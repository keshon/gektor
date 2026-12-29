package workflow

import (
	"encoding/json"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/recipe"
	"github.com/keshon/gektor/pkg/tui/components/cell"
	"github.com/keshon/gektor/pkg/tui/components/graph"
	"github.com/keshon/gektor/pkg/tui/components/pane"
	"github.com/keshon/gektor/pkg/tui/components/popup"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) definition() workflow.Definition {
	if m.run != nil {
		// The execution definition contains compiler bookkeeping. Orientation uses
		// the frozen authoring snapshot, never the current workspace file.
		if d, err := Decode([]byte(m.run.RecipeSource)); err == nil {
			return d
		}
		return m.run.Definition
	}
	return m.editor.Definition
}

func (m *Model) steps() ([]workflow.Step, error) {
	d := m.definition()
	steps, err := recipe.Order(d.Steps)
	if err != nil {
		return d.Steps, err
	}
	return steps, nil
}

func (m *Model) ensureSelection() {
	if m.selectedSchedule() != nil && m.run == nil {
		return
	}
	steps, _ := m.steps()
	for _, step := range steps {
		if step.ID == m.graph.Selected {
			return
		}
	}
	m.graph.Selected = ""
	m.portSelected = false
	if len(steps) > 0 {
		m.graph.Selected = steps[0].ID
	}
	m.offset = 0
}

func workflowValue(raw json.RawMessage) string {
	var ref map[string]json.RawMessage
	if json.Unmarshal(raw, &ref) == nil {
		for _, kind := range []string{"$input", "$step"} {
			var name, pointer string
			if json.Unmarshal(ref[kind], &name) == nil && name != "" {
				_ = json.Unmarshal(ref["pointer"], &pointer)
				prefix := "Input "
				if kind == "$step" {
					prefix = "Step "
				}
				return prefix + name + pointer
			}
		}
	}
	return string(raw)
}

func (m *Model) page(key string) {
	if m.inspect {
		height := m.inspectorCapacity()
		switch key {
		case "home":
			m.offset = 0
		case "end":
			m.offset = max(0, len(m.inspectorContent())-height)
		case "pgup":
			m.offset = max(0, m.offset-height)
		case "pgdown":
			m.offset += height
		}
		return
	}
	if len(m.graph.Nodes) == 0 {
		return
	}
	switch key {
	case "home":
		m.graph.Selected = m.graph.Nodes[0].ID
	case "end":
		m.graph.Selected = m.graph.Nodes[len(m.graph.Nodes)-1].ID
	case "pgup":
		m.graph.SelectNext(-1)
	case "pgdown":
		m.graph.SelectNext(1)
	}
	width, height := m.canvasSize()
	m.graph.Reveal(width, height)
}

func (m *Model) canvasSize() (int, int) {
	view := m.viewSurface()
	area := view.Panes(m.inspectorOpen).Main
	layout := view.Layout(area.Width, false)
	return max(layout.Body.Width, 1), max(layout.Body.Height, 1)
}

