package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/tui/agent"
	"github.com/keshon/gektor/internal/tui/settings"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) openProfileManagement(path string, profile config.Profile) {
	m.chrome.Suspend()
	m.chrome.PresentDialog(screen.Dialog{Title: "Manage " + profile.LaunchLabel(path), Table: &screen.Table{
		Rows: []table.Row{
			{ID: "edit", Cells: []string{"Edit profile…"}},
			{ID: "duplicate", Cells: []string{"Duplicate…"}},
			{ID: "rename", Cells: []string{"Rename…"}},
			{ID: "delete", Cells: []string{"Delete…"}},
		},
		Columns: []table.Column{{}},
		Actions: []table.Action{{ID: "select", Label: "Select", Key: "enter", Enabled: true}},
	}})
	m.profileManageDialog, m.profileManagementPath = m.chrome.DialogID(), path
}

func (m *Model) manageLaunchProfile(action string) {
	path, pref := m.profileManagementPath, m.application.PreferencePath
	profile, err := config.LoadLaunchProfile(path, pref)
	m.profileManageDialog = screen.DialogID{}
	m.chrome.Close()
	if err != nil {
		m.returnToLaunchProfiles(err.Error())
		return
	}
	label := profile.LaunchLabel(path)
	if settings.ProfileSection(action) {
		edit := &settings.EditSession{Draft: settings.New(profile), ManageProfile: true, ProfilePath: path, ProfileName: label}
		m.openSettingsPage(edit, action)
		return
	}
	switch action {
	case "edit":
		m.chrome.PresentDialog(screen.Dialog{Title: "Edit " + label, Table: &screen.Table{
			Rows: profilePageRows(), Columns: []table.Column{{}},
			Description: "Choose a page. F7 switches pages without losing your edits.",
			Actions:     []table.Action{{ID: "select", Label: "Open page", Key: "enter", Enabled: true}},
		}})
		m.profileManageDialog = m.chrome.DialogID()
	case "duplicate":
		edit := &settings.EditSession{Draft: settings.New(profile), ManageProfile: true, ProfilePath: path, ProfileName: label}
		edit.CreatingProfile, edit.CopyName = true, label+" copy"
		m.openSettingsPage(edit, "model")
	case "rename":
		m.openProfileForm(screen.Form{
			Title: "Rename " + label, Hint: "Sessions and the default keep using this profile.", ApplyLabel: "Rename",
			Fields: []form.Field{{Key: "name", Label: "New name", Value: label}},
		}, func(values map[string]string) error {
			err := config.RenameNamedLaunchProfile(pref, path, values["name"])
			if err != nil {
				return err
			}
			if path == m.application.Preferences.ProfilePath && m.profile != nil {
				m.profile.Profile.Name = strings.TrimSpace(values["name"])
			}
			return nil
		})
	case "delete":
		m.confirmDeleteProfile(path, label)
	default:
		m.returnToLaunchProfiles("")
	}
}

func (m *Model) confirmDeleteProfile(path, label string) {
	if path == m.application.Preferences.ProfilePath {
		m.returnToLaunchProfiles("Switch profiles, use the default, or apply a private session setup before deleting the profile in use.")
		return
	}
	pref := m.application.PreferencePath
	defaults, err := config.LoadPreferences(pref)
	if err != nil {
		m.returnToLaunchProfiles(err.Error())
		return
	}
	hint := "Saved sessions keep their history and will ask for a replacement. Credentials are not deleted."
	if defaults.ProfilePath == path {
		hint += " Deleting this profile resets the default to the built-in setup. To keep a named default, set another profile as default first."
	}
	m.openProfileForm(screen.Form{
		Title: "Delete " + label, Hint: hint, ApplyLabel: "Delete profile", Destructive: true,
		Fields: []form.Field{{Key: "confirm", Label: "Type the profile name to delete"}},
	}, func(values map[string]string) error {
		if values["confirm"] != label {
			return fmt.Errorf("type %q to confirm deletion", label)
		}
		current, err := config.LoadPreferences(pref)
		if err != nil {
			return err
		}
		if current.ProfilePath == path {
			if defaults.ProfilePath != path {
				return fmt.Errorf("this is now the default; reopen Delete to confirm the reset")
			}
			err = setLaunchProfileDefault(pref, "")
			if err != nil {
				return err
			}
			m.application.SessionProfile = true
		}
		err = config.DeleteNamedLaunchProfile(pref, path)
		if err != nil && current.ProfilePath == path {
			return fmt.Errorf("default reset, but deleting the profile failed: %w", err)
		}
		return err
	})
}

func (m *Model) confirmFollowDefault() {
	target := m.profileTarget
	_, err := loadDefaultLaunchProfile(m.application.PreferencePath)
	if err != nil {
		m.openLaunchProfiles(target, err.Error())
		return
	}
	m.chrome.Suspend()
	m.openProfileForm(screen.Form{
		Title: "Use default for this session", Hint: "Remove the session's profile attachment or private setup. History and unsent input are kept.", ApplyLabel: "Use default",
		Fields: []form.Field{{Key: "choice", Label: "Profile", Value: "Follow default", ReadOnly: true}},
	}, func(_ map[string]string) error {
		return m.followDefault(target)
	})
}

func loadDefaultLaunchProfile(path string) (config.Profile, error) {
	prefs, err := config.LoadPreferences(path)
	if err != nil {
		return config.Profile{}, err
	}
	profile := config.DefaultProfile()
	if prefs.ProfilePath != "" {
		profile, err = config.Load(prefs.ProfilePath)
		if err != nil {
			return profile, err
		}
	} else if prefs.Profile != nil {
		profile = prefs.Profile.Clone()
	}
	return profile, checkLaunchProfileAuthentication(profile)
}

func (m *Model) followDefault(target *agent.OpenSavedSession) error {
	err := m.canRelaunchSession()
	if err != nil {
		return err
	}
	preferences := m.application.Preferences
	var retained agent.RetainedSession
	if target != nil {
		preferences.Workspace = target.Workspace
		retained = target.Session
	} else {
		retained, err = m.agent.Snapshot()
		if err != nil {
			return err
		}
	}
	m.modeChange = &ModeChange{
		RetainedSession: retained, Preferences: preferences, UseDefaultProfile: true,
		DetachProfile: retained.Directory != "", SkipPreferencesSave: true,
	}
	m.commands = append(m.commands, tea.Quit)
	return nil
}

func (m *Model) openProfileForm(dialog screen.Form, apply func(map[string]string) error) {
	m.openForm(dialog, apply)
	m.profileCreateDialog = m.chrome.DialogID()
}

func (m *Model) returnToLaunchProfiles(notice string) {
	if m.chrome.ResumeID(m.launchProfilesDialog) {
		m.openLaunchProfiles(m.profileTarget, notice)
	}
}
