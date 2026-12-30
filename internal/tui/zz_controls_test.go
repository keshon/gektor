package tui

import (
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/keshon/gektor/internal/config"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func TestFormsShareRightAlignedActionRowAndDivider(t *testing.T) {
	for _, width := range []int{40, 80, 120} {
		for _, workspace := range []bool{false, true} {
			m := settingsModel(t)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			if workspace {
				m.editSettings("generation")
			} else {
				m.chrome.OpenForm("Delete Identity", "Removes the saved Identity.", "Delete", nil)
			}
			rows, hits, _, _ := m.formRows()
			buttons := hits[len(hits)-2:]
			if buttons[0].Y0 != buttons[1].Y0 || buttons[0].X1 >= buttons[1].X0 {
				t.Fatal("buttons not on one row", buttons)
			}
			y := buttons[0].Y0
			line := ansi.Strip(rows[y])
			// Settings include the category rail; action coordinates exclude it.
			if !strings.HasSuffix(line, "[ Cancel ]") {
				t.Fatal("actions not right aligned", line)
			}
			if y < 2 || !strings.Contains(ansi.Strip(rows[y-2]), "────") || y != len(rows)-1 {
				t.Fatal("actions must sit in the footer beneath its divider")
			}
		}
	}
}

func TestSettingsToolbarDisabledApplyIsVisibleAndCannotRun(t *testing.T) {
	defer setTheme("dark")
	for _, theme := range config.ThemeNames() {
		m := settingsModel(t)
		m.applyTheme(theme)
		m.editSettings("generation")
		m.preferences.EditSession.PersistCurrent = false
		if m.preferences.Dirty() {
			t.Fatal("unchanged settings fixture is dirty")
		}
		for i, action := range m.footerActions() {
			if action.Key != 's' {
				continue
			}
			if action.Enabled {
				t.Fatal("toolbar offers Apply for unchanged settings")
			}
			hit := m.chrome.ToolbarLayout().Cells[i].Bounds
			screen := uv.NewScreenBuffer(m.termW, 1)
			uv.NewStyledString(m.chrome.ActionBar()).Draw(screen, uv.Rect(0, 0, m.termW, 1))
			if c := screen.CellAt(hit.X, 0); c == nil || !sameColor(c.Style.Fg, themeColor(colorDisabledText)) {
				t.Fatal("disabled action uses enabled styling", theme)
			}
			before := m.chrome.DialogID()
			_, cmd := m.handleMouse(tea.MouseClickMsg{X: hit.X, Y: m.termH - 1, Button: tea.MouseLeft})
			if cmd != nil || m.chrome.DialogID() != before {
				t.Fatal("disabled Apply executed")
			}
		}
	}
}

func TestFormFooterMatchesActionsAndViewIsPure(t *testing.T) {
	m := settingsModel(t)
	m.editSettings("generation")
	before := formSnapshot(m).EditorValue
	cursor := formSnapshot(m).EditorColumn
	first := m.View().Content
	second := m.View().Content
	if first != second || formSnapshot(m).EditorValue != before || formSnapshot(m).EditorColumn != cursor {
		t.Fatal("render mutated form")
	}
	for _, action := range m.footerActions() {
		if action.Name == "F1" {
			t.Fatal("footer advertises unrelated help action")
		}
	}
	for _, cell := range m.chrome.FooterCells() {
		if cell.Action.Name == "Esc" {
			m.Update(tea.MouseClickMsg{X: cell.Start, Y: m.termH - 1, Button: tea.MouseLeft})
			break
		}
	}
	if m.chrome.DialogInfo().Kind != screen.NoDialog {
		t.Fatal("footer cancel click failed")
	}
}

func TestReplacedSharedFormCannotApplyPendingValues(t *testing.T) {
	m := settingsModel(t)
	before := m.agent.Appearance().Frame
	target := "minimal"
	if before == target {
		target = "outlined"
	}
	m.openAppearance()
	first := m.chrome.DialogID()
	m.chrome.FocusForm(1)
	replaceFormText(m, target)
	m.chrome.ApplyForm()
	m.applicationAction("appearance")
	replacement := m.chrome.DialogID()
	m.Update(nil)
	if m.chrome.DialogID() != replacement || m.agent.Appearance().Frame != before {
		t.Fatal("a replaced form applied its pending submission")
	}
	if m.form.dialog == first {
		t.Fatal("replaced form retained its operation")
	}
}

