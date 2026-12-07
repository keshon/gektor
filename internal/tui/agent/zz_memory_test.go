package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/memory"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func TestMemoryFilterAndSelectionSurviveDetails(t *testing.T) {
	isolateMemory(t)
	defer screen.SetModern(false)
	for _, style := range []string{"commander", "modern"} {
		t.Run(style, func(t *testing.T) {
			m := sizeModelTo(t, memoryModel(t.TempDir()), 60, 24)
			m.applyAppearance(config.Appearance{Style: style})
			m.command("/memory save --literal Keep the parser simple")
			m.command("/memory save --literal Use pnpm")
			m.command("/memory search pnpm")

			before := m.chrome.TableSnapshot(m.chrome.DialogID())
			if before.Filter != "pnpm" || before.Selected == "" {
				t.Fatalf("initial filter or selection missing: %+v", before)
			}
			m.testKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.chrome.DialogID() != m.memories.detail {
				t.Fatal("Enter did not open memory details")
			}
			m.testKey(tea.KeyPressMsg{Code: tea.KeyEscape})
			after := m.chrome.TableSnapshot(m.chrome.DialogID())
			if after.Filter != before.Filter || after.Selected != before.Selected {
				t.Fatalf("list lost its position: filter %q, selection %q", after.Filter, after.Selected)
			}
		})
	}
}

