package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/permission"
	toolfiles "github.com/keshon/gektor/internal/tools/files"
	"github.com/keshon/gektor/internal/workspace"
	"github.com/keshon/gektor/pkg/tui/components/gate"
	"github.com/keshon/gektor/pkg/tui/components/pane"
	"github.com/keshon/gektor/pkg/tui/components/popup"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// gateStage is the permission overlay stage: permit, always-confirm,
// or reject-with-note. Ask gates keep
// their own path and never touch stages.
type gateStage int

const (
	// gsPermit answers inline: allow once, escalate to always-confirm,
	// or drop to reject-with-note.
	gsPermit gateStage = iota
	// gsAlways confirms the session approval scope before answering.
	gsAlways
	// gsReject takes a redirect note; empty means plain deny.
	gsReject
)

// newNote builds the reject-note input: single line, capped, no
// history. Esc is handled by the stager (back), never the widget.
func newNote() textinput.Model {
	ti := textinput.New()
	ti.SetStyles(textInputStyles(ti.Styles()))
	ti.SetVirtualCursor(false)
	ti.Prompt = "note> "
	ti.CharLimit = 240
	return ti
}

// gateKey handles keys while a permission gate is open, one stage at
// a time. It answers through resolveGate only: every exit path tears
// the overlay down, so a answered gate can never strand a stage.
func (m *Model) gateKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	defer m.fitBottom()
	if msg.String() == "f4" && m.gatePreview != "" {
		m.chrome.Open("Full proposal"+screen.Separator()+"Esc returns to approval", strings.Split(m.gatePreview, "\n"))
		return m, nil
	}
	if msg.String() == "ctrl+q" {
		// Quit works from every gate stage: letters are answers here.
		m.quit = true
		m.cancel()
		return m, tea.Quit
	}
	switch m.gstage {
	case gsAlways:
		switch msg.String() {
		case "enter":
			m.resolveGate("a")
			return m, nil
		case "esc":
			m.gstage = gsPermit
			return m, nil
		}
		return m, nil
	case gsReject:
		switch msg.String() {
		case "enter":
			note := strings.TrimSpace(m.note.Value())
			ans := "n"
			if note != "" {
				ans = "n: " + note
				rb := userBlock("reject: " + note)
				m.appendBlock(rb)
			}
			m.resolveGate(ans)
			return m, nil
		case "esc":
			m.note.Blur()
			m.note.SetValue("")
			m.gstage = gsPermit
			return m, nil
		case "ctrl+c":
			m.quit = true
			m.cancel()
			return m, tea.Quit
		}
		var cmd tea.Cmd
		m.note, cmd = m.note.Update(msg)
		return m, cmd
	default: // gsPermit
		// The popup owns up/down; Enter confirms the highlighted
		// option. Letter shortcuts still answer directly.
		if m.gatePopup.Keypress(msg) {
			return m, nil
		}
		switch msg.String() {
		case "enter":
			if m.gatePopup.Pending() {
				m.confirmGateOption()
				return m, nil
			}
			return m, nil
		case "y", "Y":
			m.resolveGate("y")
		case "a", "A":
			m.gstage = gsAlways
		case "n", "N":
			m.gstage = gsReject
			m.note.SetValue("")
			return m, m.note.Focus()
		case "esc":
			// Esc denies, as before: a gate left open would hang the
			// run, and there is no "later" to defer to.
			m.resolveGate("n")
		case "ctrl+c":
			m.quit = true
			m.cancel()
			return m, tea.Quit
		}
		return m, nil
	}
}

// confirmGateOption answers with the highlighted popup option.
func (m *Model) confirmGateOption() {
	if !m.gatePopup.Pending() {
		return
	}
	opt := m.gatePopup.Current()
	switch opt.Value {
	case "y":
		m.resolveGate("y")
	case "a":
		m.gstage = gsAlways
	case "n":
		m.gstage = gsReject
		m.note.SetValue("")
		_ = m.note.Focus()
	default:
		m.resolveGate(opt.Value)
	}
}

