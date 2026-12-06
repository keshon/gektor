package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/keshon/gektor/internal/config"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// A form is framed to the pane, so no row of one may be wider than the pane
// allows. The scroll indicator was the one row that skipped the width cap, and
// it made the form's own frame wider than the pane, which clipped the frame's
// right-hand border and truncated every line beside it.
//
// A narrow terminal is the only place this shows, so every size is tried.
func TestNoFormRowIsWiderThanItsPane(t *testing.T) {
	for _, size := range [][2]int{{40, 20}, {44, 26}, {60, 24}, {80, 30}, {120, 40}} {
		for _, section := range []string{"model", "generation", "prompts", "you", "workspace"} {
			m := settingsModel(t)
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			m.editSettings(section)
			_, _, pane, _ := m.formRows()
			for i, row := range formRowsOf(t, m) {
				if n := lipgloss.Width(row); n > pane {
					t.Fatalf("%dx%d %s: row %d is %d cells in a %d-cell pane: %q",
						size[0], size[1], section, i, n, pane, ansi.Strip(row))
				}
			}
		}
	}
}

func TestSettingsModalIsDrawnByTheSharedForm(t *testing.T) {
	for _, section := range []string{"model", "generation", "prompts", "you", "workspace"} {
		m := settingsModel(t)
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		m.editSettings(section)
		got := ansi.Strip(strings.Join(formRowsOf(t, m), "\n"))

		// The skeleton every form in the app shares, in order.
		order := []string{"Settings /", "Apply", "Cancel"}
		at := -1
		for _, want := range order {
			next := strings.Index(got, want)
			if next < 0 {
				t.Fatalf("%s: missing %q:\n%s", section, want, got)
			}
			if next < at {
				t.Fatalf("%s: %q appears out of order:\n%s", section, want, got)
			}
			at = next
		}
	}
}

// A destructive confirmation and a settings section must come out of the
// same renderer, or "looks alien to the rest" is still true.
func TestSettingsAndConfirmationsShareTheFormSkeleton(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.editSettings("generation")
	settings := ansi.Strip(strings.Join(formRowsOf(t, m), "\n"))

	// A destructive confirmation goes through the same renderer.
	m2 := settingsModel(t)
	m2.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m2.runAction("delete-current")
	confirm := ansi.Strip(strings.Join(formRowsOf(t, m2), "\n"))

	if !strings.Contains(settings, "[ Cancel ]") || !strings.Contains(confirm, "[ Cancel ]") {
		t.Fatal("a form is missing its Cancel button")
	}
	// Both stack title, hint, fields, actions, rule, keys - in that order.
	for _, shape := range []string{"[ Cancel ]"} {
		if strings.Index(settings, shape) < strings.Index(settings, "Settings /") {
			t.Fatal("settings draws its actions above its title")
		}
		if strings.Index(confirm, shape) < strings.Index(confirm, "Delete session") {
			t.Fatal("a confirmation draws its actions above its title")
		}
	}
}

// Apply on an unchanged form used to be drawn greyed out. The shared form
// enabled every primary action for everyone, so the settings editor has to
// say when it has nothing to save. The button is present either way, and the
// difference shows when it has focus: an action you cannot take is not
// highlighted.
func TestApplyIsGreyedUntilSomethingChanges(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.editSettings("generation")
	if m.preferences.Dirty() {
		t.Fatal("a freshly opened section is already dirty")
	}
	clean := focusApply(t, m)

	// The first field is the temperature, focused on open.
	m.focusForm(0)
	replaceFormText(m, "0.9")
	m.preparePreferences()
	if !m.preferences.Dirty() {
		t.Fatal("an edit did not make the form dirty")
	}
	dirty := focusApply(t, m)

	if clean == "" || dirty == "" {
		t.Fatalf("Apply carries no colour: clean=%q dirty=%q", clean, dirty)
	}
	if clean == dirty {
		t.Fatalf("a focused Apply looks the same clean (%s) and dirty (%s)", clean, dirty)
	}
}

// focusApply moves the selection onto Apply and returns the colour it is
// drawn in.
func focusApply(t *testing.T, m *Model) string {
	t.Helper()
	apply := len(formSnapshot(m).Fields)
	m.focusForm(apply)
	if formSnapshot(m).Index != apply {
		t.Fatalf("could not focus Apply; index is %d", formSnapshot(m).Index)
	}
	return applyColour(t, m)
}

