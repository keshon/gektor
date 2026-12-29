package agent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"time"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

// finalizeRun retains accepted work before verification and outcome persistence.
// It runs before the budget is cancelled on every initialized run exit.
func (a *Agent) finalizeRun(ctx, workCtx context.Context, st *runState, history []llm.Message, runStart int, answer string, runErr error) (string, error) {
	if a.cfg.RunTimeout > 0 && errors.Is(workCtx.Err(), context.DeadlineExceeded) && runErr != nil {
		a.closeBudget(ctx, st, history)
		runErr = ErrRunBudget
		if errors.Is(ctx.Err(), context.Canceled) {
			runErr = ctx.Err()
		}
	}

	// Even when cancelled or failed, retain accepted steering for retry.
	pending := a.cfg.Inbox.Stop()
	if len(pending) > 0 {
		history = a.acceptInputs(a.snapshot.Context(), pending, st)
	}
	ctxErr := ctx.Err()
	if ctxErr != nil && (runErr == nil || errors.Is(runErr, ErrMaxSteps)) {
		// Cancellation during the last tool call is not step exhaustion.
		runErr = ctxErr
	}

	if runErr == nil && a.cfg.Verify != nil {
		err := a.verify(ctx)
		if err != nil {
			runErr = fmt.Errorf("verification failed: %w", err)
			// A user-triggered retry needs the measured failure, not only
			// the preceding final answer. Persist it without requesting
			// another model turn automatically.
			if ctx.Err() == nil {
				message := fmt.Sprintf("Verification failed: %v\n%s", err, a.report.Verification)
				history = a.nudge(history, NudgeVerification, message)
				a.saveState(history)
			}
		}
	}

	a.observeWorkspace(ctx, st)
	if runErr == nil {
		runErr = ctx.Err()
	}

	a.report.Mutations = st.mutationCount
	a.report.MutatedPaths = st.mutatedPaths
	_, a.report.OpenTodos = a.cfg.Tools.TodoProgress()
	if st.observationErr != nil {
		a.report.Warnings = append(a.report.Warnings, "workspace observation failed: "+st.observationErr.Error())
	}
	if runErr == nil && st.observationErr != nil {
		answer = ""
		runErr = fmt.Errorf("cannot verify workspace effects: %w", st.observationErr)
	}

	if runErr == nil {
		a.report.checkEvidence()
	}

	a.report.Outcome = "completed"
	if runErr != nil {
		answer = ""
		a.report.Outcome = "failed"
		a.report.Final = ""
	}
	if ctx.Err() != nil {
		a.report.Outcome = "cancelled"
	}
	if errors.Is(runErr, ErrRunBudget) {
		a.report.Outcome = "incomplete"
	}

	if a.cfg.StateFile != "" {
		run := conversation.Run{
			Start:               runStart,
			End:                 len(a.snapshot.History),
			Outcome:             a.report.Outcome,
			Steps:               a.report.Steps,
			ChangedPaths:        slices.Clone(a.report.MutatedPaths),
			Verification:        a.report.Verification,
			VerificationReceipt: a.report.VerificationReceipt,
			Error:               conversation.FailureText(runErr),
		}
		a.snapshot.Runs = append(a.snapshot.Runs, run)
		err := a.writeSnapshot()
		if err != nil {
			a.report.Warnings = append(a.report.Warnings, "run boundary persistence failed: "+err.Error())
		}
	}

	return answer, runErr
}

// validateWiring checks the tool registry and policy before any run state is
// opened.
func (a *Agent) validateWiring() error {
	err := a.cfg.Tools.Err()
	if err != nil {
		return fmt.Errorf("tool registry: %w", err)
	}
	return a.cfg.Policy.Validate()
}

// restoreSelections restores the saved browser profile and capability state
// before the run starts.
func (a *Agent) restoreSelections(ctx context.Context) error {
	if a.cfg.Browser != nil {
		err := a.cfg.Browser.SelectProfile(a.snapshot.Browser)
		if err != nil {
			return fmt.Errorf("restore browser profile: %w", err)
		}
	}
	if a.cfg.Catalog != nil {
		err := a.cfg.Catalog.Restore(ctx, a.snapshot.Capabilities)
		if err != nil {
			return fmt.Errorf("restore capabilities: %w", err)
		}
	}

	return nil
}

// resetReport opens a fresh report before run validation, so a preparation
// failure cannot expose the previous run's outcome.
func (a *Agent) resetReport() {
	a.report = RunReport{MaxSteps: a.cfg.MaxSteps, Archive: a.cfg.StateFile}
}

