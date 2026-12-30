package roles

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/llm"
)

func TestDelegatedRunHasSeparateEventsAndSavedHistory(t *testing.T) {
	e := testEnv(t)
	e.Client = &seqStub{steps: []llm.ChatResponse{
		{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "delegate-1", Name: "delegate_task", Arguments: json.RawMessage(`{"task":"inspect"}`)}}}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "child evidence", Reasoning: "child summary"}},
		{Message: llm.Message{Role: llm.RoleAssistant, Content: "parent done"}},
	}}
	var parent, child []llm.Message
	e.OnStep = func(_ string, _ int, msg llm.Message) { parent = append(parent, msg) }
	e.ChildEvents = childEventVisitor(func(id, kind string, fields map[string]any) {
		if id != "delegate-1" {
			t.Errorf("wrong parent call %q", id)
		}
		if kind == "message" {
			child = append(child, fields["message"].(llm.Message))
		}
	})
	path := filepath.Join(t.TempDir(), "state.json")
	a, aErr := Interactive(e, "", path, nil, nil)
	if aErr != nil {
		t.Fatal(aErr)
	}
	answer, err := a.Run(t.Context(), "delegate this")
	if err != nil || answer != "parent done" {
		t.Fatal(answer, err)
	}
	if len(parent) != 2 || len(child) != 1 || child[0].Content != "child evidence" {
		t.Fatal(parent, child)
	}
	snapshot, err := conversation.Load(conversation.ChildStatePath(path, "delegate-1"))
	if err != nil || len(snapshot.History) < 3 {
		t.Fatal(snapshot, err)
	}
	task := snapshot.History[1]
	if task.Role != llm.RoleUser || !strings.HasSuffix(task.Content, "User request:\ndelegate this\n\nAssigned subtask:\ninspect") {
		t.Fatal("wrong child request or assignment", task)
	}
	if snapshot.Runs[0].Outcome != "completed" {
		t.Fatal(snapshot.Runs)
	}
}

type streamingChildClient struct{ calls int }

func (c *streamingChildClient) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	return c.Stream(ctx, req, nil, nil)
}
func (c *streamingChildClient) Stream(_ context.Context, _ llm.ChatRequest, reasoning, text func(string)) (llm.ChatResponse, error) {
	c.calls++
	if c.calls == 1 {
		return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "child-stream", Name: "delegate_task", Arguments: json.RawMessage(`{"task":"inspect"}`)}}}}, nil
	}
	answer := "parent final"
	thought := ""
	if c.calls == 2 {
		answer = "child final"
		thought = "child reasoning"
		if reasoning != nil {
			reasoning(thought)
		}
	}
	if text != nil {
		text(answer)
	}
	return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, Content: answer, Reasoning: thought}}, nil
}
func TestChildStreamsOnlyToChildObserver(t *testing.T) {
	e := testEnv(t)
	e.Stream = true
	e.Client = &streamingChildClient{}
	parentText, childText, childReason := "", "", ""
	e.OnDelta = func(s string) { parentText += s }
	e.OnReasoning = func(s string) { t.Error("child reasoning leaked", s) }
	e.ChildEvents = childEventVisitor(func(id, kind string, fields map[string]any) {
		if kind == "delta" {
			childText += fields["text"].(string)
		}
		if kind == "reasoning" {
			childReason += fields["text"].(string)
		}
	})
	interactiveAgent, interactiveAgentErr := Interactive(e, "", "", nil, nil)
	if interactiveAgentErr != nil {
		t.Fatal(interactiveAgentErr)
	}
	_, err := interactiveAgent.Run(t.Context(), "delegate")
	if err != nil || parentText != "parent final" || childText != "child final" || childReason != "child reasoning" {
		t.Fatal(err, parentText, childText, childReason)
	}
}

// The agent's nudge callback already supplies model-facing text with its
// provenance mark. The child observer forwards it; adding another mark would
// show the child a doubled prefix.
func TestChildNudgeKeepsOneHarnessPrefix(t *testing.T) {
	var got llm.Message
	sink := childEventVisitor(func(_ string, kind string, fields map[string]any) {
		if kind == "message" {
			got, _ = fields["message"].(llm.Message)
		}
	})
	observer := &childObserver{callID: "delegate-1", sink: sink}
	observer.nudge("truncated", llm.HarnessPrefix+"step budget extended")
	if want := llm.HarnessPrefix + "step budget extended"; got.Content != want {
		t.Fatalf("child nudge = %q, want %q", got.Content, want)
	}
}

// childEventVisitor retains the existing per-field assertions in role tests.
type childEventVisitor func(string, string, map[string]any)

func (visit childEventVisitor) Handle(event events.Event) {
	visit(event.Fields["call_id"].(string), event.Fields["kind"].(string), event.Fields["fields"].(map[string]any))
}
