package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
)

const checkpointSchema = `{"type":"object","properties":{"goal":{"type":"string"},"decisions":{"type":"array","items":{"type":"string"}},"completed":{"type":"array","items":{"type":"string"}},"remaining":{"type":"array","items":{"type":"string"}},"evidence":{"type":"array","items":{"type":"string"}}},"required":["goal","decisions","completed","remaining","evidence"],"additionalProperties":false}`

const checkpointGrammar = `root ::= "{" ws "\"goal\"" ws ":" ws string ws "," ws "\"decisions\"" ws ":" ws array ws "," ws "\"completed\"" ws ":" ws array ws "," ws "\"remaining\"" ws ":" ws array ws "," ws "\"evidence\"" ws ":" ws array ws "}"
array ::= "[" ws (string ws ("," ws string ws)*)? "]"
string ::= "\"" ([^"\\\x00-\x1F] | "\\" (["\\/bfnrt] | "u" [0-9a-fA-F] [0-9a-fA-F] [0-9a-fA-F] [0-9a-fA-F]))* "\""
ws ::= [ \t\n\r]*`

// prepareCompaction keeps the mechanical projection as a fallback while the
// checkpoint model runs. A cancelled run keeps its previous projection.
func (a *Agent) prepareCompaction(ctx context.Context, previous, next []llm.Message, budget int) ([]llm.Message, error) {
	mechanical, err := retainArchivedInstructions(a.snapshot, next)
	if err != nil || !a.cfg.Summarize {
		return mechanical, err
	}

	summarized, summaryErr := a.checkpoint(ctx, previous, mechanical)
	if summaryErr == nil && budget > 0 {
		summarized, summaryErr = a.fitCheckpoint(summarized, budget)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if summaryErr == nil {
		return summarized, nil
	}

	if budget > 0 {
		fitted, fitErr := a.fitCheckpoint(mechanical, budget)
		if fitErr != nil {
			return nil, errors.Join(summaryErr, fitErr)
		}
		mechanical = fitted
	}
	if a.cfg.OnProgress != nil {
		a.cfg.OnProgress(llm.Progress{Phase: "checkpoint", Detail: "Checkpoint unavailable. Retaining verifiable facts and recent turns."})
	}
	return mechanical, nil
}

// Checkpoints summarize work, never replace the verbatim user instructions
// carried by compactHistory. No tool execution, silent repair or retry loop.
func (a *Agent) checkpoint(ctx context.Context, previous, next []llm.Message) ([]llm.Message, error) {
	if a.cfg.Client == nil {
		return nil, fmt.Errorf("no checkpoint client")
	}
	facts, ok := parseFacts(strings.TrimPrefix(next[2].Content, harnessPrefix))
	if !ok {
		return nil, fmt.Errorf("invalid compact projection")
	}
	var transcript strings.Builder
	if facts.checkpoint != "" {
		transcript.WriteString("Previous checkpoint (may be superseded):\n" + facts.checkpoint + "\n")
	}
	for index, msg := range previous {
		if msg.Role == llm.RoleSystem {
			continue
		}
		archiveIndex, archived := a.snapshot.ContextArchiveIndex(index)
		label := fmt.Sprintf("Archive message %d", archiveIndex+1)
		if !archived {
			label = "Previous summary (unverified)"
		}
		fmt.Fprintf(&transcript, "%s (%s, call_id=%s, status=%s): %s\n", label, msg.Role, msg.ToolCallID, observedStatus(msg), TruncateMiddle(msg.Content, 2400))
		for _, call := range msg.ToolCalls {
			fmt.Fprintf(&transcript, "Call %s %s: %s\n", call.ID, call.Name, TruncateMiddle(string(call.Arguments), 1200))
		}
	}
	output := min(a.cfg.MaxTokens, 2048)
	budget := 16000
	if a.cfg.ContextLimit > 0 {
		budget = min(budget, (a.cfg.ContextLimit-output-1024)*3)
	}
	if budget < 1024 {
		return nil, fmt.Errorf("insufficient context for a checkpoint")
	}
	text := TruncateMiddle(transcript.String(), budget)
	req := llm.ChatRequest{
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: prompts.Checkpoint},
			{Role: llm.RoleUser, Content: "Session excerpts (some long messages are explicitly shortened):\n" + text},
		}, MaxTokens: output, Temperature: a.cfg.Temperature, JSONSchema: checkpointSchema, Grammar: checkpointGrammar,
	}
	if a.cfg.OnProgress != nil {
		a.cfg.OnProgress(llm.Progress{Phase: "checkpoint", Detail: "summarizing session in a separate bounded context"})
	}
	req.OnProgress = func(p llm.Progress) {
		if a.cfg.OnProgress != nil {
			p.Subphase, p.Phase = p.Phase, "checkpoint"
			a.cfg.OnProgress(p)
		}
	}
	resp, err := llm.ChatWithRetry(ctx, a.cfg.Client, req, llm.DefaultRetryPolicy())
	if err != nil {
		return nil, err
	}
	if resp.FinishReason == "length" {
		return nil, fmt.Errorf("checkpoint reached its %d-token generation limit before finishing (summary: %d bytes, reasoning: %d bytes); previous context was not changed", output, len(resp.Message.Content), len(resp.Message.Reasoning))
	}
	if len(resp.Message.ToolCalls) != 0 {
		return nil, fmt.Errorf("checkpoint returned %d tool calls instead of a JSON summary; no checkpoint tools were executed", len(resp.Message.ToolCalls))
	}
	if len(resp.Message.Content) > 12000 {
		return nil, fmt.Errorf("checkpoint summary exceeded its 12000-byte limit (%d bytes)", len(resp.Message.Content))
	}
	if err := validateArguments(json.RawMessage(resp.Message.Content), json.RawMessage(checkpointSchema)); err != nil {
		return nil, fmt.Errorf("invalid checkpoint: %w", err)
	}
	var summary map[string]json.RawMessage
	_ = json.Unmarshal([]byte(resp.Message.Content), &summary) // validated above
	// Rebuild from the immutable originals each time, never from the previous
	// model summary. Successful execution alone does not prove task completion.
	summary["evidence"], _ = json.Marshal(checkpointEvidence(a.snapshot.History))
	encoded, _ := json.Marshal(summary)
	facts.checkpoint = string(encoded)
	next = append([]llm.Message(nil), next...)
	next[2] = llm.Message{Role: llm.RoleUser, Content: facts.notice(), Harness: NudgeCompact, Runtime: llm.RuntimeCompactedContext}
	return next, nil
}

