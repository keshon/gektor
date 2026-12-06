package background

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/keshon/gektor/internal/agent"
)

type Stop struct{ Procs *Processes }

func (Stop) Name() string         { return "stop_background" }
func (Stop) Mode() agent.ToolMode { return agent.Exclusive }
func (Stop) Description() string {
	return "Stop a process started with start_background or start_program."
}
func (Stop) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {"id": {"type": "string"}},
		"required": ["id"]
	}`)
}

func (t Stop) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	if err := agent.RejectUnknownFields(args, "id"); err != nil {
		return "", err
	}
	// IDs are supplied by the manager, never inferred from executable names.
	proc, err := t.Procs.lookup(ctx, in.ID)
	if err != nil {
		return "", fmt.Errorf("%w; use the exact id returned by start_program/start_background. Processes launched through run_shell or Start-Process have no managed id; do not invent an id or kill processes by application name", err)
	}
	if err := t.Procs.stop(in.ID); err != nil {
		return "", err
	}
	t.Procs.mu.Lock()
	stopped := proc.info.Stopped
	t.Procs.mu.Unlock()
	if !stopped {
		return "already exited", nil
	}
	return "stopped", nil
}
