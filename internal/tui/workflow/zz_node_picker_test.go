package workflow

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/pkg/tui/screen"
)

func TestNodePickerFiltersAndOpensArguments(t *testing.T) {
	m := workflowTestModel(t)
	sizeModelTo(t, m, 80, 24)
	m.handleKey(tea.KeyPressMsg{Code: 'a', Text: "a"})
	id := m.chrome.DialogID()
	if m.chrome.DialogInfo().Kind != screen.TableDialog {
		t.Fatal("expected the operation list")
	}
	for _, r := range "/script transform" {
		m.handleKey(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if selected := m.chrome.TableSnapshot(id).Selected; selected != "script_transform" {
		t.Fatalf("filtered selection = %q", selected)
	}
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if form := m.chrome.DialogInfo(); form.Title != "Add script_transform" {
		t.Fatal(form.Title)
	}
}

func TestNodePickerDropsStaleSelection(t *testing.T) {
	m := workflowTestModel(t)
	w := m.workflows
	w.editor.Definition = workflowRecipe()
	w.addNodeForm("transform")
	id := m.chrome.DialogID()
	for _, row := range m.chrome.TableSnapshot(id).Rows {
		if row.ID == scheduleChoice {
			t.Fatal("cannot connect a step to a trigger")
		}
	}
	m.closeDialog()
	w.addNodeForm("")
	current := m.chrome.DialogID()
	w.HandleControl(screen.Event{Kind: screen.TableAction, ID: id, Action: "add", Row: "script_transform"})
	if m.chrome.DialogID() != current || w.addNode.from != "" {
		t.Fatal("closed picker affected a later choice")
	}
}
