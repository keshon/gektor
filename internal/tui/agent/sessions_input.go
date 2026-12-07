package agent

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/keshon/gektor/pkg/tui/components/popup"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// sessionsKey routes browser input. Rename owns typing until Enter or Escape;
// confirmation modes accept only their explicit choices.
func (m *Model) sessionsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	defer m.fitBottom()

	s := m.sessions
	if msg.String() == "ctrl+c" || msg.String() == "ctrl+q" {
		m.quit = true
		m.cancel()
		return m, tea.Quit
	}

	if s.mode == sessRename {
		switch msg.String() {
		case "enter":
			m.commitRename()
			return m, nil
		case "esc":
			s.rename.Blur()
			s.rename.SetValue("")
			s.mode = sessList

			return m, nil
		}

		var cmd tea.Cmd
		s.rename, cmd = s.rename.Update(msg)

		return m, cmd
	}

	if s.mode == sessReassign {
		switch msg.String() {
		case "y", "Y":
			m.reassignSelected()
		case "n", "N", "esc":
			s.mode = sessList
			s.reassign = nil
			s.flash = ""
		}
		return m, nil
	}

	key := msg.String()
	if msg.Mod == 0 && (msg.Code == tea.KeyKpPlus || msg.BaseCode == tea.KeyKpPlus || key == "+") {
		s.markVisible()
		return m, nil
	}
	if msg.Mod == 0 && (msg.Code == tea.KeyKpMinus || msg.BaseCode == tea.KeyKpMinus || key == "-") {
		return m, m.applySessionAction("clear-visible")
	}

	switch key {
	case "alt+m":
		m.openSessionActions()
		return m, nil
	case "esc", "ctrl+p":
		m.closeSessions()
		return m, nil
	case "enter":
		if s.deleteOnly {
			m.confirmSessionDeletion()
			return m, nil
		}
		return m, m.openSelected()
	case "up", "down", "pgup", "pgdown":
		s.flash = ""
		if len(s.entries) == 0 {
			return m, nil
		}

		// Selection owns cursor and viewport bounds for keys and mouse.
		s.Update(msg, len(s.entries), m.sessVisible())

		return m, nil
	case "ctrl+f":
		return m, m.applySessionAction("scope")
	case "ctrl+w":
		return m, m.applySessionAction("assign")
	case "ctrl+r":
		return m, m.applySessionAction("rename")
	case "insert", "kpinsert", "ctrl+space", "ctrl+@":
		if len(s.entries) > 0 {
			s.toggleMark(s.entries[s.Cursor].dir)
			s.Update(tea.KeyPressMsg{Code: tea.KeyDown}, len(s.entries), m.sessVisible())
		}
		return m, nil
	case "ctrl+a":
		return m, m.applySessionAction("mark-all")
	case "delete", "kpdelete", "ctrl+d":
		return m, m.applySessionAction("delete")
	}

	if m.activeInputOwner() == focusSearch {
		return m.updateSearchInput(msg)
	}

	return m, nil
}

func (m *Model) openSessionActions() {
	s := m.sessions
	rows := []table.Row{
		{ID: "scope", Cells: []string{"Change workspace filter"}},
	}
	if len(s.entries) > 0 {
		if !s.deleteOnly {
			rows = append(rows, table.Row{ID: "rename", Cells: []string{"Rename selected session…"}})
			if m.state == stDone {
				rows = append(rows, table.Row{ID: "assign", Cells: []string{"Assign selected session to this workspace…"}})
			}
		}
		rows = append(rows, table.Row{ID: "mark-all", Cells: []string{"Mark all visible sessions"}})
	}
	if len(s.marked) > 0 {
		rows = append(rows, table.Row{ID: "clear-visible", Cells: []string{"Clear marks on visible sessions"}})
		rows = append(rows, table.Row{ID: "delete", Cells: []string{"Delete marked sessions…"}})
	} else if len(s.entries) > 0 {
		rows = append(rows, table.Row{ID: "delete", Cells: []string{"Delete selected session…"}})
	}
	m.chrome.PresentDialog(screen.Dialog{Title: "Session actions", Table: &screen.Table{
		Rows: rows, Columns: []table.Column{{}},
		Actions: []table.Action{{ID: "select", Label: "Select", Key: "enter", Enabled: true}},
	}})
	s.actions = m.chrome.DialogID()
	s.confirmation = s.actions
}

func (m *Model) sessionAction(row string) tea.Cmd {
	m.chrome.Close()
	m.sessions.confirmation = screen.DialogID{}
	m.sessions.actions = screen.DialogID{}
	defer m.fitBottom()
	return m.applySessionAction(row)
}

func (m *Model) applySessionAction(action string) tea.Cmd {
	s := m.sessions
	switch action {
	case "scope":
		s.currentOnly = !s.currentOnly
		s.applyFilter()
	case "assign":
		if s.deleteOnly || len(s.entries) == 0 {
			return nil
		}
		if m.state != stDone {
			s.flash = "stop the run first"
			return nil
		}
		cur := s.entries[s.Cursor]
		s.flash = ""
		s.reassign = &sessionAssignment{directory: cur.dir, workspace: m.wsRoot, previous: cur.workspace}
		s.mode = sessReassign
	case "rename":
		if s.deleteOnly || len(s.entries) == 0 {
			return nil
		}
		s.flash = ""
		s.mode = sessRename
		s.rename = newSessionRenameInput()
		return s.rename.Focus()
	case "mark-all":
		s.markVisible()
	case "clear-visible":
		for _, entry := range s.entries {
			delete(s.marked, entry.dir)
		}
	case "delete":
		m.confirmSessionDeletion()
	}
	return nil
}

