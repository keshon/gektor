package workflow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func workflowRecipe() workflow.Definition {
	return workflow.Definition{Version: 4, Name: "Test", Steps: []workflow.Step{{ID: "transform", Tool: "script_transform", NodeVersion: 1, Args: json.RawMessage(`{"code":"return input + 1;","input":2}`)}}}
}

func TestReviewFormSelectsChildOperation(t *testing.T) {
	m := workflowTestModel(t)
	child := workflow.Run{
		Definition: workflow.Definition{Steps: []workflow.Step{{ID: "save", Review: true}}},
		Steps:      []workflow.StepResult{{ID: "save", Status: "waiting_review", Args: json.RawMessage(`{"text":"child resolved input"}`)}},
	}
	m.workflows.run = &workflow.Run{
		Approved:   map[string]bool{"call": true},
		Definition: workflow.Definition{Steps: []workflow.Step{{ID: "call", Tool: "workflow_call", Review: true}}},
		Steps:      []workflow.StepResult{{ID: "call", Status: "waiting_review", Child: &child}},
	}
	m.workflows.reviewForm()
	dialog := m.formSnapshot(t)
	if dialog.Fields[1].Value != "call/save" || !strings.Contains(dialog.Fields[0].Value, "child resolved input") {
		t.Fatal("review selected a scope container instead of its operation", dialog)
	}
}

func TestReviewFormSelectsMappedChildOperation(t *testing.T) {
	m := workflowTestModel(t)
	child := workflow.Run{Definition: workflow.Definition{Steps: []workflow.Step{{ID: "save", Review: true}}}, Steps: []workflow.StepResult{{ID: "save", Status: "waiting_review", Args: json.RawMessage(`{"text":"mapped input"}`)}}}
	m.workflows.run = &workflow.Run{
		Approved:   map[string]bool{"batch": true},
		Definition: workflow.Definition{Steps: []workflow.Step{{ID: "batch", Tool: "workflow_call", Review: true, Child: &workflow.Definition{}}}},
		Steps:      []workflow.StepResult{{ID: "batch", Status: "waiting_review", Iterations: []workflow.StepResult{{ID: "batch[0]", Status: "waiting_review", Child: &child}}}},
	}
	m.workflows.reviewForm()
	dialog := m.formSnapshot(t)
	if dialog.Fields[1].Value != "batch[0]/save" || !strings.Contains(dialog.Fields[0].Value, "mapped input") {
		t.Fatal("review selected the mapped container", dialog)
	}
}

func TestWorkflowExecutionReviewAndSave(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	w.editor.Definition.Steps[0].Review = true
	w.editor.Path = "recipe.json"
	drain := func(cmd tea.Cmd) workflowResult {
		t.Helper()
		if cmd == nil {
			t.Fatal("no operation")
		}
		msg := cmd()
		for {
			switch v := msg.(type) {
			case workflowRunID:
				w.runID = string(v)
			case workflowPermission:
				t.Fatal("unexpected permission request")
			case workflowResult:
				return v
			default:
				t.Fatalf("unexpected %T", v)
			}
			select {
			case msg = <-w.events:
			case <-time.After(5 * time.Second):
				t.Fatal("operation hung")
			}
		}
	}
	result := drain(m.workflows.action(workflowAction{"save-path", "recipe.json"}))
	if result.err != nil {
		t.Fatal(result.err)
	}
	if cmd := m.workflows.acceptResult(result); cmd != nil {
		m.workflows.acceptResult(cmd().(workflowResult))
	}
	if w.editor.Dirty() {
		t.Fatal("save remained dirty")
	}
	if _, err := os.Stat(filepath.Join(m.wsRoot, "recipe.json")); err != nil {
		t.Fatal(err)
	}
	result = drain(m.workflows.action(workflowAction{"run-inputs", "{}"}))
	if result.err != nil {
		t.Fatal(result.err)
	}
	if result.outcome.Status != "waiting_review" {
		t.Fatal(result.outcome)
	}
	m.workflows.acceptResult(result)
	result = drain(m.workflows.action(workflowAction{"review-approve", "transform"}))
	if result.err != nil {
		t.Fatal(result.err)
	}
	if result.outcome.Status != "completed" {
		t.Fatal(result.outcome)
	}
}
func TestWorkflowPermissionDismissalDenies(t *testing.T) {
	m := workflowTestModel(t)
	reply := make(chan permission.Effect, 1)
	m.workflows.acceptPermission(workflowPermission{tool: "run_program", reply: reply})
	m.closeDialog()
	select {
	case eff := <-reply:
		if eff != permission.Deny {
			t.Fatal(eff)
		}
	default:
		t.Fatal("dismissal left permission waiting")
	}
}
func TestWorkflowFrozenRunCannotEditAndDraftSurvives(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	source := w.editor.Source()
	w.run = &workflow.Run{RunID: "run", Definition: workflowRecipe()}
	m.workflowCommand("add")
	if m.chrome.DialogID() != (screen.DialogID{}) {
		t.Fatal("frozen run editable")
	}
	m.workflowCommand("draft")
	if w.run != nil || w.editor.Source() != source {
		t.Fatal("draft lost")
	}
}

