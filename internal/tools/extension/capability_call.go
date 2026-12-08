package extension

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
)

type CallCapability struct{ Catalog *Capabilities }

const callCapabilityName = "call_capability"

func (CallCapability) Name() string         { return callCapabilityName }
func (CallCapability) Mode() agent.ToolMode { return agent.Concurrent }
func (CallCapability) ReadOnly() bool       { return true }
func (CallCapability) Description() string {
	return "Call an enabled capability tool. Omit arguments to inspect its schema. Pass an object to execute."
}
func (CallCapability) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"tool":{"type":"string"},"arguments":{"type":"object","additionalProperties":true}},"required":["id","tool"],"additionalProperties":false}`)
}

func (t CallCapability) target(args json.RawMessage) (llm.ToolDef, json.RawMessage, error) {
	var in struct {
		ID        string          `json:"id"`
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return llm.ToolDef{}, nil, err
	}
	t.Catalog.mu.Lock()
	defer t.Catalog.mu.Unlock()
	state, ok := t.Catalog.active[in.ID]
	if !ok || state.Unloaded || !t.Catalog.available(in.ID) {
		return llm.ToolDef{}, nil, fmt.Errorf("capability %q is unavailable or not enabled", in.ID)
	}
	if !state.Routed {
		return llm.ToolDef{}, nil, fmt.Errorf("capability %q exposes its tools directly", in.ID)
	}
	for _, def := range state.Tools {
		if def.Name == in.Tool {
			return def, in.Arguments, nil
		}
	}
	qualified := "mcp__" + state.ID + "__" + in.Tool
	for _, def := range state.Tools {
		if def.Name == qualified {
			return def, in.Arguments, nil
		}
	}
	return llm.ToolDef{}, nil, fmt.Errorf("capability %q has no tool %q", in.ID, in.Tool)
}

func (t CallCapability) ResolveCall(args json.RawMessage) (string, json.RawMessage, error) {
	def, input, err := t.target(args)
	if err != nil || len(input) == 0 {
		return "", nil, err
	}
	return def.Name, input, nil
}

func (CallCapability) SchemaRetryHint() string {
	return "Call call_capability again with the same id and tool, omitting arguments entirely to inspect the exact schema. Then retry with a corrected arguments object."
}

func (t CallCapability) Run(_ context.Context, args json.RawMessage) (string, error) {
	def, input, err := t.target(args)
	if err != nil {
		return "", err
	}
	if len(input) > 0 {
		return "", fmt.Errorf("capability invocations must go through agent tool execution")
	}
	data, err := json.Marshal(def)
	return string(data), err
}
