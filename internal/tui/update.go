package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/tui/agent"
	"github.com/keshon/gektor/internal/tui/settings"
	toolsui "github.com/keshon/gektor/internal/tui/tools"
	"github.com/keshon/gektor/internal/tui/workflow"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// Update routes screen results and application input on one update loop.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	if m.chrome.UpdateNotification(msg) {
		return m, nil
	}
	switch value := msg.(type) {
	case toolsetChanged:
		m.acceptToolsetChange(value)
	case toolsui.SSHCheckResult:
		if m.tools.AcceptSSH(value) && m.toolsDialog != (screen.DialogID{}) && m.chrome.DialogID() == m.toolsDialog && m.toolsPage == toolSSH {
			m.chrome.PresentDialog(value.Dialog())
			m.toolsDialog, m.toolsPage = m.chrome.DialogID(), toolSSHDetails
		}
	case toolsui.CheckResult:
		if m.tools.Accept(value) && m.toolsDialog != (screen.DialogID{}) && m.chrome.DialogID() == m.toolsDialog && m.toolsPage == toolMedia {
			m.chrome.PresentDialog(value.Dialog())
			m.toolsDialog = m.chrome.DialogID()
			m.toolsPage = toolMediaDetails
		}
	case fieldform.DiscoveryRequest:
		cmd = m.discoverSettings(value)
	case fieldform.DetailMsg, fieldform.ScanMsg:
		m.acceptSettings(msg)
	case workflow.Message:
		if m.workflows != nil {
			_, cmd = m.workflows.Update(value)
		}
	case tea.ColorProfileMsg:
		m.colorProfile = value.Profile
	case tea.WindowSizeMsg:
		m.termW, m.termH = value.Width, value.Height
		m.chrome.Props.Width, m.chrome.Props.Height = value.Width, value.Height
		_, cmd = m.agent.Update(value)
	case tea.KeyPressMsg:
		_, cmd = m.handleKey(value)
	case tea.MouseMsg:
		_, cmd = m.handleMouse(value)
	case tea.PasteMsg, tea.PasteStartMsg, tea.PasteEndMsg:
		if m.chrome.DialogInfo().Kind != screen.NoDialog {
			cmd = m.chrome.UpdateFormInput(msg)
		} else if !m.workflowActive() {
			_, cmd = m.agent.Update(msg)
		}
	default:
		_, cmd = m.agent.Update(msg)
	}
	requests := m.settleControls()
	for _, request := range m.agent.TakeRequests() {
		switch request := request.(type) {
		case screen.Navigate:
			if request.Screen == "workflow" {
				requests = append(requests, m.workflowCommand(request.Action))
			} else if request.Screen == "agent" {
				m.showAgent()
			}
		case screen.ApplicationCommand:
			requests = append(requests, m.runAction(request.Command))
		case agent.OpenSavedSession:
			requests = append(requests, m.openSavedSession(request))
		case agent.NewSessionWithDefault:
			requests = append(requests, m.newSessionWithDefault(request))
		case screen.QuitRequest:
			_, next := m.requestQuit()
			requests = append(requests, next)
		}
	}
	if m.pendingQuit {
		m.pendingQuit = false
		_, next := m.requestQuit()
		requests = append(requests, next)
	}
	if m.workflowActive() && !m.workflows.State().Active {
		m.showAgent()
	}
	requests = append(requests, m.settleControls()...)
	if _, resized := msg.(tea.WindowSizeMsg); resized {
		m.chrome.ScrollDialog(0)
	}
	return m, tea.Batch(cmd, tea.Batch(requests...), m.takeCommands())
}
func (m *Model) handleKey(msg tea.KeyPressMsg) (next tea.Model, cmd tea.Cmd) {
	if m.toolLoadCancel != nil {
		if msg.String() == "esc" {
			m.toolLoadCancel()
		}
		if msg.String() == "ctrl+c" {
			m.quit = true
			m.Close()
			return m, tea.Quit
		}
		return m, nil
	}
	defer func() { cmd = tea.Batch(cmd, tea.Batch(m.settleControls()...)) }()
	switch msg.String() {
	case "ctrl+c":
		m.quit = true
		m.Close()
		return m, tea.Quit
	case "ctrl+q":
		return m.requestQuit()
	}
	if m.agent.Status().Gated {
		_, cmd := m.agent.Update(msg)
		return m, cmd
	}
	if m.chrome.DialogInfo().Kind != screen.NoDialog {
		if m.chrome.DialogInfo().Kind == screen.TableDialog {
			return m, m.chrome.TableInput(msg)
		}
		if m.chrome.DialogInfo().Kind == screen.FormDialog {
			if m.preferences != nil && m.preferencesDialog == m.chrome.DialogID() {
				m.preparePreferences()
				snapshot, _ := m.chrome.FormSnapshot(m.preferencesDialog)
				if !snapshot.FeedbackOpen && !snapshot.PickerOpen {
					if msg.String() == "f6" && m.openProviderKey() {
						return m, nil
					}
					if msg.String() == "f7" && settings.ProfileSection(m.preferences.EditSession.Section) {
						m.openProfileEditorMenu(false)
						return m, nil
					}
				}
			}
			return m, m.chrome.FormKey(msg)
		}
		return m, m.chrome.InfoKey(msg)
	}
	if msg.String() == "ctrl+l" {
		return m, m.runAction("launch-profiles")
	}
	if m.chrome.Header.Focused {
		return m, m.runAction(m.chrome.HeaderKey(msg))
	}
	switch msg.String() {
	case "f9":
		if !m.agent.Status().BrowserOpen {
			m.chrome.Header = screen.MenuState{Focused: true, Global: true}
		}
		return m, nil
	case "f12":
		return m, m.runAction("actions")
	case "f10":
		return m.requestQuit()
	}
	if m.workflowActive() {
		_, cmd := m.workflows.Update(msg)
		return m, cmd
	}
	_, cmd = m.agent.Update(msg)
	return m, cmd
}
func (m *Model) handleMouse(msg tea.MouseMsg) (next tea.Model, cmd tea.Cmd) {
	if m.toolLoadCancel != nil {
		return m, nil
	}
	defer func() { cmd = tea.Batch(cmd, tea.Batch(m.settleControls()...)) }()
	if m.chrome.DialogInfo().Kind != screen.NoDialog && !m.agent.Status().Gated {
		mouse := msg.Mouse()
		if m.chrome.ActionBarVisible() && mouse.Y == m.termH-1 && mouse.Button == tea.MouseLeft && screen.IsMouseClick(msg) {
			if key, ok := m.chrome.ToolbarKey(mouse.X); ok {
				return m.handleKey(key)
			}
		}
		return m, m.chrome.DialogMouse(msg)
	}
	if !m.workflowActive() {
		_, cmd := m.agent.Update(msg)
		return m, cmd
	}
	if m.chrome.DialogInfo().Kind == screen.NoDialog && m.workflows.State().MouseCaptured {
		_, cmd := m.workflows.Update(msg)
		return m, cmd
	}
	mouse := msg.Mouse()
	if m.chrome.ActionBarVisible() && mouse.Y == m.termH-1 && mouse.Button == tea.MouseLeft && screen.IsMouseClick(msg) {
		if key, ok := m.chrome.ToolbarKey(mouse.X); ok {
			return m.handleKey(key)
		}
	}
	if handled, command := m.chrome.HeaderMouse(msg); handled {
		return m, m.runAction(command)
	}
	_, cmd = m.workflows.Update(msg)
	return m, cmd
}
func (m *Model) runAction(command string) tea.Cmd {
	if m.toolLoadCancel != nil {
		return nil
	}
	if command == "tools" || command == "/tools" {
		m.chrome.CloseHeader()
		m.openTools()
		return nil
	}
	if command == "launch-profiles" {
		m.chrome.CloseHeader()
		m.openLaunchProfiles(nil, "")
		return nil
	}
	if m.applicationAction(command) {
		return nil
	}
	switch command {
	case "actions":
		m.chrome.CloseHeader()
		m.syncPresentation()
		m.chrome.OpenActions("actions")
		m.actionsDialog = m.chrome.DialogID()
		return nil
	case "":
		return nil
	case "quit":
		_, cmd := m.requestQuit()
		return cmd
	case "interrupt":
		m.quit = true
		m.Close()
		return tea.Quit
	case "screen:agent":
		m.showAgent()
		return nil
	case "screen:workflows":
		m.openWorkflows()
		return nil
	case "help-keys":
		if m.workflowActive() {
			return m.workflowCommand("help")
		}
	}
	if command == "/workflows" {
		m.openWorkflows()
		return nil
	}
	if strings.HasPrefix(command, "/workflows ") {
		return m.workflowCommand(strings.TrimPrefix(command, "/workflows "))
	}
	if command == "/sessions" || strings.HasPrefix(command, "/new") {
		m.showAgent()
	}
	return m.agent.Action(command)
}
