package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/permission"
)

func TestAllPathResourcesAreAuthorizedBeforeMutation(t *testing.T) {
	runs := 0
	c := &repeatSeqClient{responses: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "move", Name: "required_tool", Arguments: json.RawMessage(`{"path":"source"}`)}}}}, say("blocked"),
	}}
	a := New(Config{Client: c, Tools: NewRegistry(requiredTool{&runs}), System: "sys",
		Paths:  fixedPathResolver{resources: []string{"source", "protected"}},
		Policy: permission.Policy{Rules: []permission.Rule{{Tool: "required_tool", Pattern: "protected", Effect: permission.Deny}}},
	})
	if _, err := a.Run(t.Context(), "task"); err != nil {
		t.Fatal(err)
	}
	if runs != 0 {
		t.Fatal("destination denial was ignored")
	}
}

func TestToolCallBudgetCapsBatchAndRemovesToolsFromClosingRequest(t *testing.T) {
	runs := 0
	calls := []llm.ToolCall{
		{ID: "one", Name: "required_tool", Arguments: json.RawMessage(`{"path":"one"}`)},
		{ID: "two", Name: "required_tool", Arguments: json.RawMessage(`{"path":"two"}`)},
	}
	client := &repeatSeqClient{responses: []llm.ChatResponse{
		{FinishReason: "tool_calls", Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: calls}},
		say("one check completed"),
	}}
	a := New(Config{Client: client, Tools: NewRegistry(requiredTool{&runs}), MaxToolCalls: 1})
	_, err := a.Run(t.Context(), "check")
	if err != nil || runs != 1 || len(client.reqs) != 2 || len(client.reqs[1].Tools) != 0 {
		t.Fatal("budget did not bound tool execution and the closing request", runs, len(client.reqs), err)
	}
}

type requiredTool struct{ runs *int }

func (requiredTool) Name() string        { return "required_tool" }
func (requiredTool) Description() string { return "test mutation" }
func (requiredTool) Mode() ToolMode      { return Exclusive }
func (requiredTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","minLength":1},"count":{"type":"integer","minimum":1}},"required":["path"],"additionalProperties":false}`)
}
func (t requiredTool) Run(context.Context, json.RawMessage) (string, error) {
	*t.runs++
	return "ok", nil
}

func TestRegistryRejectsInvalidInputsBeforeMutation(t *testing.T) {
	runs := 0
	registry := NewRegistry(requiredTool{&runs})
	for _, args := range []string{`{}`, `null`, `[]`, `{"path":4}`, `{"path":""}`, `{"path":"a","count":1.5}`, `{"path":"a","extra":1}`, `{"path":"cut`} {
		if _, err := registry.Run(t.Context(), "required_tool", json.RawMessage(args)); err == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	if runs != 0 {
		t.Fatal("invalid input executed")
	}
	if _, err := registry.Run(t.Context(), "required_tool", json.RawMessage(`{"path":"a","count":2}`)); err != nil || runs != 1 {
		t.Fatal(err, runs)
	}
}

func TestRejectedRawInputSurvivesWithoutFakeWireCall(t *testing.T) {
	const raw = `{"path":"notes.go","content":"unfinished`
	runs := 0
	c := &repeatSeqClient{responses: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "bad", Name: "required_tool", Arguments: json.RawMessage(raw)}, {ID: "good", Name: "required_tool", Arguments: json.RawMessage(`{"path":"ok"}`)}}}, FinishReason: "length"}, say("done"),
	}}
	path := filepath.Join(t.TempDir(), "state.json")
	var delivered []llm.Message
	a := New(Config{Client: c, Tools: NewRegistry(requiredTool{&runs}), System: "sys", StateFile: path, OnContext: func(m llm.Message) { delivered = append(delivered, m) }})
	if _, err := a.Run(t.Context(), "task"); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatal("valid sibling was lost or invalid input executed", runs)
	}
	for _, m := range c.reqs[1].Messages {
		for _, call := range m.ToolCalls {
			if call.ID == "bad" {
				t.Fatal("rejected call replayed to model")
			}
		}
		if m.ToolCallID == "bad" {
			t.Fatal("orphan tool result")
		}
	}
	if len(delivered) != 1 || delivered[0].Request != 2 || !strings.Contains(delivered[0].Content, raw) || !strings.Contains(delivered[0].Content, "not omitted") {
		t.Fatalf("wrong diagnostic delivery: %+v", delivered)
	}
	s, err := conversation.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	call := s.History[2].ToolCalls[0]
	if call.RawArguments != raw || call.InputError == "" || string(call.Arguments) != "null" {
		t.Fatalf("raw input lost: %+v", call)
	}
	found := false
	for _, m := range s.History {
		if m.Harness == "tool_input" {
			found = m.Request == 2
		}
	}
	if !found {
		t.Fatal("delivery metadata not persisted")
	}
}

