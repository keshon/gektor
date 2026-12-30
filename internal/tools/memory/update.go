package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/memory"
)

type Update struct {
	Directory string
	Edits     *PendingEdits
}

type updateInput struct {
	ID, Text string
	Revision int64
}

func (Update) Name() string         { return "memory_update" }
func (Update) Mode() agent.ToolMode { return agent.Exclusive }
func (Update) Description() string {
	return "Correct durable facts only. No secrets, guesses or transient state. On conflict, refresh by ID and retry."
}
func (Update) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"revision":{"type":"integer","minimum":1},"text":` + memoryTextSchema + `},"required":["id","revision","text"],"additionalProperties":false}`)
}

func (t Update) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in updateInput
	err := json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.ID == "" || in.Revision < 1 {
		return "", fmt.Errorf("provide the memory ID and current revision")
	}
	if in.Text == "" || utf8.RuneCountInString(in.Text) > memory.MaxTextRunes {
		return "", fmt.Errorf("use nonempty memory text of at most %d characters", memory.MaxTextRunes)
	}
	t.Edits.reject(in.ID, in.Text)
	directory := t.Directory
	if directory == "" {
		directory, err = memory.DefaultDir()
		if err != nil {
			return "", err
		}
	}
	store, err := memory.OpenExisting(directory)
	if err != nil {
		return "", err
	}
	if store == nil {
		return "", memory.ErrNotFound
	}
	entry, err := store.Update(ctx, "", in.ID, in.Revision, memory.Input{Scope: memory.User, Text: in.Text})
	if errors.Is(err, memory.ErrConflict) {
		return "", fmt.Errorf("%w\nCurrent revision for %s: %d. Call memory_search with {\"id\":%q} to read the current text. Then retry memory_update with the same ID and refreshed revision. Do not use memory_save for this edit", err, entry.ID, entry.Revision, entry.ID)
	}
	if err != nil {
		return "", err
	}
	t.Edits.resolve(in.ID)
	data, err := json.Marshal(recalledEntry{ID: entry.ID, Text: entry.Text, Revision: entry.Revision})
	return string(data), err
}