func TestWorkflowNestedPermissionDenialAndCancellation(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	w.editor.Path = "recipe.json"
	m.workflows.config.Policy = permission.Policy{Rules: []permission.Rule{{Tool: "workflow_run", Pattern: "*", Effect: permission.Allow}, {Tool: "script_transform", Pattern: "*", Effect: permission.Ask}}}
	cmd := m.workflows.action(workflowAction{"run-inputs", "{}"})
	msg := cmd()
	seen := false
	for {
		switch v := msg.(type) {
		case workflowRunID:
			w.runID = string(v)
		case workflowPermission:
			seen = true
			v.reply <- permission.Deny
		case workflowResult:
			if !seen || v.err == nil {
				t.Fatalf("permission bypass: %+v", v)
			}
			return
		default:
			t.Fatalf("unexpected %T", v)
		}
		select {
		case msg = <-w.events:
		case <-time.After(5 * time.Second):
			t.Fatal("hung")
		}
	}
}
func TestWorkflowRejectsInvalidProposalBeforeReview(t *testing.T) {
	for _, tc := range []struct{ name, steps, diagnostic string }{
		{"cycle", `{"id":"a","tool":"script_transform","args":{"code":"return input","input":{"$step":"b"}}},{"id":"b","tool":"script_transform","args":{"code":"return input","input":{"$step":"a"}}}`, "cycle"},
		{"script", `{"id":"a","tool":"script_transform","args":{"code":"...","input":1}}`, "javascript"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := workflowTestModel(t)
			w := m.workflows
			before := w.editor.Source()
			source := `{"version":4,"name":"Bad","steps":[` + tc.steps + `]}`
			w.acceptProposal(workflowProposal{before: before, source: source})
			dialog := m.chrome.DialogSnapshot(m.chrome.DialogID())
			if len(dialog.Actions) != 0 || !strings.Contains(strings.Join(dialog.Lines, " "), tc.diagnostic) || w.editor.Source() != before {
				t.Fatalf("unexpected proposal dialog: %s", dialog.Title)
			}
		})
	}
}

func TestWorkflowAIProposalCannotApplyToChangedDraft(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	before := w.editor.Source()
	m.workflows.acceptProposal(workflowProposal{before: before, source: before})
	if m.chrome.DialogID() == (screen.DialogID{}) || len(m.chrome.DialogSnapshot(m.chrome.DialogID()).Actions) == 0 {
		t.Fatal("missing proposal review")
	}
	w.editor.Definition.Name = "Changed elsewhere"
	if err := m.workflows.applyProposal(); err == nil {
		t.Fatal("stale proposal applied")
	}
}

