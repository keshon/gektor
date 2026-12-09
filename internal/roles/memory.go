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
	directory := e.MemoryDir
	var err error
	if directory == "" {
		directory, err = memory.DefaultDir()
		if err != nil {
			return e.memoryUnavailable(err)
		}
	}
	store, err := memory.OpenExisting(directory)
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
