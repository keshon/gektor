package agent

import (
	"context"
	"strings"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

// pruneMinimumTokens keeps large-window compaction from firing on small gains.
const pruneMinimumTokens = 20000

// projectPrompt anchors the estimate to the last provider count and adds
// newly appended content. It is still approximate for an unknown tokenizer.
func (st *runState) projectPrompt(estimate int) int {
	if st.lastPromptEstimate > 0 && st.lastPromptTokens > 0 {
		return max(1, st.lastPromptTokens+estimate-st.lastPromptEstimate)
	}
	return estimate
}

// effectiveMaxTokens reserves space against the current projected input.
func (a *Agent) effectiveMaxTokens(lastPromptTokens int) int {
	if a.cfg.ContextLimit <= 0 {
		return a.cfg.MaxTokens
	}
	promptEstimate := lastPromptTokens
	if promptEstimate <= 0 {
		// System prompt and tool schemas alone are routinely over 1000 tokens.
		promptEstimate = 1536
	}
	const safetyMargin = 256 // chat template and role overhead
	room := a.cfg.ContextLimit - promptEstimate - safetyMargin
	if room < 1 {
		room = 1 // the backend reports an overflow if even this cannot fit
	}
	if room > a.cfg.MaxTokens {
		return a.cfg.MaxTokens
	}
	return room
}

// defaultCompactAtPercent is a share of the full input and output window.
const defaultCompactAtPercent = 85

// compactionCooldown is how much the prompt must grow past the last
// compaction before another pass is worth its price. Compaction rewrites
// history from the notice onward, so a caching backend re-reads everything.
// Without a cooldown, a keep-window above the threshold compacts every step:
// each pass drops one group, the next adds one back, and the notice changes.
// One measured loop turned 9 of 12 steps into full re-reads. Overflow recovery
// still compacts immediately.
const compactionCooldownNumerator = 20

func (a *Agent) compactionCooldown() int {
	return max(a.cfg.ContextLimit/compactionCooldownNumerator, 512)
}

// maybeCompact drops old step groups after the prompt passes the threshold. It
// may run again later in a long run, bounded by compactionCooldown; an
// unchanged history stops it from repeating to no effect.
func (a *Agent) maybeCompact(ctx context.Context, history *[]llm.Message, usage llm.Usage, st *runState) bool {
	if a.cfg.ContextLimit <= 0 || a.cfg.CompactKeepSteps < 0 || usage.PromptTokens <= 0 {
		return false
	}
	if usage.PromptTokens*100/a.cfg.ContextLimit < a.cfg.CompactAtPercent {
		return false
	}
	// Small windows compact on percent alone; large windows also require
	// enough absolute tokens to be worth the churn.
	if a.cfg.ContextLimit >= 32000 && usage.PromptTokens < pruneMinimumTokens {
		return false
	}
	// Still over the line from the last pass, and not enough new work has
	// happened for another pass to free anything the first one could not.
	if st.lastCompactTokens > 0 && usage.PromptTokens < a.cfg.ContextLimit-256 && usage.PromptTokens < st.lastCompactTokens+a.compactionCooldown() {
		return false
	}
	inputBudget := a.compactInputBudget()
	compacted := a.compactRecent(*history, false)
	if !compactionChanged(*history, compacted) {
		return false
	}
	a.captureHistory(*history)
	compacted, err := a.prepareCompaction(ctx, *history, compacted, inputBudget)
	if err != nil {
		st.compactErr = err
		return false
	}
	a.compactContext(*history, compacted)
	*history = compacted
	st.lastCompactTokens = usage.PromptTokens
	// Put the notice itself on the event stream so observers know where the
	// dropped turns went.
	if len(compacted) > 2 && strings.HasPrefix(compacted[2].Content, harnessPrefix) {
		a.notifyNudge(NudgeCompact, compacted[2].Content)
	}
	return true
}

func compactionChanged(previous, next []llm.Message) bool {
	return len(next) < len(previous) || len(next) == len(previous) &&
		len(next) > 2 && next[2].Content != previous[2].Content
}

// Keep a bounded recent tail even when the model offers a much larger window.
const compactRecentTokens = 20000

func (a *Agent) compactRecent(history []llm.Message, overflow bool) []llm.Message {
	if len(history) <= 2 {
		return history
	}
	facts, rest := splitNotice(history[2:])
	groups := stepGroups(rest)
	keep := len(groups)
	target := compactRecentTokens
	if a.cfg.ContextLimit > 0 {
		target = min(target, max(1, a.compactInputBudget()/2))
	}
	if overflow {
		target = max(1, target/2)
		keep = max(0, keep-1)
	}
	if limit := a.cfg.CompactKeepSteps; limit > 0 {
		if overflow {
			limit = max(1, limit/2)
		}
		keep = min(keep, limit)
	}

	cut := len(groups)
	for cut > len(groups)-keep {
		cost := llm.EstimatePromptTokens(llm.ChatRequest{Messages: groups[cut-1]})
		if cost > target {
			break
		}
		target -= cost
		cut--
	}
	return compactGroups(history, facts, groups, cut)
}

func (a *Agent) compactInputBudget() int {
	inputBudget := a.cfg.ContextLimit - 256
	if a.cfg.ContextLimit >= 2048 {
		inputBudget = a.cfg.ContextLimit - min(a.cfg.MaxTokens, max(1024, a.cfg.ContextLimit/4)) - 512
	}
	return inputBudget
}

// CompactFile mechanically compacts a saved snapshot in place: the
// same compactHistory the loop uses, invoked on demand (/compact)
// instead of at the usage threshold. Writes only when something actually
// dropped, through the same atomic writer as saveState. An error leaves the
// snapshot untouched.
//
// The compacted history is returned rather than left for the caller to read
// back: it was already decoded here, and the /compact path read the same
// file a second time purely to get it.
func CompactFile(stateFile string, keepSteps int) (before, after int, history []llm.Message, err error) {
	writer, err := conversation.OpenWriter(stateFile)
	if err != nil {
		return 0, 0, nil, err
	}
	defer writer.Close()

	snapshot, err := writer.Load()
	if err != nil {
		return 0, 0, nil, err
	}
	history = snapshot.Context()
	before = len(history)
	compacted := compactHistory(history, keepSteps)
	if len(compacted) < len(history) {
		compacted, err = retainArchivedInstructions(snapshot, compacted)
		if err != nil {
			return before, before, history, err
		}
	}
	after = len(compacted)
	if after >= before {
		return before, after, history, nil
	}
	snapshot.Compact(compacted)
	if err := writer.Save(snapshot); err != nil {
		return before, after, history, err
	}
	return before, after, compacted, nil
}
