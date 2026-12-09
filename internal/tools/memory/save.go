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

type Save struct {
	Directory, SourceSession string
	Edits                    *PendingEdits
}

func (Save) Name() string         { return "memory_save" }
func (Save) Mode() agent.ToolMode { return agent.Exclusive }
func (Save) Description() string {
	return "Save one concise durable fact. Never save secrets, transient state, or guesses. Use memory_update for corrections, including after a conflict. Report what was saved."
}
func (Save) Schema() json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{"text":{"type":"string","minLength":1,"maxLength":%d}},"required":["text"],"additionalProperties":false}`, memory.MaxTextRunes))
}

func (t Save) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct{ Text string }
	err := json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || utf8.RuneCountInString(in.Text) > memory.MaxTextRunes {
		return "", fmt.Errorf("memory text must contain 1–%d characters", memory.MaxTextRunes)
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	err = t.Edits.checkSave(t.SourceSession, in.Text)
	if err != nil {
		return "", err
	}
	directory := t.Directory
	if directory == "" {
		directory, err = memory.DefaultDir()
		if err != nil {
			return "", err
		}
	}
	store, err := memory.Open(directory)
	if err != nil {
		return "", err
	}
	entry, created, err := store.Add(ctx, "", memory.Input{
		Scope: memory.User, Text: in.Text, SourceSession: t.SourceSession, SourceMessage: agent.ToolCallID(ctx),
	})
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(struct {
		ID       string `json:"id"`
		Text     string `json:"text"`
		Revision int64  `json:"revision"`
		Created  bool   `json:"created"`
	}{entry.ID, entry.Text, entry.Revision, created})
	return string(data), err
}
