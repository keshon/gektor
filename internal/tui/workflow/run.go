package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/userdirs"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/pkg/tui/components/graph"
	"github.com/keshon/gektor/pkg/tui/components/pane"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) action(a workflowAction) tea.Cmd {
	if m.ctx.Err() != nil {
		return nil
	}
	if m.busy {
		return nil
	}
	switch a.action {
	case "confirm-replace":
		m.confirmReplace(a.value)
		return nil
	case "schedule-save", "schedule-delete":
		return m.scheduleChange(a.action, a.value)
	case "input-form", "invoke":
		var in workflowInvocation
		if json.Unmarshal([]byte(a.value), &in) != nil {
			return nil
		}
		if in.Draft != m.editor.Source() || m.run != nil {
			m.setNotice(pane.NoticeWarning, "Draft changed"+screen.Separator()+"reopen run inputs")
			return nil
		}
		if a.action == "input-form" {
			m.inputForm(in)
			return nil
		}
		if in.Action == "schedule" {
			m.scheduleForm(in)
			return nil
		}
		if in.Action != "run" && in.Action != "validate" {
			return nil
		}
		return m.action(workflowAction{in.Action + "-inputs", string(in.Inputs)})
	case "behavior-edit":
		var edit behaviorEdit
		if json.Unmarshal([]byte(a.value), &edit) == nil {
			m.editBehavior(edit)
		}
		return nil
	case "parameter-edit":
		var edit workflowParameterEdit
		if json.Unmarshal([]byte(a.value), &edit) == nil {
			m.parameterEdit(edit)
		}
		return nil
	case "connection-edit":
		var edit workflowConnectionEdit
		if json.Unmarshal([]byte(a.value), &edit) == nil {
			m.connectionEdit(edit)
		}
		return nil
	case "link-target":
		m.linkTarget(a.value)
		return nil
	case "ai-prompt":
		return m.propose(a.value)
	case "new-path":
		m.approvals.Reset()
		m.runID = ""
		m.sample = nil
		m.editor = NewEditor()
		m.editor.Path = a.value
		m.graph = graph.Model{}
		m.run = nil
		m.setNotice(pane.NoticeInfo, "Draft created. Add a node to get started.")
		return nil
	case "inspect-run":
		m.runID = a.value
		return m.poll(a.value, false)
	case "test-fixture", "capture-fixture", "validate-draft", "test-script", "open-path", "save-path", "replace-path", "validate-inputs", "run-inputs", "review-approve", "review-reject":
	default:
		return m.command(a.action)
	}
	m.setNotice(pane.NoticeInfo, "Working…")
	source, path := m.editor.Source(), m.editor.Path
	editor := m.editor
	ws, policy := m.config.WS, m.config.Policy
	if path == "" {
		path = "recipe.json"
	}
	events := m.events
	screenCtx := m.ctx
	runID := m.runID
	if a.action == "capture-fixture" && m.run != nil {
		runID = m.run.RunID
	}
	return m.startOperation(func(ctx context.Context) tea.Msg {
		gate := func(ctx context.Context, tool, resource string, args json.RawMessage) (permission.Effect, error) {
			if m.approvals.Allows(tool, resource) {
				return permission.Allow, nil
			}
			reply := make(chan permission.Effect, 1)
			select {
			case events <- workflowPermission{tool, resource, args, reply}:
			case <-ctx.Done():
				return permission.Deny, ctx.Err()
			}
			select {
			case eff := <-reply:
				return eff, nil
			case <-ctx.Done():
				return permission.Deny, ctx.Err()
			}
		}
		s, err := app.NewWorkflow(ws, userdirs.Sub("workflows"), policy, gate)
		if err == nil {
			path, err = ws.Relative(path)
		}
		result := workflowResult{action: a.action}
		if err == nil {
			s.OnRun = func(id string) error {
				select {
				case events <- workflowRunID(id):
					return nil
				case <-screenCtx.Done():
					return screenCtx.Err()
				}
			}
			switch a.action {
			case "test-fixture":
				var report service.FixtureReport
				err = s.AuthorizeResource(ctx, "workflow_test", filepath.ToSlash(path), json.RawMessage(source))
				if err == nil {
					report, err = s.TestFile(ctx, path, a.value, []byte(source))
				}
				if err == nil {
					result.text = report.Status
					result.source = string(report.Outputs)
				}
			case "capture-fixture":
				err = s.AuthorizeResource(ctx, "workflow_capture", filepath.ToSlash(a.value), nil)
				if err == nil {
					_, err = s.CaptureNew(ctx, runID, a.value)
				}
				result.path = a.value
			case "test-script":
				var sample scriptSample
				err = json.Unmarshal([]byte(a.value), &sample)
				if err == nil {
					var output json.RawMessage
					output, err = s.TestScript(ctx, sample.Code, sample.Input)
					result.text = string(output)
				}
			case "open-path":
				var b []byte
				b, err = s.Snapshot(ctx, a.value)
				if err == nil {
					_, err = Decode(b)
				}
				result.source, result.path = string(b), a.value
			case "save-path":
				result.text, err = s.SaveNew(ctx, a.value, []byte(source))
				result.path = a.value
			case "replace-path":
				result.text, err = s.Save(ctx, a.value, []byte(source))
				result.path = a.value
			case "validate-draft":
				err = s.AuthorizeResource(ctx, "workflow_validate", filepath.ToSlash(path), json.RawMessage(source))
				if err == nil {
					_, err = s.ValidateDraft([]byte(source))
				}
				if err == nil {
					result.text = "Draft valid. Inputs, child files and connections were not checked."
				}
			case "run-inputs", "validate-inputs":
				s.ValidateOnly = a.action == "validate-inputs"
				var inputs map[string]json.RawMessage
				err = json.Unmarshal([]byte(a.value), &inputs)
				if err == nil {
					operation := "workflow_run"
					if s.ValidateOnly {
						operation = "workflow_validate"
					}
					err = s.AuthorizeResource(ctx, operation, filepath.ToSlash(path), json.RawMessage(source))
				}
				if err == nil {
					result.outcome, err = s.RunSource(ctx, []byte(source), path, inputs)
					if err == nil && s.ValidateOnly && result.outcome.Valid {
						result.validation = validatedInputs{editor: editor, draft: source, values: json.RawMessage(a.value)}
					}
				}
			case "review-approve", "review-reject":
				result.outcome, err = s.Review(ctx, runID, a.value, a.action == "review-approve")
			}
		}
		result.err = err
		return result
	})
}