// resolveGate answers the pending gate and tears the overlay down:
// stage reset, note blurred, focus restored, run resumed.
func (m *Model) resolveGate(answer string) {
	_ = m.hub.Respond(answer)
	m.gstage = gsPermit
	m.note.Blur()
	m.gatePopup.Close()
	m.popOverlay()
	m.state = stRunning
	m.fitBottom()
	m.refreshContent()
	m.input.Focus()
}

// answerAsk sends an stAsk reply and resumes. One place so the Enter
// path and the plan Y/N shortcuts cannot diverge.
func (m *Model) answerAsk(answer string) {
	m.input.Push(strings.TrimSpace(answer))
	_ = m.hub.Respond(answer)
	m.gatePopup.Close()
	m.state = stRunning
}

// openGatePopup builds the bottom popup for the pending gate. The
// transcript stays mounted behind it: history remains readable while
// the question is open.
func (m *Model) openGatePopup() {
	switch m.state {
	case stPermission:
		m.gatePopup.Open("Permission required", []gate.Option{
			{Value: "y", Label: "Allow once", Hint: "Y"},
			{Value: "a", Label: "Allow for this session", Hint: "A"},
			{Value: "n", Label: "Deny with note", Hint: "N"},
		})
	case stAsk:
		// A free-text question has no fixed answers: the popup shows
		// the question and the composer takes the reply.
		m.gatePopup.Open("Answer required", nil)
	}
}

// gateHint uses the shared key/action treatment. Essential actions come first
// so narrow panes never show half a shortcut.
func (m *Model) gateHint(width int) string {
	var hints []popup.Shortcut
	switch m.state {
	case stPermission:
		switch m.gstage {
		case gsAlways:
			hints = []popup.Shortcut{{Key: "Esc", Action: "back"}, {Key: "Enter", Action: "confirm"}}
		case gsReject:
			hints = []popup.Shortcut{{Key: "Esc", Action: "back"}, {Key: "Enter", Action: "deny with note"}}
		default:
			hints = []popup.Shortcut{{Key: "Esc", Action: "deny"}, {Key: "Enter", Action: "confirm"}, {Key: "↑↓", Action: "select"}}
			if m.gatePreview != "" {
				hints = append(hints, popup.Shortcut{Key: "F4", Action: "full proposal"})
			}
		}
	case stAsk:
		hints = []popup.Shortcut{{Key: "Esc", Action: "stop"}, {Key: "Enter", Action: "send answer"}}
	}
	return popup.Shortcuts(width, m.shortcutStyles(), hints...)
}

// gateLayout places the framed choices in the transcript. An empty layout
// leaves the gate viewport in control of the compact prompt.
func (m *Model) gateLayout() (gate.Layout, pane.Rect) {
	width := min(m.transcript.Viewport.Width(), 78)
	bodyHeight := m.transcript.Viewport.Height()
	height := min(max(bodyHeight-gateTranscriptRows, 6), bodyHeight)
	questionText := m.gate
	if m.state == stPermission && m.gstage == gsAlways {
		target := permission.Target(m.gateTool, m.gateResource)
		questionText = fmt.Sprintf("Allow %s on %q for this session?", m.gateTool, target)
	}
	inner := max(width-4, 1)
	question := gate.Wrap(questionText, inner)
	layout := m.gatePopup.Layout(width, height, question, m.gateHint(inner),
		m.gstage == gsReject, popupSurface())
	bounds := pane.Rect{X: m.promptOffset(), Y: m.transcriptTop() + bodyHeight - len(layout.Rows),
		Width: width, Height: len(layout.Rows)}
	return layout, bounds
}

