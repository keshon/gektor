package runner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/memory"
)

type memoryClient struct {
	requests []llm.ChatRequest
	search   bool
	save     bool
}

func recalledText(messages []llm.Message) string {
	var text strings.Builder
	for _, msg := range messages {
		if msg.Runtime == llm.RuntimeRecalledMemory {
			text.WriteString(msg.Content)
		}
	}
	return text.String()
}

func TestMemoryEditConflictCanBeRefreshedWithoutCreatingDuplicate(t *testing.T) {
	first := &seqClient{}
	env := testEnv(t, first, nil)
	store, err := memory.Open(env.MemoryDir)
	if err != nil {
		t.Fatal(err)
	}
	entry, _, err := store.Add(t.Context(), "", memory.Input{Scope: memory.User, Text: "Account tag is violet."})
	if err != nil {
		t.Fatal(err)
	}
	entry, err = store.Update(t.Context(), "", entry.ID, entry.Revision, memory.Input{Scope: memory.User, Text: "Account tag is violet in the example project."})
	if err != nil {
		t.Fatal(err)
	}
	replacement := "Account tag is indigo. " + strings.Repeat("界", 557)
	state := filepath.Join(t.TempDir(), conversation.SnapshotFile)
	call := func(id, tool string, fields map[string]any) llm.ChatResponse {
		t.Helper()
		args, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: id, Name: tool, Arguments: args},
		}}}
	}
	load := func() conversation.Snapshot {
		t.Helper()
		saved, err := conversation.Load(state)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	output := func(history []llm.Message, id string) llm.Message {
		t.Helper()
		for _, msg := range history {
			if msg.Role == llm.RoleTool && msg.ToolCallID == id {
				return msg
			}
		}
		t.Fatalf("no result for %q", id)
		return llm.Message{}
	}

	first.steps = []llm.ChatResponse{
		call("conflict", "memory_update", map[string]any{"id": entry.ID, "revision": 3, "text": replacement}),
		call("literal", "memory_search", map[string]any{"query": "example account"}),
		call("duplicate", "memory_save", map[string]any{"text": replacement}),
		budgetSay("Paused"),
	}
	session, err := New(Config{Env: env, Task: "Correct the account tag", StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	_, err = session.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	saved := load()
	if recall := recalledText(saved.History); !strings.Contains(recall, entry.ID) || !strings.Contains(recall, `"revision":2`) {
		t.Fatal("automatic recall omitted the current revision")
	}
	if conflict := output(saved.History, "conflict"); !strings.Contains(conflict.Content, "Current revision for "+entry.ID+": 2") ||
		!strings.Contains(conflict.Content, `{"id":"`+entry.ID+`"}`) {
		t.Fatalf("conflict did not direct the agent to the exact entry: %q", conflict.Content)
	}
	if literal := output(saved.History, "literal"); !strings.Contains(literal.Content, `"total":0`) {
		t.Fatalf("fixture query should miss: %q", literal.Content)
	}
	if duplicate := output(saved.History, "duplicate"); duplicate.ToolFailed == nil || !*duplicate.ToolFailed ||
		!strings.Contains(duplicate.Content, entry.ID) {
		t.Fatalf("same-run fallback save was not blocked: %q", duplicate.Content)
	}
	before, after, _, err := agent.CompactFile(state, 1)
	if err != nil || after >= before {
		t.Fatalf("fixture compaction: %d → %d, %v", before, after, err)
	}
	saved = load()

	env.Client = &seqClient{steps: []llm.ChatResponse{
		call("reopened-duplicate", "memory_save", map[string]any{"text": replacement}),
		call("exact", "memory_search", map[string]any{"id": entry.ID}),
		call("retry", "memory_update", map[string]any{"id": entry.ID, "revision": 2, "text": replacement}),
		budgetSay("Corrected"),
	}}
	reopened, err := New(Config{Env: env, StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	_, err = reopened.Continue(t.Context(), saved.Context(), "Continue the account tag edit")
	if err != nil {
		t.Fatal(err)
	}
	history := load().History
	if duplicate := output(history, "reopened-duplicate"); duplicate.ToolFailed == nil || !*duplicate.ToolFailed ||
		!strings.Contains(duplicate.Content, entry.ID) {
		t.Fatalf("reopened fallback save was not blocked: %q", duplicate.Content)
	}
	if exact := output(history, "exact"); !strings.Contains(exact.Content, entry.ID) || !strings.Contains(exact.Content, `"revision":2`) ||
		!strings.Contains(exact.Content, `"total":1`) {
		t.Fatalf("exact refresh did not return the current entry: %q", exact.Content)
	}
	if retry := output(history, "retry"); retry.ToolFailed == nil || *retry.ToolFailed || !strings.Contains(retry.Content, `"revision":3`) {
		t.Fatalf("corrected revision or longer text failed: %q", retry.Content)
	}
	rows, err := store.List(t.Context(), "", "")
	if err != nil || len(rows) != 1 || rows[0].ID != entry.ID || rows[0].Text != replacement || rows[0].Revision != 3 {
		t.Fatalf("expected one corrected entry: %+v, %v", rows, err)
	}
}

func (c *memoryClient) Chat(_ context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	c.requests = append(c.requests, request)
	message := llm.Message{Role: llm.RoleAssistant, Content: "done"}
	if c.search && len(c.requests) == 1 {
		message.Content = ""
		message.ToolCalls = []llm.ToolCall{{ID: "recall", Name: "memory_search", Arguments: json.RawMessage(`{}`)}}
	}
	if c.save && len(c.requests) == 1 {
		message.Content = ""
		message.ToolCalls = []llm.ToolCall{{ID: "remember", Name: "memory_save", Arguments: json.RawMessage(`{"text":"Use pnpm in Gektor."}`)}}
	}
	return llm.ChatResponse{Message: message}, nil
}

func TestAgentSavesGlobalMemoryWithSourceInActAndPlan(t *testing.T) {
	for _, mode := range []struct {
		name string
		plan bool
	}{{"act", false}, {"plan", true}} {
		t.Run(mode.name, func(t *testing.T) {
			client := &memoryClient{save: true}
			env := testEnv(t, client, nil)
			env.MemoryDir = t.TempDir()
			source := filepath.Join(t.TempDir(), "state.json")
			session, err := New(Config{Env: env, Task: "Remember the package manager", StateFile: source, Plan: mode.plan})
			if err != nil {
				t.Fatal(err)
			}
			_, err = session.Run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			store, err := memory.OpenExisting(env.MemoryDir)
			if err != nil || store == nil {
				t.Fatalf("memory_save did not open the library: %v", err)
			}
			rows, err := store.List(t.Context(), "", "")
			if err != nil || len(rows) != 1 || rows[0].Text != "Use pnpm in Gektor." || rows[0].SourceSession != source || rows[0].SourceMessage != "remember" {
				t.Fatalf("unexpected saved memory: %+v, %v", rows, err)
			}
		})
	}
}

func TestFollowUpRanksMemoryUsingTheNewRequest(t *testing.T) {
	client := &memoryClient{}
	env := testEnv(t, client, nil)
	store, err := memory.Open(env.MemoryDir)
	if err != nil {
		t.Fatal(err)
	}
	fact := "The ledger uses a JSON snapshot for reconciliation."
	for _, text := range []string{fact, "Use yellow.", "Use orange.", "Use purple.", "Use green.", "Use blue."} {
		_, _, err = store.Add(t.Context(), "", memory.Input{Scope: memory.User, Text: text})
		if err != nil {
			t.Fatal(err)
		}
	}
	sess, err := New(Config{Env: env, Task: "Say hello", StateFile: filepath.Join(t.TempDir(), "state.json")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = sess.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := conversation.Load(sess.cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sess.Continue(t.Context(), snapshot.History, "Explain the ledger reconciliation.")
	if err != nil {
		t.Fatal(err)
	}
	first, next := client.requests[0], client.requests[1]
	if strings.Contains(recalledText(first.Messages), fact) || !strings.Contains(recalledText(next.Messages), fact) {
		t.Fatal("recall did not follow the current user request")
	}
	if len(next.Messages) <= len(first.Messages) || !reflect.DeepEqual(first.Messages, next.Messages[:len(first.Messages)]) ||
		!reflect.DeepEqual(first.Tools, next.Tools) {
		t.Fatal("new recall changed the previously sent prefix")
	}
}

func TestNewMemoryAppendsAndCompactReopenRecallsCurrentVersions(t *testing.T) {
	client := &memoryClient{}
	env := testEnv(t, client, nil)
	store, err := memory.Open(env.MemoryDir)
	if err != nil {
		t.Fatal(err)
	}
	add := func(text string) memory.Entry {
		t.Helper()
		entry, _, err := store.Add(t.Context(), "", memory.Input{Scope: memory.User, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	edited := add("The release checklist uses YAML.")
	deleted := add("Reports use green labels.")
	state := filepath.Join(t.TempDir(), conversation.SnapshotFile)
	session, err := New(Config{Env: env, Task: "Start the release checklist", StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	load := func() conversation.Snapshot {
		t.Helper()
		saved, err := conversation.Load(state)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}

	added := add("The checklist also needs a build receipt.")
	if _, err := session.Continue(t.Context(), load().Context(), "Continue the checklist"); err != nil {
		t.Fatal(err)
	}
	first, next := client.requests[0], client.requests[1]
	if len(next.Messages) <= len(first.Messages) || !reflect.DeepEqual(first.Messages, next.Messages[:len(first.Messages)]) ||
		!reflect.DeepEqual(first.Tools, next.Tools) || !strings.Contains(recalledText(next.Messages[len(first.Messages):]), added.Text) {
		t.Fatal("added memory did not extend the existing request prefix")
	}

	updated, err := store.Update(t.Context(), "", edited.ID, edited.Revision, memory.Input{Scope: memory.User, Text: "The release checklist uses TOML."})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "", deleted.ID, deleted.Revision); err != nil {
		t.Fatal(err)
	}
	before, after, compacted, err := agent.CompactFile(state, 1)
	if err != nil || after >= before || recalledText(compacted) != "" {
		t.Fatalf("compaction did not drop old recall notices: %d -> %d, %v", before, after, err)
	}

	reopened, err := New(Config{Env: env, StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Continue(t.Context(), load().Context(), "Check the release checklist"); err != nil {
		t.Fatal(err)
	}
	request := client.requests[2]
	for _, msg := range request.Messages {
		if strings.Contains(msg.Content, edited.Text) || strings.Contains(msg.Content, deleted.Text) {
			t.Fatal("reopen replayed a superseded memory")
		}
	}
	if recall := recalledText(request.Messages); !strings.Contains(recall, updated.Text) || !strings.Contains(recall, added.Text) {
		t.Fatal("reopen did not restore current recall")
	}
}

func TestMemoryPersistsRefreshesAndSharesAcrossSessions(t *testing.T) {
	directory := t.TempDir()
	client := &memoryClient{search: true}
	env := testEnv(t, client, nil)
	env.MemoryDir = directory
	other := testEnv(t, &memoryClient{}, nil)
	other.MemoryDir = directory
	store, err := memory.Open(directory)
	if err != nil {
		t.Fatal(err)
	}

	shared, _, err := store.Add(t.Context(), env.WS.Root(), memory.Input{Scope: memory.User, Text: "Prefer short replies."})
	if err != nil {
		t.Fatal(err)
	}
	project, _, err := store.Add(t.Context(), env.WS.Root(), memory.Input{Scope: memory.User, Text: "Project Alpha uses pnpm."})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.Add(t.Context(), other.WS.Root(), memory.Input{Scope: memory.User, Text: "Project Beta uses cargo."})
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "state.json")
	session, err := New(Config{Env: env, Task: "Say done", StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	_, err = session.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first := client.requests[len(client.requests)-1]
	if text := recalledText(first.Messages); !strings.Contains(text, project.Text) || !strings.Contains(text, shared.Text) || !strings.Contains(text, "Project Beta") {
		t.Fatal("initial global memory is incomplete")
	}
	foundSection := false
	for _, section := range session.Report().Prompt.Sections {
		if section.Name == "memory" && section.Bytes > 0 {
			foundSection = true
		}
	}
	if !foundSection {
		t.Fatal("memory missing from context accounting")
	}
	saved, err := conversation.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	secondClient := &memoryClient{}
	other.Client = secondClient
	second, err := New(Config{Env: other})
	if err != nil {
		t.Fatal(err)
	}
	_, err = second.Continue(t.Context(), saved.Context(), "Say done")
	if err != nil {
		t.Fatal(err)
	}
	if text := recalledText(secondClient.requests[0].Messages); !strings.Contains(text, "Project Beta uses cargo.") || !strings.Contains(text, shared.Text) || !strings.Contains(text, project.Text) {
		t.Fatal("new project lost applicable memory")
	}

	stableClient := &memoryClient{}
	env.Client = stableClient
	stable, err := New(Config{Env: env, StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stable.Resume(t.Context(), saved.Context(), "Keep going"); err != nil {
		t.Fatal(err)
	}
	projected := stableClient.requests[0].Messages
	if len(projected) < len(first.Messages) || !reflect.DeepEqual(first.Messages, projected[:len(first.Messages)]) {
		t.Fatal("unchanged search broke the resumed prefix")
	}
	saved, err = conversation.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := store.Update(t.Context(), env.WS.Root(), project.ID, project.Revision, memory.Input{Scope: memory.User, Text: "Project Alpha uses bun."})
	if err != nil {
		t.Fatal(err)
	}
	followupClient := &memoryClient{}
	env.Client = followupClient
	followup, err := New(Config{Env: env, StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	_, err = followup.Resume(t.Context(), saved.Context(), "Say done")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(recalledText(followupClient.requests[0].Messages), updated.Text) {
		t.Fatal("edit not recalled on next turn")
	}
	for _, msg := range followupClient.requests[0].Messages {
		if strings.Contains(msg.Content, project.Text) {
			t.Fatal("old search result resurrected edited memory")
		}
	}
	archived, err := conversation.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	keptSearch := false
	for _, msg := range archived.History {
		if msg.Role == llm.RoleTool && msg.ToolCallID == "recall" && strings.Contains(msg.Content, project.Text) {
			keptSearch = true
		}
	}
	if !keptSearch {
		t.Fatal("request projection altered archived search evidence")
	}
	err = store.Delete(t.Context(), env.WS.Root(), updated.ID, updated.Revision)
	if err != nil {
		t.Fatal(err)
	}
	err = store.Delete(t.Context(), env.WS.Root(), shared.ID, shared.Revision)
	if err != nil {
		t.Fatal(err)
	}
	lastClient := &memoryClient{}
	env.Client = lastClient
	last, err := New(Config{Env: env})
	if err != nil {
		t.Fatal(err)
	}
	_, err = last.Continue(t.Context(), saved.Context(), "Say done")
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range lastClient.requests[0].Messages {
		if strings.Contains(msg.Content, "Project Alpha") || strings.Contains(msg.Content, shared.Text) {
			t.Fatal("deleted memory resurrected")
		}
	}
	// Projection must not erase the original archived evidence.
	if !strings.Contains(recalledText(saved.History), project.Text) {
		t.Fatal("archive memory was mutated")
	}
}

func TestMemorySearchAllowedInPlan(t *testing.T) {
	client := &memoryClient{search: true}
	env := testEnv(t, client, nil)
	env.MemoryDir = t.TempDir()
	session, err := New(Config{Env: env, Task: "Look up saved facts", Plan: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = session.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range session.Report().RecentTools {
		if result.Name == "memory_search" && result.Status != "success" {
			t.Fatalf("read-only memory lookup blocked: %+v", result)
		}
	}
	if len(client.requests) != 2 {
		t.Fatal("lookup not executed")
	}
}
