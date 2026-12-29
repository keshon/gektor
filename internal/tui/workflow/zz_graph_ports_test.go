package workflow

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/pkg/tui/components/graph"
)

func TestGraphShowsUnsetInputsWithoutChangingDraft(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	d := workflowRecipe()
	d.Steps = []workflow.Step{
		{ID: "transform", Tool: "script_transform", Args: json.RawMessage(`{"code":"return input"}`)},
		{ID: "merge", Tool: "workflow_join", Args: json.RawMessage(`{}`)},
		{ID: "run", Tool: "run_program", Args: json.RawMessage(`{"program":"go"}`)},
	}
	w.editor.Replace(d)
	before := w.editor.Source()
	g := w.buildGraph(graph.Model{})
	want := []graph.Port{{Key: "args/input", Label: "input"}, {Key: "@order", Label: "after"}}
	if !slices.Equal(g.Nodes[0].Inputs, want) {
		t.Fatal(g.Nodes[0].Inputs)
	}
	merge := g.Nodes[1]
	if merge.Label != "Join arrays" || !slices.Contains(merge.Inputs, graph.Port{Key: "args/mode", Label: "mode"}) {
		t.Fatal(merge)
	}
	if !slices.Contains(g.Nodes[2].Inputs, graph.Port{Key: "args/workdir", Label: "workdir"}) {
		t.Fatal(g.Nodes[2].Inputs)
	}
	if w.editor.Source() != before {
		t.Fatal("graph filled in missing arguments")
	}
}
