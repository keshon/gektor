package roles

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/memory"
)

// Each turn takes one snapshot of selected facts and current revisions.
func (e Env) memoryContext() agent.MemoryRecall {
	store, err := e.memoryStore()
	if err != nil {
		return e.memoryUnavailable(err)
	}
	if store == nil {
		return agent.MemoryRecall{}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	query := e.MemoryQuery + " " + filepath.Base(e.WS.Root())
	snapshot, err := store.Recall(ctx, query, memory.DefaultBudget)
	if err != nil {
		return e.memoryUnavailable(err)
	}
	recall := agent.MemoryRecall{Revisions: snapshot.Revisions}
	if snapshot.Text != "" {
		for _, entry := range snapshot.Entries {
			recall.Entries = append(recall.Entries, agent.RecalledFact{ID: entry.ID, Text: entry.Text, Revision: entry.Revision})
		}
	}
	return recall
}

func (e Env) memoryUnavailable(err error) agent.MemoryRecall {
	if e.OnLocal != nil {
		e.OnLocal(fmt.Sprintf("Persistent memory unavailable: %v", err))
	}
	return agent.MemoryRecall{}
}

func (e Env) memoryStore() (*memory.Store, error) {
	directory := e.MemoryDir
	if directory == "" {
		path, err := memory.DefaultDir()
		if err != nil {
			return nil, err
		}
		directory = path
	}
	return memory.OpenExisting(directory)
}

// MemoryEditor retains one revision-checked inverse for an operator launch.
type MemoryEditor struct {
	env  Env
	undo func(context.Context) error
}

func (e Env) NewMemoryEditor() *MemoryEditor { return &MemoryEditor{env: e} }

func (m *MemoryEditor) Apply(ctx context.Context, action, id, text string, revision int64) (any, error) {
	e := m.env
	root := e.WS.Root()
	if action == "undo" {
		if m.undo == nil {
			return nil, fmt.Errorf("nothing to undo")
		}
		if err := m.undo(ctx); err != nil {
			return nil, err
		}
		m.undo = nil
	} else if action != "" {
		dir := e.MemoryDir
		if dir == "" {
			var err error
			dir, err = memory.DefaultDir()
			if err != nil {
				return nil, err
			}
		}
		store, err := memory.Open(dir)
		if err != nil {
			return nil, err
		}
		switch action {
		case "save":
			row, created, err := store.Add(ctx, root, memory.Input{Scope: memory.User, Text: text})
			if err != nil {
				return nil, err
			}
			if !created {
				return nil, fmt.Errorf("memory already exists")
			}
			m.undo = func(ctx context.Context) error { return store.Delete(ctx, root, row.ID, row.Revision) }
		case "edit", "delete":
			rows, err := store.List(ctx, root, "")
			if err != nil {
				return nil, err
			}
			var old memory.Input
			for _, row := range rows {
				if row.ID == id && row.Revision == revision {
					old = memory.Input{Scope: row.Scope, Text: row.Text, SourceSession: row.SourceSession, SourceMessage: row.SourceMessage}
					break
				}
			}
			if old.Scope == "" {
				return nil, memory.ErrConflict
			}
			if action == "delete" {
				if err := store.Delete(ctx, root, id, revision); err != nil {
					return nil, err
				}
				m.undo = func(ctx context.Context) error { _, _, err := store.Add(ctx, root, old); return err }
			} else {
				next := old
				next.Text = text
				row, err := store.Update(ctx, root, id, revision, next)
				if err != nil {
					return nil, err
				}
				m.undo = func(ctx context.Context) error { _, err := store.Update(ctx, root, id, row.Revision, old); return err }
			}
		default:
			return nil, fmt.Errorf("unknown memory action")
		}
	}
	rows, err := e.MemoryEntries(ctx, "")
	return map[string]any{"entries": rows, "limit": memory.MaxTextRunes, "canUndo": m.undo != nil}, err
}

// MemoryEntries lists visible facts without creating a store or changing recall.
func (e Env) MemoryEntries(ctx context.Context, query string) ([]memory.Entry, error) {
	store, err := e.memoryStore()
	if err != nil || store == nil {
		return []memory.Entry{}, err
	}
	return store.List(ctx, e.WS.Root(), query)
}
