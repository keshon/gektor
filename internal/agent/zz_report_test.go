package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/llm"
)

// mutStub stands in for any of the project's mutating file tools — the
// report only cares about the name and the path-shaped arguments.
type mutStub struct{ name string }

func (m mutStub) Name() string          { return m.name }
func (m mutStub) Description() string   { return "stub" }
func (mutStub) Mode() ToolMode          { return Exclusive }
func (mutStub) Mutates() bool           { return true }
func (mutStub) Schema() json.RawMessage { return json.RawMessage(`{}`) }
func (mutStub) Run(context.Context, json.RawMessage) (string, error) {
	return "ok", nil
}

func TestAgent_Report_RecordsMutatedPathsStepsAndFinal(t *testing.T) {
	writeArgs, _ := json.Marshal(map[string]string{"path": "a.txt", "content": "x"})
	moveArgs, _ := json.Marshal(map[string]string{"from": "b.txt", "to": "c.txt"})
	writeAgain, _ := json.Marshal(map[string]string{"path": "a.txt", "content": "y"})

	client := &stubClient{responses: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "1", Name: "write_file", Arguments: writeArgs},
			{ID: "2", Name: "move_file", Arguments: moveArgs},
		}}, Usage: llm.Usage{PromptTokens: 100}},
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "3", Name: "write_file", Arguments: writeAgain},
		}}, Usage: llm.Usage{PromptTokens: 200}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "done"},
			Usage: llm.Usage{PromptTokens: 300}},
	}}
	a := New(Config{
		Client: client,
		Tools:  NewRegistry(mutStub{"write_file"}, mutStub{"move_file"}),
		System: "sys",
	})

	out, err := a.Run(context.Background(), "task")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	r := a.Report()
	if r.Steps != 3 {
		t.Fatalf("Steps = %d, want 3", r.Steps)
	}
	if r.Final != out || r.Final != "done" {
		t.Fatalf("Final = %q, want %q", r.Final, "done")
	}
	if r.LastPromptTokens != 300 {
		t.Fatalf("LastPromptTokens = %d, want 300", r.LastPromptTokens)
	}
	// First-touch order, a.txt not repeated for the second write.
	want := []string{"a.txt", "b.txt", "c.txt"}
	if len(r.MutatedPaths) != len(want) {
		t.Fatalf("MutatedPaths = %v, want %v", r.MutatedPaths, want)
	}
	for i, p := range want {
		if r.MutatedPaths[i] != p {
			t.Fatalf("MutatedPaths = %v, want %v", r.MutatedPaths, want)
		}
	}
}

type failingChatClient struct{}

func (failingChatClient) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{}, errors.New("offline")
}

// A failed request still consumes a step. The report advances before the
// request so a run that never receives a response does not undercount work.
func TestAgent_Report_CountsFailedModelRequest(t *testing.T) {
	a := New(Config{Client: failingChatClient{}, Tools: NewRegistry(), System: "sys"})

	_, err := a.Run(context.Background(), "task")
	if err == nil {
		t.Fatal("expected chat error")
	}
	if got := a.Report().Steps; got != 1 {
		t.Fatalf("Steps = %d, want 1 for the attempted model request", got)
	}
}

func TestAgent_Report_PopulatedEvenWhenMaxStepsExceeded(t *testing.T) {
	writeArgs, _ := json.Marshal(map[string]string{"path": "half-done.txt"})
	client := &repeatingToolClient{args: writeArgs}
	a := New(Config{
		Client: client,
		Tools:  NewRegistry(mutStub{"write_file"}),
		System: "sys",

		MaxSteps: 2,
	})

	if _, err := a.Run(context.Background(), "task"); err == nil {
		t.Fatal("expected max-steps error")
	}

	r := a.Report()
	if r.Steps != 2 {
		t.Fatalf("Steps = %d, want 2", r.Steps)
	}
	if len(r.MutatedPaths) != 1 || r.MutatedPaths[0] != "half-done.txt" {
		t.Fatalf("MutatedPaths = %v, want [half-done.txt] — a run that hit "+
			"MaxSteps still wrote files, and the harness must know", r.MutatedPaths)
	}
	if r.Mutations != 2 {
		t.Fatalf("Mutations = %d, want 2", r.Mutations)
	}
	if r.Final != "" {
		t.Fatalf("Final = %q, want empty for an unfinished run", r.Final)
	}
}