func (m *Model) content() string {
	view := m.viewSurface()
	cw, ch := m.canvasSize()
	m.ensureSelection()
	if m.run == nil {
		m.graph = m.buildGraph(m.graph)
	}
	canvas := m.graph
	if m.overview {
		canvas = m.graph.Overview(cw)
	}
	canvas.Nodes = append([]graph.Node(nil), canvas.Nodes...)
	for i := range canvas.Nodes {
		n := &canvas.Nodes[i]
		if m.overview && strings.HasPrefix(n.ID, "step_") && n.Title == "" {
			n.Title = strings.TrimPrefix(n.ID, "step_") + " " + n.Label
		}
		canvas.Nodes[i].Detail, canvas.Nodes[i].DetailTone = CardDetail(canvas.Nodes[i].Detail)
		if view.Styles.Graph.SquarePorts && strings.HasPrefix(canvas.Nodes[i].Detail, "○ ") {
			canvas.Nodes[i].Detail = "□ " + strings.TrimPrefix(canvas.Nodes[i].Detail, "○ ")
		}
	}
	left := canvas.View(cw, ch, view.Styles.Graph)
	if len(canvas.Nodes) == 0 {
		left = cellFrame(m.emptyRecipe(view), cw, ch)
	}
	title := m.editor.Definition.Name
	if m.editor.Dirty() {
		title += " *"
	}
	if m.run != nil {
		title = m.run.Definition.Name + " / " + m.run.Status
	}
	mode := "Workflow"
	if m.approvals.FullAccess() {
		mode += " / AUTO"
	}
	if m.positionsLocked {
		mode += " / Positions locked"
	}
	regions := view.Panes(m.inspectorOpen)
	split := m.inspectorOpen && !regions.Covered
	leftWidth := regions.Main.Width
	footerWidth := view.Layout(leftWidth, false).Footer.Width
	rows := view.Render(screen.Panel{
		Title: mode + " / " + cleanText(title),
		Hint:  pane.NoticeRow(cleanText(m.notice), m.noticeLevel, footerWidth, view.Styles.Notice),
		Body:  left, Width: leftWidth, Focused: m.inspectorOpen && !m.inspect,
	})
	if m.inspectorOpen {
		width := regions.Side.Width
		content := m.inspectorContent()
		tabs := m.inspectorTabs()
		capacity := m.inspectorCapacity()
		m.offset = min(m.offset, max(0, len(content)-capacity))
		visible := content[m.offset:min(len(content), m.offset+capacity)]
		inner := view.Layout(width, true).Body.Width
		body := strings.Join(tabs.Rows, "\n") + "\n\n" + strings.Join(popup.ScrollRows(visible, inner, m.offset, len(content), view.Styles.Muted), "\n")
		heading := "Inspect / " + cleanText(m.graph.Selected)
		if m.selectedSchedule() != nil && m.run == nil {
			heading = "Inspect / Schedule"
		}
		if m.rawDetails {
			heading += " / Raw"
		}
		shortcuts := []popup.Shortcut{{Key: "Tab", Action: "focus inspector"}, {Key: "1–3", Action: "tabs"}}
		if m.inspect {
			shortcuts = []popup.Shortcut{{Key: "Esc", Action: "close"}, {Key: "Tab", Action: "parent"}, {Key: "1–3", Action: "tabs"}}
		}
		if m.inspect && m.run == nil && !m.busy && m.inspectorTab != 1 {
			shortcuts = []popup.Shortcut{{Key: "Esc", Action: "close"}, {Key: "Tab", Action: "parent"}, {Key: "E", Action: "edit"}, {Key: "1–3", Action: "tabs"}}
		}
		if regions.Covered {
			visible := shortcuts[:0]
			for _, shortcut := range shortcuts {
				if shortcut.Key != "Tab" {
					visible = append(visible, shortcut)
				}
			}
			shortcuts = visible
		}
		shortcuts = append(shortcuts, popup.Shortcut{Key: "F11", Action: "expand"})
		right := view.Render(screen.Panel{
			Title: heading, Hint: view.Hints(width, shortcuts...), Body: body,
			Width: width, Focused: m.inspect, Close: true,
		})
		if split {
			for i := range rows {
				rows[i] += right[i]
			}
		} else {
			rows = right
		}
	}
	return strings.Join(rows, "\n")
}

const firstNodeLabel = "Add first node [A]"
const newRecipeLabel = "New recipe [Ctrl+N]"
const openRecipeLabel = "Open recipe [Ctrl+O]"

func (m *Model) emptyRecipe(view screen.Surface) string {
	if m.hasRecipeDraft() {
		path := m.editor.Path
		if path == "" {
			path = "Unsaved recipe"
		}
		title := cleanText(m.editor.Definition.Name) + " / " + cleanText(path)
		return title + "\n" + view.Styles.Accent.Bold(true).Render(firstNodeLabel)
	}
	return "No workflow open.\n" + view.Styles.Accent.Bold(true).Render(newRecipeLabel) + "\n" + view.Styles.Accent.Bold(true).Render(openRecipeLabel)
}

func (m *Model) emptyRecipeAction(x, y int) string {
	if m.run != nil || len(m.graph.Nodes) > 0 || len(m.editor.Definition.Steps) > 0 || x < 0 {
		return ""
	}
	if m.hasRecipeDraft() {
		if y == 1 && x < lipgloss.Width(firstNodeLabel) {
			return "add"
		}
		return ""
	}
	if y == 1 && x < lipgloss.Width(newRecipeLabel) {
		return "new"
	}
	if y == 2 && x < lipgloss.Width(openRecipeLabel) {
		return "open"
	}
	return ""
}

func (m *Model) hasRecipeDraft() bool {
	return m.run == nil && (m.editor.Path != "" || m.editor.Dirty())
}

// CardDetail presents an execution status without changing selection styling.
func CardDetail(status string) (string, graph.Tone) {
	tone := graph.ToneNormal
	switch status {
	case "":
		status = "○ Not run"
	case "completed":
		status = "✓ Completed"
		tone = graph.ToneSuccess
	case "running":
		status = "▶ Running"
		tone = graph.ToneWarning
	case "failed":
		status = "× Failed"
		tone = graph.ToneError
	case "skipped":
		status = "− Skipped"
		tone = graph.ToneDisabled
	case "pending":
		status = "○ Pending"
	case "waiting":
		status = "○ Waiting"
		tone = graph.ToneWarning
	case "waiting_review", "Review before running":
		status = "? Awaiting approval"
		tone = graph.ToneWarning
	case "cancelled":
		status = "× Cancelled"
		tone = graph.ToneWarning
	case "interrupted":
		status = "! Interrupted"
		tone = graph.ToneWarning
	case "Disabled / condition false":
		tone = graph.ToneDisabled
	}
	return status, tone
}

func (m *Model) View() tea.View { return tea.NewView("\n" + m.content()) }

func (m *Model) inspectorContent() []string {
	view := m.viewSurface()
	width := view.Layout(view.Panes(true).Side.Width, true).Body.Width
	var out []string
	for _, line := range m.detailRows()[1:] {
		out = append(out, cell.Wrap(strings.ReplaceAll(line, "\t", "    "), width-1)...)
	}
	return out
}
