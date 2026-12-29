package agenttools

import (
	"context"
	"encoding/json"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/service"
)

// ScriptTest uses the same literal sample and authorization as the TUI.
type ScriptTest struct {
	Service     service.Service
	InputSchema json.RawMessage
}

func (ScriptTest) Name() string         { return "workflow_test_script" }
func (ScriptTest) Mode() agent.ToolMode { return agent.Concurrent }
func (ScriptTest) ReadOnly() bool       { return true }
func (ScriptTest) Description() string {
	return "Test one JavaScript transform with literal JSON input. Returns its JSON value. No recipe, file access or run history."
}
func (t ScriptTest) Schema() json.RawMessage { return t.InputSchema }

func (t ScriptTest) Run(ctx context.Context, args json.RawMessage) (string, error) {
	if err := workflow.ValidateJSON(args, t.Schema()); err != nil {
		return "", err
	}
	var sample struct {
		Code  string
		Input json.RawMessage
	}
	if err := decode(args, &sample); err != nil {
		return "", err
	}

	out, err := t.Service.TestScript(ctx, sample.Code, sample.Input)
	return string(out), err
}