// startRun records the archive boundary before accepting tools or steering.
func (a *Agent) startRun(history []llm.Message) ([]llm.Message, int) {
	runStart := len(a.snapshot.History)
	if runStart == 2 {
		runStart = 1
	}

	hasRequest := false
	for _, msg := range history[a.checkpointLen:] {
		if msg.Role == llm.RoleUser {
			hasRequest = true
			break
		}
	}

	if !hasRequest {
		runStart = 1
		if len(a.snapshot.Runs) > 0 {
			runStart = a.snapshot.Runs[len(a.snapshot.Runs)-1].Start
		}
	}
	n := len(a.snapshot.History)
	if hasRequest && n > 0 && len(a.snapshot.History[n-1].ToolCalls) > 0 {
		runStart = n - 1
	}

	a.report.VerificationReceipt = &conversation.VerificationReceipt{Disposition: conversation.VerificationNotRequested}
	if a.cfg.Verify != nil {
		a.report.VerificationReceipt.Disposition = conversation.VerificationNotRun
		a.report.VerificationReceipt.Command = a.cfg.VerifyCommand
	}
	a.cfg.Inbox.Start()
	inputStart := a.checkpointLen
	if inputStart == 2 && len(history) == 2 {
		inputStart = 1
	}
	inputs := history[inputStart:]
	history = a.withDirective(history)
	history = a.withSkillIndex(history, inputs)
	a.saveState(history)

	return history, runStart
}

// prepareRun may fail after initialization; finalization still owns that exit.
func (a *Agent) prepareRun(ctx, workCtx context.Context, st *runState, history []llm.Message) ([]llm.Message, error) {
	if a.cfg.Changes != nil {
		err := a.cfg.Changes.Begin(workCtx)
		if err != nil {
			return history, fmt.Errorf("observe workspace: %w", err)
		}
		st.observing = true
	}

	// Restore the task checklist when resuming a saved conversation.
	a.rehydrateTodo(ctx)

	if a.cfg.Catalog != nil {
		err := a.cfg.Catalog.Prepare(workCtx)
		if err != nil {
			return history, fmt.Errorf("prepare tools: %w", err)
		}
	}

	return history, nil
}

type runState struct {
	// Workspace effects, from the observer or the tool pipeline.
	observing      bool
	observationErr error
	mutationCount  int
	mutatedPaths   []string

	// Token accounting for context projection and compaction.
	lastPromptTokens   int
	lastCompactTokens  int
	lastPromptEstimate int

	// Recovery from an empty finish or a context overflow.
	emptyFinishRetried bool
	overflowRetried    bool
	compactErr         error

	// Repetition guard: the loop stops offering tools after maxRepeatedSteps
	// identical signatures. A mutation clears it; repeating across a write is
	// work, not a spin.
	repeatSignature    string
	repeatCount        int
	observations       [][32]byte
	observationWarning bool
}

func (st *runState) addPaths(paths []string) {
	for _, p := range paths {
		if !slices.Contains(st.mutatedPaths, p) {
			st.mutatedPaths = append(st.mutatedPaths, p)
		}
	}
}

// verify runs the configured check once after the final answer and records
// its measured receipt; a model's final text is not itself evidence.
func (a *Agent) verify(ctx context.Context) error {
	started := time.Now()
	output, err := a.cfg.Verify(ctx)
	receipt := a.report.VerificationReceipt
	receipt.DurationMS = time.Since(started).Milliseconds()
	receipt.Output = TruncateMiddle(output, 8192)
	a.report.Verification = receipt.Output

	// A callback that ignores cancellation cannot turn a stopped check into a pass.
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err == nil {
		receipt.Disposition = conversation.VerificationPassed
		if receipt.Command != "" {
			code := 0
			receipt.ExitCode = &code
		}
		return nil
	}

	receipt.Error = TruncateMiddle(err.Error(), 8192)
	var exitError *exec.ExitError
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		receipt.Disposition = conversation.VerificationCancelled
	case errors.As(err, &exitError):
		receipt.Disposition = conversation.VerificationFailed
		if code := exitError.ExitCode(); code >= 0 {
			receipt.ExitCode = &code
		}
	case receipt.Command != "":
		receipt.Disposition = conversation.VerificationError
	default:
		// Non-shell validators report a rejected check through their error.
		receipt.Disposition = conversation.VerificationFailed
	}
	return err
}

// observeWorkspace measures effects during budget closing and finalization,
// including changes made by shell, MCP, or failed tool calls.
func (a *Agent) observeWorkspace(ctx context.Context, st *runState) {
	if !st.observing {
		return
	}

	paths, err := a.cfg.Changes.Observe(ctx)
	if err != nil {
		st.observationErr = err
		return
	}

	st.addPaths(paths)
	st.mutationCount = len(paths)
}
