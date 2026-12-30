package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/fixture"
	"github.com/keshon/gektor/internal/workflow/recipe"
)

// StepTest belongs to a single preview. Pins are literal root step outputs.
type StepTest struct {
	StepID  string                     `json:"step_id"`
	Inputs  map[string]json.RawMessage `json:"inputs,omitempty"`
	Pins    map[string]json.RawMessage `json:"pins,omitempty"`
	Fixture json.RawMessage            `json:"fixture,omitempty"`
}

type Preview struct {
	Status string           `json:"status"`
	Steps  []StepInspection `json:"steps"`
	Input  json.RawMessage  `json:"input,omitempty"`
	Output json.RawMessage  `json:"output,omitempty"`
	Pinned []string         `json:"pinned,omitempty"`
}

// TestStep executes only the dependency closure, with no external executors or durable run.
func (s Service) TestStep(ctx context.Context, path string, source []byte, p StepTest) (Preview, error) {
	var result Preview
	if p.StepID == "" {
		return result, fmt.Errorf("step_id required")
	}
	session := &fixture.Session{Inputs: p.Inputs}
	if p.Fixture != nil {
		if p.Inputs != nil {
			return result, fmt.Errorf("supply inputs in the fixture only")
		}
		var err error
		session, err = fixture.New(p.Fixture)
		if err != nil {
			return result, err
		}
	}
	run, err := s.runFixture(ctx, path, source, session, p.StepID, p.Pins)
	if err != nil && workflow.OperationFailure(err) == nil {
		return result, err
	}
	result.Status = run.Status
	result.Steps = InspectSteps(run)
	for i, step := range result.Steps {
		if _, ok := p.Pins[step.ID]; ok {
			result.Pinned = append(result.Pinned, step.ID)
			result.Steps[i].Operation = ""
			result.Steps[i].Attempts = 0
		}
	}
	for _, step := range run.Steps {
		if step.ID == p.StepID {
			if p.Pins[step.ID] == nil {
				result.Input = step.Args
			}
			if json.Valid([]byte(step.Output)) {
				result.Output = json.RawMessage(step.Output)
			}
		}
	}
	return result, nil
}

// Order expands implicit references, failure routes and finalizers. Walking it
// backwards stops at pins without interpreting their JSON as recipe expressions.
func (s Service) previewSteps(steps []workflow.Step, target string, pins map[string]json.RawMessage) ([]workflow.Step, error) {
	ordered, err := recipe.Order(steps)
	if err != nil {
		return nil, err
	}
	needed := map[string]bool{target: true}
	var selected []workflow.Step
	known := 0
	for _, step := range slices.Backward(ordered) {
		if step.CollectOutputs {
			continue
		}
		value, pinned := pins[step.ID]
		if pinned {
			known++
		}
		if !needed[step.ID] {
			continue
		}
		if pinned {
			if len(value) > recipe.MaxOutput || !json.Valid(value) {
				return nil, fmt.Errorf("invalid or oversized pin for %s", step.ID)
			}
			node, err := s.Registry.Node(step.Tool)
			if err != nil {
				return nil, err
			}
			if len(step.ForEach) == 0 && step.Repeat == nil && len(node.OutputSchema) > 0 {
				if err = workflow.ValidateJSON(value, node.OutputSchema); err != nil {
					return nil, fmt.Errorf("pin %s: %w", step.ID, err)
				}
			}
			step = workflow.Step{ID: step.ID, Tool: "workflow_value", Args: json.RawMessage(`{}`)}
		} else {
			for _, dep := range step.DependsOn {
				needed[dep] = true
			}
		}
		selected = append(selected, step)
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("unknown step %q", target)
	}
	if known != len(pins) {
		return nil, fmt.Errorf("pin must reference a root recipe step")
	}
	slices.Reverse(selected)
	return selected, nil
}
