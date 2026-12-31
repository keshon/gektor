package tui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/tui/settings"
)

func (m *Model) commitProfileEdit(edit *settings.EditSession, profile config.Profile) error {
	pref := m.application.PreferencePath
	if edit.CreatingProfile || edit.Destination == settings.SaveNewProfile {
		_, err := config.CreateNamedLaunchProfile(pref, edit.CopyName, profile)
		if err != nil {
			return err
		}
		m.commands = append(m.commands, m.chrome.Notify("Saved profile: "+edit.CopyName))
		return nil
	}

	profile.Name = "" // Renaming is a separate action in the TUI.
	private := edit.Destination == settings.ApplyPrivateProfile
	active := m.application.Preferences.ProfilePath
	if edit.ManageProfile && edit.ProfilePath != active {
		return config.UpdateNamedLaunchProfile(pref, edit.ProfilePath, profile)
	}
	if !private && edit.ProfilePath == "" {
		return fmt.Errorf("choose where to save these settings")
	}
	err := m.canRelaunchSession()
	if err != nil {
		return err
	}
	err = checkLaunchProfileAuthentication(profile)
	if err != nil {
		return err
	}
	snapshot, err := m.agent.Snapshot()
	if err != nil {
		return err
	}

	path := edit.ProfilePath
	if private {
		source := ""
		if config.NamedLaunchProfile(active, pref) {
			profile.EditedFrom = m.profile.Profile.LaunchLabel(active)
		} else if m.application.SessionProfile && config.IsAutomaticLaunchProfile(active) {
			source = active
		}
		path, err = config.SaveCustom(profile, config.CustomLaunchProfileDirectory(pref), source)
	} else {
		err = config.UpdateNamedLaunchProfile(pref, path, profile)
		profile.Name, profile.EditedFrom = edit.ProfileName, ""
	}
	if err != nil {
		return err
	}

	preferences := m.application.Preferences
	preferences.ProfilePath, preferences.Profile = path, &profile
	m.modeChange = &ModeChange{
		RetainedSession: snapshot, Preferences: preferences,
		UseSessionProfile:   private || m.application.SessionProfile,
		AttachProfile:       snapshot.Directory != "" && (private || !m.application.Temporary),
		SkipPreferencesSave: true,
	}
	m.commands = append(m.commands, tea.Quit)
	return nil
}