func TestWorkflowProposalShowsScheduleHandoff(t *testing.T) {
	m := workflowTestModel(t)
	m.workflows.editor.Replace(workflowRecipe())
	before := m.workflows.editor.Source()
	note := "Add a Schedule card to save the trigger. This proposal has not scheduled anything."
	m.workflows.acceptProposal(workflowProposal{before: before, source: before, note: note})
	if m.chrome.DialogID() == (screen.DialogID{}) || !strings.Contains(strings.Join(m.chrome.DialogSnapshot(m.chrome.DialogID()).Lines, "\n"), note) {
		t.Fatal("missing handoff")
	}
}

func TestMissingWorkflowKeepsDraftAndOffersPathCorrection(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	before := w.editor.Source()
	cmd := m.workflows.action(workflowAction{"open-path", "missing.json"})
	result, ok := cmd().(workflowResult)
	if !ok || result.err == nil {
		t.Fatalf("expected missing recipe: %+v", result)
	}
	m.workflows.acceptResult(result)
	if w.editor.Source() != before {
		t.Fatal("failed open replaced draft")
	}
	if m.chrome.DialogID() == (screen.DialogID{}) || m.chrome.DialogInfo().Kind != screen.FormDialog {
		t.Fatal("path correction form missing")
	}
	if m.formSnapshot(t).EditorValue != "missing.json" || !strings.Contains(m.formSnapshot(t).Error, "Recipe not found") {
		t.Fatal(m.formSnapshot(t).Error)
	}
	if !strings.Contains(m.formSnapshot(t).Hint, m.wsRoot) {
		t.Fatal("workspace not shown")
	}
}

