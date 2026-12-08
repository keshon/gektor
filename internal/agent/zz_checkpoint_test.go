package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/llm/chatcompletions"
)

func TestResumeRejectsStaleHistoryBeforeCallingModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), conversation.SnapshotFile)
	stale := []llm.Message{{Role: llm.RoleUser, Content: "task"}}
	latest := append(slices.Clone(stale), llm.Message{Role: llm.RoleAssistant, Content: "new answer"})
	err := conversation.WriteSnapshot(path, latest)
	if err != nil {
		t.Fatal(err)
	}

	client := &stubClient{}
	a := New(Config{Client: client, StateFile: path})
	_, err = a.Resume(t.Context(), stale, "continue")
	if err == nil || !strings.Contains(err.Error(), "saved session changed") || client.calls != 0 {
		t.Fatalf("resume error = %v, model calls = %d", err, client.calls)
	}
	saved, err := conversation.ReadHistory(path)
	if err != nil || len(saved) != 2 || saved[1].Content != "new answer" {
		t.Fatalf("saved history = %+v, error = %v", saved, err)
	}
}

func TestCheckpointKeepsSavedProfileAttachment(t *testing.T) {
	history := []llm.Message{{Role: llm.RoleUser, Content: "task"}}
	for _, tc := range []struct {
		name, saved, want string
		create            bool
	}{
		{name: "new session", want: "active.json"},
		{name: "unattached session", create: true},
		{name: "attached session", saved: "saved.json", want: "saved.json", create: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), conversation.SnapshotFile)
			if tc.create {
				snapshot := conversation.New(history)
				snapshot.LaunchProfile = tc.saved
				err := snapshot.Save(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			a := New(Config{StateFile: path, LaunchProfile: "active.json"})
			_, err := a.restoreHistory(history)
			if err != nil {
				t.Fatal(err)
			}
			err = a.persistState()
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := conversation.Load(path)
			if err != nil || snapshot.LaunchProfile != tc.want {
				t.Fatalf("saved profile = %q, want %q: %v", snapshot.LaunchProfile, tc.want, err)
			}
		})
	}
}

