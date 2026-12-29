package agent

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
)

type finishOutcome struct {
	done    bool
	answer  string
	err     error
	history []llm.Message
}

// Only incomplete or malformed responses need another model turn.
func (a *Agent) handleFinish(st *runState, resp llm.ChatResponse, leaked bool, history []llm.Message) finishOutcome {
	if resp.FinishReason == "length" {
		if strings.TrimSpace(resp.Message.Content) == "" && len(resp.Message.ToolCalls) == 0 {
			warning := fmt.Sprintf("Generation limit reached after %d completion tokens without an answer or tool call.", resp.Usage.CompletionTokens)
			a.report.Warnings = append(a.report.Warnings, warning)
		}
		return finishOutcome{history: a.nudge(history, NudgeTruncated, prompts.Truncated+a.hint("truncated"))}
	}
	if leaked {
		return finishOutcome{history: a.nudge(history, NudgeLeak, prompts.LeakDetected)}
	}
	if strings.TrimSpace(resp.Message.Content) == "" {
		if !st.emptyFinishRetried {
			st.emptyFinishRetried = true
			return finishOutcome{history: a.nudge(history, NudgeTruncated, "The response was empty. Return an answer or a tool call.")}
		}
		return finishOutcome{done: true, history: history, err: fmt.Errorf("empty response after retry")}
	}
	a.report.Final = resp.Message.Content
	return finishOutcome{done: true, answer: resp.Message.Content, history: history}
}

const (
	NudgeOverflow     = "overflow"
	NudgeTruncated    = "truncated"
	NudgeLeak         = "leak"
	NudgeCompact      = conversation.CompactHarness
	NudgeRepeating    = "repeating"
	NudgeVerification = "verification"
	NudgeRecovery     = "capability_recovery"
	// HarnessDirective marks the run-mode message that states this role's stance.
	HarnessDirective = "directive"
	harnessPrefix    = llm.HarnessPrefix
)

func harnessText(text string) string { return harnessPrefix + text }

func (a *Agent) notifyNudge(kind, text string) {
	if a.cfg.OnNudge != nil {
		a.cfg.OnNudge(kind, text)
	}
}

func (a *Agent) nudge(history []llm.Message, kind, text string) []llm.Message {
	return a.runtimeNudge(history, kind, text, "")
}

func (a *Agent) runtimeNudge(history []llm.Message, kind, text string, runtime llm.RuntimeKind) []llm.Message {
	marked := harnessText(text)
	a.notifyNudge(kind, marked)
	return append(history, llm.Message{Role: llm.RoleUser, Content: marked, Harness: kind, Runtime: runtime})
}

var onlyJSON = regexp.MustCompile(`(?i)(?:^|[.!?:;\n])\s*(?:please\s+)?(?:return only (?:a )?json|respond only with json|(?:верни|ответь) только json)\b`)

// Only the latest user request can trigger a format correction. Keep the
// original answer in history instead of silently discarding caveats.
func fencedJSONOnlyReply(history []llm.Message) bool {
	last := len(history) - 1
	if last < 1 || !strings.HasPrefix(strings.TrimSpace(history[last].Content), "```json") {
		return false
	}

	for i := last - 1; i >= 0; i-- {
		msg := history[i]
		if msg.Role != llm.RoleUser || msg.Harness != "" || msg.Runtime != "" {
			continue
		}
		return onlyJSON.MatchString(msg.Content)
	}
	return false
}
