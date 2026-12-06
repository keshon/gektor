package tui

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/tui/settings"
)

func TestProfileSettingsPagesSaveToActiveProfile(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Coding")
	other := savePickerProfile(t, m, "Other")
	err := setLaunchProfileDefault(m.application.PreferencePath, other)
	if err != nil {
		t.Fatal(err)
	}
	m.application.Preferences.ProfilePath = path
	m.application.SessionProfile = true
	m.editSettings("you")
	replaceFormText(m, "Operator")
	m.Update(tea.KeyPressMsg{Code: tea.KeyF7})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.preferences == nil || m.preferences.EditSession.Section != "prompts" {
		t.Fatal("profile page navigation lost the editor")
	}
	focusSetting(m, "system")
	replaceFormText(m, "Profile system prompt")
	m.applyForm()

	change := m.modeChange
	if change == nil || change.Preferences.ProfilePath != path || !change.UseSessionProfile || !change.SkipPreferencesSave || change.Draft != "unfinished draft" {
		t.Fatalf("profile save did not retain the launch, session, and default: %+v", change)
	}
	saved, err := config.Load(path)
	if err != nil || saved.Identity.UserName != "Operator" || saved.Identity.SystemPrompt != "Profile system prompt" {
		t.Fatalf("profile did not save both pages: %+v (%v)", saved.Identity, err)
	}
	defaults, err := config.LoadPreferences(m.application.PreferencePath)
	if err != nil || defaults.ProfilePath != other {
		t.Fatal("saving an active profile changed the default", defaults, err)
	}
}

func TestProfileManagementEditsInactiveProfileAndRenamesDefault(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Coding")
	err := setLaunchProfileDefault(m.application.PreferencePath, path)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, page := range []string{"Model connection", "Response settings", "Identity and persona", "Agent instructions"} {
		if !strings.Contains(m.View().Content, page) {
			t.Fatalf("edit menu does not show %q", page)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.preferences == nil || !m.preferences.EditSession.ManageProfile || m.preferences.EditSession.Section != "generation" {
		t.Fatal("profile page picker did not open Response settings")
	}
	focusSetting(m, "max")
	replaceFormText(m, "4096")
	m.Update(tea.KeyPressMsg{Code: tea.KeyF7})
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	focusSetting(m, "model")
	replaceFormText(m, "revised-model")
	m.applyForm()
	if m.modeChange != nil || m.chrome.DialogID() != m.launchProfilesDialog {
		t.Fatal("saving an inactive profile should return to the picker without switching")
	}

	m.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	replaceFormText(m, "Work")
	m.applyForm()
	saved, err := config.Load(path)
	if err != nil || saved.Name != "Work" || saved.Provider.Model != "revised-model" || saved.Generation.MaxTokens != 4096 {
		t.Fatal("rename did not preserve the edited file", saved, err)
	}
	defaults, err := config.LoadPreferences(m.application.PreferencePath)
	if err != nil || defaults.ProfilePath != path || defaults.Profile != nil {
		t.Fatal("rename broke the default reference", defaults, err)
	}
}

func TestDeletingDefaultRequiresConfirmationAndDoesNotDeleteSession(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Coding")
	pref := m.application.PreferencePath
	err := setLaunchProfileDefault(pref, path)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	focusSetting(m, "confirm")
	replaceFormText(m, "not Coding")
	m.applyForm()
	if !strings.Contains(formSnapshot(m).Error, "confirm") {
		t.Fatal("delete did not require the name")
	}
	focusSetting(m, "confirm")
	replaceFormText(m, "Coding")
	m.applyForm()
	_, err = os.Stat(path)
	if !os.IsNotExist(err) {
		t.Fatal("confirmed profile was not deleted", err)
	}
	p, err := config.LoadPreferences(pref)
	if err != nil || p.ProfilePath != "" || p.Profile != nil {
		t.Fatal("default did not reset", p, err)
	}
	if m.modeChange != nil || draftOf(m) != "unfinished draft" {
		t.Fatal("deletion changed the running session")
	}
}

func TestPrivateSetupCanBeSelectedWithoutEditingFields(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Coding")
	m.application.Preferences.ProfilePath = path
	m.editSettings("you")
	setProfileDestination(m, settings.ApplyPrivateProfile)
	m.applyForm()
	if m.modeChange == nil || !m.modeChange.AttachProfile || !config.IsAutomaticLaunchProfile(m.modeChange.Preferences.ProfilePath) {
		t.Fatal("could not keep an unmodified profile as a private setup")
	}
}
