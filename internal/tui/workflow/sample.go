package workflow

import (
	"encoding/json"
	"fmt"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/recipe"
	"github.com/keshon/gektor/pkg/tui/components/pane"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// Samples belong to a saved execution. Never use them to populate a live run.
func (m *Model) sampleFor(step workflow.Step) *workflow.Run {
	if m.sample == nil || m.sample.RecipePath != m.editor.Path {
		return nil
	}
	for _, old := range m.sample.Definition.Steps {
		if old.ID == step.ID && old.Tool == step.Tool {
			return m.sample
		}
	}
	return nil
}

func (m *Model) scriptInput(step workflow.Step) (string, string) {
	var args map[string]json.RawMessage
	if json.Unmarshal(step.Args, &args) != nil || len(args["input"]) == 0 {
		return "", "Enter sample JSON."
	}
	input := args["input"]
	outputs := map[string]string{}
	if m.sample != nil && m.sample.RecipePath == m.editor.Path {
		current := make(map[string]string)
		for _, node := range m.editor.Definition.Steps {
			current[node.ID] = node.Tool
		}
		for _, node := range m.sample.Definition.Steps {
			if current[node.ID] != node.Tool {
				delete(current, node.ID)
			}
		}
		for _, result := range m.sample.Steps {
			if current[result.ID] != "" && result.Status == "completed" {
				outputs[result.ID] = result.Output
			}
		}
		var ref struct {
			Input string `json:"$input"`
		}
		if json.Unmarshal(input, &ref) == nil && ref.Input != "" && m.sample.Inputs[ref.Input] != nil {
			return string(m.sample.Inputs[ref.Input]), "Recipe input from " + m.sample.RunID + ". Check the value before testing."
		}
	}
	value, err := recipe.ResolveOutputs(input, outputs)
	if err != nil {
		return "", "No matching result. Enter sample JSON or open a run with H and return with D."
	}
	if recipe.HasOutputReferences(input) && m.sample != nil {
		return string(value), "Sample from " + m.sample.RunID + ". Upstream edits are not reflected."
	}
	return string(value), "Draft input. Edits here apply only to this test."
}

func (m *Model) testScriptForm() {
	step := m.selectedStep()
	code, ok := workflowScript(step.Args)
	if step.Tool != "script_transform" || !ok {
		m.setNotice(pane.NoticeInfo, "Select a JavaScript node with a literal script to test")
		return
	}
	input, hint := m.scriptInput(step)
	draft := m.editor.Source()
	m.openForm(screen.Form{
		Title:      "Test script / " + step.ID,
		Hint:       hint + " Runs only this script. No workflow record is saved.",
		ApplyLabel: "Test",
		Fields:     []formField{{Key: "input", Label: "Sample input (JSON)", Value: input, Multiline: true}, {Key: "code", Label: "Draft script", Value: code, Multiline: true, ReadOnly: true}},
	}, func(v map[string]string) error {
		if m.busy || m.run != nil || m.editor.Source() != draft {
			return fmt.Errorf("draft changed; reopen the test")
		}
		if !json.Valid([]byte(v["input"])) {
			return fmt.Errorf("enter valid JSON, including quotes around strings")
		}
		data, err := json.Marshal(scriptSample{Code: code, Input: json.RawMessage(v["input"])})
		if err != nil {
			return err
		}
		m.queueAction("test-script", string(data))
		return nil
	})
}

type scriptSample struct {
	Code  string
	Input json.RawMessage
}