func (m *Model) openRuns(runs []store.RunSummary) {
	if len(runs) == 0 {
		m.setNotice(pane.NoticeInfo, "No runs in this workspace")
		return
	}
	runs = append([]store.RunSummary(nil), runs...)
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Started.After(runs[j].Started) })
	if m.runsTable == (screen.TableID{}) {
		m.runsTable = m.dialogs.NewTable()
	}
	rows := make([]table.Row, 0, len(runs))
	for _, run := range runs {
		started := "Unknown"
		if !run.Started.IsZero() {
			started = run.Started.Local().Format("2006-01-02 15:04")
		}
		rows = append(rows, table.Row{ID: run.ID, Cells: []string{cleanText(nonEmpty(run.Name)), cleanText(run.Status), started, run.ID, cleanText(run.RecipePath)}})
	}
	m.dialogs.PresentDialog(screen.Dialog{Title: "Workflow runs", Lines: nil,
		Table: &screen.Table{
			State:       m.runsTable,
			Rows:        rows,
			Columns:     []table.Column{{Label: "Recipe", Width: 14}, {Label: "Status", Width: 12}, {Label: "Started"}},
			Description: "Saved runs in this workspace, newest first. Search by recipe, status, date or run ID. Open inspects a saved record; it does not run the recipe.",
		},
	})

	m.runsDialog = m.dialogs.DialogID()
	m.refreshRunActions()
}
func (m *Model) acceptPermission(p workflowPermission) tea.Cmd {
	m.openForm(screen.Form{
		Title:      "Allow operation?",
		Hint:       p.tool + " on " + p.resource + "\nSession target: " + permission.Target(p.tool, p.resource),
		ApplyLabel: "Decide",
		Fields: []formField{
			{Key: "decision", Label: "Permission", Value: "Deny"},
			{Key: "args", Label: "Resolved arguments", Value: prettyToolArguments(string(p.args)), Multiline: true, ReadOnly: true},
		},
		Choices: map[string][]string{"decision": {"Deny", "Allow once", "Allow for this session"}},
	}, func(v map[string]string) error {
		eff := permission.Deny
		if v["decision"] == "Allow once" || v["decision"] == "Allow for this session" {
			eff = permission.Allow
		}
		if v["decision"] == "Allow for this session" {
			m.approvals.Remember(p.tool, p.resource)
		}
		select {
		case p.reply <- eff:
		default:
		}
		delete(m.permissionRequests, m.dialogs.DialogID())
		return nil
	})

	m.permissionDialog = m.dialogs.DialogID()
	if m.permissionRequests == nil {
		m.permissionRequests = make(map[screen.DialogID]chan permission.Effect)
	}
	m.permissionRequests[m.dialogs.DialogID()] = p.reply
	return m.wait()
}
func (m *Model) acceptResult(r workflowResult) tea.Cmd {
	if m.ctx.Err() != nil {
		return nil
	}
	m.busy = false
	m.cancel = nil
	m.finishPermission()
	if r.err != nil {
		if r.action == "save-path" && os.IsExist(r.err) {
			if m.active {
				m.saveForm(r.path)
				m.dialogs.FormFeedback(m.dialogs.DialogID(), "This path already exists. Choose a new path or confirm replacement.")
			}
			return nil
		}
		if r.action == "open-path" {
			m.setNotice(pane.NoticeWarning, "Recipe was not opened"+screen.Separator()+"Ctrl+O choose a file")
			if m.active {
				m.recipePath("open", r.path)
				message := "Could not open recipe: " + r.err.Error()
				if os.IsNotExist(r.err) {
					message = "Recipe not found: " + r.path + ". Enter an existing path, or Esc then Ctrl+N to create one."
				}
				m.dialogs.FormFeedback(m.dialogs.DialogID(), message)
			}
			return nil
		}
		m.setNotice(pane.NoticeError, r.err.Error())
		rows := m.validationRows(r.err)
		if r.text != "" {
			rows = append(rows, r.text)
		}
		if r.outcome.RunID != "" {
			rows = append(rows, "Run: "+r.outcome.RunID+screen.Separator()+r.outcome.Status)
		}
		title := "Workflow failed"
		if r.action == "test-fixture" {
			title = "Fixture test failed"
		}
		if r.action == "validate-inputs" || r.action == "validate-draft" {
			title = "Recipe validation failed"
		}
		m.dialogs.PresentDialog(screen.Dialog{Title: title, Lines: rows})
		return nil
	}
	if r.action == "test-fixture" {
		lines := []string{"Expected run status matched: " + r.text}
		if r.source != "" {
			lines = append(lines, workflowValues(json.RawMessage(r.source))...)
		}
		m.setNotice(pane.NoticeSuccess, "Fixture passed")
		m.dialogs.PresentDialog(screen.Dialog{Title: "Fixture passed / no run saved", Lines: lines})
		return nil
	}
	if r.action == "capture-fixture" {
		m.setNotice(pane.NoticeSuccess, "Fixture saved: "+cleanText(r.path))
		return nil
	}
	if r.action == "test-script" {
		m.setNotice(pane.NoticeSuccess, "Script test completed")
		m.dialogs.PresentDialog(screen.Dialog{Title: "Sample output / not saved", Lines: workflowValues(json.RawMessage(r.text))})
		return nil
	}
	if r.action == "schedule-save" || r.action == "schedule-delete" || r.action == "schedule-refresh" {
		m.schedules = r.schedules
		m.scheduleStatus, m.workerLeaseHeld = r.scheduleStatus, r.workerLeaseHeld
		m.graph = m.buildGraph(m.graph)
		m.loadLayout()
		if r.action == "schedule-save" {
			m.graph.Selected = workflowSchedulePrefix + r.scheduleID
			m.setNotice(pane.NoticeSuccess, "Schedule saved. Keep the workflow service running.")
		} else if r.action == "schedule-delete" {
			m.setNotice(pane.NoticeSuccess, "Schedule removed. Queued jobs and saved runs are kept.")
		} else {
			m.setNotice(pane.NoticeSuccess, "Schedules refreshed")
		}
		m.persistLayout()
		return nil
	}
	if r.source != "" {
		d, err := Decode([]byte(r.source))
		if err != nil {
			m.setNotice(pane.NoticeError, err.Error())
			return nil
		}
		if r.action == "open-path" {
			m.approvals.Reset()
		}
		m.runID = ""
		m.sample = nil
		m.editor = &Editor{Definition: d, Path: r.path, savedPath: r.path}
		m.editor.Saved = m.editor.Source()
		m.run = nil
		m.graph = m.buildGraph(graph.Model{})
		m.loadLayout()
	}
	if r.path != "" && r.source == "" {
		m.editor.Path = r.path
		m.editor.savedPath = r.path
		m.editor.Saved = m.editor.Source()
		if err := m.saveLayout(); err != nil {
			m.setNotice(pane.NoticeError, "Recipe saved; layout: "+err.Error())
			return nil
		}
	}
	m.setNotice(pane.NoticeInfo, "Ready")
	if r.outcome.Status != "" {
		level := pane.NoticeInfo
		switch r.outcome.Status {
		case "completed":
			level = pane.NoticeSuccess
		case "failed":
			level = pane.NoticeError
		case "cancelled":
			level = pane.NoticeWarning
		}
		message := "Run: " + r.outcome.Status + " / D draft / H history"
		if r.outcome.Status == "waiting_review" {
			message = "Waiting for review / P review / D draft"
		}
		m.setNotice(level, message)
	} else if r.outcome.Valid {
		if r.validation.editor == m.editor {
			m.validated = r.validation
		}
		if len(r.outcome.Warnings) == 0 {
			m.setNotice(pane.NoticeSuccess, "Recipe valid"+screen.Separator()+r.outcome.Scope)
		} else {
			m.setNotice(pane.NoticeWarning, "Recipe valid with warnings")
			var lines []string
			for _, warning := range r.outcome.Warnings {
				lines = append(lines, cleanText(warning.RecipePath+" "+warning.Pointer), cleanText(warning.Message))
			}
			m.dialogs.PresentDialog(screen.Dialog{Title: "Recipe warnings", Lines: lines})
		}
	} else if r.text != "" {
		m.setNotice(pane.NoticeInfo, r.text)
	}
	if m.runID != "" {
		return m.poll(m.runID, false)
	}
	if r.action == "open-path" || r.action == "save-path" || r.action == "replace-path" {
		return m.scheduleRefresh()
	}
	return nil
}
func (m *Model) poll(id string, delay bool) tea.Cmd {
	root := m.config.WS.Root()
	return func() tea.Msg {
		if delay {
			time.Sleep(250 * time.Millisecond)
		}
		s, err := store.OpenStore(userdirs.Sub("workflows"), root)
		if err != nil {
			return workflowPoll{id: id, err: err}
		}
		defer s.Close()
		r, err := s.Run(id)
		if err != nil {
			return workflowPoll{id: id, err: err}
		}
		r.Record.Status = r.Status
		return workflowPoll{id: id, run: &r.Record}
	}
}
func (m *Model) acceptPoll(p workflowPoll) tea.Cmd {
	if m.ctx.Err() != nil || m.runID != p.id {
		return nil
	}
	if p.err != nil {
		m.setNotice(pane.NoticeError, p.err.Error())
		return nil
	}
	m.run = p.run
	e := &Editor{Definition: m.definition()}
	m.graph = e.graphWithRegistry(m.graph, m.registry)
	for i := range m.graph.Nodes {
		for _, s := range p.run.Steps {
			if m.graph.Nodes[i].ID == s.ID {
				m.graph.Nodes[i].Detail = s.Status
			}
		}
	}
	if m.busy {
		return m.poll(p.id, true)
	}
	return nil
}
func (m *Model) layoutPath() string {
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(m.config.WS.Root()+"\x00"+m.editor.Path)))
	return filepath.Join(userdirs.Sub("workflow-layouts"), key+".json")
}

