package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/keshon/gektor/internal/memory"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

type memoryView struct {
	list, detail screen.DialogID
	table        screen.TableID
	workspace    string
	directory    string
	entries      []memory.Entry
	selected     memory.Entry
	lastSaved    memory.Entry
}

func memoryText(text string) string {
	text = strings.TrimSpace(text)
	if len(text) >= 2 && (text[0] == '"' || text[0] == '\'') && text[len(text)-1] == text[0] && !strings.ContainsRune(text[1:len(text)-1], rune(text[0])) {
		return text[1 : len(text)-1]
	}
	return text
}

func (m *Model) memoryWorkspace() string {
	if m.ws != nil {
		return m.ws.Root()
	}
	return m.wsRoot
}

func (m *Model) memoryContext() context.Context {
	if m.base != nil {
		return m.base
	}
	return context.Background()
}

func (m *Model) memoryIdle() bool {
	if m.state != stDone {
		m.appendBlock(markerBlock("Finish the current run before changing memory."))
		return false
	}
	return true
}

func openMemoryStore(dir string, create bool) (*memory.Store, error) {
	if dir == "" {
		var err error
		dir, err = memory.DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	if create {
		return memory.Open(dir)
	}
	return memory.OpenExisting(dir)
}

func (m *Model) saveLiteralMemory(arg string) {
	if !m.memoryIdle() {
		return
	}
	text := memoryText(arg)
	if strings.TrimSpace(text) == "" {
		m.appendBlock(errorBlock("Usage: /memory save --literal \"fact or preference\""))
		return
	}
	store, err := openMemoryStore(m.baseEnv.MemoryDir, true)
	if err != nil {
		m.appendBlock(errorBlock(err.Error()))
		return
	}

	entry, created, err := store.Add(m.memoryContext(), "", memory.Input{Scope: memory.User, Text: text, SourceSession: m.stateFile})
	if err != nil {
		m.appendBlock(errorBlock(err.Error()))
		return
	}
	if !created {
		m.appendBlock(markerBlock("Already remembered. No duplicate saved."))
		return
	}
	m.memories.lastSaved = entry
	m.appendBlock(markerBlock("Remembered. /memory undo removes this save. Available on the next request."))
}

func (m *Model) memoryCommand(arg string) {
	action, query, _ := strings.Cut(strings.TrimSpace(arg), " ")
	switch action {
	case "":
		m.openMemory("")
	case "undo":
		m.undoMemory()
	case "search":
		m.openMemory(memoryText(query))
	default:
		m.appendBlock(errorBlock("Use /memory, /memory search <query>, /memory save <request>, or /memory undo."))
	}
}

func (m *Model) openMemory(query string) {
	m.memories.list = screen.DialogID{}
	m.memories.table = m.chrome.NewTable()
	m.showMemory(query)
}

func (m *Model) showMemory(filter string) {
	store, err := openMemoryStore(m.baseEnv.MemoryDir, false)
	if err != nil {
		m.chrome.Open("Cannot read memory", []string{err.Error()})
		return
	}
	entries := []memory.Entry{}
	if store != nil {
		entries, err = store.List(m.memoryContext(), "", "")
		if err != nil {
			m.chrome.Open("Cannot read memory", []string{err.Error()})
			return
		}
	}
	rows := make([]table.Row, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, table.Row{
			ID: entry.ID, Cells: []string{strings.Join(strings.Fields(entry.Text), " ")},
			Detail: "Updated " + entry.Updated.Local().Format("2006-01-02"),
		})
	}
	description := "Saved facts and preferences."
	actions := []table.Action{
		{ID: "memory-details", Label: "Details", Key: "enter", Enabled: len(rows) > 0},
		{ID: "memory-edit", Label: "Edit…", Key: "e", Enabled: len(rows) > 0 && m.state == stDone, Overflow: true},
		{ID: "memory-delete", Label: "Delete…", Key: "d", Enabled: len(rows) > 0 && m.state == stDone, Overflow: true},
		{ID: "memory-refresh", Label: "Refresh", Key: "r", Enabled: true, Overflow: true},
	}
	if !m.chrome.UpdateTable(m.memories.list, description, rows, actions) {
		m.chrome.PresentDialog(screen.Dialog{Title: "Memory", PreferredWidth: 84, Table: &screen.Table{
			State: m.memories.table, Rows: rows, Filter: filter, SelectedDetail: true,
			Columns: []table.Column{{}}, Description: description, Actions: actions,
			EmptyMessage: "No saved memories. Use /memory save to save one.",
		}})
	}
	m.memories.list, m.memories.entries = m.chrome.DialogID(), entries
	m.memories.workspace, m.memories.directory = m.memoryWorkspace(), m.baseEnv.MemoryDir
}

