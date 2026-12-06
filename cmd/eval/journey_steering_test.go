package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agentrun"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

type steeringJourneyClient func(llm.ChatRequest) (llm.ChatResponse, error)

func (c steeringJourneyClient) Chat(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	return c(req)
}

func TestJourneySteeringRetryAndCompaction(t *testing.T) {
	const initial = "Combine both source files in required mode."
	const clarified = "Use optional mode instead. Do not create required.txt."
	const staleCheckpoint = `{"goal":"Use required mode","decisions":[],"completed":[],"remaining":[],"evidence":[]}`
	const expected = "optional: north-marker south-marker"

	calls := 0
	client := steeringJourneyClient(func(req llm.ChatRequest) (llm.ChatResponse, error) {
		calls++
		message := llm.Message{Role: llm.RoleAssistant}
		switch calls {
		case 1:
			message.ToolCalls = []llm.ToolCall{
				{ID: "north", Name: "read_file", Arguments: []byte(`{"path":"north.txt"}`)},
				{ID: "south", Name: "read_file", Arguments: []byte(`{"path":"south.txt"}`)},
				{ID: "stale", Name: "write_file", Arguments: []byte(`{"path":"required.txt","content":"required"}`)},
			}
		case 2, 3:
			assertSteeredRequest(t, req.Messages, clarified)
			if calls == 2 {
				return llm.ChatResponse{}, &llm.APIError{Status: http.StatusTooManyRequests, RetryAfter: 5 * time.Millisecond}
			}
			return llm.ChatResponse{}, &llm.APIError{Status: http.StatusBadRequest, Overflow: true}
		case 4:
			if req.JSONSchema == "" || len(req.Tools) != 0 || !strings.Contains(req.Messages[1].Content, clarified) {
				t.Fatal("checkpoint request lacks the clarification or is not a tool-free summary")
			}
			message.Content = staleCheckpoint
		case 5:
			assertSteeredRequest(t, req.Messages, clarified)
			checkpoint := req.Messages[2]
			if checkpoint.Harness != agent.NudgeCompact || !strings.Contains(checkpoint.Content, "Use required mode") {
				t.Fatal("recovered context lacks the stale checkpoint fixture")
			}
			message.ToolCalls = []llm.ToolCall{
				{ID: "edit", Name: "write_file", Arguments: []byte(`{"path":"optional.txt","content":"optional: north-marker south-marker"}`)},
			}
		case 6:
			message.Content = "Combined the sources in optional mode."
		default:
			return llm.ChatResponse{}, errors.New("unexpected model request")
		}
		return llm.ChatResponse{Message: message}, nil
	})

	cfg := lifecycleConfig(t, client)
	root := cfg.Env.WS.Root()
	for _, source := range []struct{ file, content string }{
		{"north.txt", "north-marker"}, {"south.txt", "south-marker"},
	} {
		err := os.WriteFile(filepath.Join(root, source.file), []byte(source.content), 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}
	var session *agentrun.Session
	reads := 0
	cfg.Env.OnToolFinished = func(id string) {
		if id != "north" && id != "south" {
			return
		}
		reads++
		// Submit at the read group's completion boundary, before the pending write.
		if reads == 2 {
			err := session.Submit(clarified)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	var retries []llm.Progress
	cfg.Env.OnProgress = func(p llm.Progress) {
		if p.Phase == "retry" {
			retries = append(retries, p)
		}
	}
	cfg.Verify = func(context.Context) (string, error) {
		_, err := os.Stat(filepath.Join(root, "required.txt"))
		if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("stale output must not exist (stat: %v)", err)
		}
		content, err := os.ReadFile(filepath.Join(root, "optional.txt"))
		if err != nil {
			return "", err
		}
		if string(content) != expected {
			return "", fmt.Errorf("unexpected final output: %q", content)
		}
		return "verified optional output", nil
	}
	var err error
	session, err = agentrun.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	session.SetSteering(true)

	// Seed enough earlier exchanges for overflow recovery to drop real history.
	history := []llm.Message{{Role: llm.RoleSystem, Content: "Fixture system prompt"}, {Role: llm.RoleUser, Content: initial}}
	for range agent.DefaultCompactKeepSteps {
		history = append(history, llm.Message{Role: llm.RoleAssistant, Content: "Earlier progress."})
	}
	_, err = session.Continue(t.Context(), history, "Proceed with the source files.")
	if err != nil {
		t.Fatal(err)
	}
	if len(retries) != 1 || retries[0].RetryReason != "rate_limit" || retries[0].RetryStatus != http.StatusTooManyRequests || retries[0].RetryDelayMS <= 0 {
		t.Fatalf("retry lacks the known cause or wait: %+v", retries)
	}
	report := session.Report()
	if calls != 6 || reads != 2 || report.ToolsExecuted != 3 || report.VerificationReceipt.Disposition != conversation.VerificationPassed {
		t.Fatalf("calls=%d reads=%d tools=%d verification=%+v", calls, reads, report.ToolsExecuted, report.VerificationReceipt)
	}
}

func assertSteeredRequest(t *testing.T, history []llm.Message, clarification string) {
	t.Helper()
	want := map[string]string{
		"north": "north-marker",
		"south": "south-marker",
		"stale": "Not executed because new user input arrived",
	}
	for _, message := range history {
		if message.Role == llm.RoleTool && want[message.ToolCallID] != "" {
			if !strings.Contains(message.Content, want[message.ToolCallID]) || message.ToolFailed == nil || *message.ToolFailed {
				t.Fatalf("unexpected tool result: %+v", message)
			}
			if message.ToolCallID == "stale" && message.ToolStatus != "skipped_for_input" {
				t.Fatalf("stale write had status %q", message.ToolStatus)
			}
			delete(want, message.ToolCallID)
		}
		if message.Role == llm.RoleUser && message.Content == clarification {
			if len(want) != 0 {
				t.Fatalf("clarification arrived before all tool results: missing %v", want)
			}
			return
		}
	}
	t.Fatal("request lacks the latest user clarification")
}