func TestWorkflowConnectionUsesDestinationSchema(t *testing.T) {
	m := workflowTestModel(t)
	d := workflowRecipe()
	second := d.Steps[0]
	second.ID = "second"
	d.Steps = append(d.Steps, second)
	m.workflows.editor.Replace(d)
	m.workflows.linkTarget(`["transform","second"]`)
	if m.chrome.DialogID() == (screen.DialogID{}) || m.chrome.DialogInfo().Kind != screen.FormDialog {
		t.Fatal("missing mapping form")
	}
	f := m.formSnapshot(t)
	if !strings.Contains(strings.Join(f.Choices["arg"], ","), "Argument: input") {
		t.Fatal(f.Choices)
	}
	before := m.workflows.editor.Source()
	if err := m.applyValues(map[string]string{"arg": "Argument: nonexistent"}); err == nil {
		t.Fatal("accepted unknown argument")
	}
	if m.workflows.editor.Source() != before {
		t.Fatal("invalid mapping changed draft")
	}
	if err := m.applyValues(map[string]string{"from": "transform", "arg": "Argument: input"}); err != nil {
		t.Fatal(err)
	}
	m.chrome.Close()
	action := m.workflows.commands[len(m.workflows.commands)-1]()
	m.workflows.action(action.(workflowAction))
	f = m.formSnapshot(t)
	if err := m.applyValues(map[string]string{"pointer": "/result"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(m.workflows.editor.Definition.Steps[1].Args), `"$step":"transform"`) {
		t.Fatal("missing data reference")
	}
	m.workflows.editor.Undo()
	if m.workflows.editor.Source() != before {
		t.Fatal("mapping not undoable")
	}
}

func TestWorkflowReplacementDeniesOnlyTheReplacedPermission(t *testing.T) {
	m := workflowTestModel(t)
	first := make(chan permission.Effect, 1)
	second := make(chan permission.Effect, 1)
	m.workflows.acceptPermission(workflowPermission{tool: "first", reply: first})
	m.workflows.acceptPermission(workflowPermission{tool: "second", reply: second})
	m.syncControls()
	select {
	case effect := <-first:
		if effect != permission.Deny {
			t.Fatal(effect)
		}
	default:
		t.Fatal("replacement lost the old reply")
	}
	select {
	case <-second:
		t.Fatal("replacement answered the new request")
	default:
	}

	err := m.applyValues(map[string]string{"decision": "Allow once"})
	if err != nil {
		t.Fatal(err)
	}
	m.closeDialog()
	select {
	case effect := <-second:
		if effect != permission.Allow {
			t.Fatal(effect)
		}
	default:
		t.Fatal("approval lost its reply")
	}
	select {
	case <-second:
		t.Fatal("closing an answered request sent another reply")
	default:
	}
}

func TestWorkflowShutdownDeniesPendingPermission(t *testing.T) {
	m := workflowTestModel(t)
	reply := make(chan permission.Effect, 1)
	m.workflows.acceptPermission(workflowPermission{tool: "run_program", reply: reply})
	m.workflows.Close()
	select {
	case effect := <-reply:
		if effect != permission.Deny {
			t.Fatal(effect)
		}
	default:
		t.Fatal("shutdown left permission pending")
	}
}

func TestWorkflowSessionApprovalAndAccessReset(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	reply := make(chan permission.Effect, 1)
	w.acceptPermission(workflowPermission{tool: "ssh_exec", resource: "ssh://root@host:22 df -h", reply: reply})
	m.syncControls()
	err := m.applyValues(map[string]string{"decision": "Allow for this session"})
	if err != nil {
		t.Fatal(err)
	}
	m.closeDialog()
	if <-reply != permission.Allow || !w.approvals.Allows("ssh_exec", "ssh://root@host:22 ls /opt") {
		t.Fatal("session approval did not cover the same target")
	}

	w.command("access-full")
	if !w.approvals.FullAccess() || !strings.Contains(m.workflowScreen(), "AUTO") {
		t.Fatal("full access missing or invisible")
	}
	w.busy = true
	w.command("access-ask")
	if !w.approvals.FullAccess() {
		t.Fatal("access changed during operation")
	}
	w.busy = false
	w.command("access-ask")
	if w.approvals.FullAccess() || w.approvals.Count() != 0 {
		t.Fatal("Ask kept grants")
	}
	w.command("access-full")
	w.action(workflowAction{"new-path", "new.json"})
	if w.approvals.FullAccess() {
		t.Fatal("new recipe inherited full access")
	}
}

func TestRunListRetainsNavigationAcrossInspection(t *testing.T) {
	m := workflowTestModel(t)
	runs := make([]store.RunSummary, 60)
	for i := range runs {
		runs[i] = store.RunSummary{ID: fmt.Sprint(i), Name: fmt.Sprintf("Saved recipe %02d", i), Status: "completed"}
	}
	m.workflows.openRuns(runs)
	m.syncControls()
	m.handleKey(tea.KeyPressMsg{Code: '/'})
	m.chrome.DialogInput(tea.PasteMsg{Content: "recipe"})
	m.syncControls()
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyPgDown})
	before := m.chrome.TableSnapshot(m.chrome.DialogID())
	if before.Offset == 0 || before.Filter != "recipe" {
		t.Fatal("run list did not establish navigation context")
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.chrome.DialogID() != (screen.DialogID{}) {
		t.Fatal("run inspection did not leave the list")
	}
	m.chrome.Open("Run inspection", []string{before.Selected})
	m.syncControls()
	m.workflows.openRuns(runs)
	m.syncControls()
	after := m.chrome.TableSnapshot(m.chrome.DialogID())
	if after.Selected != before.Selected || after.Filter != before.Filter || after.Offset != before.Offset {
		t.Fatal("return to saved runs reset navigation", before, after)
	}
}