func (m *Model) memoryTableAction(action, id string) {
	if m.memories.workspace != m.memoryWorkspace() || m.memories.directory != m.baseEnv.MemoryDir {
		m.openMemory("")
		return
	}
	switch action {
	case "memory-refresh":
		m.showMemory("")
	case "memory-details", "memory-edit", "memory-delete":
		for _, entry := range m.memories.entries {
			if entry.ID == id {
				if action == "memory-details" {
					m.inspectMemory(entry)
				} else {
					m.memories.selected = entry
					m.memoryDetailAction(action)
				}
				return
			}
		}
	}
}

func (m *Model) inspectMemory(entry memory.Entry) {
	lines := []string{entry.Text, "", "Saved: " + entry.Created.Local().Format("2006-01-02 15:04"), "Updated: " + entry.Updated.Local().Format("2006-01-02 15:04"), fmt.Sprintf("Revision: %d", entry.Revision)}
	if entry.SourceSession != "" {
		lines = append(lines, "Source session: "+entry.SourceSession)
	}
	lines = append(lines, "", "Deleting memory excludes it from future recall; the original conversation remains.")
	actions := []screen.DialogAction{{ID: "memory-back", Key: 'b', Label: "back"}}
	if m.state == stDone {
		actions = append(actions, screen.DialogAction{ID: "memory-edit", Key: 'e', Label: "edit"}, screen.DialogAction{ID: "memory-delete", Key: 'd', Label: "delete"})
	}
	m.chrome.PresentDialog(screen.Dialog{Title: "Memory details", Lines: lines, Actions: actions})
	m.rememberReturn(dialogReturn{memory: true})
	m.memories.detail, m.memories.selected = m.chrome.DialogID(), entry
	m.memories.workspace, m.memories.directory = m.memoryWorkspace(), m.baseEnv.MemoryDir
}

func (m *Model) memoryDetailAction(action string) {
	entry := m.memories.selected
	if action == "memory-back" {
		m.showMemory("")
		return
	}
	if !m.memoryIdle() {
		return
	}
	root, directory := m.memories.workspace, m.memories.directory
	if root != m.memoryWorkspace() || directory != m.baseEnv.MemoryDir {
		m.chrome.Open("Memory context changed", []string{"Workspace changed; reopen memory before editing or deleting an entry."})
		return
	}
	switch action {
	case "memory-edit":
		m.openForm(screen.Form{Title: "Edit memory", ApplyLabel: "Save", Fields: []form.Field{
			{Key: "text", Label: "Memory", Value: entry.Text, Multiline: true},
		}}, func(values map[string]string) error {
			if !m.memoryIdle() {
				return fmt.Errorf("finish the current run before changing memory")
			}
			if root != m.memoryWorkspace() || directory != m.baseEnv.MemoryDir {
				return fmt.Errorf("workspace changed; reopen memory before editing")
			}
			store, err := openMemoryStore(directory, true)
			if err != nil {
				return err
			}

			_, err = store.Update(m.memoryContext(), "", entry.ID, entry.Revision, memory.Input{Scope: memory.User, Text: values["text"], SourceSession: entry.SourceSession, SourceMessage: entry.SourceMessage})
			if err != nil {
				return err
			}
			m.showMemory("")
			return nil
		})
	case "memory-delete":
		m.openForm(screen.Form{Title: "Delete memory", ApplyLabel: "Delete", Destructive: true, StartOnCancel: true, Hint: entry.Text}, func(map[string]string) error {
			if !m.memoryIdle() {
				return fmt.Errorf("finish the current run before changing memory")
			}
			if root != m.memoryWorkspace() || directory != m.baseEnv.MemoryDir {
				return fmt.Errorf("workspace changed; reopen memory before deleting")
			}
			err := m.deleteMemory(entry)
			if err != nil {
				return err
			}
			m.showMemory("")
			return nil
		})
	default:
		return
	}
	m.rememberReturn(dialogReturn{memory: true})
}

func (m *Model) deleteMemory(entry memory.Entry) error {
	store, err := openMemoryStore(m.baseEnv.MemoryDir, false)
	if err != nil {
		return err
	}
	if store == nil {
		return memory.ErrNotFound
	}

	return store.Delete(m.memoryContext(), "", entry.ID, entry.Revision)
}

func (m *Model) undoMemory() {
	if !m.memoryIdle() {
		return
	}
	entry := m.memories.lastSaved
	if entry.ID == "" {
		m.appendBlock(markerBlock("No new memory save to undo."))
		return
	}
	err := m.deleteMemory(entry)
	if err != nil {
		m.appendBlock(errorBlock(err.Error()))
		return
	}
	m.memories.lastSaved = memory.Entry{}
	m.appendBlock(markerBlock("Removed the last saved memory from future recall."))
}
