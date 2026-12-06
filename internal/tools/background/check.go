package background

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/keshon/gektor/internal/agent"
)

type Check struct{ Procs *Processes }

func (Check) Name() string         { return "check_background" }
func (Check) Mode() agent.ToolMode { return agent.Concurrent }
func (Check) Description() string {
	return "Read status and output of a process started with start_background or start_program. " +
		"Pass next_cursor as cursor for new output, or 0 for the beginning. Older output discarded from the buffer is marked."
}
func (Check) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {"id": {"type": "string"}, "cursor": {"type":"integer","minimum":0}},
		"required": ["id", "cursor"]
	}`)
}

func (t Check) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ID     string `json:"id"`
		Cursor *int   `json:"cursor"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	if err := agent.RejectUnknownFields(args, "id", "cursor"); err != nil {
		return "", err
	}
	if in.Cursor == nil {
		return "", fmt.Errorf("cursor is required; use next_cursor from the previous result, or 0 to read from the beginning")
	}
	return t.read(ctx, in.ID, *in.Cursor)
}

func (t Check) read(ctx context.Context, id string, cursor int) (string, error) {
	proc, err := t.Procs.view(ctx, id, cursor)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("status: %s\nnext_cursor: %d\noutput:\n%s", proc.status(), proc.next, proc.output), nil
}
