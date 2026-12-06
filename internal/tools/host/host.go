// Package host exposes bounded host and executable discovery.
package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	commandrun "github.com/keshon/gektor/internal/tools/command"
	"github.com/keshon/gektor/internal/tools/ranking"
	"github.com/keshon/gektor/internal/workspace"
)

type catalog interface {
	Save() []conversation.Capability
}

type Tool struct {
	Capabilities catalog
	WS           *workspace.Workspace
	BrowserTools []string
}

func (Tool) Name() string         { return "system_info" }
func (Tool) Mode() agent.ToolMode { return agent.Concurrent }
func (Tool) Description() string {
	return "Inspect OS, hardware, environment, PATH executables, skills or browser setup. group=tools lists executables; use discover_capabilities for Agent tools. tools/skills support filter/offset/limit. Browser setup does not prove launch succeeds. Installs nothing."
}
func (Tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"group":{"type":"string","enum":["os","hardware","environment","tools","skills","browser"]},"filter":{"type":"string","description":"Skill query words match in any order, best matches first. PATH tool filenames use a case-insensitive substring."},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":100,"default":50}},"required":["group"],"additionalProperties":false}`)
}
func (t Tool) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		Group  string `json:"group"`
		Filter string `json:"filter"`
		Offset int    `json:"offset"`
		Limit  *int   `json:"limit"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	if err := agent.RejectUnknownFields(args, "group", "filter", "offset", "limit"); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	limit := 50
	if in.Limit != nil {
		limit = *in.Limit
	}
	if in.Offset < 0 || limit < 1 || limit > 100 {
		return "", fmt.Errorf("offset must be >= 0; limit must be 1–100")
	}
	if in.Group != "tools" && in.Group != "skills" && (in.Filter != "" || in.Offset != 0 || in.Limit != nil) {
		return "", fmt.Errorf("filter, offset and limit apply only to tools and skills")
	}
	var result any
	switch in.Group {
	case "skills":
		entries, discoveryErr := t.WS.Skills()
		matches := []workspace.Skill{}
		scores := map[string]int{}
		counts := map[string]int{"builtin": 0, "workspace": 0, "library": 0}
		for _, skill := range entries {
			score := ranking.Score(in.Filter, skill.ID, skill.Path, skill.Description)
			if score > 0 {
				matches = append(matches, skill)
				scores[skill.ID] = score
				counts[skill.SourceKind()]++
			}
		}

		sort.SliceStable(matches, func(i, j int) bool { return scores[matches[i].ID] > scores[matches[j].ID] })
		start := min(in.Offset, len(matches))
		end := start + min(limit, len(matches)-start)
		page := map[string]any{"skills": matches[start:end], "total": len(matches), "source_counts": counts, "more": end < len(matches)}
		if len(matches) == 0 {
			page["hint"] = "Try fewer words, or omit filter to list skills."
		}
		if discoveryErr != nil {
			page["warnings"] = strings.Split(discoveryErr.Error(), "\n")
		}
		if end < len(matches) {
			page["next_offset"] = end
		}
		result = page
	case "browser":
		result = t.browserInfo(ctx)
	case "environment":
		result = map[string]any{"workspace": t.WS.Root(), "shell": commandrun.ShellName(), "temp_dir": os.TempDir(), "path": filepath.SplitList(os.Getenv("PATH")), "pathext": os.Getenv("PATHEXT")}
	case "tools":
		entries, warnings, err := pathTools(ctx, t.WS.Root(), in.Filter)
		if err != nil {
			return "", err
		}
		start := min(in.Offset, len(entries))
		end := start + min(limit, len(entries)-start)
		page := map[string]any{"tools": entries[start:end], "total": len(entries), "more": end < len(entries), "warnings": warnings}
		if end < len(entries) {
			page["next_offset"] = end
		}
		result = page
	case "os", "hardware":
		result = hostInfo(ctx, in.Group, t.WS.Root())
	default:
		return "", fmt.Errorf("group must be os, hardware, environment, tools, skills or browser")
	}
	b, err := json.Marshal(result)
	return string(b), err
}
