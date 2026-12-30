package recipe

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/workflow"
)

func TestReferenceLocations(t *testing.T) {
	for _, tc := range []struct {
		step        workflow.Step
		path, field string
	}{
		{workflow.Step{When: json.RawMessage(`{"$step":"a","pointer":"/ok","equals":true}`)}, "/when", "equals"},
		{workflow.Step{Args: json.RawMessage(`{"input":{"a/b~c":{"$step":"a","pointer":"/x","merge":"any"}}}`)}, "/args/input/a~1b~0c", "merge"},
		{workflow.Step{ForEach: json.RawMessage(`[{},{"x":{"$step":"missing"}}]`)}, "/for_each/1/x", "missing"},
		{workflow.Step{CollectOutputs: true, Args: json.RawMessage(`{"report":{"$step":"a","pointer":"bad"}}`)}, "/outputs/report", "pointer"},
	} {
		tc.step.ID = "b"
		_, err := Order([]workflow.Step{{ID: "a"}, tc.step})
		got := workflow.Diagnose(err, workflow.Definition{})
		if len(got) != 1 || got[0].StepID != "b" || got[0].Pointer != tc.path || !strings.Contains(err.Error(), tc.field) || !strings.Contains(err.Error(), tc.path) {
			t.Fatalf("%s: %v", tc.path, got)
		}
	}
}

func TestGraphOrderAndCycles(t *testing.T) {
	steps := []workflow.Step{{ID: "consumer", Args: json.RawMessage(`{"value":{"$step":"producer"}}`)}, {ID: "producer", Args: json.RawMessage(`{}`)}}
	ordered, err := Order(steps)
	if err != nil || ordered[0].ID != "producer" || ordered[1].DependsOn[0] != "producer" {
		t.Fatal(ordered, err)
	}
	steps[1].DependsOn = []string{"consumer"}
	if _, err := Order(steps); err == nil {
		t.Fatal("cycle accepted")
	}
	steps[1].DependsOn = []string{"missing"}
	if _, err := Order(steps); err == nil {
		t.Fatal("unknown dependency accepted")
	}
}

func TestFailureRoutesAndFinalizerOrdering(t *testing.T) {
	steps := []workflow.Step{
		{ID: "finish", Finally: true, Args: json.RawMessage(`{}`)},
		{ID: "report", OnFailure: "fetch", Args: json.RawMessage(`{}`)},
		{ID: "fetch", Args: json.RawMessage(`{}`)},
		{ID: "@outputs", CollectOutputs: true, Args: json.RawMessage(`{}`), DependsOn: []string{"fetch", "report", "finish"}},
	}
	ordered, err := Order(steps)
	if err != nil || ordered[0].ID != "fetch" || ordered[1].ID != "report" || ordered[2].ID != "finish" || ordered[3].ID != "@outputs" {
		t.Fatal(ordered, err)
	}
	for _, invalid := range [][]workflow.Step{
		{{ID: "report", OnFailure: "missing"}},
		{{ID: "report", OnFailure: "report"}},
		{{ID: "finish", Finally: true}, {ID: "report", OnFailure: "finish"}},
		{{ID: "fetch"}, {ID: "report", OnFailure: "fetch"}, {ID: "another", OnFailure: "report"}},
		{{ID: "fetch"}, {ID: "report", Finally: true, OnFailure: "fetch"}},
		{{ID: "finish", Finally: true}, {ID: "fetch", DependsOn: []string{"finish"}}},
	} {
		_, err = Order(invalid)
		if err == nil {
			t.Fatal("invalid failure/finalizer graph accepted", invalid)
		}
	}
}