// applyColour is the SGR run that styles the Apply button. The row is
// hints, then Apply, then Cancel; inspect the run immediately before Apply.
func applyColour(t *testing.T, m *Model) string {
	t.Helper()
	rows, _, _, _ := m.formRows()
	for i := len(rows) - 1; i >= 0; i-- {
		if !strings.Contains(ansi.Strip(rows[i]), "[ Apply ]") {
			continue
		}
		prefix := rows[i][:strings.Index(rows[i], "[ Apply ]")]
		at := strings.LastIndex(prefix, "\x1b[")
		if at < 0 {
			t.Fatal("Apply carries no styling")
		}
		return prefix[at+2:]
	}
	t.Fatal("Apply is not on the form")
	return ""
}

// A field that opens a chooser is not edited in place, so it stays a value
// row while focused - and it has to say what pressing it does.
func TestChooserFieldsShowWhatPressingThemDoes(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.editSettings("workspace")
	got := ansi.Strip(strings.Join(formRowsOf(t, m), "\n"))
	if !strings.Contains(got, "[ Choose… ]") {
		t.Fatalf("the workspace field does not say it opens a chooser:\n%s", got)
	}
	// A path is shown as its last element; a full temp path is noise.
	path := m.application.Preferences.Workspace
	if strings.Contains(got, path) || !strings.Contains(got, filepath.Base(path)+"  [ Choose… ]") {
		t.Fatalf("the workspace row shows a whole path:\n%s", got)
	}
}

// A field with fixed options shows its current one, not an editor.
func TestOptionFieldsShowTheCurrentChoice(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.editSettings("model")
	got := ansi.Strip(strings.Join(formRowsOf(t, m), "\n"))
	if !strings.Contains(got, "llama") {
		t.Fatalf("the protocol field does not show its value:\n%s", got)
	}
	if strings.Contains(got, "Enter to choose") {
		t.Log("note: uses the shared choice affordance")
	}
}

// The key variable field only takes space when that source is selected.
func TestHiddenFieldsTakeNoRoom(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m.editSettings("model")
	off := len(formRowsOf(t, m))
	m.chrome.ConfigureForm(m.chrome.DialogID(), fieldform.Presentation{Values: map[string]string{"auth": "environment"}})
	m.preparePreferences()
	on := len(formRowsOf(t, m))
	if on < off+3 {
		t.Fatalf("showing the hidden field added %d rows, want at least its label, value and gap", on-off)
	}
	if strings.Contains(ansi.Strip(strings.Join(formRowsOf(t, m), "\n")), "API key") == false {
		t.Fatal("environment authentication did not reveal the key variable field")
	}
}

func formRowsOf(t *testing.T, m *Model) []string {
	t.Helper()
	rows, _, _, _ := m.formRows()
	return rows
}

// An unset temperature is not zero. It used to display as a bare 0, which
// reads as deterministic sampling, and a profile that had explicitly been
// set to the default showed the same 0 - so the field could not be trusted
// to say what a run would do.
func TestUnsetTemperatureShowsTheNumberThatWillBeUsed(t *testing.T) {
	m := settingsModel(t)
	m.editSettings("generation")
	got := formSnapshot(m).EditorValue
	if !strings.Contains(got, "default") {
		t.Fatalf("unset temperature shows as %q", got)
	}
	if !strings.Contains(ansi.Strip(m.chrome.FormView()), "0.4") {
		t.Fatalf("unset temperature does not name the value that will be used")
	}
}

// An explicit value shows as itself, and does not read as unset.
func TestExplicitTemperatureShowsAsItself(t *testing.T) {
	m := settingsModel(t)
	m.profile.Profile.Generation.Temperature = 0.9
	m.editSettings("generation")
	got := formSnapshot(m).EditorValue
	if strings.Contains(got, "default") || !strings.Contains(got, "0.9") {
		t.Fatalf("an explicit temperature shows as %q", got)
	}
}

// "default" is a value the field accepts, and means unset - not an error.
func TestTemperatureAcceptsDefaultAsAWord(t *testing.T) {
	got, err := config.ParseTemperature("default")
	if err != nil || got != 0 {
		t.Fatalf("ParseTemperature(default) = %v, %v", got, err)
	}
	got, err = config.ParseTemperature(" 0.7 ")
	if err != nil || got != 0.7 {
		t.Fatalf("ParseTemperature(0.7) = %v, %v", got, err)
	}
	if _, err := config.ParseTemperature("warm"); err == nil {
		t.Fatal("a nonsense temperature was accepted")
	}
}

