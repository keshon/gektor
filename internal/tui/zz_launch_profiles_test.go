package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/keshon/gektor/internal/config"
	agentui "github.com/keshon/gektor/internal/tui/agent"
	"github.com/keshon/gektor/internal/tui/settings"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func TestPrivateProfileHeaderUsesAppearanceSeparator(t *testing.T) {
	previous := screen.CurrentPalette().Modern
	defer screen.SetModern(previous)
	m := settingsModel(t)
	path, err := config.SaveCustom(m.profile.Profile, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	m.application.Preferences.ProfilePath = path
	m.profile.Profile.EditedFrom = "Coding · Local"

	for _, tc := range []struct {
		modern    bool
		separator string
	}{{false, " · "}, {true, " ▪ "}} {
		screen.SetModern(tc.modern)
		m.syncPresentation()
		want := "Session only" + tc.separator + "based on Coding · Local" + tc.separator
		if got := m.chrome.Props.Identity; !strings.HasPrefix(got, want) {
			t.Fatalf("modern=%t: identity %q does not start with %q", tc.modern, got, want)
		}
	}
}

func TestLaunchProfilePickerEnterUsesSessionOnly(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Local")
	savePickerProfile(t, m, "Coding")
	m.Update(tea.WindowSizeMsg{Width: 74, Height: 24})
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	if !strings.Contains(m.View().Content, "Local") || m.modeChange != nil {
		t.Fatal("shortcut did not display a non-mutating picker")
	}
	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "local" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	change := m.modeChange
	if change == nil || change.Preferences.ProfilePath != path || !change.AttachProfile || !change.UseSessionProfile || !change.SkipPreferencesSave {
		t.Fatalf("Enter did not select a session profile: %#v", change)
	}
	if change.Draft != "unfinished draft" || change.Directory != filepath.Dir(stateFileOf(m)) || len(change.History) == 0 {
		t.Fatal("switch did not retain session and draft")
	}
	prefs, err := config.LoadPreferences(m.application.PreferencePath)
	if err != nil || prefs.ProfilePath != "" {
		t.Fatal("using a session profile set the new-session default", prefs.ProfilePath, err)
	}
}

func TestGEKTORMenuProfilesShowsNamedSetupsAndFullModelDetails(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 65, Height: 24})
	path := savePickerProfile(t, m, "Local Qwen")
	profile, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	const filename = "Qwen2.5-Coder-32B-Instruct-Q4_K_M.gguf"
	profile.Provider.Model = `F:\Projects\ai\models\` + filename
	if err = config.SaveCopy(profile, filepath.Join(filepath.Dir(path), "Model test.json")); err != nil {
		t.Fatal(err)
	}
	auto, err := config.SaveCustom(profile, filepath.Dir(path), "")
	if err != nil {
		t.Fatal(err)
	}
	m.application.Preferences.ProfilePath = auto
	m.syncPresentation()
	clickVisible(t, m, "GEKTOR")
	clickVisible(t, m, "Launch profiles…")
	view := func() string { return ansi.Strip(m.View().Content) }
	if !strings.Contains(view(), "Launch profiles") || !strings.Contains(view(), "Local Qwen") || strings.Contains(view(), filepath.Base(auto)) {
		t.Fatal(view())
	}
	m.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, r := range "qwen2" {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !strings.Contains(view(), filename) || strings.Contains(view(), `F:\Projects`) || strings.Contains(view(), "Local Qwen") {
		t.Fatal(view())
	}
	for _, action := range []string{"Set default", "Use default…", "Model details", "Create profile…"} {
		if strings.Contains(view(), action) {
			t.Fatalf("secondary action %q is visible before opening More", action)
		}
	}
	clickVisible(t, m, "More…")
	if !strings.Contains(view(), "Model details") {
		t.Fatal("More did not expose model details")
	}
	m.Update(tea.KeyPressMsg{Code: 'i', Text: "i"})
	if !strings.Contains(view(), "Model details") || !strings.Contains(view(), `F:\Projects\ai\models\`) {
		t.Fatal(view())
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !strings.Contains(view(), "qwen2") || !strings.Contains(view(), filename) {
		t.Fatal("returning from model details lost the picker selection or filter")
	}
}

func TestCreateNamedProfileFromEmptyPicker(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'n', Text: "n"})
	focusSetting(m, "name")
	replaceFormText(m, "Coding")
	m.applyForm()
	m.applyForm()
	if !strings.Contains(ansi.Strip(m.View().Content), "Coding") || m.modeChange != nil {
		t.Fatal("creation did not return to the picker with the saved profile")
	}
}

func TestNonModelSettingsSaveAsProfileDoesNotApply(t *testing.T) {
	m := settingsModel(t)
	m.editSettings("you")
	replaceFormText(m, "Alex")
	focusSetting(m, "profile-destination")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	focusSetting(m, "profile-name")
	replaceFormText(m, "Coding")
	m.applyForm()
	paths := config.LaunchProfilePaths(m.application.PreferencePath)
	if len(paths) != 1 || m.modeChange != nil {
		t.Fatal("save as did not save independently of Apply", paths)
	}
	saved, err := config.Load(paths[0])
	if err != nil || saved.Name != "Coding" || saved.Identity.UserName != "Alex" {
		t.Fatal("save as did not include identity edits", saved, err)
	}
}

func setProfileDestination(m *Model, destination string) {
	m.chrome.ConfigureForm(m.chrome.DialogID(), fieldform.Presentation{Values: map[string]string{"profile-destination": destination}})
	m.preparePreferences()
}

func TestLaunchProfilePickerDefaultIsSeparate(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Coding")
	m.Update(tea.KeyPressMsg{Code: 'l', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
	if m.modeChange != nil || m.application.Preferences.ProfilePath != "" {
		t.Fatal("setting the default switched the active runtime")
	}
	err := m.application.Save(&m.profile.Profile, "plan", m.agent.Appearance())
	if err != nil {
		t.Fatal(err)
	}
	prefs, err := config.LoadPreferences(m.application.PreferencePath)
	if err != nil || prefs.ProfilePath != path {
		t.Fatal("saving other settings overwrote the new default", prefs.ProfilePath, err)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF4})
	if m.modeChange == nil || !m.modeChange.UseDefaultProfile || m.modeChange.Directory != "" {
		t.Fatal("new session did not request the updated default")
	}
}

func TestEditingNamedProfileKeepsTemplateUnchanged(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Coding")
	m.application.Preferences.ProfilePath = path
	m.application.SessionProfile = true
	m.editSettings("you")
	replaceFormText(m, "Alex")
	setProfileDestination(m, settings.ApplyPrivateProfile)
	m.applyForm()
	change := m.modeChange
	if change == nil || !change.AttachProfile || !config.IsAutomaticLaunchProfile(change.Preferences.ProfilePath) {
		t.Fatalf("expected a private session setup: %+v", change)
	}
	private, err := config.Load(change.Preferences.ProfilePath)
	if err != nil || private.EditedFrom != "Coding" || private.Identity == nil || private.Identity.UserName != "Alex" {
		t.Fatalf("private setup did not keep its display origin: %+v %v", private, err)
	}
	original, err := config.Load(path)
	if err != nil || original.Identity == nil || original.Identity.UserName == "Alex" {
		t.Fatal("editing modified the named profile", err)
	}
}

func TestApplyingSettingsOnFreshDraftKeepsDefault(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyF4})
	if m.agent.HasSession() {
		t.Fatal("did not start a fresh draft")
	}
	m.editSettings("you")
	replaceFormText(m, "Alex")
	m.applyForm()
	change := m.modeChange
	if change == nil || change.Preferences.ProfilePath == "" || !change.UseSessionProfile || change.AttachProfile || !change.SkipPreferencesSave {
		t.Fatalf("fresh draft Settings apply should stay private: %+v", change)
	}
}

func TestMissingLaunchProfileOffersReplacement(t *testing.T) {
	m := settingsModel(t)
	path := savePickerProfile(t, m, "Local")
	retained := snapshotOf(m)
	request := agentui.OpenSavedSession{Workspace: m.application.Preferences.Workspace, LaunchProfile: filepath.Join(filepath.Dir(path), "Missing.json"), Session: retained}
	if m.openSavedSession(request) != nil || m.modeChange != nil || !strings.Contains(m.View().Content, "replacement") {
		t.Fatal("missing profile did not offer recovery before opening the session")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.modeChange == nil || m.modeChange.Preferences.ProfilePath != path || m.modeChange.Directory != retained.Directory || !m.modeChange.AttachProfile {
		t.Fatal("replacement was not scoped to the saved session")
	}
}

func TestMissingLaunchProfileCanFollowDefault(t *testing.T) {
	m := settingsModel(t)
	retained := snapshotOf(m)
	request := agentui.OpenSavedSession{Workspace: m.application.Preferences.Workspace, LaunchProfile: filepath.Join(t.TempDir(), "Missing.json"), Session: retained}
	m.openSavedSession(request)
	m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	if m.chrome.DialogInfo().Title != "Use default for this session" {
		t.Fatal("no default recovery without a replacement profile")
	}
	m.applyForm()
	change := m.modeChange
	if change == nil || !change.DetachProfile || !change.UseDefaultProfile || change.Directory != retained.Directory || len(change.History) != len(retained.History) {
		t.Fatalf("using the default did not retain the session and request detachment: %+v", change)
	}
}

func savePickerProfile(t *testing.T, m *Model, name string) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(m.application.PreferencePath), "profiles", "custom", name+".json")
	p := m.profile.Profile.Clone()
	p.Provider.Model = name + "-model"
	err := config.SaveCopy(p, path)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
