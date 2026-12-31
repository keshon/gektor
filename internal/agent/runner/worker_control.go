package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/inbox"
	"github.com/keshon/gektor/internal/llm"
)

func (g *workers) control(ctx context.Context, cmd agent.WorkerCommand) (string, error) {
	g.mu.Lock()
	if cmd.Action == "list" {
		var lines []string
		for _, w := range g.all {
			lines = append(lines, g.status(w))
		}
		g.mu.Unlock()
		if len(lines) == 0 {
			return "No workers in this run.", nil
		}
		return strings.Join(lines, "\n"), nil
	}

	w := g.find(cmd.ID)
	if w == nil {
		g.mu.Unlock()
		return "", fmt.Errorf("unknown worker %q in this run", cmd.ID)
	}
	switch cmd.Action {
	case "message":
		if w.state != workerRunning {
			status := g.status(w)
			g.mu.Unlock()
			return "", fmt.Errorf("%s; messages require a running worker", status)
		}
		err := w.inputs.Send(cmd.Text)
		g.mu.Unlock()
		if errors.Is(err, inbox.ErrInputClosed) {
			return "", fmt.Errorf("%s is finishing; collect its result", w.id)
		}
		if err != nil {
			return "", err
		}
		g.childEvent(w.id, "message_queued", map[string]any{"text": "Follow-up queued"})
		return w.id + " follow-up queued", nil
	case "extend":
		runErr := w.err
		work, err := g.extend(ctx, w, cmd.Steps)
		g.mu.Unlock()
		if err != nil {
			return "", err
		}
		g.emit(w.id, workerRunning)
		g.launch(w, func() (string, error) { return w.agent.ExtendCheckpoint(work, cmd.Steps, runErr) })
		return fmt.Sprintf("%s running with %d additional model steps", w.id, cmd.Steps), nil
	case "cancel":
		w.cancel()
		if w.state == workerCheckpoint {
			w.state, w.err = workerCancelled, context.Canceled
			w.collected = false
			g.mu.Unlock()
			g.emit(w.id, workerCancelled)
			return g.collect(ctx, w)
		}
	case "wait":
	default:
		g.mu.Unlock()
		return "", fmt.Errorf("unknown worker action %q", cmd.Action)
	}
	g.mu.Unlock()
	return g.collect(ctx, w)
}

// extend prepares a checkpoint under the worker lock. Only an explicit grant
// can restart work, and prior grants count against the ceiling.
func (g *workers) extend(ctx context.Context, w *worker, steps int) (context.Context, error) {
	if w.state != workerCheckpoint {
		return nil, fmt.Errorf("%s; only a step checkpoint can be extended", g.status(w))
	}
	if remaining := g.ceiling - w.offered; steps < 1 || steps > remaining {
		return nil, fmt.Errorf("%s has %d additional steps available under its ceiling", w.id, remaining)
	}
	if g.running() >= maxRunningWorkers {
		return nil, fmt.Errorf("wait for a running worker before extending %s", w.id)
	}
	work, cancel := context.WithDeadline(ctx, w.deadline)
	if err := work.Err(); err != nil {
		cancel()
		return nil, err
	}
	w.inputs.Start()
	w.cancel, w.done = cancel, make(chan struct{})
	w.state, w.collected = workerRunning, false
	w.offered += steps
	return work, nil
}

func (g *workers) collect(ctx context.Context, w *worker) (string, error) {
	g.mu.Lock()
	done := w.done
	g.mu.Unlock()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-done:
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	w.collected = true
	var report strings.Builder
	fmt.Fprintln(&report, g.status(w))
	fmt.Fprintf(&report, "elapsed_ms: %d\ntools_executed: %d\n", w.elapsed.Milliseconds(), w.report.ToolsExecuted)
	fmt.Fprintf(&report, "tokens: prompt=%d completion=%d cached=%d estimated=%t\n", w.report.Usage.PromptTokens, w.report.Usage.CompletionTokens, w.report.Usage.CachedTokens, w.report.Usage.Estimated)
	if w.state == workerCheckpoint {
		fmt.Fprintf(&report, "termination: step_limit (%d additional steps available)\n", g.ceiling-w.offered)
	}
	if api, ok := llm.AsAPIError(w.err); ok {
		fmt.Fprintf(&report, "backend HTTP status: %d\n", api.Status)
	}
	for _, tool := range w.report.RecentTools {
		fmt.Fprintf(&report, "tool_result: %q %q %q\n", tool.CallID, tool.Name, tool.Status)
	}
	if w.report.Summary != "" {
		fmt.Fprintf(&report, "Model partial summary: %s\n", agent.TruncateMiddle(w.report.Summary, 2048))
	}
	if w.result != "" {
		fmt.Fprintf(&report, "Model findings: %s\n", agent.TruncateMiddle(w.result, 8192))
	}
	return report.String(), nil
}

// collectRemaining joins workers at the parent's completion boundary.
// Explicitly collected results already appear in ordinary tool history.
func (g *workers) collectRemaining(ctx context.Context) []string {
	var results []string
	for _, w := range g.all {
		g.mu.Lock()
		collected := w.collected
		g.mu.Unlock()
		if collected {
			continue
		}
		result, err := g.collect(ctx, w)
		if err != nil {
			break
		}
		results = append(results, agent.TruncateMiddle(result, 4096))
	}
	return results
}