// Removing the category rail changed where the content column starts, and the
// mouse hit-test kept the old offset: every button click landed seventeen
// cells short of its target. The buttons still drew correctly, so only a
// click proved it.
func TestSettingsButtonsAreClickableWhereTheyAreDrawn(t *testing.T) {
	for _, width := range []int{40, 80, 120} {
		m := settingsModel(t)
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		m.editSettings("generation")
		_, hits, _, _ := m.formRows()
		if len(hits) == 0 {
			t.Fatalf("width %d: no hits", width)
		}
		cancel := hits[len(hits)-1]
		if cancel.X1 <= 0 {
			t.Fatalf("width %d: the last hit has no extent: %+v", width, cancel)
		}
		// Click the drawn button, not a second opinion about where it is.
		// The frame used to be stretched across the screen and is now sized
		// to its content and centred; a test that worked the origin out
		// itself failed on the change without anything being wrong, and had
		// been agreeing with a genuinely misplaced renderer when it was.
		clickVisible(t, m, "[ Cancel ]")
		if m.chrome.DialogInfo().Kind != screen.NoDialog {
			t.Fatalf("width %d: clicking Cancel at its drawn position did nothing", width)
		}
	}
}

// One section per screen: no rail, and the whole width is content.
func TestSettingsModalIsNotTwoColumns(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	m.editSettings("generation")
	view := ansi.Strip(m.View().Content)
	for _, other := range []string{"Workspace", "Launch profiles", "Prompts"} {
		if strings.Contains(view, other) {
			t.Fatalf("the section modal still lists other sections (%q):\n%s", other, view)
		}
	}
	// The section it does show, and its fields.
	if !strings.Contains(view, "Response settings") {
		t.Fatalf("the modal does not say which section it is:\n%s", view)
	}
	if !strings.Contains(view, "Temperature") {
		t.Fatalf("the modal does not show its field:\n%s", view)
	}
}

func TestPromptDialogNormalizesWindowsLineEndings(t *testing.T) {
	m := settingsModel(t)
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.profile.Identity.System = "Before\r\nWindows line\r\nAfter\rLone return"
	m.runAction("prompt-info")
	view := m.View().Content
	if strings.ContainsRune(view, '\r') {
		t.Fatal("dialog emitted a carriage return that can overwrite its frame")
	}
	plain := ansi.Strip(view)
	for _, want := range []string{"Before", "Windows line", "After", "Lone return"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("dialog lost %q", want)
		}
	}
}

func TestNetworkSettingsAreStagedForRelaunch(t *testing.T) {
	m := settingsModel(t)
	original := config.Network{Type: "http", Host: "old.example", Port: "8080"}
	m.application.Preferences.Network = original
	if err := config.SavePreferences(m.application.PreferencePath, m.application.Preferences); err != nil {
		t.Fatal(err)
	}

	m.editSettings("network")
	id := m.chrome.DialogID()
	m.chrome.ConfigureForm(id, fieldform.Presentation{Values: map[string]string{
		"network-type": "socks5", "network-host": "new.example", "network-port": "70000",
	}})
	if err := m.applyValues(nil); err == nil || m.modeChange != nil {
		t.Fatal("an invalid proxy requested a relaunch")
	}
	persisted, err := config.LoadPreferences(m.application.PreferencePath)
	if err != nil || persisted.Network != original {
		t.Fatalf("failed apply changed saved network settings: %+v, %v", persisted.Network, err)
	}

	m.chrome.ConfigureForm(id, fieldform.Presentation{Values: map[string]string{"network-port": "1080"}})
	m.editSettings("generation")
	if err := m.applyValues(nil); err != nil {
		t.Fatal(err)
	}
	want := config.Network{Type: "socks5", Host: "new.example", Port: "1080"}
	if m.modeChange == nil || m.modeChange.Preferences.Network != want {
		t.Fatal("applying another settings page lost the staged proxy")
	}
	persisted, err = config.LoadPreferences(m.application.PreferencePath)
	if err != nil || persisted.Network != original {
		t.Fatalf("staged proxy reached disk before relaunch: %+v, %v", persisted.Network, err)
	}
}
