package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/tui/agent"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) openWorkspace() {
	if m.application == nil || m.profile == nil || !m.agent.Status().Idle {
		return
	}
	if m.workflows != nil && m.workflows.State().Busy {
		return
	}
	fields := []form.Field{{
		Key: "app-workspace", Label: "Workspace", Value: m.application.Preferences.Workspace,
	}}
	m.openForm(screen.Form{
		Title:      "Workspace",
		Hint:       "Apply restarts GEKTOR in the selected workspace.",
		ApplyLabel: "Apply",
		Fields:     fields,
		FileFields: map[string]fieldform.FilePicker{"app-workspace": {Root: m.application.Preferences.Workspace, Directory: true}},
	}, func(_ map[string]string) error {
		return m.requestProfileChange(m.profile.Profile.Clone())
	})
}

// requestProfileChange replaces owned services without starting an Agent run.
func (m *Model) requestProfileChange(profile config.Profile) error {
	if m.workflows != nil && m.workflows.Dirty() {
		return fmt.Errorf("save or discard the retained workflow before changing application settings")
	}
	if m.application == nil {
		return fmt.Errorf("application settings are unavailable for this launch")
	}
	if err := profile.Validate(); err != nil {
		return err
	}

	snapshotForm, formOpen := m.chrome.FormSnapshot(m.chrome.DialogID())
	p := m.application.Preferences
	p.Profile = &profile
	if formOpen && (m.preferences == nil || m.preferences.EditSession == nil) {
		for _, field := range snapshotForm.Fields {
			if field.Key == "app-workspace" {
				p.Workspace = strings.TrimSpace(field.Value)
			}
		}
	}
	if formOpen && m.preferences != nil && m.preferences.EditSession != nil {
		if fields, ok := m.preferences.EditSession.Draft.Fields("network"); ok {
			network := config.Network{}
			for _, field := range fields {
				switch field.Key {
				case "network-type":
					network.Type = field.Value
				case "network-host":
					network.Host = strings.Trim(strings.TrimSpace(field.Value), "[]")
				case "network-port":
					network.Port = strings.TrimSpace(field.Value)
				}
			}
			if network.Type == "" {
				network = config.Network{}
			}
			p.Network = network
		}
		fields, _ := m.preferences.EditSession.Draft.Fields("workspace")
		for _, field := range fields {
			if field.Key == "app-workspace" {
				p.Workspace = strings.TrimSpace(field.Value)
			}
		}
	}
	if err := p.Validate(); err != nil {
		return err
	}
	absolute, err := filepath.Abs(p.Workspace)
	if err != nil {
		return err
	}
	info, err := os.Stat(absolute)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("select an existing workspace")
	}
	p.Workspace = absolute
	if profile.Identity == nil {
		// Bundled profiles may omit identity; the relaunch needs explicit defaults.
		profile.Identity = &config.Identity{
			UserName:     config.DefaultUserName,
			SystemPrompt: config.DefaultSystemPrompt,
		}
	}
	if config.NamedLaunchProfile(p.ProfilePath, m.application.PreferencePath) {
		profile.EditedFrom = config.LaunchProfileLabel(p.ProfilePath)
	}
	p.Profile = &profile
	// Read history before saving a profile so a failed relaunch leaves no new files.
	snapshot, err := m.agent.Snapshot()
	if err != nil {
		return err
	}
	custom, err := m.saveCustomSettings(profile)
	if err != nil {
		return err
	}
	if custom != "" {
		p.ProfilePath = custom
	}
	workspaceRoot := ""
	if m.launch.Env.WS != nil {
		workspaceRoot = m.launch.Env.WS.Root()
	}
	profileChanged := p.ProfilePath != m.application.Preferences.ProfilePath
	attach := profileChanged && !m.workflowActive() && snapshot.Directory != "" && config.ManagedLaunchProfile(p.ProfilePath, m.application.PreferencePath)
	m.modeChange = &ModeChange{
		RetainedSession:   snapshot,
		Preferences:       p,
		ReassignWorkspace: !sameWorkspace(p.Workspace, workspaceRoot),
		UseSessionProfile: attach || m.application.SessionProfile,
		AttachProfile:     attach,
	}
	m.commands = append(m.commands, tea.Quit)
	return nil
}

func (m *Model) openSavedSession(request agent.OpenSavedSession) tea.Cmd {
	if m.application == nil {
		m.chrome.Open("Open saved session", []string{"Reopen with -resume " + filepath.Join(request.Session.Directory, conversation.SnapshotFile)})
		return nil
	}
	if err := m.canRelaunchSession(); err != nil {
		m.chrome.Open("Open saved session", []string{err.Error()})
		return nil
	}
	preferences := m.application.Preferences
	preferences.Workspace = request.Workspace
	change := &ModeChange{
		RetainedSession:     request.Session,
		Preferences:         preferences,
		SkipPreferencesSave: sameWorkspace(request.Workspace, m.application.Preferences.Workspace),
	}
	if request.LaunchProfile != "" {
		profile, err := config.LoadLaunchProfile(request.LaunchProfile, m.application.PreferencePath)
		if err == nil {
			err = checkLaunchProfileAuthentication(profile)
		}
		if err != nil {
			m.openLaunchProfiles(&request, err.Error()+". Select a replacement to open this session.")
			return nil
		}
		change.Preferences.ProfilePath, change.Preferences.Profile = request.LaunchProfile, &profile
		change.UseSessionProfile = true
	} else if m.application.SessionProfile {
		change.UseDefaultProfile = true
	}
	m.modeChange = change
	return tea.Quit
}

func (m *Model) newSessionWithDefault(request agent.NewSessionWithDefault) tea.Cmd {
	if err := m.canRelaunchSession(); err != nil {
		m.chrome.Open("New session", []string{err.Error()})
		return nil
	}
	m.modeChange = &ModeChange{
		RetainedSession:     request.Session,
		Preferences:         m.application.Preferences,
		UseDefaultProfile:   true,
		SkipPreferencesSave: true,
		NewTask:             request.Task,
		NewTaskImages:       request.TaskImages,
	}
	return tea.Quit
}

func (m *Model) canRelaunchSession() error {
	if m.application == nil {
		return fmt.Errorf("application settings are unavailable for this launch")
	}
	if !m.toolsIdle() {
		return fmt.Errorf("finish active work before changing the launch")
	}
	if m.workflows != nil && m.workflows.Dirty() {
		return fmt.Errorf("save or discard the retained workflow before changing the launch")
	}
	return nil
}

func sameWorkspace(a, b string) bool {
	left, e := filepath.Abs(a)
	if e != nil {
		return false
	}
	right, e := filepath.Abs(b)
	return e == nil && strings.EqualFold(left, right)
}
