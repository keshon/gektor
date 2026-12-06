package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func TestPreferenceRestartHelper(t *testing.T) {
	t.Setenv("GEKTOR_TEST_KEY", "fixture-key")
	path := os.Getenv("GEKTOR_TEST_PREFERENCES")
	if path == "" {
		t.Skip("subprocess helper")
	}
	p, err := config.LoadPreferences(path)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := config.LoadLaunchProfile(p.ProfilePath, path)
	if err != nil || p.Profile != nil {
		t.Fatal("expected a profile reference without an embedded snapshot", err)
	}
	p.Profile = &profile
	m := settingsModelFor(t, &p)
	*m.application = Application{PreferencePath: path, Preferences: p}
	m.profile.Profile = profile.Clone()
	m.applyTheme(p.Theme)
	m.applyAppearance(screen.CurrentPalette().Name, p.Appearance)
	phase := os.Getenv("GEKTOR_TEST_PREF_PHASE")
	if phase == "verify" || phase == "verify-reset" {
		on := phase == "verify"
		if m.agent.Appearance().HideThinking || m.agent.Appearance().ToolNamesOnly || m.agent.Appearance().ExpandThinking != on || m.agent.Appearance().HideTools != on || m.agent.Appearance().HideSystem != on || m.agent.Appearance().HideNames != on || m.agent.Appearance().HideLabels != on || (m.agent.Appearance().Frame != "outlined") == on {
			t.Fatal("View choices lost on restart", p.Appearance)
		}
		wantTheme := "light"
		if !on {
			wantTheme = "dark"
		}
		if currentPalette().Name != wantTheme || snapshotOf(m).KeepAct || p.Harness.MaxSteps != 42 {
			t.Fatal("theme/mode/step limit lost", p.Theme, p.Mode, p.Harness)
		}
		profile := p.Profile
		if profile.Provider.Kind != "openai" || profile.Provider.URL != "http://127.0.0.1:12345/v1" || profile.Provider.Model != "fixture-model" || profile.Provider.APIKeyEnv != "GEKTOR_TEST_KEY" || profile.Provider.KeyMode != "environment" {
			t.Fatal("model settings lost", profile.Provider)
		}
		if profile.Generation.Temperature != .42 || profile.Generation.MaxTokens != 1536 || profile.Generation.ContextLimit != 12288 {
			t.Fatal("generation settings lost", profile.Generation)
		}
		id := profile.Identity
		if id.UserName != "Operator" || id.UserPersona != "Precise" || id.PromptPreset != "custom" || id.SystemPrompt != "BASE_RULES" || id.PostHistory != "POST_RULES" {
			t.Fatal("identity/prompt settings lost", id)
		}
		if p.Workspace != filepath.Join(filepath.Dir(path), "workspace") {
			t.Fatal("workspace lost", p.Workspace)
		}
		if _, err := config.Load(p.ProfilePath); err != nil {
			t.Fatal("selected profile not durable", err)
		}
		return
	}
	for _, command := range []string{"toggle-details", "toggle-tools", "toggle-sys", "toggle-names", "toggle-labels"} {
		m.chrome.Header = screen.MenuState{Global: true, Focused: true, Menu: "view"}
		m.chrome.Header.Row = headerRowFor(m, command)
		m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		if phase == "reset" && (command == "toggle-details" || command == "toggle-tools") {
			m.chrome.Header = screen.MenuState{Global: true, Focused: true, Menu: "view"}
			m.chrome.Header.Row = headerRowFor(m, command)
			m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		if m.chrome.DialogInfo().Kind != screen.NoDialog {
			t.Fatal("View save failed", dialogSnapshot(m).Lines)
		}
	}
	m.openAppearance()
	frame := "minimal"
	if m.agent.Appearance().Frame != "outlined" {
		frame = "outlined"
	}
	focusSetting(m, "frame")
	replaceFormText(m, frame)
	m.applyForm()
	if m.chrome.DialogInfo().Kind != screen.NoDialog {
		t.Fatal("Appearance save failed", formSnapshot(m).Error)
	}
	if phase == "reset" {
		m.command("theme dark")
		return
	}
	m.command("theme light")
	m.command("mode plan")
	m.command("max-steps 42")
	for _, edit := range [][3]string{
		{"model", "kind", "openai"}, {"model", "endpoint", "http://127.0.0.1:12345/v1"}, {"model", "model", "fixture-model"}, {"model", "auth", "environment"}, {"model", "key-env", "GEKTOR_TEST_KEY"},
		{"generation", "temperature", "0.42"}, {"generation", "max", "1536"}, {"generation", "context", "12288"},
		{"you", "user", "Operator"}, {"you", "persona", "Precise"},
		{"prompts", "prompt-preset", "custom"}, {"prompts", "system", "BASE_RULES"}, {"prompts", "post", "POST_RULES"},
	} {
		m.editSettings(edit[0])
		focusSetting(m, edit[1])
		replaceFormText(m, edit[2])
	}
	m.applyForm()
	if m.modeChange == nil {
		t.Fatal("Settings Apply failed", dialogSnapshot(m))
	}
	if !m.modeChange.SkipPreferencesSave || m.modeChange.Preferences.ProfilePath != p.ProfilePath {
		t.Fatal("profile edit did not update the same named profile")
	}
}

// Each phase starts a new process with only the persisted file in common.
func TestPreferencesSurviveProcessRestart(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	profile := config.DefaultProfile()
	profile.Provider.Kind = "openai"
	path := filepath.Join(root, "application.json")
	profilePath, err := config.CreateNamedLaunchProfile(path, "Work", profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SavePreferences(path, config.Preferences{Version: 1, ProfilePath: profilePath, Workspace: workspace, Mode: "act", Appearance: config.Appearance{}}); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"edit", "verify", "reset", "verify-reset"} {
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestPreferenceRestartHelper$")
		cmd.Env = append(os.Environ(), "GEKTOR_TEST_PREFERENCES="+path, "GEKTOR_TEST_PREF_PHASE="+phase)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", phase, err, out)
		}
	}
}
