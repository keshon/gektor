package workflow

import "github.com/keshon/gektor/pkg/tui/screen"

// Menus lists the workflow-specific command groups in navigation order.
func Menus() []screen.Menu {
	return []screen.Menu{{ID: "recipe", Label: "Recipe"}, {ID: "node", Label: "Node"}, {ID: "execution", Label: "Run"}, {ID: "view", Label: "View"}}
}

// MenuItems supplies recipe, node, execution, and view commands. applicationIdle
// reports whether other application work permits editing and execution.
// A nil result leaves the menu to the application host.
func (m *Model) MenuItems(menu string, applicationIdle bool) []screen.MenuItem {
	idle := applicationIdle && !m.busy
	edit := idle && m.run == nil
	hasNode := m.graph.Selected != ""
	hasSteps := len(m.definition().Steps) > 0
	sep := screen.MenuItem{}
	switch menu {
	case "recipe":
		return []screen.MenuItem{
			{Text: "New recipe…", Command: "/workflows new", Enabled: idle},
			{Text: "Open recipe…", Command: "/workflows open", Enabled: idle},
			{Text: "Save recipe…", Command: "/workflows save", Enabled: edit}, sep,
			{Text: "Recipe settings…", Command: "/workflows setup", Enabled: edit},
		}
	case "node":
		step := m.selectedStep()
		bindingEnabled := edit && supportsSavedConnection(step.Tool) && m.selectedSchedule() == nil
		return []screen.MenuItem{
			{Text: "Add node…", Command: "/workflows add", Enabled: edit},
			{Text: "Add connected node…", Command: "/workflows append", Enabled: edit && step.ID != ""},
			{Text: "Test script…", Command: "/workflows test-script", Enabled: edit && step.Tool == "script_transform"},
			{Text: "Add schedule trigger…", Command: "/workflows schedule-add", Enabled: edit}, sep,
			{Text: "Edit arguments…", Command: "/workflows edit", Enabled: edit && hasNode},
			{Text: "Bind recipe input…", Command: "/workflows bind-input", Enabled: edit && m.selectedStep().ID != "" && len(m.editor.Definition.Inputs) > 0},
			{Text: "Behavior…", Command: "/workflows behavior", Enabled: edit && hasNode},
			{Text: "Saved connection…", Command: "/workflows binding", Enabled: bindingEnabled},
			{Text: "Connections…", Command: "/workflows connections", Enabled: edit && hasNode},
			{Text: "Connect from selected node…", Command: "/workflows link", Enabled: edit && len(m.editor.Definition.Steps) >= 2 && hasNode}, sep,
			{Text: "Delete node…", Command: "/workflows delete", Enabled: edit && hasNode},
		}
	case "execution":
		return []screen.MenuItem{
			{Text: "Check draft", Command: "/workflows validate-draft", Enabled: edit},
			{Text: "Test with fixture…", Command: "/workflows test", Enabled: edit && hasSteps},
			{Text: "Validate recipe…", Command: "/workflows validate", Enabled: edit},
			{Text: "Run recipe…", Command: "/workflows run", Enabled: edit && hasSteps},
			{Text: "Stop run", Command: "/workflows stop", Enabled: m.busy}, sep,
			{Text: "Ask permission", Command: "/workflows access-ask", Enabled: idle},
			{Text: "Full access", Command: "/workflows access-full", Enabled: idle},
			sep,
			{Text: "Run history…", Command: "/workflows runs", Enabled: idle},
			{Text: "Capture fixture…", Command: "/workflows capture", Enabled: idle && m.run != nil && m.run.Status == "completed"},
			{Text: "Review run…", Command: "/workflows review", Enabled: idle && m.run != nil},
			{Text: "Return to recipe", Command: "/workflows draft", Enabled: idle && m.run != nil}, sep,
			{Text: "Set up schedule…", Command: "/workflows schedule", Enabled: edit},
			{Text: "Refresh schedule status", Command: "/workflows schedule-refresh", Enabled: idle}, sep,
			{Text: "Run with JSON inputs…", Command: "/workflows run-json", Enabled: edit && hasSteps}, sep,
		}
	case "view":
		return []screen.MenuItem{
			{Text: "Inspector", Command: "/workflows inspector", Enabled: true},
			{Text: "Raw inspection data", Command: "/workflows raw-details", Enabled: true}, sep,
			{Text: "Lock node positions", Command: "/workflows lock-positions", Enabled: true},
			{Text: "Auto-layout", Command: "/workflows layout", Enabled: idle && !m.positionsLocked},
		}
	}
	return nil
}

// MenuToggle reports whether a workflow command is checkable and currently on.
func (m *Model) MenuToggle(command string) (toggle, on bool) {
	switch command {
	case "/workflows access-ask":
		return true, !m.approvals.FullAccess()
	case "/workflows access-full":
		return true, m.approvals.FullAccess()
	case "/workflows raw-details":
		return true, m.rawDetails
	case "/workflows lock-positions":
		return true, m.positionsLocked
	case "/workflows inspector":
		return true, m.inspectorOpen
	case "/workflows overview":
		return true, m.overview
	}
	return false, false
}

// MenuShortcut names the direct key for a workflow command. An empty result
// means there is no shortcut to display beside that command.
func MenuShortcut(command string) string {
	switch command {
	case "/workflows raw-details":
		return "Ctrl+J"
	case "/workflows lock-positions":
		return "G"
	case "/workflows new":
		return "Ctrl+N"
	case "/workflows open":
		return "Ctrl+O"
	case "/workflows save":
		return "Ctrl+S"
	case "/workflows add":
		return "A"
	case "/workflows append":
		return "Shift+A"
	case "/workflows test-script":
		return "Ctrl+R"
	case "/workflows edit":
		return "Enter"
	case "/workflows behavior":
		return "E"
	case "/workflows connections":
		return "B"
	case "/workflows link":
		return "C"
	case "/workflows delete":
		return "Delete"
	case "/workflows validate":
		return "V"
	case "/workflows run":
		return "R"
	case "/workflows runs":
		return "H"
	case "/workflows review":
		return "P"
	case "/workflows draft":
		return "D"
	case "/workflows inspector":
		return "Ctrl+T"
	case "/workflows overview":
		return "F"
	case "/workflows layout":
		return "L"
	case "/workflows stop":
		return "Esc"
	}
	return ""
}
