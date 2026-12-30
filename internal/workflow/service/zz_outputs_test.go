package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/workflow"
	callnode "github.com/keshon/gektor/internal/workflow/nodes/workflow"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/internal/workspace"
)

func TestConditionalOutputAfterReview(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	writes := 0
	nodes := append(callnode.Definitions(), workflow.Node{
		Name: "publish", Version: 1, InputSchema: json.RawMessage(`{"type":"object"}`),
		Resources: func(json.RawMessage) ([]string, error) { return nil, nil },
		Execute: func(context.Context, json.RawMessage) (string, error) {
			writes++
			return `{"id":"receipt"}`, nil
		},
	})
	registry, err := workflow.NewRegistry(nodes...)
	if err != nil {
		t.Fatal(err)
	}
	s := Service{WS: ws, Registry: registry, StoreDir: t.TempDir(), ValidateOnly: true,
		AuthorizeResource: func(context.Context, string, string, json.RawMessage) error { return nil }}
	raw := []byte(`{"version":4,"name":"Conditional outputs","steps":[
		{"id":"yes","tool":"publish","args":{},"when":true,"review":true},
		{"id":"no","tool":"publish","args":{},"when":false}],
		"outputs":{"receipt":{"$step":"yes"},"other":[{"$step":"no"},{"$step":"no"}]}}`)
	check, err := s.RunSource(t.Context(), raw, "report.json", nil)
	if err != nil || !check.Valid || len(check.Warnings) != 1 || writes != 0 {
		t.Fatal(check, err, writes)
	}
	warning := check.Warnings[0]
	if warning.Pointer != "/outputs/other" || warning.StepID != "no" || warning.RecipePath != "report.json" {
		t.Fatal(warning)
	}
	s.ValidateOnly = false
	run, err := s.RunSource(t.Context(), raw, "report.json", nil)
	if err != nil || run.Status != "waiting_review" || writes != 0 {
		t.Fatal(run, err, writes)
	}
	out, err := s.Review(t.Context(), run.RunID, "yes", true)
	if err == nil || !strings.Contains(err.Error(), "not rolled back") || out.Status != "failed" || writes != 1 {
		t.Fatal(out, err, writes)
	}
	if _, err := s.Review(t.Context(), run.RunID, "yes", true); err == nil || writes != 1 {
		t.Fatal("duplicate approval repeated an effect", err, writes)
	}
	db, err := store.OpenStore(s.StoreDir, ws.Root())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	saved, err := db.Run(run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	steps := saved.Record.Steps
	if steps[0].Status != "completed" || steps[0].Output != `{"id":"receipt"}` || steps[1].Status != "skipped" || steps[2].ID != "@outputs" || steps[2].Status != "failed" {
		t.Fatal(steps)
	}
}

func TestConditionalArgumentWarnings(t *testing.T) {
	for _, merge := range []string{"all", "any"} {
		d := workflow.Definition{Steps: []workflow.Step{
			{ID: "always"},
			{ID: "branch", When: json.RawMessage(`false`)},
			{ID: "text", DependsOn: []string{"branch"}},
			{ID: "summary", DependsOn: []string{"always", "text"}, Merge: merge, Args: json.RawMessage(`{"input":{"value":{"$step":"text"}}}`)},
		}}
		warnings := outputWarnings(d, "backup.json")
		if merge == "all" {
			if len(warnings) != 0 {
				t.Fatal(warnings)
			}
			continue
		}
		if len(warnings) != 1 || warnings[0].Pointer != "/args/input/value" || warnings[0].StepID != "summary" {
			t.Fatal(warnings)
		}
	}
}

func TestOutputWarningsFollowDependencies(t *testing.T) {
	d := workflow.Definition{
		Steps: []workflow.Step{
			{ID: "always"},
			{ID: "maybe", When: json.RawMessage(`{"$step":"always"}`)},
			{ID: "dependent", DependsOn: []string{"maybe"}},
			{ID: "joined", DependsOn: []string{"maybe", "always"}, Merge: "any"},
		},
		Outputs: map[string]json.RawMessage{
			"result": json.RawMessage(`{"$step":"joined"}`),
			"nested": json.RawMessage(`{"value":{"$step":"dependent"}}`),
		},
	}
	warnings := outputWarnings(d, "parent.json")
	if len(warnings) != 1 || warnings[0].StepID != "dependent" {
		t.Fatal(warnings)
	}
}
