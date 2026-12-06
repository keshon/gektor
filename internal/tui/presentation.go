package tui

import (
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/tui/settings"
	"github.com/keshon/gektor/pkg/tui/components/pane"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) syncPresentation() {
	if m.preferences != nil && m.preferencesDialog == m.chrome.DialogID() {
		m.preparePreferences()
	}
	if m.workflows != nil {
		m.workflows.SetSurface(m.workflowSurface())
	}
	m.syncToolActions()
	var props screen.ControlProps
	if m.workflowActive() {
		props = m.workflows.Presentation()
		if ws := m.launch.Env.WS; ws != nil {
			props.Identity = filepath.Base(ws.Root())
		}
		if m.chrome.DialogInfo().Kind != screen.NoDialog || m.chrome.Header.Focused {
			props.Actions = nil
		}
	} else {
		props = m.agent.Presentation()
		if m.application != nil {
			profile := m.currentLaunchProfileLabel()
			props.Identity = profile + screen.Separator() + props.Identity
		}
	}
	const compactDialogHeight = 18
	if m.chrome.DialogInfo().Kind != screen.NoDialog && (m.chrome.DialogID() == m.toolsDialog || props.Area.Height < compactDialogHeight) {
		// Short screens lend the composer and pane chrome to the modal. Keep the
		// application menu and active action hints outside its paint and hit area.
		height := m.termH - 2
		if screen.CurrentPalette().Modern {
			height++
		}
		props.Area = pane.Rect{Y: 1, Width: m.termW, Height: max(height, 1)}
	}
	props.Width, props.Height = m.termW, m.termH
	props.Palette = screen.CurrentPalette()
	props.ColorProfile = m.colorProfile
	props.Menus = m.menus(props.Menus)
	m.chrome.Props = props
	if m.chrome.DialogInfo().Kind == screen.FormDialog || m.chrome.DialogInfo().Kind == screen.TableDialog || m.chrome.DialogInfo().Kind == screen.SecretDialog {
		m.chrome.Props.Actions = m.chrome.DialogActions()
		snapshot, formOpen := m.chrome.FormSnapshot(m.preferencesDialog)
		if m.preferences != nil && formOpen && !snapshot.PickerOpen && !snapshot.FeedbackOpen {
			ws := m.preferences.EditSession
			if _, _, ok := m.preferences.SavedKeyProvider(); ok {
				m.chrome.Props.Actions = append(m.chrome.Props.Actions, screen.Action{Key: tea.KeyF6, Name: "F6", Label: "API key", Short: "Key", Enabled: true})
			}
			if settings.ProfileSection(ws.Section) {
				m.chrome.Props.Actions = append(m.chrome.Props.Actions, screen.Action{Key: tea.KeyF7, Name: "F7", Label: "Profile pages", Short: "Pages", Enabled: true})
			}
		}
	}
}
func (m *Model) menus(localMenus []screen.Menu) []screen.Menu {
	idle := m.toolsIdle()
	app := screen.Menu{ID: "app", Label: "GEKTOR", Items: []screen.MenuItem{
		{Text: "Agent", Command: "screen:agent", Enabled: idle, Checked: !m.workflowActive()},
		{Text: "Workflows", Command: "screen:workflows", Enabled: idle, Checked: m.workflowActive()}, {},
		{Text: "Launch profiles…", Command: "launch-profiles", Enabled: idle && m.application != nil, Shortcut: "Ctrl+L"},
		{Text: "Change workspace…", Command: "workspace", Enabled: idle && m.launch.Application != nil}, {},
		{Text: "Quit", Command: "quit", Enabled: true, Shortcut: "Ctrl+Q"},
	}}
	groups := []screen.Menu{app}
	for _, menu := range localMenus {
		if menu.Label == "Run" {
			at := len(menu.Items)
			for i, item := range menu.Items {
				if item.Command == "/mcp" {
					at = i
					break
				}
			}
			items := append([]screen.MenuItem(nil), menu.Items[:at]...)
			items = append(items, screen.MenuItem{Text: "Tools…", Command: "tools", Enabled: idle})
			menu.Items = append(items, menu.Items[at:]...)
		}
		groups = append(groups, menu)
	}
	return append(groups, m.applicationMenus(idle)...)
}
func (m *Model) workflowSurface() screen.Surface {
	inset := 0
	if m.termW >= 40 && m.termH >= 14 {
		inset = 1
	}
	bottom := inset > 0
	palette := screen.CurrentPalette()
	return screen.Surface{Palette: palette, Area: pane.Rect{Y: 1, Width: m.termW, Height: max(m.termH-1-palette.ActionBarRows(m.termW, m.termH), 1)}, Quiet: palette.Modern, Inset: inset, SplitWidth: screen.SidePaneWidth, Outlined: palette.Outlined && inset > 0, BottomEdge: bottom, HeaderFocused: m.chrome.Header.Focused, Styles: palette.SurfaceStyles()}
}

// View composes either feature with shared controls and terminal modes.
func (m *Model) View() tea.View {
	var view tea.View
	if m.workflowActive() {
		view = m.workflows.View()
	} else {
		view = m.agent.View()
	}
	view = m.chrome.Compose(view)
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	view.ReportFocus = true
	return view
}