func (m *Model) browserMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.actionBarVisible() && msg.Mouse().Y == m.termH-1 && msg.Mouse().Button == tea.MouseLeft && isMouseClick(msg) {
		return m.toolbarClick(msg.Mouse().X)
	}

	s := m.sessions
	g := m.searchGeometry()
	mouse := msg.Mouse()
	if isMouseClick(msg) && mouse.Button == tea.MouseLeft && mouse.Y == g.y+1 && mouse.X >= g.x+g.width-5 && mouse.X < g.x+g.width-2 {
		m.closeSessions()
		return m, nil
	}

	if s.mode != sessList {
		if isMouseClick(msg) && mouse.Button == tea.MouseLeft {
			_, hits := m.sessionButtons(g)
			x, y := mouse.X-g.x-2, mouse.Y-g.y
			for _, hit := range hits {
				if x < hit.X0 || x >= hit.X1 || y < hit.Y0 || y >= hit.Y1 {
					continue
				}
				key := tea.KeyEscape
				if hit.Index == 0 {
					key = 'y'
					if s.mode == sessRename {
						key = tea.KeyEnter
					}
				}
				return m.sessionsKey(tea.KeyPressMsg{Code: key})
			}
		}
		return m, nil
	}

	if isMouseClick(msg) && mouse.Button == tea.MouseLeft && mouse.Y == g.y+g.height-2 {
		x := mouse.X - g.x - 2
		if x >= 0 && x < g.width-4 {
			for _, action := range s.footerActions() {
				width := lipgloss.Width(action.label)
				if x >= 0 && x < width {
					return m.sessionsKey(action.key)
				}
				x -= width + lipgloss.Width(screen.Separator())
			}
		}
	}

	if m.sessionsScrollbarMouse(msg) {
		return m, nil
	}

	if mouse.X < g.x || mouse.X >= g.x+g.width || mouse.Y < g.y || mouse.Y >= g.y+g.height {
		return m, nil
	}

	switch mouse.Button {
	case tea.MouseWheelUp:
		s.Cursor--
	case tea.MouseWheelDown:
		s.Cursor++
	case tea.MouseLeft:
		if !isMouseClick(msg) {
			return m, nil
		}

		at := mouse.Y - g.y - 4
		row := at / 4
		if at < 0 || at%4 == 3 || row >= m.sessVisible() || s.Offset+row >= len(s.entries) {
			return m, nil
		}

		s.Cursor = s.Offset + row
		if at%4 == 0 {
			x := mouse.X - g.x - 2
			if x >= sessionCheckStart && x < sessionCheckEnd {
				s.toggleMark(s.entries[s.Cursor].dir)
			}
		}
	default:
		return m, nil
	}

	m.clampOffset()

	return m, nil
}

func (m *Model) updateSearchInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	s := m.sessions
	before := s.filter.Value()
	var cmd tea.Cmd
	s.filter, cmd = s.filter.Update(msg)
	if s.filter.Value() != before {
		s.applyFilter()
	}

	return m, cmd
}

func newSearchInput(width int) textinput.Model {
	filter := textinput.New()
	filter.SetStyles(textInputStyles(filter.Styles()))
	filter.Prompt = screen.InputPrompt
	filter.SetVirtualCursor(false)
	filter.Placeholder = "Session name or history text"
	filter.CharLimit = 80
	filter.SetWidth(width)

	return filter
}

// The list scrolls in whole entries; the track is measured in terminal rows.
func (m *Model) sessionsScrollbarMouse(msg tea.MouseMsg) bool {
	s := m.sessions
	visible := m.sessVisible()
	if len(s.entries) <= visible {
		s.drag = scrollDrag{}
		return false
	}

	g := m.searchGeometry()
	height, total := visible*4-1, len(s.entries)*4-1
	mouse := msg.Mouse()
	row := mouse.Y - g.y - 4

	if s.drag.Active {
		switch msg.(type) {
		case tea.MouseMotionMsg, tea.MouseReleaseMsg:
			offset := (popup.ScrollOffset(row, height, total, s.drag.Grab) + 2) / 4
			s.scrollTo(offset, visible)
			if _, ok := msg.(tea.MouseReleaseMsg); ok {
				s.drag = scrollDrag{}
			}

			return true
		}
	}

	if !isMouseClick(msg) || mouse.Button != tea.MouseLeft || mouse.X != g.x+g.width-3 || row < 0 || row >= height {
		return false
	}

	top, size := popup.ScrollThumb(height, total, s.Offset*4)
	if row >= top && row < top+size {
		s.drag = scrollDrag{Active: true, Grab: row - top}
	} else if row < top {
		s.scrollTo(s.Offset-visible, visible)
	} else {
		s.scrollTo(s.Offset+visible, visible)
	}

	return true
}

func newSessionRenameInput() textinput.Model {
	input := newSearchInput(0)
	input.Prompt = "name> "
	input.Placeholder = ""

	return input
}
