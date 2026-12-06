package files

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/keshon/gektor/internal/workspace"
)

// previewMaxLines caps a preview: approval prompts share context with the
// work, so the evidence must stay small.
const previewMaxLines = 40

// Preview renders what a mutating call is about to do, for approval prompts.
// patch_file yields the unified diff the call would produce; write_file shows
// new-file size or a capped diff against the existing file; move_file shows the
// rename. Anything else (or unparseable args, missing files, UTF-16) returns
// "" — no preview beats a wrong one, and the gate still asks with the tool name
// and resource.
func Preview(ws *workspace.Workspace, tool string, args json.RawMessage) string {
	switch tool {
	case "patch_file":
		return previewPatch(ws, args)
	case "write_file":
		return previewWrite(ws, args)
	case "move_file":
		return previewMove(args)
	default:
		return ""
	}
}

func previewPatch(ws *workspace.Workspace, args json.RawMessage) string {
	in, err := parsePatch(args)
	if err != nil {
		return ""
	}
	full, err := ws.Resolve(in.path)
	if err != nil {
		return ""
	}
	data, err := ws.ReadFile(full)
	if err != nil {
		return ""
	}
	if isUTF16(data) {
		return ""
	}
	content, _ := normalizeContent(data)
	plan, err := in.plan(content)
	if err != nil {
		return fmt.Sprintf("(this patch would fail: %v)", err)
	}
	return capLines(plan.diff(in.path), previewMaxLines)
}

func previewWrite(ws *workspace.Workspace, args json.RawMessage) string {
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return ""
	}
	full, err := ws.Resolve(in.Path)
	if err != nil {
		return ""
	}
	old, err := ws.ReadFile(full)
	if err != nil {
		if !os.IsNotExist(err) {
			return ""
		}
		n := len(strings.Split(in.Content, "\n"))
		return fmt.Sprintf("(new file, %d lines)", n)
	}
	if isUTF16(old) {
		return ""
	}
	oldText, _ := normalizeContent(old)
	newText, _ := normalizeContent([]byte(in.Content))
	if oldText == newText {
		return "(identical to the file on disk — this write changes nothing)"
	}
	return capLines(unifiedDiff(in.Path, oldText, newText), previewMaxLines)
}

func previewMove(args json.RawMessage) string {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return ""
	}
	if in.From == "" || in.To == "" {
		return ""
	}
	return fmt.Sprintf("rename %s -> %s", in.From, in.To)
}

func capLines(s string, max int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= max {
		return s
	}
	return strings.Join(lines[:max], "\n") +
		fmt.Sprintf("\n... (%d more lines)", len(lines)-max)
}
