package background

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/keshon/gektor/internal/agent"
)

type Wait struct{ Procs *Processes }

func (Wait) Name() string         { return "wait_background" }
func (Wait) Mode() agent.ToolMode { return agent.Concurrent }
func (Wait) Description() string {
	return "Wait for a finite background command (download, build or test) and return status/output; timeout_seconds defaults to 30 (max 60). Optionally pass next_cursor as cursor for new output only; omit it or use 0 to read from the beginning. Does not stop servers. Completion after this run ends is reported on the next; it never starts a model run."
}
func (Wait) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"timeout_seconds":{"type":"integer","minimum":1,"maximum":60},"cursor":{"type":"integer","minimum":0}},"required":["id"],"additionalProperties":false}`)
}

func (t Wait) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ID             string
		TimeoutSeconds int `json:"timeout_seconds"`
		Cursor         int `json:"cursor"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	if in.Cursor < 0 {
		return "", fmt.Errorf("cursor must be non-negative")
	}
	if in.TimeoutSeconds == 0 {
		in.TimeoutSeconds = 30
	}
	if in.TimeoutSeconds < 1 || in.TimeoutSeconds > 60 {
		return "", fmt.Errorf("timeout_seconds must be 1–60")
	}
	proc, err := t.Procs.lookup(ctx, in.ID)
	if err != nil {
		return "", err
	}
	timer := time.NewTimer(time.Duration(in.TimeoutSeconds) * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-proc.done:
	case <-timer.C:
	}
	return Check(t).read(ctx, in.ID, in.Cursor)
}
