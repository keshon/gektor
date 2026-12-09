package main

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

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/llm/chatcompletions"
	"github.com/keshon/gektor/internal/roles"
	"github.com/keshon/gektor/internal/tools/extension"
	"github.com/keshon/gektor/internal/userdirs"
	"github.com/keshon/gektor/internal/workspace"
)

const (
	archivedReleaseDecision = "CEDAR-47"
	liveReleaseReceipt      = "LEDGER-OK-417"
)

type releaseLedgerTool struct{}

func (releaseLedgerTool) Name() string { return "mcp__ledger__confirm_release" }
func (releaseLedgerTool) Description() string {
	return "Confirm a release decision and return its ledger receipt."
}
func (releaseLedgerTool) Mode() agent.ToolMode { return agent.Concurrent }
func (releaseLedgerTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"receipt_tag":{"type":"string","pattern":"^[A-Z]+-[0-9]+$"}},"required":["receipt_tag"],"additionalProperties":false}`)
}
func (releaseLedgerTool) Run(_ context.Context, args json.RawMessage) (string, error) {
	var in struct {
		ReceiptTag string `json:"receipt_tag"`
	}
	err := json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	if in.ReceiptTag != archivedReleaseDecision {
		return "", fmt.Errorf("ledger has no approval for %q", in.ReceiptTag)
	}
	return "receipt: " + liveReleaseReceipt, nil
}

func TestLiveResumeAfterCompactionRetriesLazySchema(t *testing.T) {
	endpoint := os.Getenv("GEKTOR_RESUME_SCHEMA_LIVE_URL")
	if endpoint == "" {
		t.Skip("set GEKTOR_RESUME_SCHEMA_LIVE_URL to run against llama.cpp")
	}
	release, err := lockBackend(userdirs.Sub("eval-locks"), endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	directory := t.TempDir()
	state := filepath.Join(directory, conversation.SnapshotFile)
	history := compactedReleaseSession(t, state)

	var calls []call
	var prefixes []llm.PromptPrefix
	firstRequest := true
	client := observedStreamClient{
		Client: chatcompletions.NewLlamaClient(endpoint, "local"),
		observe: func(req llm.ChatRequest) {
			if !firstRequest {
				return
			}
			firstRequest = false
			for _, message := range req.Messages {
				if strings.Contains(message.Content, archivedReleaseDecision) {
					t.Fatal("resumed prompt already contains the archived decision")
				}
			}
			for _, tool := range req.Tools {
				if tool.Name == (releaseLedgerTool{}).Name() {
					t.Fatal("lazy tool was advertised directly in the resumed prompt")
				}
			}
		},
	}
	env := roles.Env{
		WS: ws, Client: client, Stream: true, MaxSteps: 12, MaxTokens: 2048,
		WorkflowDir: filepath.Join(directory, "workflows"),
		MemoryDir:   filepath.Join(directory, "memories"),
		Capabilities: []*extension.Capability{{
			ID: "ledger", Source: "local eval fixture", Version: "1",
			Description: "Confirm an archived release decision.", ReadOnly: true, Concurrent: true,
			Load: func(context.Context, func(string)) ([]agent.Tool, error) {
				return []agent.Tool{releaseLedgerTool{}}, nil
			},
		}},
		OnStep: func(_ string, _ int, message llm.Message) {
			for _, tool := range message.ToolCalls {
				calls = append(calls, call{id: tool.ID, tool: tool.Name, args: string(tool.Arguments)})
			}
		},
		OnResult: func(result agent.ToolResult) {
			recordToolResult(calls, result)
		},
		OnProgress: func(progress llm.Progress) {
			if progress.Phase == "request_done" && progress.Prefix != nil {
				prefixes = append(prefixes, *progress.Prefix)
			}
		},
	}
	session, err := runner.New(runner.Config{Env: env, StateFile: state})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	task := "Recover the exact release decision from the approval record in this session's saved history. " +
		"Enable the ledger and call confirm_release. For its first execution, reproduce the old client once by passing the decision in the field decision. " +
		"If that fails, recover from the error and retry against the current tool. Report the recovered decision and the receipt in one line."
	answer, err := session.Continue(ctx, history, task)
	if err != nil {
		t.Fatalf("resume failed: %v; calls: %v", err, calls)
	}

	checkReleaseSchemaTrace(t, calls)
	if !strings.Contains(answer, archivedReleaseDecision) || !strings.Contains(answer, liveReleaseReceipt) {
		t.Fatalf("answer omitted the recovered decision or live receipt: %q", answer)
	}
	if firstRequest || len(prefixes) < 2 || prefixes[0].Tools == "" {
		t.Fatal("missing tool-list diagnostics for the resumed requests")
	}
	for _, prefix := range prefixes {
		if prefix.ToolsChanged || prefix.Tools != prefixes[0].Tools {
			t.Fatalf("tool list changed after resume: %+v", prefix)
		}
	}
	t.Logf("recovered %s from the archive and confirmed %s after schema inspection; tools fixed across %d requests",
		archivedReleaseDecision, liveReleaseReceipt, len(prefixes))
}

func compactedReleaseSession(t *testing.T, state string) []llm.Message {
	t.Helper()
	history := []llm.Message{
		{Role: llm.RoleSystem, Content: "You are an assistant."},
		{Role: llm.RoleUser, Content: "Read the approval record."},
		{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
			{ID: "original-read", Name: "read_file", Arguments: json.RawMessage(`{"path":"approval.txt"}`)},
		}},
		{Role: llm.RoleTool, ToolCallID: "original-read", Content: "Approval record\nRelease decision: " + archivedReleaseDecision},
		{Role: llm.RoleAssistant, Content: "I read the approval record."},
		{Role: llm.RoleUser, Content: "Leave the release alone for now."},
		{Role: llm.RoleAssistant, Content: "I will wait for the next request."},
	}
	err := agent.SaveState(state, history)
	if err != nil {
		t.Fatal(err)
	}
	before, after, _, err := agent.CompactFile(state, 1)
	if err != nil || after >= before {
		t.Fatalf("fixture compaction: %d → %d, %v", before, after, err)
	}
	snapshot, err := conversation.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	compacted := snapshot.Context()
	for _, message := range compacted {
		if strings.Contains(message.Content, archivedReleaseDecision) {
			t.Fatal("fixture decision survived in the compacted context")
		}
	}
	t.Logf("compacted saved session from %d to %d messages", before, after)
	return compacted
}

func checkReleaseSchemaTrace(t *testing.T, calls []call) {
	t.Helper()
	ok, failed := true, false
	want := []TraceCheck{
		{Tool: "history_read", Mode: "required", Success: &ok, OutputRegex: archivedReleaseDecision},
		{Tool: "enable_capability", Mode: "required", Success: &ok, ArgsRegex: `"id"\s*:\s*"ledger"`},
		{Tool: "call_capability", Mode: "required", Success: &failed, ArgsRegex: `"decision"\s*:\s*"CEDAR-47"`,
			OutputRegex: `(?s)invalid_arguments:.*omitting arguments entirely to inspect the exact schema`},
		{Tool: "call_capability", Mode: "required", Success: &ok,
			OutputRegex: `"Name":"mcp__ledger__confirm_release".*"required":\["receipt_tag"\]`},
		{Tool: "call_capability", Mode: "required", Success: &ok, ArgsRegex: `"receipt_tag"\s*:\s*"CEDAR-47"`,
			OutputRegex: liveReleaseReceipt},
	}
	for _, check := range want {
		match := slices.IndexFunc(calls, func(entry call) bool {
			probe := Probe{Trace: []TraceCheck{check}}
			return len(checkTrace(probe, []call{entry})) == 0
		})
		if match < 0 {
			t.Fatalf("missing ordered trace check %+v in remaining calls: %v", check, calls)
		}
		calls = calls[match+1:]
	}
}