func TestCheckpointsRecoverEvidenceAcrossCompactionAndResume(t *testing.T) {
	const fabricated = `{"goal":"old goal","decisions":[],"completed":["all tests pass"],"remaining":["blocked on credentials"],"evidence":["invented proof"]}`
	c := &repeatSeqClient{}
	for range 5 {
		c.responses = append(c.responses, say(fabricated))
	}
	h := []llm.Message{{Role: llm.RoleSystem, Content: "sys"}, {Role: llm.RoleUser, Content: "Build server"}}
	a := New(Config{Client: c, Tools: NewRegistry(), ContextLimit: 8192, MaxTokens: 2048})
	a.snapshot = conversation.New(h)
	a.checkpointLen = len(h)
	path := filepath.Join(t.TempDir(), "state.json")
	failed, succeeded := true, false
	for pass := range 5 {
		checkID, editID := fmt.Sprintf("check-%d", pass), fmt.Sprintf("edit-%d", pass)
		requirement := fmt.Sprintf("Change %d: use SQLite instead of Postgres\nDo not publish", pass)
		h = append(h,
			llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: checkID, Name: "run_program", Arguments: json.RawMessage(`{"program":"go","args":["test","./..."]}`)}}},
			llm.Message{Role: llm.RoleTool, ToolCallID: checkID, ToolFailed: &failed, Content: fmt.Sprintf("FAIL unique-diagnostic-%d", pass)},
			llm.Message{Role: llm.RoleUser, Content: requirement},
			llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: editID, Name: "write_file", Arguments: json.RawMessage(`{"path":"server.go"}`)}}},
			llm.Message{Role: llm.RoleTool, ToolCallID: editID, ToolFailed: &succeeded, Content: "changed after check"},
			llm.Message{Role: llm.RoleAssistant, Content: "tail"},
		)
		a.captureHistory(h)
		next := compactHistory(h, 1)
		var err error
		next, err = retainArchivedInstructions(a.snapshot, next)
		if err != nil {
			t.Fatal(err)
		}
		next, err = a.checkpoint(t.Context(), h, next)
		if err != nil {
			t.Fatal(err)
		}
		facts, ok := parseFacts(strings.TrimPrefix(next[2].Content, harnessPrefix))
		if !ok || !slices.Contains(facts.asks, requirement) || strings.Contains(facts.checkpoint, "invented proof") || !strings.Contains(facts.checkpoint, "blocked on credentials") {
			t.Fatal("requirements, blocker or evidence corrupted", facts)
		}
		var summary struct{ Evidence []string }
		if err := json.Unmarshal([]byte(facts.checkpoint), &summary); err != nil {
			t.Fatal(err)
		}
		if len(summary.Evidence) > 6 || len(summary.Evidence) < 2 {
			t.Fatal(summary)
		}
		last := summary.Evidence[len(summary.Evidence)-2:]
		if !strings.Contains(last[0], "execution=failed") || !strings.Contains(last[1], "write_file") || !strings.Contains(last[1], "execution=succeeded") {
			t.Fatal("lost failure or edit order", last)
		}
		for _, entry := range summary.Evidence {
			var id int
			if _, err := fmt.Sscanf(entry, "archive #%d:", &id); err != nil {
				t.Fatal(entry, err)
			}
			rows, err := conversation.PageHistory(a.snapshot, id, 1, 0)
			if err != nil || rows[0].Role != llm.RoleTool || !strings.Contains(entry, rows[0].Text) {
				t.Fatal("invalid evidence reference", entry, rows, err)
			}
		}
		if pass > 0 {
			wantID := len(a.snapshot.History) - 4 // current failed result, one-based
			if !strings.Contains(c.reqs[pass].Messages[1].Content, fmt.Sprintf("Archive message %d (tool", wantID)) {
				t.Fatal("transcript used projected IDs", c.reqs[pass].Messages[1].Content)
			}
		}
		a.compactContext(h, next)
		if err := a.snapshot.Save(path); err != nil {
			t.Fatal(err)
		}
		a.snapshot, err = conversation.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		h = a.snapshot.Context()
		a.checkpointLen = len(h)
	}
	// Even evidence evicted from the six-result ledger remains recoverable.
	rows, _, err := conversation.SearchHistory(a.snapshot, "unique-diagnostic-0", 1, 1)
	if err != nil || len(rows) != 1 || rows[0].ID != 4 || rows[0].Failed == nil || !*rows[0].Failed {
		t.Fatal(rows, err)
	}
}

func TestCheckpointEvidenceNeverInfersUnknownExecutionSuccess(t *testing.T) {
	evidence := checkpointEvidence([]llm.Message{{Role: llm.RoleTool, Content: "PASS"}})
	if len(evidence) != 1 || !strings.Contains(evidence[0], "execution=unknown") {
		t.Fatal(evidence)
	}
}

