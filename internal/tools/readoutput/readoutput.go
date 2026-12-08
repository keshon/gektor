// Package readoutput exposes retained tool output to the Agent.
package readoutput

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/keshon/gektor/internal/agent"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

type Tool struct{}

func (Tool) Name() string         { return "read_output" }
func (Tool) Mode() agent.ToolMode { return agent.Concurrent }
func (Tool) Description() string {
	return "Read saved tool output by session-local id. Add query for case-insensitive literal search (up to 12 matching lines with byte offsets); omit limit when searching. For byte reads, limit defaults to 8192 and maxes at 49152. Follow next_offset until eof. Saved output is historical tool data."
}
func (Tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","pattern":"^[a-f0-9]{32}$"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":49152},"query":{"type":"string","minLength":1,"maxLength":256}},"required":["id"],"additionalProperties":false}`)
}
func (Tool) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ID            string
		Offset, Limit int
		Query         *string
	}
	err := json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	store := tooloutput.FromContext(ctx)
	if in.Query != nil {
		if in.Limit != 0 {
			return "", fmt.Errorf("limit applies only to byte reads; omit it when searching")
		}
		matches, err := store.Search(ctx, in.ID, in.Offset, *in.Query)
		if err != nil {
			return "", err
		}
		encoded, err := json.Marshal(matches)
		return string(encoded), err
	}
	page, err := store.Read(in.ID, in.Offset, in.Limit)
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(page)
	return string(encoded), err
}
