package roles

import (
	"context"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/tools/delegate"
)

// WorkerTools binds the role's fixed worker schemas to a run owner.
// An empty value is suitable for offline prompt inspection.
type WorkerTools struct {
	Start   func(ctx context.Context, callID, task, role string, steps int) (string, error)
	Control func(context.Context, agent.WorkerCommand) (string, error)
	Results func(context.Context) []string
}

func (w *WorkerTools) tools() []agent.Tool {
	if w == nil {
		return nil
	}
	return []agent.Tool{delegate.StartWorker{Start: w.Start}, delegate.ControlWorker{Control: w.Control}}
}

func (e Env) WorkerBudget() (initial, maximum int, err error) {
	return (config.Harness{DelegateSteps: e.DelegateSteps, DelegateMaxSteps: e.DelegateMaxSteps}).DelegateBudget()
}