func TestRecipePermissionPath(t *testing.T) {
	for _, tc := range []struct{ action, tool string }{{"validate-inputs", "workflow_validate"}, {"run-inputs", "workflow_run"}} {
		t.Run(tc.tool, func(t *testing.T) {
			m := workflowTestModel(t)
			w := m.workflows
			w.editor.Definition = workflowRecipe()
			w.editor.Path = filepath.Join(m.wsRoot, "recipes", "report.json")
			w.config.Policy = permission.Policy{Rules: []permission.Rule{{Tool: tc.tool, Pattern: "recipes/*.json", Effect: permission.Deny}}}
			msg := w.action(workflowAction{tc.action, "{}"})()
			result, ok := msg.(workflowResult)
			if !ok || result.err == nil || !strings.Contains(result.err.Error(), tc.tool+" on recipes/report.json") {
				t.Fatalf("expected denial before execution, got %T valid=%t err=%v", msg, result.outcome.Valid, result.err)
			}
		})
	}
}

func TestWorkflowOfflineDraft(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	raw := `{"version":4,"name":"Offline","inputs":{"revision":{"type":"string","required":true}},"steps":[{"id":"backup","tool":"ssh_exec","args":{"connection":"vps-demo","connection_revision":{"$input":"revision"},"command":"backup"}}]}`
	w.acceptProposal(workflowProposal{before: w.editor.Source(), source: raw})
	if len(m.chrome.DialogSnapshot(m.chrome.DialogID()).Actions) == 0 {
		t.Fatal("valid draft rejected")
	}
	if err := w.applyProposal(); err != nil {
		t.Fatal(err)
	}
	cmd := w.command("validate-draft")
	if cmd == nil {
		t.Fatal("draft check unavailable")
	}
	result := cmd().(workflowResult)
	if result.err != nil || result.validation.editor != nil || !strings.Contains(result.text, "Draft") {
		t.Fatal(result)
	}
}

func TestFixtureUsesUnsavedDraft(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	w.editor.Path = "unsaved.json"
	if err := w.config.WS.WriteFile("fixture.json", []byte(`{"version":1,"calls":[],"expect":{"status":"completed"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	r := w.action(workflowAction{"test-fixture", "fixture.json"})().(workflowResult)
	if r.err != nil || r.text != "completed" {
		t.Fatal(r)
	}
	w.acceptResult(r)
	if w.run != nil || w.editor.Path != "unsaved.json" {
		t.Fatal("fixture changed editor")
	}
	w.config.Policy = permission.Default().WithExtra([]permission.Rule{{Tool: "workflow_test", Pattern: "fixture.json", Effect: permission.Deny}})
	r = w.action(workflowAction{"test-fixture", "./fixture.json"})().(workflowResult)
	if r.err == nil || !strings.Contains(r.err.Error(), "blocked by policy") {
		t.Fatal(r)
	}
}

func TestCaptureFromHistoryThenReplay(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	w.editor.Path = "recipe.json"
	svc, err := w.service(nil)
	if err != nil {
		t.Fatal(err)
	}
	run, err := svc.RunSource(t.Context(), []byte(w.editor.Source()), w.editor.Path, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.runID = run.RunID
	w.acceptPoll(w.poll(run.RunID, false)().(workflowPoll))
	if w.run == nil || w.run.Status != "completed" {
		t.Fatal("missing history")
	}
	m.workflowCommand("capture")
	if m.formSnapshot(t).Fields[0].Value != "fixture.json" {
		t.Fatal("missing capture form")
	}
	m.closeDialog()
	r := w.action(workflowAction{"capture-fixture", "saved.json"})().(workflowResult)
	if r.err != nil {
		t.Fatal(r.err)
	}
	w.acceptResult(r)
	if w.run == nil || w.editor.Path != "recipe.json" {
		t.Fatal("capture changed editor")
	}
	m.workflowCommand("draft")
	m.workflowCommand("test")
	if m.formSnapshot(t).Fields[0].Value != "fixture.json" {
		t.Fatal("missing test form")
	}
	m.closeDialog()
	r = w.action(workflowAction{"test-fixture", "saved.json"})().(workflowResult)
	if r.err != nil || r.text != "completed" {
		t.Fatal(r)
	}
}
