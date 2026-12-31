package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/tools/delegate"
)

type workerClientFunc func(context.Context, llm.ChatRequest) (llm.ChatResponse, error)

func (f workerClientFunc) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	return f(ctx, req)
}

func workerTestCall(id, name, args string) llm.ToolCall {
	return llm.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}
}

func workerTestCalls(calls ...llm.ToolCall) llm.ChatResponse {
	return llm.ChatResponse{
		FinishReason: "tool_calls",
		Message:      llm.Message{Role: llm.RoleAssistant, ToolCalls: calls},
	}
}

func workerTestHas(req llm.ChatRequest, text string) bool {
	for _, msg := range req.Messages {
		if strings.Contains(msg.Content, text) {
			return true
		}
	}
	return false
}

func TestLiveWorkersMessageCheckpointAndCollect(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	started := make(chan string, 2)
	release := make(chan struct{})
	first, second := agent.WorkerID("start-a"), agent.WorkerID("start-b")
	var parentStep, firstStep, secondStep int

	client := workerClientFunc(func(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
		switch {
		case workerTestHas(req, "Inspect branch alpha"):
			firstStep++
			switch firstStep {
			case 1:
				started <- first
				select {
				case <-release:
				case <-ctx.Done():
					return llm.ChatResponse{}, ctx.Err()
				}
				var calls []llm.ToolCall
				for i := range delegate.ToolCallLimit {
					id := fmt.Sprintf("read-%d", i)
					calls = append(calls, workerTestCall(id, "read_file", fmt.Sprintf(`{"path":"%s.txt"}`, id)))
				}
				return workerTestCalls(calls...), nil
			case 2:
				if len(req.Tools) != 0 || !workerTestHas(req, "alpha-only follow-up") || !workerTestHas(req, "alpha evidence") {
					t.Error("extended worker lost the original results, steering, or cumulative tool budget")
				}
				return budgetSay("alpha findings"), nil
			}
		case workerTestHas(req, "Inspect branch beta"):
			secondStep++
			switch secondStep {
			case 1:
				started <- second
				select {
				case <-release:
				case <-ctx.Done():
					return llm.ChatResponse{}, ctx.Err()
				}
				return workerTestCalls(workerTestCall("forbidden", "write_file", `{"path":"forbidden.txt","content":"bad"}`)), nil
			case 2:
				if workerTestHas(req, "alpha-only follow-up") || !workerTestHas(req, "unknown tool") {
					t.Error("beta received alpha steering or the write was admitted")
				}
				return budgetSay("beta findings"), nil
			}
		default:
			parentStep++
			switch parentStep {
			case 1:
				return workerTestCalls(
					workerTestCall("start-a", delegate.StartWorkerName, `{"task":"Inspect branch alpha","steps":1}`),
					workerTestCall("start-b", delegate.StartWorkerName, `{"task":"Inspect branch beta","steps":2}`),
				), nil
			case 2:
				for range 2 {
					select {
					case <-started:
					case <-ctx.Done():
						return llm.ChatResponse{}, ctx.Err()
					}
				}
				return workerTestCalls(workerTestCall("send-a", delegate.ControlWorkerName, fmt.Sprintf(`{"action":"message","id":%q,"text":"alpha-only follow-up"}`, first))), nil
			case 3:
				return workerTestCalls(workerTestCall("wait-a", delegate.ControlWorkerName, fmt.Sprintf(`{"action":"wait","id":%q}`, first))), nil
			case 4:
				if !workerTestHas(req, "termination: step_limit") || !workerTestHas(req, "tools_executed: 16") {
					t.Error("parent did not receive the worker checkpoint")
				}
				return workerTestCalls(workerTestCall("extend-a", delegate.ControlWorkerName, fmt.Sprintf(`{"action":"extend","id":%q,"steps":2}`, first))), nil
			case 5:
				return workerTestCalls(workerTestCall("wait-a-again", delegate.ControlWorkerName, fmt.Sprintf(`{"action":"wait","id":%q}`, first))), nil
			case 6:
				if !workerTestHas(req, "alpha findings") {
					t.Error("parent did not collect the extended worker")
				}
				return budgetSay("candidate answer before collecting beta"), nil
			case 7:
				if !workerTestHas(req, "beta findings") {
					t.Error("completion did not deliver the uncollected worker result")
				}
				return budgetSay("both audits finished"), nil
			}
		}
		return llm.ChatResponse{}, fmt.Errorf("unexpected model request")
	})

	env := testEnv(t, client, nil)
	env.DelegateSteps, env.DelegateMaxSteps = 2, 3
	for i := range delegate.ToolCallLimit {
		err := env.WS.WriteFile(fmt.Sprintf("read-%d.txt", i), []byte("alpha evidence"), 0600)
		if err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(t.TempDir(), conversation.SnapshotFile)
	parent := make(chan any, 1)
	session, err := New(Config{
		Task:      "Coordinate both audits",
		Env:       env,
		StateFile: state,
		Events: eventVisitor(func(ev Event) {
			if ev.Name == "child" && ev.Fields["kind"] == "status" && ev.Fields["call_id"] == first {
				fields, _ := ev.Fields["fields"].(map[string]any)
				select {
				case parent <- fields["parent_call_id"]:
				default:
				}
			}
			if ev.Name == "child" && ev.Fields["kind"] == "message_queued" && ev.Fields["call_id"] == first {
				close(release)
			}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	answer, err := session.Run(ctx)
	if err != nil || answer != "both audits finished" {
		t.Fatalf("answer=%q err=%v", answer, err)
	}
	select {
	case id := <-parent:
		if id != "start-a" {
			t.Fatalf("first worker parent = %v", id)
		}
	default:
		t.Fatal("missing worker status")
	}
	_, err = os.Stat(filepath.Join(env.WS.Root(), "forbidden.txt"))
	if !os.IsNotExist(err) || session.Report().Mutations != 0 {
		t.Fatalf("workspace changed: %v, report=%+v", err, session.Report())
	}
	for _, id := range []string{first, second} {
		saved, err := conversation.Load(conversation.ChildStatePath(state, id))
		if err != nil {
			t.Fatal(err)
		}
		hasFollowUp := workerTestHas(llm.ChatRequest{Messages: saved.History}, "alpha-only follow-up")
		if hasFollowUp != (id == first) {
			t.Fatalf("worker %s: saved follow-up=%t", id, hasFollowUp)
		}
	}
}

func TestParentCancellationJoinsWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, exited := make(chan struct{}), make(chan struct{})
	client := workerClientFunc(func(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
		if workerTestHas(req, "Wait inside child") {
			close(started)
			<-ctx.Done()
			close(exited)
			return llm.ChatResponse{}, ctx.Err()
		}
		if !workerTestHas(req, "worker-") {
			return workerTestCalls(workerTestCall("start", delegate.StartWorkerName, `{"task":"Wait inside child"}`)), nil
		}
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
		return llm.ChatResponse{}, ctx.Err()
	})
	session, err := New(Config{Task: "Start a reader", Env: testEnv(t, client, nil)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = session.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run error %v", err)
	}
	select {
	case <-exited:
	default:
		t.Fatal("parent returned before the worker exited")
	}
}