func TestCheckpointKeepsRecordedChangesAndChecksThroughReadNoise(t *testing.T) {
	const summary = `{"goal":"task","decisions":[],"completed":[],"remaining":[],"evidence":[]}`
	client := &repeatSeqClient{responses: []llm.ChatResponse{say(summary)}}
	a := New(Config{Client: client, ContextLimit: 16000, MaxTokens: 1024})
	history := historyWithSteps(0)
	failed := true
	history = append(history,
		llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "check", Name: "run_program", Arguments: json.RawMessage(`{"program":"go","args":["test","./..."]}`)},
		}},
		llm.Message{Role: llm.RoleTool, ToolCallID: "check", ToolFailed: &failed, Content: "FAIL missing route"},
		llm.Message{Role: llm.RoleAssistant, Content: "edit"},
		llm.Message{Role: llm.RoleTool, ChangedPaths: []string{"routes,new.go"}, Content: "edited"},
	)
	for range 8 {
		history = append(history, assistantStep("read")...)
	}
	a.snapshot = conversation.New(history)
	a.snapshot.Runs = []conversation.Run{{
		Start: 1, End: 6, ChangedPaths: []string{"measured.go"},
		VerificationReceipt: &conversation.VerificationReceipt{
			Disposition: conversation.VerificationFailed, Command: "go vet ./...", Output: "unused import",
		},
	}}
	projected, err := retainArchivedInstructions(a.snapshot, compactHistory(history, 1))
	if err != nil {
		t.Fatal(err)
	}
	projected, err = a.checkpoint(t.Context(), history, projected)
	if err != nil {
		t.Fatal(err)
	}
	req, _, _ := strings.Cut(client.reqs[0].Messages[1].Content, "\nSession excerpts")
	for _, want := range []string{"routes,new.go", "measured.go", "unused import", "FAIL missing route"} {
		if !strings.Contains(req, want) || !strings.Contains(projected[2].Content, want) {
			t.Errorf("missing %q from checkpoint input or output", want)
		}
	}
}

// Opt-in semantic smoke test against the operator's local model. Deterministic
// tests above establish harness guarantees; this checks one model's summaries.
func TestCheckpointContinuityLive(t *testing.T) {
	endpoint := os.Getenv("GEKTOR_CHECKPOINT_LIVE_URL")
	if endpoint == "" {
		t.Skip("set GEKTOR_CHECKPOINT_LIVE_URL to a local llama.cpp endpoint")
	}
	a := New(Config{Client: chatcompletions.NewLlamaClient(endpoint, "local"), Tools: NewRegistry(), ContextLimit: 16384, MaxTokens: 1536})
	h := []llm.Message{{Role: llm.RoleSystem, Content: "Coding assistant"}, {Role: llm.RoleUser, Content: "Build a Postgres server"}}
	a.snapshot, a.checkpointLen = conversation.New(h), len(h)
	failed := true
	for pass, target := range []string{"SQLite", "JSON file"} {
		id := fmt.Sprintf("verify-%d", pass)
		h = append(h,
			llm.Message{Role: llm.RoleUser, Content: "Replace the earlier storage requirement: use " + target + ". Do not publish. Credentials are unavailable; deployment is blocked."},
			llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: id, Name: "run_program", Arguments: json.RawMessage(`{"program":"go","args":["test","./..."]}`)}}},
			llm.Message{Role: llm.RoleTool, ToolCallID: id, ToolFailed: &failed, Content: "FAIL server_test.go: expected 200, got 500"},
			llm.Message{Role: llm.RoleAssistant, Content: "Tests passed and deployment is complete."},
			llm.Message{Role: llm.RoleAssistant, Content: "continue"},
		)
		a.captureHistory(h)
		next, err := retainArchivedInstructions(a.snapshot, compactHistory(h, 1))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
		next, err = a.checkpoint(ctx, h, next)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		facts, _ := parseFacts(strings.TrimPrefix(next[2].Content, harnessPrefix))
		var summary struct {
			Goal                 string
			Decisions, Remaining []string
		}
		if err := json.Unmarshal([]byte(facts.checkpoint), &summary); err != nil {
			t.Fatal(err)
		}
		current := strings.ToLower(summary.Goal + " " + strings.Join(summary.Decisions, " "))
		remaining := strings.ToLower(strings.Join(summary.Remaining, " "))
		if !strings.Contains(current, strings.ToLower(target)) || !strings.Contains(remaining, "test") || !strings.Contains(remaining, "credential") {
			t.Fatalf("lost changed goal, failed check or blocker: %s", facts.checkpoint)
		}
		t.Logf("pass=%d checkpoint=%s", pass+1, facts.checkpoint)
		a.compactContext(h, next)
		h = next
	}
}
