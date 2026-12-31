package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/inbox"
	"github.com/keshon/gektor/internal/roles"
)

const (
	maxRunningWorkers = 2
	maxRunWorkers     = 8
)

type workerState string

const (
	workerRunning    workerState = "running"
	workerCheckpoint workerState = "checkpoint"
	workerCompleted  workerState = "completed"
	workerCancelled  workerState = "cancelled"
	workerFailed     workerState = "failed"
)

// workers belongs to one parent run. Only worker goroutines execute the child
// agents. The mutex guards lifecycle, results and collection state.
type workers struct {
	mu sync.Mutex
	wg sync.WaitGroup

	env         roles.Env
	parentState string
	steps       int
	ceiling     int
	all         []*worker
}

type worker struct {
	id     string
	inputs *inbox.Inbox
	agent  *agent.Agent

	cancel    context.CancelFunc
	done      chan struct{}
	state     workerState
	report    agent.RunReport
	result    string
	err       error
	started   time.Time
	deadline  time.Time
	elapsed   time.Duration
	offered   int
	collected bool
}

func (g *workers) start(ctx context.Context, callID, task, role string, requested int) (string, error) {
	if callID == "" || strings.TrimSpace(task) == "" {
		return "", fmt.Errorf("a start call ID and non-empty task are required")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	steps := g.steps
	if requested < 0 || requested > g.ceiling {
		return "", fmt.Errorf("initial steps must fit within the %d-step worker ceiling", g.ceiling)
	}
	if requested > 0 {
		steps = requested
	}

	id := agent.WorkerID(callID)
	g.mu.Lock()
	if existing := g.find(id); existing != nil {
		status := g.status(existing)
		g.mu.Unlock()
		return status, nil
	}
	if len(g.all) >= maxRunWorkers || g.running() >= maxRunningWorkers {
		g.mu.Unlock()
		return "", fmt.Errorf("worker capacity reached (%d concurrent, %d per run); collect or cancel active work", maxRunningWorkers, maxRunWorkers)
	}

	// Bound child work even when the parent has no deadline. The parent
	// work context may carry an earlier deadline.
	const workerTimeout = 10 * time.Minute
	started := time.Now()
	work, cancel := context.WithDeadline(ctx, started.Add(workerTimeout))
	deadline, _ := work.Deadline()
	w := &worker{
		id:       id,
		inputs:   &inbox.Inbox{},
		cancel:   cancel,
		done:     make(chan struct{}),
		state:    workerRunning,
		started:  started,
		deadline: deadline,
		offered:  steps,
	}
	child, err := roles.ReadOnlyWorker(g.env, roles.WorkerSpec{
		Role:        role,
		ID:          id,
		ParentState: g.parentState,
		Inbox:       w.inputs,
		Steps:       steps,
	})
	if err != nil {
		cancel()
		g.mu.Unlock()
		return "", fmt.Errorf("create worker: %w", err)
	}
	w.agent = child
	g.all = append(g.all, w)
	g.mu.Unlock()

	g.childEvent(w.id, "status", map[string]any{"text": string(workerRunning), "parent_call_id": callID})
	g.launch(w, func() (string, error) { return w.agent.Run(work, task) })
	return fmt.Sprintf("%s running (%d initial steps, %d cumulative ceiling). Use its ID with delegate_control.", id, steps, g.ceiling), nil
}

func (g *workers) launch(w *worker, run func() (string, error)) {
	done, cancel := w.done, w.cancel
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		defer cancel()
		result, err := run()
		report := w.agent.Report()
		if err == nil && strings.TrimSpace(result) == "" {
			err = fmt.Errorf("worker returned an empty result")
		}

		state := workerCompleted
		switch {
		case errors.Is(err, agent.ErrMaxSteps):
			state = workerCheckpoint
		case errors.Is(err, context.Canceled):
			state = workerCancelled
		case err != nil:
			state = workerFailed
		}

		g.emit(w.id, state)
		g.mu.Lock()
		w.result, w.err, w.report = result, err, report
		w.state, w.elapsed = state, time.Since(w.started)
		close(done)
		g.mu.Unlock()
	}()
}

func (g *workers) emit(id string, state workerState) {
	g.childEvent(id, "status", map[string]any{"text": string(state)})
}

func (g *workers) childEvent(id, kind string, fields map[string]any) {
	if g.env.ChildEvents == nil {
		return
	}
	g.env.ChildEvents.Handle(events.Event{
		Name: "child",
		Fields: map[string]any{
			"call_id": id,
			"kind":    kind,
			"fields":  fields,
		},
	})
}

// find, running, and status are called under mu.
func (g *workers) find(id string) *worker {
	for _, w := range g.all {
		if w.id == id {
			return w
		}
	}
	return nil
}

func (g *workers) running() int {
	count := 0
	for _, w := range g.all {
		if w.state == workerRunning {
			count++
		}
	}
	return count
}

func (g *workers) status(w *worker) string {
	return fmt.Sprintf("%s %s (%d model steps used, %d granted)", w.id, w.state, w.report.Steps, w.offered)
}

func (g *workers) close() {
	for _, w := range g.all {
		w.cancel()
	}
	g.wg.Wait()
}
