package delegate

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/keshon/gektor/internal/agent"
)

func TestControlWorkerPortableSchemaAndValidation(t *testing.T) {
	var schema struct {
		OneOf []json.RawMessage `json:"oneOf"`
	}
	if err := json.Unmarshal((ControlWorker{}).Schema(), &schema); err != nil || len(schema.OneOf) != 0 {
		t.Fatalf("expected a flat worker control schema for llama.cpp, got %s (%v)", (ControlWorker{}).Schema(), err)
	}

	cases := []struct {
		args  string
		valid bool
	}{
		{`{"action":"list"}`, true},
		{`{"action":"message","id":"worker-1","text":"Follow up"}`, true},
		{`{"action":"wait","id":"worker-1"}`, true},
		{`{"action":"cancel","id":"worker-1"}`, true},
		{`{"action":"extend","id":"worker-1","steps":2}`, true},
		{`{"action":"list","id":"worker-1"}`, false},
		{`{"action":"message","id":"worker-1"}`, false},
		{`{"action":"message","id":"worker-1","text":"Follow up","steps":2}`, false},
		{`{"action":"wait"}`, false},
		{`{"action":"cancel","id":"worker-1","text":"extra"}`, false},
		{`{"action":"extend","id":"worker-1"}`, false},
		{`{"action":"extend","id":"worker-1","steps":0}`, false},
		{`{"action":"list","extra":true}`, false},
		{`{"action":"unknown"}`, false},
	}
	for _, tc := range cases {
		dispatches := 0
		reg := agent.NewRegistry(ControlWorker{
			Control: func(context.Context, agent.WorkerCommand) (string, error) {
				dispatches++
				return "ok", nil
			},
		})
		_, err := reg.Run(t.Context(), ControlWorkerName, json.RawMessage(tc.args))
		if (err == nil) != tc.valid || (dispatches == 1) != tc.valid {
			t.Errorf("%s: valid=%t, dispatches=%d, error=%v", tc.args, tc.valid, dispatches, err)
		}
	}
}