func TestCompactRetainsEveryMultilineUserInstructionAcrossPasses(t *testing.T) {
	h := []llm.Message{{Role: llm.RoleSystem, Content: "sys"}, {Role: llm.RoleUser, Content: "task"}}
	var wants []string
	for i := 0; i < 12; i++ {
		text := fmt.Sprintf("request %d; preserve punctuation\nDO NOT touch private-%d", i, i)
		wants = append(wants, text)
		h = append(h, llm.Message{Role: llm.RoleAssistant, Content: "working"}, llm.Message{Role: llm.RoleUser, Content: text})
	}
	h = append(h, llm.Message{Role: llm.RoleAssistant, Content: "tail"})
	h = compactHistory(h, 1)
	h = append(h, llm.Message{Role: llm.RoleAssistant, Content: "new tail"})
	h = compactHistory(h, 1)
	facts, ok := parseFacts(strings.TrimPrefix(h[2].Content, harnessPrefix))
	if !ok || !reflect.DeepEqual(facts.asks, wants) {
		t.Fatalf("instructions lost: %#v", facts.asks)
	}
}

func TestScopedRulesArriveBeforeMutation(t *testing.T) {
	runs := 0
	c := &repeatSeqClient{responses: []llm.ChatResponse{
		stepOf(llm.ToolCall{ID: "first", Name: "required_tool", Arguments: json.RawMessage(`{"path":"nested/a.go"}`)}),
		stepOf(llm.ToolCall{ID: "retry", Name: "required_tool", Arguments: json.RawMessage(`{"path":"nested/a.go"}`)}), say("done"),
	}}
	a := New(Config{Client: c, Tools: NewRegistry(requiredTool{&runs}), Paths: fixedPathResolver{instructions: "Applies only to nested/: preserve exports"}, OnStep: func(step int, _ llm.Message) {
		if step == 1 && runs != 0 {
			t.Fatal("mutation happened before model received scoped rules")
		}
	}})
	if _, err := a.Run(t.Context(), "task"); err != nil {
		t.Fatal(err)
	}
	if runs != 1 || !strings.Contains(c.reqs[1].Messages[len(c.reqs[1].Messages)-1].Content, "preserve exports") {
		t.Fatal("scoped delivery failed", runs)
	}
}

func TestExhaustedCheckpointFallsBackToMechanicalProjection(t *testing.T) {
	h := longHistory(12, 200)
	h[3].Content = "Preserve exports"
	c := &repeatSeqClient{responses: []llm.ChatResponse{{
		FinishReason: "length",
		Message:      llm.Message{Reasoning: strings.Repeat("x", 7696)},
	}}}
	a := New(Config{Client: c, Tools: NewRegistry(), Summarize: true, ContextLimit: 4096, CompactKeepSteps: 2})
	st := &runState{}
	before := len(h)
	if !a.maybeCompact(t.Context(), &h, llm.Usage{PromptTokens: 4000}, st) || st.compactErr != nil || len(h) >= before {
		t.Fatalf("automatic compaction did not fall back: %v", st.compactErr)
	}
	facts, ok := parseFacts(strings.TrimPrefix(h[2].Content, harnessPrefix))
	if !ok || !slices.Contains(facts.asks, "Preserve exports") || facts.checkpoint != "" {
		t.Fatal("fallback projection lost the archived requirement or kept a partial summary", facts)
	}
}