func TestPendingFormKeepsReplacementAndReleasesOnClose(t *testing.T) {
	m := settingsModel(t)
	firstCalls, secondCalls := 0, 0
	m.openForm(screen.Form{Title: "First"}, func(map[string]string) error { firstCalls++; return nil })
	m.chrome.ApplyForm()
	m.openForm(screen.Form{Title: "Second"}, func(map[string]string) error { secondCalls++; return nil })
	replacement := m.chrome.DialogID()
	m.Update(nil)
	if firstCalls != 0 || secondCalls != 0 || m.form.dialog != replacement || m.form.apply == nil {
		t.Fatal("late events lost or submitted the replacement")
	}

	m.chrome.ApplyForm()
	m.Update(nil)
	if firstCalls != 0 || secondCalls != 1 || m.chrome.DialogInfo().Kind != screen.NoDialog || m.form.dialog != (screen.DialogID{}) || m.form.apply != nil {
		t.Fatal("current submission did not apply exactly once and release its callback")
	}
}

func TestToolsIntentCannotActAfterReplacementBeforeEventsDrain(t *testing.T) {
	m := settingsModel(t)
	m.chrome.Open("Tools", nil)
	m.toolsDialog = m.chrome.DialogID()
	m.toolsPage = toolMedia
	old := m.toolsDialog
	m.chrome.Open("Replacement", []string{"keep"})
	current := m.chrome.DialogID()
	m.dispatchControl(screen.Event{Kind: screen.TableAction, ID: old, Action: "check", Row: "stale"})
	if m.mediaSelection != "" || m.chrome.DialogID() != current {
		t.Fatal("stale tool action reached replacement")
	}
	m.applySSHSecret(old)
	if m.chrome.DialogID() != current {
		t.Fatal("stale secret submission changed replacement")
	}
}

func TestProviderKeyPasteReturnsToModelConnection(t *testing.T) {
	homeVariable := "HOME"
	if runtime.GOOS == "windows" {
		homeVariable = "USERPROFILE"
	}
	t.Setenv(homeVariable, t.TempDir())
	m := settingsModel(t)

	m.editSettings("model")
	formID := m.chrome.DialogID()
	m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
	if m.chrome.DialogID() != formID {
		t.Fatal("provider without saved key support opened a dialog")
	}
	m.chrome.ConfigureForm(formID, fieldform.Presentation{Values: map[string]string{"kind": "llama"}})
	m.preparePreferences()
	m.chrome.ConfigureForm(formID, fieldform.Presentation{Values: map[string]string{"model": "staged-model", "auth": "saved", "endpoint": "http://localhost:9981"}})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
	if m.chrome.DialogInfo().Kind != screen.SecretDialog {
		t.Fatal("selected provider did not open its key dialog")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.chrome.DialogID() != formID {
		t.Fatal("cancel did not restore the original model form")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
	if m.chrome.DialogInfo().Kind != screen.SecretDialog {
		t.Fatal("provider key did not open the masked dialog")
	}
	const sentinel = "private-provider-key-fixture"
	m.Update(tea.PasteMsg{Content: sentinel})
	if strings.Contains(m.chrome.DialogView(), sentinel) {
		t.Fatal("pasted key appeared in the dialog")
	}
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	if m.chrome.DialogID() != formID || m.preferences.EditSession.Section != "model" {
		t.Fatal("saving the key did not return to Model connection")
	}
	for _, field := range formSnapshot(m).Fields {
		if field.Key == "model" && field.Value != "staged-model" {
			t.Fatal("model draft changed after saving the key")
		}
		if strings.Contains(field.Value, sentinel) {
			t.Fatal("key was copied into the profile form")
		}
	}
}

func TestApplyRejectsMissingEnvironmentKeyBeforeRelaunch(t *testing.T) {
	t.Setenv("GEKTOR_MISSING_MODEL_KEY", "")
	m := settingsModel(t)
	m.editSettings("model")
	id := m.chrome.DialogID()
	m.chrome.ConfigureForm(id, fieldform.Presentation{Values: map[string]string{
		"auth": "environment", "key-env": "GEKTOR_MISSING_MODEL_KEY",
	}})

	m.applyForm()
	if m.modeChange != nil || m.chrome.DialogID() != id {
		t.Fatal("invalid authentication left the connection form")
	}
	if !strings.Contains(formSnapshot(m).Error, "GEKTOR_MISSING_MODEL_KEY is empty or unset") {
		t.Fatal("missing variable was not reported in the connection form")
	}
}
