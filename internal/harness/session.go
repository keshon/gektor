package harness

import (
	"context"
	"fmt"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/contentcheck"
	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/inbox"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/roles"
)

func (s *Session) build(ctx context.Context) (*agent.Agent, *events.Emitter, roles.Env, error) {
	emitter := events.NewSink(s.cfg.Events)

	askFn := s.asker()

	env := s.cfg.Env
	observer := &sessionObserver{emitter: emitter, previous: env}
	env = observer.observe(env)
	env.Inbox = &s.inbox

	// Refresh once before construction so display and execution share model facts.
	if env.RefreshModelFacts != nil {
		env = env.Refreshed(ctx)
		emitter.Emit("backend", map[string]any{"model": env.Model, "context_limit": env.ContextLimit, "context_window": env.ContextWindow, "context_estimated": env.ContextEstimated})
	}

	var a *agent.Agent
	// Each session owns its reporter and routes findings through its event sink.
	env.Checks = contentcheck.NewReporter(env.Rules, observer.finding)
	var err error
	if s.cfg.WorkflowRecipe != "" {
		a, err = roles.WorkflowAuthor(env, s.cfg.WorkflowRecipe, s.cfg.StateFile)
	} else if s.cfg.Plan {
		emitter.Emit("plan_mode", map[string]any{"read_only": true})
		a, err = roles.Planner(env, "plan", s.cfg.StateFile, askFn)
	} else {
		var verification *roles.Verification
		if s.cfg.Verify != nil {
			verification = &roles.Verification{Run: s.cfg.Verify, Command: s.cfg.VerifyCommand}
		}
		a, err = roles.Interactive(env, "", s.cfg.StateFile, askFn, verification)
	}
	if err != nil {
		return nil, emitter, env, err
	}
	observer.agent = a

	return a, emitter, env, nil
}

// Run executes the task to completion and returns the final answer.
// Framing (run start/end) is the caller's job: in-process callers have
// call boundaries, and wire transports add their own. Session streams
// step events only.
func (s *Session) Run(ctx context.Context) (string, error) {
	diagnostics := s.diagnostics()
	defer diagnostics.Close()
	if strings.TrimSpace(s.cfg.Task) == "" && len(s.cfg.Images) == 0 {
		return "", fmt.Errorf("run: task is empty")
	}
	a, emitter, env, err := s.build(ctx)
	if err != nil {
		return "", err
	}
	defer s.finish(a, emitter, env)
	ans, err := a.Run(ctx, s.cfg.Task, s.cfg.Images...)
	if err != nil && s.cfg.WorkflowRecipe == "" {
		if resAns, resErr, ok := agent.BudgetContinue(ctx, a, err, s.cfg.StateFile, s.cfg.Answer); ok {
			ans, err = resAns, resErr
		}
	}
	return ans, err
}

// asker builds the ask_user implementation over the session suspender,
// sharing one question budget across Run and Resume calls. Resume runs
// used to refuse all questions; a follow-up that needs clarification
// should ask like any other turn.
func (s *Session) asker() func(context.Context, string) (string, error) {
	return s.askerBudget.Ask(s.cfg.Answer, s.cfg.AskPrompt)
}

// Resume recovers an interrupted run. A pending question is answered through
// ResumeAnswer or the operator gate before generation continues.
func (s *Session) Resume(ctx context.Context, history []llm.Message, note string, images ...string) (string, error) {
	return s.resume(ctx, history, note, images, true)
}

// Continue starts a new user turn from history, including a fork. Outstanding
// tool calls are closed without prompting; note and images reach the new turn.
func (s *Session) Continue(ctx context.Context, history []llm.Message, note string, images ...string) (string, error) {
	return s.resume(ctx, history, note, images, false)
}

func (s *Session) resume(ctx context.Context, history []llm.Message, note string, images []string, answerPendingQuestion bool) (string, error) {
	diagnostics := s.diagnostics()
	defer diagnostics.Close()
	if s.cfg.WorkflowRecipe != "" {
		return "", fmt.Errorf("workflow draft sessions do not support resume")
	}
	a, emitter, env, err := s.build(ctx)
	if err != nil {
		return "", err
	}
	defer s.finish(a, emitter, env)
	var ans string
	if callID, question, paused := agent.PausedOnQuestion(a.Tools(), history); answerPendingQuestion && paused {
		reply := agent.SuspendReply{Answer: s.cfg.ResumeAnswer}
		var rerr error
		if s.cfg.ResumeAnswer == "" {
			if s.cfg.AskPrompt != nil {
				question = s.cfg.AskPrompt(question)
			}
			reply, rerr = s.cfg.Answer(ctx, agent.SuspendRequest{Kind: agent.SuspendAsk, Prompt: question})
		}
		if rerr != nil {
			return "", rerr
		}
		ans, err = a.ResumeWithAnswer(ctx, history, agent.ResumeAnswer{
			CallID: callID,
			Answer: reply.Answer,
			Note:   note,
			Images: images,
		})
	} else {
		ans, err = a.Resume(ctx, history, note, images...)
	}
	if err != nil {
		if resAns, resErr, ok := agent.BudgetContinue(ctx, a, err, s.cfg.StateFile, s.cfg.Answer); ok {
			ans, err = resAns, resErr
		}
	}
	return ans, err
}

func (s *Session) finish(a *agent.Agent, e *events.Emitter, env roles.Env) {
	env.Sweep(a.MutatedPaths())
	s.lastReport = a.Report()
	EmitOutcome(e, s.lastReport, s.cfg.StateFile)
}

// Report returns the measured outcome of the most recent run or continuation.
func (s *Session) Report() agent.RunReport { return s.lastReport.Clone() }

// EmitOutcome reports measured effects and check output in every frontend.
func EmitOutcome(e *events.Emitter, r agent.RunReport, stateFile string) {
	if e == nil {
		return
	}
	r = r.Clone()
	e.Emit("outcome", map[string]any{"outcome": r.Outcome, "files": r.MutatedPaths, "verification": r.Verification, "verification_receipt": r.VerificationReceipt, "warnings": r.Warnings, "resume": stateFile, "open_todos": r.OpenTodos, "summary": r.Summary})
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

// Submit queues steering for the next complete model/tool boundary.
// ErrInputClosed means the caller should start a follow-up turn instead.
func (s *Session) Submit(text string, images ...string) error { return s.inbox.Send(text, images...) }
func (s *Session) PendingInputCount() int                     { return s.inbox.Len() }
func (s *Session) PendingInput() (llm.Message, int)           { return s.inbox.Latest() }
func (s *Session) RecallInput() (llm.Message, bool)           { return s.inbox.RecallLatest() }

// SetSteering controls tool admission without restarting the session.
func (s *Session) SetSteering(enabled bool)              { s.inbox.SetSteering(enabled) }
func (s *Session) InputPreview() (llm.Message, int, int) { return s.inbox.Preview() }

// PendingInputs snapshots the queue without transferring attachment ownership.
func (s *Session) PendingInputs() []inbox.QueuedInput     { return s.inbox.Inputs() }
func (s *Session) EditInput(id uint64, text string) error { return s.inbox.EditInput(id, text) }
func (s *Session) RemoveInput(id uint64) error            { return s.inbox.RemoveInput(id) }
