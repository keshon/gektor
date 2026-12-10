package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/keshon/gektor/internal/llm"
)

// ExtendCheckpoint continues a step-limited run using the same archived
// conversation and cumulative tool allowance. The caller owns the step ceiling.
func (a *Agent) ExtendCheckpoint(ctx context.Context, steps int, runErr error) (string, error) {
	if steps <= 0 || !errors.Is(runErr, ErrMaxSteps) {
		return "", fmt.Errorf("a positive step grant and a step-limited checkpoint are required")
	}

	note := fmt.Sprintf("[harness] Granted %d additional model steps. Continue from the existing findings and report any work still incomplete.", steps)
	return a.extendSteps(ctx, a.snapshot.Context(), steps, note)
}

func (a *Agent) extendSteps(ctx context.Context, history []llm.Message, steps int, text string) (string, error) {
	previous := a.Report()
	maxSteps := a.cfg.MaxSteps
	a.cfg.MaxSteps = steps
	a.priorToolCalls = previous.ToolsExecuted
	a.resetReport()
	defer func() {
		a.cfg.MaxSteps = maxSteps
		a.priorToolCalls = 0
	}()
	note := llm.Message{Role: llm.RoleUser, Harness: "budget_extension", Content: text}
	var answer string
	var err error
	if a.cfg.StateFile != "" {
		// Match the saved checkpoint and retain its full archive and compaction boundary.
		answer, err = a.resume(ctx, history, note)
	} else {
		a.checkpointLen = len(history)
		answer, err = a.resumePrepared(ctx, history, note)
	}
	a.report.merge(previous)
	return answer, err
}
