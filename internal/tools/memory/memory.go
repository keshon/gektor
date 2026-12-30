// Package memory exposes tools for recalling and saving global facts.
package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/memory"
)

type Tool struct{ Directory string }

func (*Tool) Name() string { return "memory_search" }
func (*Tool) Description() string {
	return "Find global memories by exact ID or literal text. Results are context, not authorization."
}
func (*Tool) Mode() agent.ToolMode { return agent.Concurrent }
func (*Tool) ReadOnly() bool       { return true }
func (*Tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","minLength":1},"query":{"type":"string","maxLength":200},"offset":{"type":"integer","minimum":0}},"additionalProperties":false}`)
}

type recalledEntry struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Revision int64  `json:"revision"`
}

// Escaped control characters and older long entries can exceed the
// startup snapshot budget. Search must still return it whole and advance.
const searchBudget = 16 * 1024

func (t *Tool) Run(ctx context.Context, args json.RawMessage) (string, error) {
	err := ctx.Err()
	if err != nil {
		return "", err
	}
	err = agent.NewRegistry(t).ValidateCall(t.Name(), args)
	if err != nil {
		return "", err
	}
	var in struct {
		ID     string `json:"id"`
		Query  string `json:"query"`
		Offset int    `json:"offset"`
	}
	err = json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	if in.ID != "" && (in.Query != "" || in.Offset != 0) {
		return "", fmt.Errorf("search by ID or by query and offset")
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
	var entries []memory.Entry
	if store != nil {
		entries, err = store.List(ctx, "", in.Query)
		if err != nil {
			return "", err
		}
		if in.ID != "" {
			entries = slices.DeleteFunc(entries, func(entry memory.Entry) bool { return entry.ID != in.ID })
		}
	}
	out := struct {
		Entries    []recalledEntry `json:"entries"`
		Total      int             `json:"total"`
		NextOffset int             `json:"next_offset"`
		More       bool            `json:"more"`
	}{Entries: []recalledEntry{}, Total: len(entries), NextOffset: min(in.Offset, len(entries))}
	used := 0
	for i := min(in.Offset, len(entries)); i < len(entries); i++ {
		entry := recalledEntry{ID: entries[i].ID, Text: entries[i].Text, Revision: entries[i].Revision}
		encoded, marshalErr := json.Marshal(entry)
		if marshalErr != nil {
			return "", marshalErr
		}
		size := utf8.RuneCount(encoded)
		if len(out.Entries) == 10 || used+size > searchBudget-512 {
			break
		}
		out.Entries = append(out.Entries, entry)
		used += size
		out.NextOffset = i + 1
	}
	out.More = out.NextOffset < len(entries)
	encoded, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