func isolateMemory(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

func memoryModel(root string) *Model {
	m := testModel()
	m.state = stDone
	m.wsRoot = root
	return m
}

func savedMemories(t *testing.T, root string) []memory.Entry {
	t.Helper()
	store, err := openMemoryStore("", false)
	if err != nil {
		t.Fatal(err)
	}
	if store == nil {
		return nil
	}

	entries, err := store.List(context.Background(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestLiteralMemoryPersistsAcrossModelsAndWorkspaces(t *testing.T) {
	isolateMemory(t)
	firstRoot, otherRoot := t.TempDir(), t.TempDir()
	first := memoryModel(firstRoot)
	first.command(`/memory save --literal "Preserve single-row tool calls"`)
	first.command(`/memory save --literal "Prefer concise explanations"`)

	reopened := memoryModel(firstRoot)
	reopened.command("/memory")
	if len(reopened.memories.entries) != 2 {
		t.Fatalf("new session lost saved memories: %+v", reopened.memories.entries)
	}
	if reopened.memories.lastSaved.ID != "" {
		t.Fatal("new session inherited undo ownership")
	}
	other := memoryModel(otherRoot)
	other.command("/memory")
	if len(other.memories.entries) != 2 {
		t.Fatalf("global memories missing after workspace change: %+v", other.memories.entries)
	}
	for _, root := range []string{firstRoot, otherRoot} {
		files, err := os.ReadDir(root)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 0 {
			t.Fatalf("memory created project files: %+v", files)
		}
	}
}

func TestMemoryBrowseDoesNotCreateStoreAndUserNeedsNoWorkspace(t *testing.T) {
	isolateMemory(t)
	m := memoryModel("")
	m.command("/memory")
	dir, err := memory.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(dir)
	if !os.IsNotExist(err) {
		t.Fatalf("browsing created storage: %v", err)
	}
	m.command(`/memory save --literal "Use plain language"`)
	if entries := savedMemories(t, ""); len(entries) != 1 || entries[0].Scope != memory.User {
		t.Fatalf("explicit user save without workspace: %+v", entries)
	}
}

func TestMemoryManagementEditsAndDeletes(t *testing.T) {
	isolateMemory(t)
	root, other := t.TempDir(), t.TempDir()
	m := memoryModel(root)
	m.command(`/memory save --literal "Use npm"`)
	m.command("/memory search npm")
	if len(m.memories.entries) != 1 {
		t.Fatal("search did not return saved memory")
	}
	entry := m.memories.entries[0]
	m.HandleControl(screen.Event{Kind: screen.TableAction, ID: m.memories.list, Action: "memory-details", Row: entry.ID})
	m.HandleControl(screen.Event{Kind: screen.DialogActionRequested, ID: m.memories.detail, Action: "memory-edit"})
	err := m.applySubmission(m.form.dialog, map[string]string{"text": "Use pnpm"})
	if err != nil {
		t.Fatal(err)
	}
	entries := savedMemories(t, other)
	if len(entries) != 1 || entries[0].Text != "Use pnpm" || entries[0].Scope != memory.User || entries[0].Revision <= entry.Revision {
		t.Fatalf("edit did not persist: %+v", entries)
	}
	m.command("/memory")
	m.memoryTableAction("memory-details", entries[0].ID)
	m.memoryDetailAction("memory-delete")
	err = m.applySubmission(m.form.dialog, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(savedMemories(t, root)) != 0 || len(savedMemories(t, other)) != 0 {
		t.Fatal("deleted memory remained visible")
	}
}

func TestMemoryUndoDoesNotDeleteEditedEntry(t *testing.T) {
	isolateMemory(t)
	root := t.TempDir()
	m := memoryModel(root)
	m.command(`/memory save --literal "Initial fact"`)
	entry := m.memories.lastSaved
	store, err := openMemoryStore("", false)
	if err != nil {
		t.Fatal(err)
	}

	_, err = store.Update(context.Background(), "", entry.ID, entry.Revision, memory.Input{Scope: memory.User, Text: "Corrected fact"})
	if err != nil {
		t.Fatal(err)
	}
	m.command("/memory undo")
	entries := savedMemories(t, root)
	if len(entries) != 1 || entries[0].Text != "Corrected fact" {
		t.Fatal("undo deleted a subsequently edited memory")
	}
	m.command(`/memory save --literal "Another fact"`)
	m.command("/memory undo")
	if len(savedMemories(t, root)) != 1 {
		t.Fatal("undo did not remove newly saved memory")
	}
}

func TestMemoryBusySaveDoesNotWriteAndCompletionAllowsText(t *testing.T) {
	isolateMemory(t)
	m := memoryModel(t.TempDir())
	m.state = stRunning
	m.command(`/memory save --literal "Not yet"`)
	if len(savedMemories(t, m.wsRoot)) != 0 {
		t.Fatal("active run changed memory")
	}
	if !commandTakesArgument("/memory") || lookupCommand("/memorize") != nil || !runsImmediate("/memory save --literal text") {
		t.Fatal("memory command cannot accept text or reject active writes")
	}
	m.state = stDone
	m.input.SetValue("/memo")
	m.testUpdate(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.memories.lastSaved.ID != "" {
		t.Fatal("completion saved memory")
	}
}

func TestMemoryFormsRejectWorkspaceChanges(t *testing.T) {
	for _, action := range []string{"memory-edit", "memory-delete"} {
		t.Run(action, func(t *testing.T) {
			isolateMemory(t)
			first, second := t.TempDir(), t.TempDir()
			m := memoryModel(first)
			m.command(`/memory save --literal "Keep this global preference"`)
			m.command("/memory")
			entry := m.memories.entries[0]
			m.memoryTableAction("memory-details", entry.ID)
			m.memoryDetailAction(action)
			m.wsRoot = second
			err := m.applySubmission(m.form.dialog, map[string]string{"text": "Incorrect preference"})
			if err == nil || !strings.Contains(err.Error(), "workspace changed") {
				t.Fatalf("stale form accepted changed workspace: %v", err)
			}
			for _, root := range []string{first, second} {
				entries := savedMemories(t, root)
				if len(entries) != 1 || entries[0].Scope != memory.User || entries[0].Text != entry.Text || entries[0].Revision != entry.Revision {
					t.Fatalf("stale form changed memory: %+v", entries)
				}
			}
		})
	}
}

func TestMemoryDetailsRejectWorkspaceChanges(t *testing.T) {
	isolateMemory(t)
	m := memoryModel(t.TempDir())
	m.command(`/memory save --literal "Keep this global preference"`)
	m.command("/memory")
	m.memoryTableAction("memory-details", m.memories.entries[0].ID)
	m.wsRoot = t.TempDir()
	m.memoryDetailAction("memory-edit")
	if m.form.apply != nil || m.chrome.DialogSnapshot(m.chrome.DialogID()).Title != "Memory context changed" {
		t.Fatal("stale detail opened edit against a different workspace")
	}
}

func TestMemoryUIUsesConfiguredStoreDirectory(t *testing.T) {
	isolateMemory(t)
	root, directory := t.TempDir(), filepath.Join(t.TempDir(), "memory")
	m := memoryModel(root)
	m.baseEnv.MemoryDir = directory
	m.command(`/memory save --literal "Use the configured store"`)
	reopened := memoryModel(root)
	reopened.baseEnv.MemoryDir = directory
	reopened.command("/memory")
	if len(reopened.memories.entries) != 1 || reopened.memories.entries[0].Text != "Use the configured store" {
		t.Fatal("UI ignored the recall store override")
	}
	if len(savedMemories(t, root)) != 0 {
		t.Fatal("UI wrote the default store despite an override")
	}
	reopened.memoryTableAction("memory-details", reopened.memories.entries[0].ID)
	reopened.memoryDetailAction("memory-edit")
	reopened.baseEnv.MemoryDir = t.TempDir()
	err := reopened.applySubmission(reopened.form.dialog, map[string]string{"text": "Wrong store"})
	if err == nil {
		t.Fatal("stale edit accepted changed memory directory")
	}
}
