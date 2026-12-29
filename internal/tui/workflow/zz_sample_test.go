package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/workflow"
)

func TestDraftKeepsSelectionAndHistoricalSample(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	d := workflowRecipe()
	d.Steps = append(d.Steps, workflow.Step{ID: "next", Tool: "script_transform", Args: json.RawMessage(`{"input":{"$step":"transform","pointer":"/text"},"code":"return input"}`)})
	w.editor.Replace(d)
	w.editor.Path = "recipe.json"
	w.run = &workflow.Run{RecipePath: w.editor.Path, RunID: "saved", Definition: d, Steps: []workflow.StepResult{{ID: "transform", Status: "completed", Output: `{"text":"sample"}`}, {ID: "next", Status: "completed", Output: `"sample"`}}}
	w.graph.Selected = "next"
	m.workflowCommand("draft")
	if w.graph.Selected != "next" || w.run != nil {
		t.Fatal("lost selected step or remained frozen")
	}
	rows := strings.Join(w.resultRows(w.selectedStep()), " ")
	if !strings.Contains(rows, "Sample only") || !strings.Contains(rows, "saved") {
		t.Fatal(rows)
	}
	before := w.editor.Source()
	m.workflowCommand("test-script")
	f := m.formSnapshot(t)
	if f.Fields[0].Value != `"sample"` {
		t.Fatal(f.Fields)
	}
	err := m.applyValues(map[string]string{"input": "["})
	if err == nil || w.editor.Source() != before {
		t.Fatal("bad sample accepted or draft changed")
	}
	m.closeDialog()
	w.editor.Path = "other.json"
	input, _ := w.scriptInput(w.selectedStep())
	if input != "" || w.sampleFor(w.selectedStep()) != nil {
		t.Fatal("sample crossed recipe boundary")
	}
}

func TestConnectedNodeSuggestsMatchingOutput(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Replace(workflow.Definition{Version: 4, Name: "log", Steps: []workflow.Step{{ID: "file", Tool: "artifact_import", Args: json.RawMessage(`{"path":"application.log"}`)}}})
	w.addOperation("artifact_read_text", "file")
	submitAuthoringForm(t, m, map[string]string{"$id": "read"})
	submitAuthoringForm(t, m, map[string]string{"from": "file", "arg": "Argument: id"})
	f := m.formSnapshot(t)
	if f.Fields[0].Key != "source_field" || f.Fields[0].Value != "/id" {
		t.Fatal(f.Fields)
	}
	submitAuthoringForm(t, m, map[string]string{"source_field": "/id"})
	if !strings.Contains(string(w.editor.Definition.Steps[1].Args), `"pointer":"/id"`) {
		t.Fatal(w.editor.Source())
	}
}

func TestScriptTestUsesLiteralInputAndSavedRecipeInput(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Replace(workflowRecipe())
	w.editor.Path = "demo.json"
	w.graph.Selected = "transform"
	step := w.selectedStep()
	input, _ := w.scriptInput(step)
	if input != "2" {
		t.Fatal(input)
	}
	w.sample = &workflow.Run{RecipePath: w.editor.Path, RunID: "old", Inputs: map[string]json.RawMessage{"items": json.RawMessage(`[3,4]`)}}
	step.Args = json.RawMessage(`{"input":{"$input":"items"}}`)
	input, hint := w.scriptInput(step)
	if input != "[3,4]" || !strings.Contains(hint, "old") {
		t.Fatal(input, hint)
	}
	before := w.editor.Source()
	m.workflowCommand("test-script")
	err := m.applyValues(map[string]string{"input": "false", "code": "changed"})
	if err != nil {
		t.Fatal(err)
	}
	action := w.commands[0]().(workflowAction)
	var sample scriptSample
	err = json.Unmarshal([]byte(action.value), &sample)
	if err != nil || action.action != "test-script" || sample.Code != "return input + 1;" || string(sample.Input) != "false" || before != w.editor.Source() {
		t.Fatal(action, err)
	}
}

func TestOverviewAndReviewHints(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	d := workflowRecipe()
	d.Steps[0].ID = "step_1"
	w.editor.Replace(d)
	w.overview = true
	if !strings.Contains(m.workflowScreen(), "JavaScript") {
		t.Fatal("overview lost operation name")
	}
	w.run = &workflow.Run{Definition: d, Status: "waiting_review"}
	actions := w.footerActions()
	if !actions[0].Enabled || actions[0].Name != "P" || actions[1].Name != "D" {
		t.Fatal(actions)
	}
}