func (m *Model) gateView(body string) string {
	layout, bounds := m.gateLayout()
	if bounds.Height == 0 {
		return m.gateVP.View()
	}
	width, height := m.transcript.Viewport.Width(), m.transcript.Viewport.Height()
	return popup.Overlay(cellFrame(body, width, height), layout.Rows, 0,
		bounds.Y-m.transcriptTop(), bounds.Width, width)
}

// gateTranscriptRows is how much conversation stays visible above a gate.
const gateTranscriptRows = 4

// gateBar renders the bottom bar for the permission overlay by stage.
// The reject stage costs two lines (label + input); fitBottom budgets
// it, the transcript keeps scrolling above.
func (m *Model) gateBar() string {
	switch m.gstage {
	case gsAlways:
		target := permission.Target(m.gateTool, m.gateResource)
		scope := fmt.Sprintf("Allow %s on %q for this session", m.gateTool, target)
		hints := m.controlHints(popup.Shortcut{Key: "Esc", Action: "back"}, popup.Shortcut{Key: "Enter", Action: "confirm"})
		return hints + "  " + m.styles.Gate.Render(scope)
	case gsReject:
		return m.controlHints(popup.Shortcut{Key: "Esc", Action: "back"}, popup.Shortcut{Key: "Enter", Action: "deny"}) +
			"\n" + m.note.View()
	default:
		return m.controlHints(popup.Shortcut{Key: "Esc", Action: "deny"}, popup.Shortcut{Key: "Y", Action: "allow once"},
			popup.Shortcut{Key: "N", Action: "deny with note"}, popup.Shortcut{Key: "A", Action: "allow for this session"})
	}
}

func (m *Model) contextGate(hub *runner.GateHub, ws *workspace.Workspace) func(context.Context, string, string, json.RawMessage) (permission.Effect, error) {
	return func(runCtx context.Context, tool, resource string, args json.RawMessage) (permission.Effect, error) {
		if m.approvals.Allows(tool, resource) {
			return permission.Allow, nil
		}
		stale := false
		for {
			evidence := toolfiles.Proposal(ws, tool, args)
			// This private UI event bypasses the run/archive event publisher.
			select {
			case m.events <- runner.Event{Name: "_permission_preview", Fields: map[string]any{"text": evidence.Text}}:
			case <-runCtx.Done():
				return permission.Deny, runCtx.Err()
			}
			prompt := fmt.Sprintf("[permission] %s on %q", tool, resource)
			if stale {
				prompt += "\nSource changed during approval. Review the refreshed proposal and approve again."
			}
			preview := evidence.Preview()
			if preview == "" {
				preview = toolfiles.Preview(ws, tool, args)
			}
			if preview != "" {
				prompt += "\n" + preview
			}
			rep, err := hub.Suspender()(runCtx, agent.SuspendRequest{
				Kind:     agent.SuspendPermission,
				Tool:     tool,
				Resource: resource,
				Prompt:   prompt,
			})
			if err != nil {
				return permission.Deny, err
			}
			eff, derr := permission.Decide(rep.Answer)
			if derr != nil {
				return permission.Deny, derr
			}
			if eff == permission.Allow && !evidence.Current(ws) {
				stale = true
				continue
			}
			err = runCtx.Err()
			if err != nil {
				return permission.Deny, err
			}
			if permission.SessionAnswer(rep.Answer) {
				m.approvals.Remember(tool, resource)
			}
			return eff, nil
		}
	}
}

func (m *Model) refreshGate() {
	title := "Permission required"
	switch {
	case m.state == stAsk:
		title = "Answer required"
	}
	rows := []string{m.styles.Gate.Render(title), ""}
	for _, line := range strings.Split(m.gate, "\n") {
		rows = append(rows, reflow(line, max(m.gateVP.Width()-1, 1))...)
	}
	m.gateVP.SetContent(strings.Join(rows, "\n"))
}

// resetNote clears the permission input when its gate finishes.
func (m *Model) resetNote() {
	m.note.Blur()
	m.note.SetValue("")
}
