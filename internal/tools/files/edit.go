package files

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/prompts"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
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

// Patch applies exact replacements to one existing file.
type Patch struct{ WS *workspace.Workspace }

func (Patch) Name() string         { return "patch_file" }
func (Patch) Mode() agent.ToolMode { return agent.Exclusive }
func (Patch) Mutates() bool        { return true }
func (Patch) NudgeAdvice(situation string) string {
	return fileWriteAdvice(situation)
}

func fileWriteAdvice(situation string) string {
	if situation == agent.NudgeTruncated {
		return prompts.WriteHint
	}
	return ""
}
func (Patch) Description() string {
	return "Batch exact replacements in one file using edits. Each old_content must match once in the original file without overlap. For one edit, top-level old_content and new_content also work."
}

func (Patch) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"path": {"type": "string"},
			"old_content": {"type":"string"},
			"new_content": {"type":"string"},
			"edits": {"type":"array","minItems":1,"items":{
				"type":"object",
				"properties":{"old_content":{"type":"string"},"new_content":{"type":"string"}},
				"required":["old_content","new_content"],"additionalProperties":false
			}}
		},
		"required": ["path"],
		"additionalProperties": false
	}`)
}

type patchEdit struct {
	old, replacement string
}

type patchRequest struct {
	path  string
	edits []patchEdit
	batch bool
}

type patchInput struct {
	Old *string `json:"old_content"`
	New *string `json:"new_content"`
}

func parsePatch(args json.RawMessage) (patchRequest, error) {
	var in struct {
		patchInput
		Path  string          `json:"path"`
		Edits json.RawMessage `json:"edits"`
	}
	err := agent.RejectUnknownFields(args, "path", "old_content", "new_content", "edits")
	if err != nil {
		return patchRequest{}, err
	}
	err = json.Unmarshal(args, &in)
	if err != nil {
		return patchRequest{}, fmt.Errorf("bad arguments: %w", err)
	}

	req := patchRequest{path: in.Path, batch: len(in.Edits) > 0}
	inputs := []patchInput{in.patchInput}
	if req.batch {
		if in.Old != nil || in.New != nil {
			return patchRequest{}, fmt.Errorf("provide edits or a single old_content/new_content pair")
		}
		var entries []json.RawMessage
		err = json.Unmarshal(in.Edits, &entries)
		if err != nil || len(entries) == 0 {
			return patchRequest{}, fmt.Errorf("edits must be a non-empty array")
		}
		inputs = make([]patchInput, len(entries))
		for i, entry := range entries {
			err = agent.RejectUnknownFields(entry, "old_content", "new_content")
			if err == nil {
				err = json.Unmarshal(entry, &inputs[i])
			}
			if err != nil {
				return patchRequest{}, fmt.Errorf("edit %d: %w", i+1, err)
			}
		}
	}

	var newBytes int
	for i, input := range inputs {
		if input.Old == nil || input.New == nil {
			return patchRequest{}, fmt.Errorf("edit %d requires old_content and new_content", i+1)
		}
		old, _ := normalizeContent([]byte(*input.Old))
		replacement, _ := normalizeContent([]byte(*input.New))
		err = guardEdit("patch_file", *input.Old, *input.New)
		if err == nil {
			err = guardEdit("patch_file", old, replacement)
		}
		if err != nil {
			return patchRequest{}, fmt.Errorf("edit %d: %w", i+1, err)
		}
		newBytes += len(*input.New)
		if newBytes > writeMaxBytes {
			return patchRequest{}, fmt.Errorf("patch_file: combined new_content exceeds write cap %d bytes", writeMaxBytes)
		}
		req.edits = append(req.edits, patchEdit{old: old, replacement: replacement})
	}
	return req, nil
}

type patchSpan struct {
	start, end, number int
	replacement        string
}

type patchPlan struct {
	before, after string
	spans         []patchSpan
	summaries     []string
}

// plan resolves every match against the original text before preparing a write.
func (r patchRequest) plan(content string) (patchPlan, error) {
	plan := patchPlan{before: content}
	for i, edit := range r.edits {
		start, err := patchMatch(r.path, content, edit.old)
		if err != nil {
			if r.batch {
				return patchPlan{}, fmt.Errorf("edit %d: %w", i+1, err)
			}
			return patchPlan{}, err
		}
		span := patchSpan{start: start, end: start + len(edit.old), number: i + 1, replacement: edit.replacement}
		plan.spans = append(plan.spans, span)

		line := strings.Count(content[:start], "\n") + 1
		oldBreaks := strings.Count(edit.old, "\n")
		endLine := line + oldBreaks
		if strings.HasSuffix(edit.old, "\n") {
			endLine--
		}
		summary := fmt.Sprintf("edited lines %d-%d", line, endLine)
		if r.batch {
			summary = fmt.Sprintf("Edit %d: original lines %d-%d", i+1, line, endLine)
		}
		if delta := strings.Count(edit.replacement, "\n") - oldBreaks; delta != 0 {
			summary += fmt.Sprintf("; line numbers below the edit shifted by %+d", delta)
		}
		plan.summaries = append(plan.summaries, summary)
	}
	slices.SortFunc(plan.spans, func(a, b patchSpan) int { return a.start - b.start })

	var after strings.Builder
	end := 0
	for i, span := range plan.spans {
		if span.start < end {
			return patchPlan{}, fmt.Errorf("edits %d and %d overlap in %s; file unchanged", plan.spans[i-1].number, span.number, r.path)
		}
		after.WriteString(content[end:span.start])
		after.WriteString(span.replacement)
		end = span.end
	}
	after.WriteString(content[end:])
	plan.after = after.String()
	if plan.before == plan.after {
		return patchPlan{}, fmt.Errorf("edits leave %s unchanged", r.path)
	}
	return plan, nil
}

func patchMatch(path, content, old string) (int, error) {
	count := strings.Count(content, old)
	if count == 0 {
		return 0, fmt.Errorf("old_content not found in %s; the file was not changed. Read the current file and copy an exact block, including whitespace", path)
	}
	if count > 1 {
		var lines []string
		for pos := 0; len(lines) < 5; {
			at := strings.Index(content[pos:], old)
			if at < 0 {
				break
			}
			at += pos
			lines = append(lines, fmt.Sprint(1+strings.Count(content[:at], "\n")))
			pos = at + len(old)
		}
		return 0, fmt.Errorf("old_content appears %d times in %s at starting lines %s (up to 5 shown); file unchanged. Read around the intended match with offset/limit and include enough surrounding text to make old_content unique", count, path, strings.Join(lines, ", "))
	}
	return strings.Index(content, old), nil
}

func (t Patch) Run(ctx context.Context, args json.RawMessage) (string, error) {
	in, err := parsePatch(args)
	if err != nil {
		return "", err
	}
	full, err := t.WS.Resolve(in.path)
	if err != nil {
		return "", err
	}
	return withPathLock(full, func() (string, error) {
		data, err := t.WS.ReadFile(full)
		if err != nil {
			return "", err
		}
		err = refuseUTF16("patch_file", in.path, data)
		if err != nil {
			return "", err
		}
		content, ending := normalizeContent(data)
		plan, err := in.plan(content)
		if err != nil {
			return "", err
		}
		encoded := denormalize(plan.after, ending)
		if strings.HasPrefix(string(data), "\xef\xbb\xbf") {
			encoded = "\xef\xbb\xbf" + encoded
		}
		err = t.WS.WriteFile(full, []byte(encoded), 0o644)
		if err != nil {
			return "", err
		}

		diff := plan.diff(in.path)
		if store := tooloutput.FromContext(ctx); store != nil {
			diff = store.Limit(diff, 3000)
		}
		summary := strings.Join(plan.summaries, "\n")
		if in.batch {
			summary = fmt.Sprintf("applied %d edits to %s\n%s", len(plan.spans), in.path, summary)
		}
		return "ok: " + summary + "\n" + diff, nil
	})
}