func observedStatus(msg llm.Message) string {
	if msg.ToolFailed == nil {
		return "unknown"
	}
	if *msg.ToolFailed {
		return "failed"
	}
	return "succeeded"
}

// The last six results include failures and mutations, preserving their order
// instead of cherry-picking successful checks. Full records remain searchable.
func checkpointEvidence(history []llm.Message) []string {
	ids := make([]int, 0, 6)
	for i := len(history) - 1; i >= 0 && len(ids) < 6; i-- {
		if history[i].Role == llm.RoleTool {
			ids = append(ids, i)
		}
	}
	evidence := make([]string, 0, len(ids))
	for j := len(ids) - 1; j >= 0; j-- {
		i := ids[j]
		msg := history[i]
		call := "unmatched call " + msg.ToolCallID
		found := false
		for n := i - 1; n >= 0 && !found; n-- {
			for _, tc := range history[n].ToolCalls {
				if tc.ID == msg.ToolCallID && tc.ID != "" {
					call = tc.Name + " " + TruncateMiddle(string(tc.Arguments), 180)
					found = true
					break
				}
			}
		}
		evidence = append(evidence, fmt.Sprintf("archive #%d: %s; execution=%s; status=%s; excerpt=%s", i+1, TruncateMiddle(call, 240), observedStatus(msg), TruncateMiddle(msg.ToolStatus, 60), TruncateMiddle(msg.Content, 360)))
	}
	return evidence
}

// Summarization adds content too. Trim whole retained groups after it, without
// another summary call, so the main model still has a useful output allowance.
func (a *Agent) fitCheckpoint(projection []llm.Message, budget int) ([]llm.Message, error) {
	projection = a.withCapabilityInstructions(projection)
	facts, ok := parseFacts(strings.TrimPrefix(projection[2].Content, harnessPrefix))
	if !ok {
		return nil, fmt.Errorf("invalid checkpoint projection")
	}
	groups := stepGroups(projection[3:])
	for llm.EstimatePromptTokens(a.modelRequest(projection)) > budget && len(groups) > 1 {
		facts.add(groups[:1])
		groups = groups[1:]
		next := append([]llm.Message(nil), projection[:2]...)
		next = append(next, llm.Message{Role: llm.RoleUser, Content: facts.notice(), Harness: NudgeCompact, Runtime: llm.RuntimeCompactedContext})
		for _, group := range groups {
			next = append(next, group...)
		}
		var err error
		projection, err = retainArchivedInstructions(a.snapshot, next)
		if err != nil {
			return nil, err
		}
		projection = a.withCapabilityInstructions(projection)
		facts, _ = parseFacts(strings.TrimPrefix(projection[2].Content, harnessPrefix))
	}
	if llm.EstimatePromptTokens(a.modelRequest(projection)) > budget {
		return nil, fmt.Errorf("checkpoint, protected instructions and tools leave insufficient generation room; use a larger context")
	}
	return projection, nil
}

// Rebuild protected user instructions from the original archive, including
// sessions compacted by older releases. Attached file snapshots stay available
// through read_history and do not crowd out the operator's instructions.
func retainArchivedInstructions(snapshot conversation.Snapshot, projection []llm.Message) ([]llm.Message, error) {
	if len(projection) < 3 {
		return projection, nil
	}
	facts, ok := parseFacts(strings.TrimPrefix(projection[2].Content, harnessPrefix))
	if !ok {
		return projection, nil
	}
	cut := len(snapshot.History) - len(projection[3:])
	if cut < 2 || cut > len(snapshot.History) {
		return nil, fmt.Errorf("invalid archive projection")
	}
	facts.asks = nil
	for _, msg := range snapshot.History[2:cut] {
		if msg.Role != llm.RoleUser || msg.Harness != "" {
			continue
		}
		if text := droppedAsk(conversation.DisplayInput(msg.Content)); text != "" {
			facts.asks = append(facts.asks, text)
		}
	}
	text := facts.notice()
	if len(text) > maxNoticeBytes {
		return nil, fmt.Errorf("protected user instructions exceed the 64 KiB compaction budget; archive retained, context was not compacted")
	}
	next := append([]llm.Message(nil), projection...)
	if next[2].Content != text {
		next[2].Request = 0
	}
	next[2].Content = text
	next[2].Harness = NudgeCompact
	next[2].Runtime = llm.RuntimeCompactedContext
	return next, nil
}
