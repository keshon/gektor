package agenttools

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/service"
)

type FixtureTest struct{ Service service.Service }

func (FixtureTest) Name() string         { return "workflow_test" }
func (FixtureTest) Mode() agent.ToolMode { return agent.Exclusive }
func (FixtureTest) ReadOnly() bool       { return true }
func (FixtureTest) Description() string {
	return "Test a saved recipe offline with a fixture. Use workflow_schema with fixture:true for the file format. External calls are mocked. Check passed even when the expected status is failed."
}
func (FixtureTest) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"recipe_path":{"type":"string","minLength":1},"fixture_path":{"type":"string","minLength":1}},"required":["recipe_path","fixture_path"],"additionalProperties":false}`)
}
func (t FixtureTest) Run(ctx context.Context, args json.RawMessage) (string, error) {
	if err := workflow.ValidateJSON(args, t.Schema()); err != nil {
		return "", err
	}
	var in struct {
		Recipe  string `json:"recipe_path"`
		Fixture string `json:"fixture_path"`
	}
	if err := decode(args, &in); err != nil {
		return "", err
	}
	report, err := t.Service.TestFile(ctx, in.Recipe, in.Fixture, nil)
	data, encodeErr := json.Marshal(report)
	return string(data), errors.Join(err, encodeErr)
}

type Capture struct{ Service service.Service }

func (Capture) Name() string         { return "workflow_capture" }
func (Capture) Mode() agent.ToolMode { return agent.Exclusive }
func (Capture) ReadOnly() bool       { return false }
func (Capture) Description() string {
	return "Export a completed workflow run to a new workspace fixture file. Recorded inputs, arguments and outputs may be sensitive. Never overwrites files."
}
func (Capture) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"run_id":{"type":"string","minLength":1},"fixture_path":{"type":"string","minLength":1}},"required":["run_id","fixture_path"],"additionalProperties":false}`)
}
func (t Capture) Run(ctx context.Context, args json.RawMessage) (string, error) {
	if err := workflow.ValidateJSON(args, t.Schema()); err != nil {
		return "", err
	}
	var in struct {
		ID      string `json:"run_id"`
		Fixture string `json:"fixture_path"`
	}
	if err := decode(args, &in); err != nil {
		return "", err
	}
	return t.Service.CaptureNew(ctx, in.ID, in.Fixture)
}