type archiveHintStub struct{ readStub }

func (archiveHintStub) ArchiveHint() string { return "archive retrieval hint" }

func TestResumedCompactionPromptsArchiveRetrieval(t *testing.T) {
	h := compactHistory(longHistory(12, 200), 2)
	notice := h[2].Content
	a := New(Config{Tools: NewRegistry(archiveHintStub{readStub{name: "history_read"}})})
	req := a.modelRequest(h)
	if !strings.Contains(req.Messages[2].Content, "archive retrieval hint") || h[2].Content != notice {
		t.Fatal("archive retrieval guidance should appear only in the outgoing request")
	}
	a = New(Config{Tools: NewRegistry()})
	if a.modelRequest(h).Messages[2].Content != notice {
		t.Fatal("archive retrieval guidance appeared without the history tool")
	}
}

func TestCheckpointRejectionReportsCause(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response llm.ChatResponse
		want     string
	}{
		{"generation limit", llm.ChatResponse{FinishReason: "length", Message: llm.Message{Content: "partial", Reasoning: "thinking"}}, "2048-token generation limit before finishing (summary: 7 bytes, reasoning: 8 bytes)"},
		{"tool calls", stepOf(llm.ToolCall{ID: "unexpected", Name: "read_file"}), "1 tool calls instead of a JSON summary"},
		{"summary size", say(strings.Repeat("x", 12001)), "12000-byte limit (12001 bytes)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := longHistory(12, 200)
			original := append([]llm.Message(nil), h...)
			c := &repeatSeqClient{responses: []llm.ChatResponse{tc.response}}
			a := New(Config{Client: c, Tools: NewRegistry(), Summarize: true, ContextLimit: 4096, CompactKeepSteps: 2})
			_, err := a.checkpoint(t.Context(), h, compactHistory(h, 2))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected checkpoint result: %v", err)
			}
			if !reflect.DeepEqual(h, original) {
				t.Fatal("failed checkpoint changed the previous context")
			}
		})
	}
}

func TestCheckpointKeepsVerbatimRequirements(t *testing.T) {
	h := longHistory(12, 200)
	h[3].Content = "Keep А; Б\nDo not publish"
	c := &repeatSeqClient{responses: []llm.ChatResponse{say(`{"goal":"repair","decisions":[],"completed":[],"remaining":["verify"],"evidence":[]}`)}}
	a := New(Config{Client: c, Tools: NewRegistry(), Summarize: true, ContextLimit: 4096, CompactKeepSteps: 2})
	if !a.maybeCompact(t.Context(), &h, llm.Usage{PromptTokens: 4000}, &runState{}) {
		t.Fatal("no checkpoint")
	}
	facts, _ := parseFacts(strings.TrimPrefix(h[2].Content, harnessPrefix))
	if !slices.Contains(facts.asks, "Keep А; Б\nDo not publish") || !strings.Contains(facts.checkpoint, "verify") || len(c.reqs[0].Tools) != 0 {
		t.Fatal("requirements or checkpoint lost", facts)
	}
}

// fixedPathResolver supplies workspace lookup results at the Agent boundary.
type fixedPathResolver struct {
	resources    []string
	instructions string
}

func (p fixedPathResolver) Resources(string, json.RawMessage) ([]string, error) {
	return p.resources, nil
}
func (p fixedPathResolver) Instructions(json.RawMessage) (string, error) { return p.instructions, nil }
