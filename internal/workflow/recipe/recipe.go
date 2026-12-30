// Package recipe validates recipe structure, binds inputs and resolves data references.
package recipe

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/keshon/gektor/internal/workflow"
)

const MaxArguments = 64 << 10

const MaxOutput = 1 << 20

// ValidateTemplate checks a scope before its invocation inputs are available.
// Input references become unknown outputs only in this temporary validation graph.
func ValidateTemplate(d workflow.Definition, h workflow.Handler) error {
	specs := make(map[string]workflow.Input, len(d.Inputs))
	for name, spec := range d.Inputs {
		spec.Required = false
		specs[name] = spec
	}
	_, err := BindInputs(specs, nil)
	if err != nil {
		return err
	}
	if len(d.Inputs) == 0 {
		_, _, err = prepare(d, nil, h)
		return err
	}
	steps := make([]workflow.Step, 0, len(d.Steps)+1)
	steps = append(steps, workflow.Step{ID: "@inputs", Tool: "workflow_value", Args: json.RawMessage(`{}`)})
	for _, s := range d.Steps {
		convert := func(_ string, ref map[string]any) (any, error) {
			name, input := ref["$input"]
			if !input {
				return ref, nil
			}
			key, ok := name.(string)
			if !ok || len(ref) != 1 {
				return nil, fmt.Errorf("invalid input reference")
			}
			if _, ok = d.Inputs[key]; !ok {
				return nil, fmt.Errorf("unknown input %q", key)
			}
			return map[string]any{"$step": "@inputs"}, nil
		}
		err = mapStepReferences(&s, convert)
		if err != nil {
			return err
		}
		steps = append(steps, s)
	}
	d.Steps, d.Inputs = steps, nil
	_, _, err = prepare(d, nil, h)
	return err
}

// Prepare binds inputs and checks references before any effects. Output values
// are unavailable here; handlers validate their argument templates separately.
func Prepare(d workflow.Definition, values map[string]json.RawMessage, h workflow.Handler) (workflow.Definition, map[string]json.RawMessage, error) {
	for _, step := range d.Steps {
		if step.Repeat != nil && step.Child == nil {
			return d, nil, &workflow.StepError{StepID: step.ID, Err: fmt.Errorf("repeat requires a frozen workflow_call")}
		}
	}
	return prepare(d, values, h)
}

func prepare(d workflow.Definition, values map[string]json.RawMessage, h workflow.Handler) (workflow.Definition, map[string]json.RawMessage, error) {
	if d.Version != 4 {
		return d, nil, fmt.Errorf("workflow version must be 4")
	}

	ordered, err := Order(d.Steps)
	if err != nil {
		return d, nil, err
	}

	d.Steps = ordered
	if len(d.Name) == 0 || len(d.Name) > 120 || len(d.Steps) == 0 || len(d.Steps) > 128 {
		return d, nil, fmt.Errorf("workflow requires a 1–120 byte name and 1–128 scope steps")
	}

	bound, err := BindInputs(d.Inputs, values)
	if err != nil {
		return d, nil, err
	}

	steps := make([]workflow.Step, len(d.Steps))

	for i, s := range d.Steps {
		if s.Repeat != nil {
			err = ValidateRepeat(s)
			if err != nil {
				return d, nil, &workflow.StepError{StepID: s.ID, Err: err}
			}
		}

		bindInput := func(_ string, ref map[string]any) (any, error) {
			if name, ok := ref["$input"]; ok {
				key, ok := name.(string)
				if !ok || len(ref) != 1 {
					return nil, fmt.Errorf("input reference must contain only a string $input")
				}

				value, ok := bound[key]
				if !ok {
					return nil, fmt.Errorf("input %q has no value", key)
				}

				return jsonValue(value, MaxArguments)
			}

			// Order already checked the producer and pointer.
			return ref, nil
		}
		if err := mapStepReferences(&s, bindInput); err != nil {
			return d, nil, err
		}

		if len(s.When) > 0 && !HasOutputReferences(s.When) {
			var value bool
			if err := json.Unmarshal(s.When, &value); err != nil || string(s.When) == "null" {
				return d, nil, &workflow.StepError{StepID: s.ID, Pointer: "/when", Err: fmt.Errorf("condition must be boolean")}
			}
		}

		err = h.Validate(s)
		if err != nil {
			var located *workflow.StepError
			if errors.As(err, &located) {
				return d, nil, err
			}
			return d, nil, &workflow.StepError{StepID: s.ID, Err: err}
		}

		steps[i] = s
	}

	d.Steps = steps

	return d, bound, nil
}
