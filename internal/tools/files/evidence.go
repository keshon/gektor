package files

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"github.com/keshon/gektor/internal/workspace"
)

// Evidence is operator-only. It must not be appended to model history.
// Its snapshot covers the source (and rename destination), including absence.
type Evidence struct {
	Text     string
	versions map[string]string
}

// Preview returns a compact version of the same proposal shown in the inspector.
func (e Evidence) Preview() string {
	return capLines(e.Text, previewMaxLines)
}

func approvalVersion(ws *workspace.Workspace, path string) (string, []byte, error) {
	full, err := ws.Resolve(path)
	if err != nil {
		return "", nil, err
	}
	data, err := ws.ReadFile(full)
	if os.IsNotExist(err) {
		return "absent", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), data, nil
}

func (e Evidence) Current(ws *workspace.Workspace) bool {
	for path, version := range e.versions {
		current, _, err := approvalVersion(ws, path)
		if err != nil || current != version {
			return false
		}
	}
	return true
}

// Proposal builds the complete diff from the same bytes it fingerprints.
// Unsupported or unreadable proposals retain the ordinary bounded gate prompt.
func Proposal(ws *workspace.Workspace, tool string, args json.RawMessage) Evidence {
	e := Evidence{versions: map[string]string{}}
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		From    string `json:"from"`
		To      string `json:"to"`
	}
	if json.Unmarshal(args, &in) != nil {
		return Evidence{}
	}
	read := func(path string) (string, string, bool) {
		version, data, err := approvalVersion(ws, path)
		if err != nil || isUTF16(data) {
			return "", "", false
		}
		e.versions[path] = version
		text, _ := normalizeContent(data)
		return text, version, true
	}
	switch tool {
	case "patch_file":
		patch, err := parsePatch(args)
		if err != nil {
			return Evidence{}
		}
		before, version, ok := read(patch.path)
		if !ok || version == "absent" {
			return Evidence{}
		}
		plan, err := patch.plan(before)
		if err != nil {
			return Evidence{}
		}
		e.Text = plan.diff(patch.path)
	case "write_file":
		before, version, ok := read(in.Path)
		if !ok {
			return Evidence{}
		}
		after, _ := normalizeContent([]byte(in.Content))
		e.Text = unifiedDiff(in.Path, before, after)
		if before == after {
			if version == "absent" {
				e.Text = fmt.Sprintf("(new empty file: %s)", in.Path)
			} else {
				e.Text = "(identical to the file on disk — this write changes nothing)"
			}
		}
	case "move_file":
		_, version, ok := read(in.From)
		if !ok || version == "absent" {
			return Evidence{}
		}
		if _, _, ok := read(in.To); !ok {
			return Evidence{}
		}
		e.Text = previewMove(args)
	default:
		return Evidence{}
	}
	return e
}
