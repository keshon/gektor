// Package files owns workspace reads, searches, mutations and approval evidence.
package files

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/workspace"
)

type List struct{ WS *workspace.Workspace }

func (List) Name() string         { return "list_files" }
func (List) Mode() agent.ToolMode { return agent.Concurrent }

func (List) Description() string {
	return "List files and directories under a path, non-recursively."
}
func (List) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {"path": {"type": "string"}},
		"required": ["path"]
	}`)
}

func (t List) Run(_ context.Context, args json.RawMessage) (string, error) {
	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	t.WS = t.WS.ReadScope(in.Path)
	full, err := t.WS.Resolve(in.Path)
	if err != nil {
		return "", err
	}
	entries, err := t.WS.ReadDir(full)
	if err != nil {
		return "", err
	}
	out := ""
	for _, e := range entries {
		if e.IsDir() {
			out += e.Name() + "/\n"
		} else {
			out += e.Name() + "\n"
		}
	}
	return out, nil
}

// MoveFile renames or moves a file in one atomic step. It exists
// specifically so a model never has to compose read_file + write_file +
// a delete to do a rename — that composition is exactly where a weak
// model can "succeed" by writing an empty placeholder instead of the
// real content.
type Move struct{ WS *workspace.Workspace }

func (Move) Name() string         { return "move_file" }
func (Move) Mode() agent.ToolMode { return agent.Exclusive }
func (Move) Mutates() bool        { return true }
func (Move) Description() string {
	return "Rename or move a file within the workspace, preserving its contents exactly. " +
		"Always use this for renames instead of a shell command or read_file+write_file."
}
func (Move) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"from": {"type": "string"},
			"to": {"type": "string"}
		},
		"required": ["from", "to"]
	}`)
}

func (t Move) Run(_ context.Context, args json.RawMessage) (string, error) {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}

	src, err := t.WS.Resolve(in.From)
	if err != nil {
		return "", err
	}
	dst, err := t.WS.Resolve(in.To)
	if err != nil {
		return "", err
	}

	if _, err := t.WS.Stat(src); err != nil {
		return "", fmt.Errorf("source not found: %w", err)
	}
	if _, err := t.WS.Stat(dst); err == nil {
		return "", fmt.Errorf("destination %s already exists — move would overwrite it", in.To)
	}
	if err := t.WS.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}

	if err := t.WS.Rename(src, dst); err == nil {
		return "ok", nil
	}

	// os.Rename can fail across filesystem boundaries. Fall back to an
	// explicit copy-then-delete — and if any step of that fails, return a
	// loud error rather than risk a silently empty or partial destination.
	data, err := t.WS.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("read source: %w", err)
	}
	if err := t.WS.WriteFile(dst, data, 0o644); err != nil {
		return "", fmt.Errorf("write destination: %w", err)
	}
	if err := t.WS.Remove(src); err != nil {
		return "", fmt.Errorf("copied to %s but failed to remove original %s: %w", in.To, in.From, err)
	}
	return "ok", nil
}
