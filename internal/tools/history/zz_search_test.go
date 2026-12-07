package history

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

func TestSearchSavedSessionsAndOpenMatch(t *testing.T) {
	root, workspace, other := t.TempDir(), t.TempDir(), t.TempDir()
	save := func(id, owner, text string, count int) string {
		t.Helper()
		messages := make([]llm.Message, count)
		for i := range messages {
			messages[i] = llm.Message{Role: llm.RoleUser, Content: text}
		}
		snapshot := conversation.New(messages)
		snapshot.Workspace = owner
		path := filepath.Join(root, id, conversation.SnapshotFile)
		err := snapshot.Save(path)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	current := save("current", workspace, "needle in this session", 1)
	save("other", other, "needle outside the project", 1)
	save("saved", workspace, "needle from the archive", 6)

	search := Search{Root: root, Workspace: workspace, CurrentPath: current}
	first, err := search.search(t.Context(), "needle", false, "", 1)
	if err != nil || len(first.Matches) != 5 || first.NextSessionID != "saved" || first.NextStart != 6 {
		t.Fatalf("unexpected first page: %+v, %v", first, err)
	}
	for _, match := range first.Matches {
		if match.SessionID != "saved" {
			t.Fatalf("unexpected session in workspace search: %+v", match)
		}
	}
	last, err := search.search(t.Context(), "needle", false, first.NextSessionID, first.NextStart)
	if err != nil || len(last.Matches) != 1 || last.Matches[0].ID != 6 || last.NextSessionID != "" {
		t.Fatalf("unexpected continuation: %+v, %v", last, err)
	}
	all, err := search.search(t.Context(), "needle", true, "", 1)
	if err != nil || len(all.Matches) == 0 || all.Matches[0].SessionID != "other" {
		t.Fatalf("explicit cross-workspace search failed: %+v, %v", all, err)
	}

	reader := Tool{Path: current, Root: root, Workspace: workspace}
	out, err := reader.Run(t.Context(), json.RawMessage(`{"session_id":"saved","start":6,"count":1}`))
	if err != nil || !strings.Contains(out, "needle from the archive") {
		t.Fatalf("cannot open match: %s, %v", out, err)
	}
	for _, input := range []string{`{"session_id":"other"}`, `{"session_id":"../saved","scope":"all"}`} {
		_, err = reader.Run(t.Context(), json.RawMessage(input))
		if err == nil {
			t.Fatalf("unexpectedly opened %s", input)
		}
	}
	out, err = reader.Run(t.Context(), json.RawMessage(`{"session_id":"other","scope":"all"}`))
	if err != nil || !strings.Contains(out, "needle outside the project") {
		t.Fatalf("explicit cross-workspace read failed: %s, %v", out, err)
	}
}
