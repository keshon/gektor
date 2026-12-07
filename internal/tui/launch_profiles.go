package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/tui/agent"
	"github.com/keshon/gektor/internal/tui/settings"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// modelFilename accepts paths reported by a server on a different OS.
func modelFilename(model string) string {
	if strings.HasPrefix(model, "/") || strings.Contains(model, `\`) || len(model) > 2 && model[1:3] == ":/" {
		path := strings.ReplaceAll(model, `\`, "/")
		return path[strings.LastIndex(path, "/")+1:]
	}
	return model
}

func (m *Model) currentLaunchProfileLabel() string {
	path := m.application.Preferences.ProfilePath
	if config.IsAutomaticLaunchProfile(path) && m.profile != nil && m.profile.Profile.EditedFrom != "" {
		return "Session only" + screen.Separator() + "based on " + m.profile.Profile.EditedFrom
	}
	if m.profile != nil {
		return m.profile.Profile.LaunchLabel(path)
	}
	return config.LaunchProfileLabel(path)
}

func (m *Model) openLaunchProfiles(target *agent.OpenSavedSession, notice string) {
	if m.application == nil || !m.toolsIdle() {
		return
	}
	path := m.application.PreferencePath
	defaults, err := config.LoadPreferences(path)
	if err != nil {
		m.chrome.Open("Launch profiles", []string{err.Error()})
		return
	}
	active := m.application.Preferences.ProfilePath
	if target != nil {
		active = target.LaunchProfile
	}
	rows := []table.Row{}
	for _, file := range config.LaunchProfilePaths(path) {
		if !config.NamedLaunchProfile(file, path) {
			continue
		}
		profile, err := config.LoadLaunchProfile(file, path)
		if err != nil {
			continue
		}
		var use []string
		if active == file {
			use = append(use, "Current")
		}
		if defaults.ProfilePath == file {
			use = append(use, "Default")
		}
		name := profile.LaunchLabel(file)
		label := name
		if len(use) > 0 {
			separator := screen.Separator()
			label += separator + strings.Join(use, separator)
		}
		provider := profile.Provider
		detail := label + "\nProvider: " + provider.Kind + "\nModel: " + modelFilename(provider.Model)
		rows = append(rows, table.Row{ID: file, Cells: []string{label}, Detail: detail, Search: provider.Kind + " " + provider.Model})
	}
	workflow := m.workflowActive()
	hasProfiles := len(rows) > 0
	description := "Enter switches this session only."
	if !hasProfiles {
		description = "Create a profile to reuse a launch setup."
	}
	if workflow {
		description = "Set the default for new Agent sessions. The current Workflow is unchanged."
	}
	if !workflow && hasProfiles && target == nil && !config.NamedLaunchProfile(active, path) {
		description = "Current: " + m.currentLaunchProfileLabel() + ". " + description
	}
	if notice != "" {
		description = notice
	}
	label := "Use for this session"
	if target == nil && !m.agent.HasSession() {
		label = "Use for this draft"
	}
	var actions []table.Action
	if !workflow && hasProfiles {
		actions = append(actions, table.Action{ID: "use", Label: label, Key: "enter", Enabled: true})
	}
	if target == nil && hasProfiles {
		actions = append(actions,
			table.Action{ID: "manage", Label: "Manage…", Key: "e", Enabled: true},
			table.Action{ID: "default", Label: "Set default", Key: "d", Enabled: true, Overflow: !workflow},
		)
	}
	if !workflow {
		actions = append(actions, table.Action{ID: "follow", Label: "Use default…", Key: "f", Enabled: true, Overflow: hasProfiles})
	}
	if hasProfiles {
		actions = append(actions, table.Action{ID: "model-details", Label: "Model details", Key: "i", Enabled: true, Overflow: true})
	}
	actions = append(actions, table.Action{ID: "create", Label: "Create profile…", Key: "n", Enabled: m.profile != nil, Overflow: hasProfiles})
	if m.launchProfilesDialog != (screen.DialogID{}) && m.profileTarget == target && m.chrome.UpdateTable(m.launchProfilesDialog, description, rows, actions) {
		return
	}
	m.chrome.PresentDialog(screen.Dialog{Title: "Launch profiles", PreferredWidth: 84, Table: &screen.Table{
		Rows: rows, Selected: active, SelectedDetail: true,
		Columns: []table.Column{{}}, Description: description, Actions: actions,
		EmptyMessage: "No saved profiles. Create one to reuse a setup.",
	}})
	m.launchProfilesDialog, m.profileTarget = m.chrome.DialogID(), target
}

func (m *Model) launchProfileAction(event screen.Event) {
	if event.Action == "create" {
		m.createLaunchProfile(m.profileTarget)
		return
	}
	if event.Action == "follow" {
		m.confirmFollowDefault()
		return
	}
	if event.Row == "" {
		return
	}
	path := m.application.PreferencePath
	profile, err := config.LoadLaunchProfile(event.Row, path)
	if err == nil {
		switch event.Action {
		case "model-details":
			m.showProfileDetails(profile)
		case "manage":
			m.openProfileManagement(event.Row, profile)
		case "default":
			err = checkLaunchProfileAuthentication(profile)
			if err == nil {
				err = setLaunchProfileDefault(path, event.Row)
			}
			if err == nil {
				m.application.SessionProfile = true // the active runtime does not become the new default
				m.openLaunchProfiles(nil, profile.LaunchLabel(event.Row)+" is the default for new sessions. The current session is unchanged.")
			}
		case "use":
			if !m.workflowActive() {
				err = m.switchLaunchProfile(event.Row, profile)
			}
		}
	}
	if err != nil {
		m.openLaunchProfiles(m.profileTarget, err.Error())
	}
}

func (m *Model) showProfileDetails(profile config.Profile) {
	m.chrome.Suspend()
	m.chrome.PresentDialog(screen.Dialog{
		Title: "Model details", PreferredWidth: 90,
		Lines: []string{"Provider: " + profile.Provider.Kind, "", "Model:", profile.Provider.Model},
	})
	m.profileDetailsDialog = m.chrome.DialogID()
}

func (m *Model) createLaunchProfile(target *agent.OpenSavedSession) {
	if m.profile == nil {
		return
	}
	active := m.profile.Profile.Clone()
	const current = "Current setup"
	choices := []string{current}
	templates := map[string]string{}
	pref := m.application.PreferencePath
	for _, path := range config.LaunchProfilePaths(pref) {
		if config.NamedLaunchProfile(path, pref) || config.IsAutomaticLaunchProfile(path) {
			continue
		}
		label := "Template: " + config.LaunchProfileLabel(path)
		choices = append(choices, label)
		templates[label] = path
	}
	m.chrome.Suspend()
	m.openForm(screen.Form{
		Title: "Create launch profile", Hint: "Choose a starting setup, then review and save the profile. This does not switch your session.", ApplyLabel: "Continue",
		Fields:  []form.Field{{Key: "name", Label: "Profile name"}, {Key: "source", Label: "Start from", Value: current}},
		Choices: map[string][]string{"source": choices},
	}, func(values map[string]string) error {
		profile := active
		if path := templates[values["source"]]; path != "" {
			var err error
			profile, err = config.LoadLaunchProfile(path, pref)
			if err != nil {
				return err
			}
		}
		m.profileCreateDialog = screen.DialogID{}
		m.openSettingsPage(&settings.EditSession{Draft: settings.New(profile), CreatingProfile: true, CopyName: values["name"]}, "model")
		return nil
	})
	m.profileCreateDialog = m.chrome.DialogID()
}

func setLaunchProfileDefault(preferencePath, profilePath string) error {
	defaults, err := config.LoadPreferences(preferencePath)
	if err != nil {
		return err
	}
	defaults.ProfilePath, defaults.Profile = profilePath, nil
	return config.SavePreferences(preferencePath, defaults)
}

func (m *Model) switchLaunchProfile(path string, profile config.Profile) error {
	if err := m.canRelaunchSession(); err != nil {
		return err
	}
	err := checkLaunchProfileAuthentication(profile)
	if err != nil {
		return err
	}
	preferences := m.application.Preferences
	preferences.ProfilePath, preferences.Profile = path, &profile
	var retained agent.RetainedSession
	if target := m.profileTarget; target != nil {
		preferences.Workspace = target.Workspace
		retained = target.Session
	} else {
		var err error
		retained, err = m.agent.Snapshot()
		if err != nil {
			return fmt.Errorf("retaining the session: %w", err)
		}
	}
	m.modeChange = &ModeChange{
		Preferences:         preferences,
		RetainedSession:     retained,
		UseSessionProfile:   true,
		AttachProfile:       true,
		SkipPreferencesSave: sameWorkspace(preferences.Workspace, m.application.Preferences.Workspace),
	}
	m.commands = append(m.commands, tea.Quit)
	return nil
}

func checkLaunchProfileAuthentication(profile config.Profile) error {
	provider := profile.Provider
	return app.CheckProviderAuthentication(app.BackendOptions{Kind: provider.Kind, URL: provider.URL, KeyMode: provider.KeyMode, APIKeyEnv: provider.APIKeyEnv})
}
