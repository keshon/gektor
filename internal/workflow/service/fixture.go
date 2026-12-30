package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/engine"
	"github.com/keshon/gektor/internal/workflow/fixture"
	"github.com/keshon/gektor/internal/workflow/store"
)

// FixtureContract exposes the offline authoring format to workflow clients.
const FixtureContract = fixture.Contract

type FixtureReport struct {
	Mode    string          `json:"mode"`
	Passed  bool            `json:"passed"`
	Status  string          `json:"status"`
	Outputs json.RawMessage `json:"outputs,omitempty"`
}

// TestScript runs a single transform on literal sample data. No recipe references
// are resolved and no workflow run is created.
func (s Service) TestScript(ctx context.Context, code string, input json.RawMessage) (json.RawMessage, error) {
	if !json.Valid(input) {
		return nil, fmt.Errorf("provide a JSON sample for the script")
	}

	args, err := json.Marshal(struct {
		Code  string          `json:"code"`
		Input json.RawMessage `json:"input"`
	}{code, input})
	if err != nil {
		return nil, err
	}

	step := workflow.Step{ID: "sample", Tool: "script_transform", Args: args}
	h := handler{registry: s.Registry, authorize: s.authorizeNode}
	err = h.Validate(step)
	if err != nil {
		return nil, err
	}

	output, err := h.Run(ctx, step)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(output), nil
}

// Capture exports the recorded arguments and outputs of a completed run.
func (s Service) Capture(ctx context.Context, id string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.WS == nil {
		return nil, fmt.Errorf("workflow workspace unavailable")
	}
	db, err := store.OpenStore(s.StoreDir, s.WS.Root())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	state, err := db.Run(id)
	if err != nil {
		return nil, err
	}
	return fixture.Capture(state.Record, DeclaredOutputs(state.Record))
}

// CaptureNew exports only to an unused, authorized workspace path.
func (s Service) CaptureNew(ctx context.Context, id, path string) (string, error) {
	if s.WS == nil || s.AuthorizeResource == nil {
		return "", fmt.Errorf("fixture authorization unavailable")
	}
	rel, err := s.WS.Relative(path)
	if err != nil {
		return "", err
	}
	args, _ := json.Marshal(map[string]string{"run_id": id})
	if err = s.AuthorizeResource(ctx, "workflow_inspect", id, args); err != nil {
		return "", err
	}
	raw, err := s.Capture(ctx, id)
	if err != nil {
		return "", err
	}
	args, _ = json.Marshal(map[string]string{"path": filepath.ToSlash(rel)})
	if err = s.AuthorizeResource(ctx, "write_file", filepath.ToSlash(rel), args); err != nil {
		return "", err
	}
	return s.publish(ctx, rel, string(raw), "fixture_path", false)
}

// AuthorizeFixtureTest mirrors the agent registry's two path checks for direct clients.
func (s Service) AuthorizeFixtureTest(ctx context.Context, path, fixturePath string) error {
	if s.WS == nil || s.AuthorizeResource == nil {
		return fmt.Errorf("fixture authorization unavailable")
	}
	args, _ := json.Marshal(map[string]string{"recipe_path": path, "fixture_path": fixturePath})
	for _, name := range []string{path, fixturePath} {
		rel, err := s.WS.Relative(name)
		if err != nil {
			return err
		}
		if err = s.AuthorizeResource(ctx, "workflow_test", filepath.ToSlash(rel), args); err != nil {
			return err
		}
	}
	return nil
}

// TestFile reads the fixture and uses the editor source when supplied.
func (s Service) TestFile(ctx context.Context, path, fixturePath string, source []byte) (FixtureReport, error) {
	raw, err := s.readSource(ctx, fixturePath, "fixture", fixture.MaxBytes)
	if err != nil {
		return FixtureReport{Mode: "fixture"}, err
	}
	return s.test(ctx, path, raw, source)
}

// Test runs in memory with a separate handler. Only the registry's named pure
// builtins execute; all external calls require exact fixture matches.
func (s Service) Test(ctx context.Context, path string, raw []byte) (FixtureReport, error) {
	return s.test(ctx, path, raw, nil)
}

func (s Service) test(ctx context.Context, path string, raw, source []byte) (FixtureReport, error) {
	report := FixtureReport{Mode: "fixture"}
	session, err := fixture.New(raw)
	if err != nil {
		return report, err
	}

	run, runErr := s.runFixture(ctx, path, source, session, "", nil)
	report.Status, report.Outputs = run.Status, DeclaredOutputs(run)
	if runErr != nil && workflow.OperationFailure(runErr) == nil {
		return report, runErr
	}

	err = session.Check(run, report.Outputs)
	if err != nil {
		return report, errors.Join(runErr, err)
	}
	report.Passed = true
	return report, nil
}

func (s Service) runFixture(ctx context.Context, path string, source []byte, session *fixture.Session, target string, pins map[string]json.RawMessage) (workflow.Run, error) {
	source, err := s.freezeSource(ctx, path, source)
	if err != nil {
		return workflow.Run{}, err
	}
	validation := &handler{registry: s.Registry, templates: true, scope: fixtureScope, authorize: s.authorizeNode}
	definition, _, err := s.compile(ctx, source, path, validation)
	if err != nil {
		return workflow.Run{}, err
	}
	if target != "" {
		definition.Steps, err = s.previewSteps(definition.Steps, target, pins)
		if err != nil {
			return workflow.Run{}, err
		}
		definition.Outputs = nil
	}
	if err = fixtureControls(definition); err != nil {
		return workflow.Run{}, err
	}
	h := &fixtureHandler{validation: validation, session: session, pins: pins}
	checkpoint := func(workflow.Run, ...int) error { return ctx.Err() }
	return engine.RunWithInputs(ctx, definition, session.Inputs, h, checkpoint)
}

func fixtureControls(definition workflow.Definition) error {
	for _, step := range definition.Steps {
		if step.Review || step.Tool == "workflow_wait" || step.Tool == "workflow_wait_callback" {
			return fmt.Errorf("fixture mode does not model reviews or durable waits (step %s)", step.ID)
		}
		if step.Child != nil {
			err := fixtureControls(*step.Child)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

type fixtureHandler struct {
	validation *handler
	session    *fixture.Session
	pins       map[string]json.RawMessage
}

func (h *fixtureHandler) Validate(step workflow.Step) error { return h.validation.Validate(step) }

func (h *fixtureHandler) Run(ctx context.Context, step workflow.Step) (string, error) {
	if value, ok := h.pins[step.ID]; ok && step.Tool == "workflow_value" {
		return string(value), nil
	}
	if fixture.Pure(step.Tool) {
		return h.validation.Run(ctx, step)
	}
	node, err := h.validation.registry.Node(step.Tool)
	if err != nil {
		return "", err
	}

	output, err := h.session.Run(ctx, step)
	if err != nil {
		return output, err
	}

	if len(node.OutputSchema) != 0 {
		err = workflow.ValidateJSON(json.RawMessage(output), node.OutputSchema)
	}
	return output, err
}
