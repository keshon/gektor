package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/memory"
)

type Update struct{ Directory string }

func (Update) Name() string         { return "memory_update" }
func (Update) Mode() agent.ToolMode { return agent.Exclusive }
func (Update) Description() string {
	return "Correct a saved fact with its ID and revision from memory_search. Keep it short and report the change."
}
func (Update) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"revision":{"type":"integer","minimum":1},"text":{"type":"string","maxLength":480}},"required":["id","revision","text"],"additionalProperties":false}`)
}

func (t Update) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ID, Text string
		Revision int64
	}
	err := json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.ID == "" || in.Revision < 1 || in.Text == "" || utf8.RuneCountInString(in.Text) > maxFactRunes {
		return "", fmt.Errorf("provide the memory ID, current revision, and a short fact")
	}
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
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(recalledEntry{ID: entry.ID, Text: entry.Text, Revision: entry.Revision})
	return string(data), err
}
