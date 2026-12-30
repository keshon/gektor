package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/memory"
)

func TestUpdateRejectsStaleRevision(t *testing.T) {
	directory := t.TempDir()
	store, err := memory.Open(directory)
	if err != nil {
		t.Fatal(err)
	}
	entry, _, err := store.Add(t.Context(), "", memory.Input{Scope: memory.User, Text: "Use npm."})
	if err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]any{"id": entry.ID, "revision": entry.Revision, "text": "Use pnpm."})
	if err != nil {
		t.Fatal(err)
	}
	tool := Update{Directory: directory}
	result, err := tool.Run(t.Context(), args)
	if err != nil || !strings.Contains(result, "Use pnpm.") || !strings.Contains(result, `"revision":2`) {
		t.Fatalf("update failed: %s %v", result, err)
	}
	_, err = tool.Run(t.Context(), args)
	if !errors.Is(err, memory.ErrConflict) || !strings.Contains(err.Error(), `{"id":"`+entry.ID+`"}`) ||
		!strings.Contains(err.Error(), "Current revision for "+entry.ID+": 2") {
		t.Fatalf("stale update returned %v", err)
	}
}

func TestSaveDeduplicatesAndRejectsLongEntries(t *testing.T) {
	dir := t.TempDir()
	tool := Save{Directory: dir, SourceSession: "source"}
	for _, expected := range []bool{true, false} {
		result, err := tool.Run(t.Context(), json.RawMessage(`{"text":"Use pnpm in GEKTOR."}`))
		if err != nil {
			t.Fatal(err)
		}
		var saved struct{ Created bool }
		err = json.Unmarshal([]byte(result), &saved)
		if err != nil || saved.Created != expected {
			t.Fatalf("unexpected save receipt: %s", result)
		}
	}
	target := fmt.Sprintf("%d characters", memoryTextTarget)
	if memoryTextTarget <= 0 || memoryTextTarget >= memory.MaxTextRunes {
		t.Fatal("model guidance must leave headroom")
	}
	for _, schema := range []json.RawMessage{tool.Schema(), (Update{}).Schema()} {
		if !strings.Contains(string(schema), target) || strings.Contains(string(schema), "maxLength") {
			t.Fatalf("expected a soft target below the storage limit: %s", schema)
		}
	}
	atLimit, err := json.Marshal(map[string]string{"text": strings.Repeat("界", memory.MaxTextRunes)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = tool.Run(t.Context(), atLimit)
	if err != nil {
		t.Fatalf("agent-facing guidance blocked the accepted limit: %v", err)
	}
	long, err := json.Marshal(map[string]string{"text": strings.Repeat("界", memory.MaxTextRunes+1)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tool.Run(t.Context(), long); err == nil || !strings.Contains(err.Error(), target) {
		t.Fatalf("expected retry guidance with headroom, got %v", err)
	}
}

func TestSearchPagesAndPreservesWholeEntries(t *testing.T) {
	directory, project, other := t.TempDir(), t.TempDir(), t.TempDir()
	store, err := memory.Open(directory)
	if err != nil {
		t.Fatal(err)
	}

	text := strings.Repeat("\x01", memory.MaxTextRunes)
	for _, in := range []memory.Input{{Scope: memory.User, Text: text}, {Scope: memory.User, Text: "visible global fact"}} {
		_, _, err = store.Add(t.Context(), project, in)
		if err != nil {
			t.Fatal(err)
		}
	}
	_, _, err = store.Add(t.Context(), other, memory.Input{Scope: memory.Project, Text: "unrelated project fact"})
	if err != nil {
		t.Fatal(err)
	}
	tool := &Tool{Directory: directory}
	result, err := tool.Run(t.Context(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Entries []recalledEntry `json:"entries"`
		Total   int             `json:"total"`
		Next    int             `json:"next_offset"`
	}
	err = json.Unmarshal([]byte(result), &page)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Next == 0 || len(page.Entries) == 0 || page.Entries[0].Text != text || utf8.RuneCountInString(result) > searchBudget {
		t.Fatalf("invalid bounded page: total=%d next=%d", page.Total, page.Next)
	}
	if strings.Contains(result, "unrelated project") {
		t.Fatal("project leaked")
	}
	filtered, err := tool.Run(t.Context(), json.RawMessage(`{"query":"VISIBLE"}`))
	if err != nil || !strings.Contains(filtered, "visible global fact") || strings.Contains(filtered, "unrelated project") {
		t.Fatal(filtered, err)
	}
}

func TestSearchAbsentStoreAndCancellationDoNotCreateStorage(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "absent")
	tool := &Tool{Directory: directory}
	result, err := tool.Run(t.Context(), json.RawMessage(`{}`))
	if err != nil || !strings.Contains(result, `"total":0`) {
		t.Fatal(result, err)
	}
	if _, err = os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("lookup created storage", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = tool.Run(ctx, json.RawMessage(`{}`))
	if err != context.Canceled {
		t.Fatal("ignored cancellation", err)
	}
}

func TestSearchByIDKeepsProjectMemoryOutOfGlobalTools(t *testing.T) {
	dir, project := t.TempDir(), t.TempDir()
	store, err := memory.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, _, err := store.Add(t.Context(), project, memory.Input{Scope: memory.Project, Text: "Private project note."})
	if err != nil {
		t.Fatal(err)
	}
	tool := &Tool{Directory: dir}
	result, err := tool.Run(t.Context(), json.RawMessage(`{"id":"`+entry.ID+`"}`))
	if err != nil || !strings.Contains(result, `"total":0`) || strings.Contains(result, entry.Text) {
		t.Fatalf("global lookup exposed project memory: %s %v", result, err)
	}
}