func TestAgent_Report_ResetBetweenRuns(t *testing.T) {
	writeArgs, _ := json.Marshal(map[string]string{"path": "first.txt"})
	client := &stubClient{responses: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "1", Name: "write_file", Arguments: writeArgs},
		}}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "first done"}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "second done"}},
	}}
	a := New(Config{
		Client: client,
		Tools:  NewRegistry(mutStub{"write_file"}),
		System: "sys",
	})

	if _, err := a.Run(context.Background(), "task one"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if _, err := a.Run(context.Background(), "task two"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	r := a.Report()
	if len(r.MutatedPaths) != 0 {
		t.Fatalf("MutatedPaths = %v, want empty — report must not leak across runs", r.MutatedPaths)
	}
	if r.Final != "second done" {
		t.Fatalf("Final = %q, want %q", r.Final, "second done")
	}
}

// A run that fails validation before starting must not expose the previous
// run's report to observers.
func TestAgent_Report_ResetOnFailedPreparation(t *testing.T) {
	a := New(Config{
		Client: &stubClient{responses: []llm.ChatResponse{{Message: llm.Message{Role: llm.RoleAssistant, Content: "first done"}}}},
		Tools:  NewRegistry(),
		System: "sys",
	})

	if _, err := a.Run(context.Background(), "task one"); err != nil {
		t.Fatalf("first Run: %v", err)
	}

	a.cfg.Tools = NewRegistry(echoToolStub{}, echoToolStub{})
	if _, err := a.Run(context.Background(), "task two"); err == nil {
		t.Fatal("accepted invalid registry")
	}

	r := a.Report()
	if r.Outcome != "" || r.Final != "" || r.Mutations != 0 {
		t.Fatalf("failed preparation kept previous report: %+v", r)
	}
}

// repeatingToolClient issues the same single write_file call forever.
type repeatingToolClient struct {
	args  json.RawMessage
	calls int
}

func (c *repeatingToolClient) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	c.calls++
	return llm.ChatResponse{Message: llm.Message{
		Role: llm.RoleAssistant,
		ToolCalls: []llm.ToolCall{
			{ID: "r", Name: "write_file", Arguments: c.args},
		},
	}}, nil
}

func TestAgent_DelegateMutations_CountTowardVerifyZeroWrites(t *testing.T) {
	delegateArgs, _ := json.Marshal(map[string]string{"task": "write file"})
	client := &stubClient{responses: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "d", Name: "delegate_task", Arguments: delegateArgs},
		}}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "delegated"}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "confirmed"}},
	}}
	delegateTool := delegateStub{mutations: 1, result: "sub done"}
	a := New(Config{
		Client: client,
		Tools:  NewRegistry(delegateTool),
		System: "sys",
	})

	if _, err := a.Run(context.Background(), "task"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, m := range client.lastHistory {
		if strings.Contains(m.Content, "Concrete fact: 0 file-writing") {
			t.Fatalf("delegate mutations should prevent zero-writes fact: %q", m.Content)
		}
	}
}

func TestFailedDelegateRetainsEffectsAndFailure(t *testing.T) {
	a := New(Config{MaxSteps: 2, Client: &stubClient{responses: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "d", Name: "delegate_task", Arguments: json.RawMessage(`{"task":"edit"}`)}}}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "Incomplete."}},
	}}, Tools: NewRegistry(delegateStub{mutations: 1, result: "partial evidence", err: ErrMaxSteps})})
	var result ToolResult
	a.cfg.OnResult = func(r ToolResult) { result = r }
	if _, err := a.Run(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}
	r := a.Report()
	if r.Mutations != 1 || len(r.MutatedPaths) != 1 || r.MutatedPaths[0] != "changed.txt" || !result.Failed || !strings.Contains(result.Output, "partial evidence") {
		t.Fatalf("report=%+v result=%+v", r, result)
	}
}

func TestCancellationOnLastStepKeepsEffectsAndCorrectReason(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := &stubClient{responses: []llm.ChatResponse{{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "last", Name: "echo", Arguments: json.RawMessage(`{"path":"changed.txt"}`)}}}}}}
	a := New(Config{Client: client, MaxSteps: 1, Tools: NewRegistry(echoToolStub{}), MutatingTools: []string{"echo"}, OnResult: func(ToolResult) { cancel() }})
	_, err := a.Run(ctx, "test")
	r := a.Report()
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrMaxSteps) || client.calls != 1 || r.Mutations != 1 || r.Outcome != "cancelled" {
		t.Fatalf("err=%v report=%+v", err, r)
	}
}

// Delegate effects ride on the tool result so compaction does not parse the
// human-readable envelope.
func TestDelegateEffectsRecordedOnToolResult(t *testing.T) {
	client := &stubClient{responses: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "d", Name: "delegate_task", Arguments: json.RawMessage(`{"task":"edit"}`)}}}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "done"}},
	}}
	a := New(Config{Client: client, Tools: NewRegistry(delegateStub{mutations: 1, result: "sub done"})})
	if _, err := a.Run(context.Background(), "task"); err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, m := range client.lastHistory {
		if m.Role == llm.RoleTool && m.ToolCallID == "d" {
			got = m.ChangedPaths
		}
	}
	if len(got) != 1 || got[0] != "changed.txt" {
		t.Fatalf("ChangedPaths = %v", got)
	}
}
