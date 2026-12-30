package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/internal/workspace"
)

func desktopService(t *testing.T) service.Service {
	t.Helper()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	s, err := app.NewWorkflow(ws, t.TempDir(), permission.Default(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWorkflowRPCReviewAndHistory(t *testing.T) {
	s := desktopService(t)
	raw := json.RawMessage(`{"recipe_path":"draft.json","recipe":{"version":4,"name":"Double","steps":[{"id":"calc","tool":"script_transform","review":true,"args":{"input":3,"code":"return input*2"}}],"outputs":{"value":{"$step":"calc"}}}}`)
	request := func(method string, args json.RawMessage) any {
		t.Helper()
		result, err := workflowRequest(t.Context(), s, "workflow."+method, args)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for decision, want := range map[string]string{"approve": "completed", "reject": "cancelled"} {
		var transitions []string
		s.OnStep = func(id, step, status string) {
			if id == "" || step != "calc" {
				t.Error(id, step)
			}
			transitions = append(transitions, status)
		}
		first := request("run", raw).(service.Result)
		if first.RunID == "" || first.Status != "waiting_review" {
			t.Fatal(first)
		}
		if strings.Join(transitions, ",") != "pending,waiting_review" {
			t.Fatal(transitions)
		}
		transitions = nil
		args := json.RawMessage(fmt.Sprintf(`{"run_id":%q,"step_id":"calc","view":"step"}`, first.RunID))
		detail := request("inspect", args).(json.RawMessage)
		if !strings.Contains(string(detail), "waiting_review") {
			t.Fatal(string(detail))
		}
		review := func(value string) json.RawMessage {
			return json.RawMessage(fmt.Sprintf(`{"run_id":%q,"step_id":"calc","decision":%q}`, first.RunID, value))
		}
		if _, err := workflowRequest(t.Context(), s, "workflow.review", review("yes")); err == nil {
			t.Fatal("implicit review accepted")
		}
		result := request("review", review(decision)).(service.Result)
		if (decision == "approve" && strings.Join(transitions, ",") != "waiting_review,running,completed") || (decision == "reject" && strings.Join(transitions, ",") != "skipped") {
			t.Fatal(transitions)
		}
		if result.Status != want || (decision == "approve" && string(result.Outputs) != `{"value":6}`) {
			t.Fatal(result)
		}
		if _, err := workflowRequest(t.Context(), s, "workflow.review", review(decision)); err == nil {
			t.Fatal("review replayed")
		}
	}
	if got := request("runs", nil).([]store.RunSummary); len(got) != 2 {
		t.Fatal(got)
	}
}

func TestWorkflowRPCStepPreview(t *testing.T) {
	s := desktopService(t)
	recipe := `{"version":4,"name":"Preview","steps":[
 {"id":"source","tool":"http_request","args":{"url":"https://example.invalid"}},
 {"id":"middle","tool":"script_transform","args":{"input":{"$step":"source","pointer":"/status_code"},"code":"return input*2"}},
 {"id":"end","tool":"script_transform","args":{"input":{"$step":"middle"},"code":"return input"}},
 {"id":"unrelated","tool":"script_transform","review":true,"args":{"input":0,"code":"throw Error()"}}]}`
	if err := s.WS.WriteFile("r.json", []byte(recipe), 0600); err != nil {
		t.Fatal(err)
	}
	preview := func(id, pins string) (any, error) {
		raw := json.RawMessage(fmt.Sprintf(`{"recipe_path":"./r.json","step_id":%q,"pins":%s}`, id, pins))
		return workflowRequest(t.Context(), s, "workflow.test_step", raw)
	}
	for _, tc := range []struct{ id, pins, output string }{
		{"middle", `{"source":{"status_code":200,"body":"","headers":{}}}`, "400"},
		{"end", `{"middle":42}`, "42"},
		{"end", `{"middle":{"$step":"source"}}`, `{"$step":"source"}`},
	} {
		got, err := preview(tc.id, tc.pins)
		if err != nil {
			t.Fatal(err)
		}
		result := got.(service.Preview)
		if len(result.Steps) != 2 || len(result.Pinned) != 1 || string(result.Output) != tc.output {
			t.Fatalf("%+v output %s", result, result.Output)
		}
	}
	for _, tc := range []struct{ id, pins string }{
		{"missing", "{}"}, {"middle", "{}"}, {"middle", `{"source":false}`}, {"middle", `{"ghost":1}`}, {"unrelated", "{}"},
	} {
		if _, err := preview(tc.id, tc.pins); err == nil {
			t.Fatal(tc)
		}
	}
	if _, err := workflowRequest(t.Context(), s, "workflow.run", json.RawMessage(`{"recipe_path":"r.json","pins":{"middle":1}}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(s.StoreDir)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestWorkflowRPCFixturesAndPermissions(t *testing.T) {
	s := desktopService(t)
	source := []byte(`{"version":4,"name":"Read","steps":[{"id":"fetch","tool":"http_request","args":{"url":"https://example.invalid"}}]}`)
	fixture := `{"version":1,"calls":[{"step_id":"fetch","operation":"http_request","node_version":1,"args":{"url":"https://example.invalid"},"responses":[{"output":{"status_code":200,"headers":{},"body":"ok"}}]}],"expect":{"status":"completed"}}`
	if err := s.WS.WriteFile("r.json", source, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.WS.WriteFile("f.json", []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	restricted := func(tool, target string) service.Service {
		t.Helper()
		policy := permission.Default().WithExtra([]permission.Rule{{Tool: tool, Pattern: target, Effect: permission.Deny}})
		v, err := app.NewWorkflow(s.WS, s.StoreDir, policy, nil)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	full := json.RawMessage(`{"recipe_path":"./r.json","fixture_path":"./f.json"}`)
	step := json.RawMessage(`{"recipe_path":"./r.json","step_id":"fetch","fixture":` + fixture + `}`)
	offline := restricted("http_request", "*")
	report, err := workflowRequest(t.Context(), offline, "workflow.test", full)
	if err != nil || !report.(service.FixtureReport).Passed {
		t.Fatal(report, err)
	}
	got, err := workflowRequest(t.Context(), offline, "workflow.test_step", step)
	if err != nil || !strings.Contains(string(got.(service.Preview).Output), "200") {
		t.Fatal(got, err)
	}
	for _, tc := range []struct {
		tool, target, method string
		raw                  json.RawMessage
	}{
		{"workflow_test", "f.json", "test", full},
		{"workflow_test", "r.json", "test_step", step},
		{"read_file", "r.json", "test_step", step},
		{"workflow_run", "r.json", "run", json.RawMessage(`{"recipe_path":"./r.json"}`)},
		{"workflow_inspect", "abc", "inspect", json.RawMessage(`{"run_id":"abc"}`)},
		{"workflow_review", "abc", "review", json.RawMessage(`{"run_id":"abc","step_id":"x","decision":"approve"}`)},
	} {
		_, err = workflowRequest(t.Context(), restricted(tc.tool, tc.target), "workflow."+tc.method, tc.raw)
		if err == nil || !strings.Contains(err.Error(), "blocked by policy") {
			t.Fatal(tc.tool, err)
		}
	}
}
