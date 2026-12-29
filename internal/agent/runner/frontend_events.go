package runner

import (
	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/llm"
)

// EmitOutcome reports measured effects and check output in every frontend.
func EmitOutcome(e *events.Emitter, r agent.RunReport, stateFile string) {
	if e == nil {
		return
	}
	r = r.Clone()
	e.Emit("outcome", map[string]any{"outcome": r.Outcome, "tools_executed": r.ToolsExecuted, "files": r.MutatedPaths, "verification": r.Verification, "verification_receipt": r.VerificationReceipt, "warnings": r.Warnings, "resume": stateFile, "open_todos": r.OpenTodos, "summary": r.Summary})
}

// EmitStep writes one step for the CLI and session driver. harnessReply
// marks a text-only answer to a harness nudge (first reply is enough); the
// field is omitted when false so old consumers see no change. maxSteps
// carries the enforced step budget; zero omits it, for callers with no run
// behind the event.
//
// It lives here rather than beside its siblings in events because it
// takes an llm.Message, and events is a leaf by an enforced invariant.
func EmitStep(emitter *events.Emitter, label string, step int, msg llm.Message, harnessReply bool, maxSteps int) {
	if emitter == nil {
		return
	}
	ev := map[string]any{"step": step, "label": label}
	if harnessReply {
		ev["harness_reply"] = true
	}
	if maxSteps > 0 {
		ev["max_steps"] = maxSteps
	}
	if msg.Content != "" {
		ev["text"] = msg.Content
	}
	// Keep final deliberation complete so folding and reopening the live
	// block never replaces streamed text with a truncated version.
	if msg.Reasoning != "" {
		ev["reasoning"] = msg.Reasoning
	}
	calls := make([]any, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		args := string(tc.Arguments)
		if tc.InputError != "" {
			args = tc.RawArguments
		}
		calls = append(calls, map[string]any{
			// The id pairs results to calls (duplicate ids across
			// steps match the most recent open card).
			"id": tc.ID, "name": tc.Name, "args": args, "input_error": tc.InputError,
		})
	}
	if len(calls) > 0 {
		ev["tool_calls"] = calls
	}
	emitter.Emit("step", ev)
}

// EmitUsage writes backend token counts. Observers that meter context
// (TUIs, JSON streams) accumulate the latest prompt count against the
// known window; the loop itself budgets off the same numbers.
func EmitUsage(emitter *events.Emitter, step int, usage llm.Usage) {
	if emitter == nil {
		return
	}
	emitter.Emit("usage", map[string]any{
		"step":       step,
		"prompt":     usage.PromptTokens,
		"completion": usage.CompletionTokens,
		"cached":     usage.CachedTokens,
		"estimated":  usage.Estimated,
	})
}
