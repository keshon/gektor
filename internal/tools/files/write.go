package files

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/workspace"
)

type Write struct{ WS *workspace.Workspace }

func (Write) Name() string         { return "write_file" }
func (Write) Mode() agent.ToolMode { return agent.Exclusive }
func (Write) Mutates() bool        { return true }
func (Write) NudgeAdvice(situation string) string {
	return fileWriteAdvice(situation)
}
func (Write) Description() string {
	return "Write a text file and create parent directories. For writes too large for one response, write the head and append with patch_file."
}
func (Write) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path": {"type": "string"},
			"content": {"type": "string"}
		},
		"required": ["path", "content"]
	}`)
}

func (t Write) Run(_ context.Context, args json.RawMessage) (string, error) {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	if err := agent.RejectUnknownFields(args, "path", "content"); err != nil {
		return "", err
	}
	full, err := t.WS.Resolve(in.Path)
	if err != nil {
		return "", err
	}
	if err := guardWriteSize("write_file", in.Content); err != nil {
		return "", err
	}
	if err := t.WS.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return "", err
	}
	res, err := withPathLock(full, func() (string, error) {
		if err := t.WS.WriteFile(full, []byte(in.Content), 0o644); err != nil {
			return "", err
		}
		return fmt.Sprintf("wrote %s (%d bytes)", in.Path, len(in.Content)), nil
	})
	if err != nil {
		return "", err
	}
	return res, nil
}

func fileWriteAdvice(situation string) string {
	if situation == agent.NudgeTruncated {
		return prompts.WriteHint
	}
	return ""
}
