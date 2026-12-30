package recipe

import (
	"encoding/json"
	"fmt"

	"github.com/keshon/gektor/internal/workflow"
)

// VisitReferences reports step-relative JSON pointers, including array indexes.
// The synthetic collection step represents the recipe's top-level outputs.
func VisitReferences(s workflow.Step, visit func(string, map[string]any) error) error {
	return mapStepReferences(&s, func(path string, ref map[string]any) (any, error) {
		return ref, visit(path, ref)
	})
}

func mapStepReferences(s *workflow.Step, lookup func(string, map[string]any) (any, error)) error {
	args := "/args"
	if s.CollectOutputs {
		args = "/outputs"
	}
	for _, field := range []struct {
		path string
		raw  *json.RawMessage
	}{{args, &s.Args}, {"/when", &s.When}, {"/for_each", &s.ForEach}} {
		if len(*field.raw) == 0 {
			continue
		}
		resolved, err := bindAt(*field.raw, field.path, func(path string, ref map[string]any) (any, error) {
			value, err := lookup(path, ref)
			if err != nil {
				return nil, &workflow.StepError{StepID: s.ID, Pointer: path, Err: fmt.Errorf("%s: %w", path, err)}
			}
			return value, nil
		})
		if err != nil {
			return err
		}
		*field.raw = resolved
	}
	return nil
}

// Order produces a stable topological order. Data references imply dependencies;
// explicit edges also order operations whose only relationship is a side effect.
func Order(steps []workflow.Step) ([]workflow.Step, error) {
	byID := map[string]workflow.Step{}

	for _, s := range steps {
		if s.ID == "" || len(s.ID) > 64 {
			return nil, fmt.Errorf("invalid step ID")
		}

		if _, ok := byID[s.ID]; ok {
			return nil, fmt.Errorf("duplicate step %s", s.ID)
		}

		byID[s.ID] = s
	}

	for _, s := range steps {
		if s.OnFailure != "" {
			source, ok := byID[s.OnFailure]
			ordinary := ok && !source.Finally && source.OnFailure == "" && !source.CollectOutputs
			if !ordinary || s.Finally || s.CollectOutputs {
				return nil, fmt.Errorf("step %s: on_failure must name an ordinary step; routes and finalizers cannot target each other", s.ID)
			}
		}
		if s.Merge != "" && s.Merge != "all" && s.Merge != "any" {
			return nil, fmt.Errorf("step %s: merge must be all or any", s.ID)
		}

		deps := append([]string(nil), s.DependsOn...)
		if s.OnFailure != "" {
			deps = append(deps, s.OnFailure)
		}
		if s.Finally {
			for _, ordinary := range steps {
				if !ordinary.Finally && !ordinary.CollectOutputs {
					deps = append(deps, ordinary.ID)
				}
			}
		}

		err := VisitReferences(s, func(_ string, ref map[string]any) error {
			if _, ok := ref["$step"]; !ok {
				return nil
			}
			name, pointer, err := outputReference(ref)
			if err != nil {
				return err
			}
			if _, err := pointerParts(pointer); err != nil {
				return err
			}
			if _, ok := byID[name]; !ok {
				return fmt.Errorf("unknown dependency %s", name)
			}
			if name == s.ID {
				return fmt.Errorf("step %s depends on itself", name)
			}
			deps = append(deps, name)
			return nil
		})
		if err != nil {
			return nil, err
		}

		seen := map[string]bool{}
		s.DependsOn = nil

		for _, id := range deps {
			if id == s.ID {
				return nil, fmt.Errorf("step %s depends on itself", id)
			}

			if _, ok := byID[id]; !ok {
				return nil, fmt.Errorf("unknown dependency %s", id)
			}
			if byID[id].Finally && !s.Finally && !s.CollectOutputs {
				return nil, fmt.Errorf("step %s: ordinary work and error routes cannot depend on finalizer %s", s.ID, id)
			}

			if !seen[id] {
				s.DependsOn = append(s.DependsOn, id)
				seen[id] = true
			}
		}

		byID[s.ID] = s
	}

	done := map[string]bool{}
	out := make([]workflow.Step, 0, len(steps))

	for len(out) < len(steps) {
		progress := false

		for _, original := range steps {
			s := byID[original.ID]
			if done[s.ID] {
				continue
			}

			ready := true

			for _, dep := range s.DependsOn {
				if !done[dep] {
					ready = false
					break
				}
			}

			if ready {
				out = append(out, s)
				done[s.ID] = true
				progress = true
			}
		}

		if !progress {
			return nil, fmt.Errorf("workflow dependency cycle")
		}
	}

	return out, nil
}
