package history

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

func TestReadHistorySearchAndOriginalPaging(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	s := conversation.New([]llm.Message{{Role: llm.RoleUser, Content: "task"}, {Role: llm.RoleTool, Content: "verification FAILED"}, {Role: llm.RoleAssistant, Content: "failed to finish"}})
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	tool := Tool{Path: path}
	for _, input := range []string{`{"query":"failed","count":1}`, `{"start":2,"count":1}`, `{}`} {
		out, err := tool.Run(t.Context(), json.RawMessage(input))
		if err != nil || !json.Valid([]byte(out)) {
			t.Fatal(out, err)
		}
	}
	out, err := tool.Run(t.Context(), json.RawMessage(`{"query":"failed","count":1}`))
	if !strings.Contains(out, `"source":"saved_archive"`) {
		t.Fatal("archive source missing", out)
	}
	var result struct {
		Next     int                       `json:"next_start"`
		Messages []conversation.HistoryRow `json:"messages"`
	}
	if json.Unmarshal([]byte(out), &result) != nil || err != nil || result.Next != 3 || result.Messages[0].ID != 2 {
		t.Fatal(out, err)
	}
	if _, err := tool.Run(t.Context(), json.RawMessage(`{"query":"failed","offset":1}`)); err == nil {
		t.Fatal("accepted query with offset")
	}
}

func TestReadHistorySelectsOnlyOwnDelegateArchive(t *testing.T) {
	dir := t.TempDir()
	parent := filepath.Join(dir, "state.json")
	child := conversation.ChildStatePath(parent, "call-1")
	if err := conversation.New([]llm.Message{{Role: llm.RoleTool, ToolCallID: "check", Content: "exit_code: 1; actual failure"}}).Save(child); err != nil {
		t.Fatal(err)
	}
	tool := Tool{Path: parent}
	out, err := tool.Run(t.Context(), json.RawMessage(`{"delegate_call_id":"call-1","query":"actual failure"}`))
	if err != nil || !strings.Contains(out, "exit_code: 1") {
		t.Fatal(out, err)
	}
	for _, args := range []string{`{"delegate_call_id":"../state.json"}`, `{"delegate_call_id":"call-1","query":"failure","offset":1}`} {
		if out, err := tool.Run(t.Context(), json.RawMessage(args)); err == nil {
			t.Fatalf("unexpected archive access: %s", out)
		}
	}
	other := Tool{Path: filepath.Join(dir, "other.json")}
	if _, err := other.Run(t.Context(), json.RawMessage(`{"delegate_call_id":"call-1"}`)); err == nil {
		t.Fatal("read another parent's child")
	}
}

func TestCompactedArchiveKeepsEvidenceButOmitsMemory(t *testing.T) {
	root, ws := t.TempDir(), t.TempDir()
	path := filepath.Join(root, "saved", conversation.SnapshotFile)
	messages := []llm.Message{
		{Role: llm.RoleSystem, Content: "system"}, {Role: llm.RoleUser, Content: "task"},
		{Role: llm.RoleUser, Runtime: llm.RuntimeRecalledMemory, Content: "obsolete"},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c", Name: "memory_save", Arguments: json.RawMessage(`{"text":"obsolete"}`)}}},
		{Role: llm.RoleTool, ToolCallID: "c", Content: `{"id":"a","text":"obsolete","revision":1}`},
		{Role: llm.RoleTool, ToolCallID: "probe", Content: "report verified"},
		{Role: llm.RoleAssistant, Content: "done"},
	}
	s := conversation.New(messages)
	s.Workspace = ws
	s.Compact([]llm.Message{messages[0], messages[1], {Role: llm.RoleUser, Content: "summary"}, messages[6]})
	if err := s.Save(path); err != nil {
		t.Fatal(err)
	}
	out, err := (Tool{Path: path}).Run(t.Context(), json.RawMessage(`{"start":3}`))
	if err != nil || strings.Contains(out, "obsolete") || !strings.Contains(out, "report verified") || !strings.Contains(out, `"id":6`) || !strings.Contains(out, `"compacted":true`) {
		t.Fatal(out, err)
	}
	search := Search{Root: root, Workspace: ws, CurrentPath: filepath.Join(root, "current", conversation.SnapshotFile)}
	page, err := search.Run(t.Context(), json.RawMessage(`{"query":"obsolete"}`))
	if err != nil || !strings.Contains(page, `"matches":[]`) {
		t.Fatal(page, err)
	}
	matches, err := search.Find(t.Context(), Query{Query: "obsolete"})
	if err != nil || len(matches.Matches) != 3 {
		t.Fatal(matches, err)
	}
	saved, err := conversation.Load(path)
	if err != nil || !strings.Contains(saved.History[4].Content, "obsolete") {
		t.Fatal("lost original evidence", err)
	}
}