type workflowLayout struct {
	Version   int                    `json:"version,omitempty"`
	Positions map[string]graph.Point `json:"positions"`
	Locked    bool                   `json:"locked"`
}

func (m *Model) saveLayout() error {
	p := m.layoutPath()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	positions := map[string]graph.Point{}
	for _, n := range m.graph.Nodes {
		positions[n.ID] = n.Point
	}
	b, err := json.Marshal(workflowLayout{Version: 2, Positions: positions, Locked: m.positionsLocked})
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0600)
}
func (m *Model) loadLayout() {
	m.positionsLocked = false
	b, err := os.ReadFile(m.layoutPath())
	if err != nil {
		return
	}
	var layout workflowLayout
	if err := json.Unmarshal(b, &layout); err != nil || layout.Version != 2 || layout.Positions == nil {
		return
	}
	m.positionsLocked = layout.Locked
	hasTrigger := false
	for _, n := range m.graph.Nodes {
		if strings.HasPrefix(n.ID, workflowSchedulePrefix) {
			if _, ok := layout.Positions[n.ID]; ok {
				hasTrigger = true
			}
		}
	}
	for i, n := range m.graph.Nodes {
		if p, ok := layout.Positions[n.ID]; ok && p.X >= 0 && p.Y >= 0 && p.X < 10000 && p.Y < 10000 {
			m.graph.Nodes[i].Point = p
			if !hasTrigger && len(m.recipeSchedules()) > 0 && !strings.HasPrefix(n.ID, workflowSchedulePrefix) {
				m.graph.Nodes[i].X += graph.NodeWidth + 10
			}
		}
	}
}

func (m *Model) persistLayout() {
	if m.run != nil || m.editor.Path == "" {
		return
	}
	if err := m.saveLayout(); err != nil {
		m.setNotice(pane.NoticeError, "Could not save layout: "+err.Error())
	}
}

func (m *Model) service(gate permission.Gate) (service.Service, error) {
	return app.NewWorkflow(m.config.WS, userdirs.Sub("workflows"), m.config.Policy, gate)
}

func (m *Model) refreshRunActions() {
	dialog := m.runsDialog
	if dialog == (screen.DialogID{}) || m.dialogs.DialogID() != dialog {
		return
	}
	selected := m.dialogs.TableSelectedID(dialog)
	m.dialogs.SetTableActions(dialog, []table.Action{
		{ID: "details", Label: "Open run", Key: "enter", Enabled: selected != "" && m.ctx.Err() == nil && !m.busy},
		{ID: "close", Label: "Close", Key: "esc", Enabled: true},
	})
}
