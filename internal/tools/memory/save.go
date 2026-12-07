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

type Save struct{ Directory, SourceSession string }

const maxFactRunes = 480

func (Save) Name() string         { return "memory_save" }
func (Save) Mode() agent.ToolMode { return agent.Exclusive }
func (Save) Description() string {
	return "Save one durable fact, decision, or preference for future sessions. Keep it short and name the project when relevant. Never save secrets, transient state, or unverified guesses. Report what you saved."
}
func (Save) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","minLength":1,"maxLength":480}},"required":["text"],"additionalProperties":false}`)
}

func (t Save) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct{ Text string }
	err := json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || utf8.RuneCountInString(in.Text) > maxFactRunes {
		return "", fmt.Errorf("memory must be a short fact of 1–480 characters")
	}
	if err = ctx.Err(); err != nil {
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
		ID      string `json:"id"`
		Text    string `json:"text"`
		Created bool   `json:"created"`
	}{entry.ID, entry.Text, created})
	return string(data), err
}
