package agent

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

func TestResumedCompactionUsesLastMeasuredPrompt(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "same system"
		if changed {
			name = "changed system"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), conversation.SnapshotFile)
			history := historyWithSteps(6)
			if err := conversation.New(history).Save(path); err != nil {
				t.Fatal(err)
			}
			client := &stubClient{responses: []llm.ChatResponse{
				{Message: llm.Message{Role: llm.RoleAssistant, Content: "first reply"}, Usage: llm.Usage{PromptTokens: 860, CacheReadKnown: true}},
				{Message: llm.Message{Role: llm.RoleAssistant, Content: "second reply"}},
			}}
			cfg := Config{Client: client, Tools: NewRegistry(), StateFile: path, System: "sys",
				ContextLimit: 1000, CompactAtPercent: 85, CompactKeepSteps: -1}
			if _, err := New(cfg).Resume(t.Context(), history, "first follow-up"); err != nil {
				t.Fatal(err)
			}
			saved, err := conversation.Load(path)
			if err != nil || saved.PromptSample == nil || saved.PromptSample.Measured != 860 {
				t.Fatalf("saved calibration = %+v, error = %v", saved.PromptSample, err)
			}

			cfg.CompactKeepSteps = 2
			if changed {
				cfg.System = "different system"
			}
			var done llm.Progress
			cfg.OnProgress = func(p llm.Progress) {
				if p.Phase == "request_done" {
					done = p
				}
			}
			if _, err := New(cfg).Resume(t.Context(), saved.Context(), "second follow-up"); err != nil {
				t.Fatal(err)
			}
			if done.Prefix == nil || !done.Prefix.TurnStart || done.Prefix.PreviousRequest != saved.PromptSample.Request ||
				done.Prefix.SystemChanged != changed || done.Prefix.FirstChangedMessage == 0 {
				t.Fatalf("prefix diagnostic = %+v", done.Prefix)
			}
			saved, err = conversation.Load(path)
			if err != nil || (saved.ContextStart > 0) == changed {
				t.Fatalf("compacted = %t, error = %v", saved.ContextStart > 0, err)
			}
		})
	}
}

func TestPromptPrefixSeparatesSchemaChangesFromAppendedMessages(t *testing.T) {
	req := llm.ChatRequest{
		Messages: []llm.Message{{Role: llm.RoleSystem, Content: "system"}, {Role: llm.RoleUser, Content: "user"}},
		Tools:    []llm.ToolDef{{Name: "search", Description: "old"}},
	}
	before := samplePrompt(req)
	req.Messages = append(req.Messages, llm.Message{Role: llm.RoleAssistant, Content: "reply"})
	req.Tools[0].Description = "new"
	diff := comparePrompt(&before, samplePrompt(req))
	if diff.SystemChanged || !diff.ToolsChanged || diff.FirstChangedMessage != 0 || diff.Messages != 3 {
		t.Fatalf("append and schema diff = %+v", diff)
	}
	req.Messages[1].Content = "edited"
	diff = comparePrompt(&before, samplePrompt(req))
	if diff.FirstChangedMessage != 2 {
		t.Fatalf("edit diff = %+v", diff)
	}
}

func TestMemoryProjectionPreservesVerifiedPrefixAndArchive(t *testing.T) {
	for _, name := range []string{"memory_search", "memory_save", "memory_update"} {
		t.Run(name, func(t *testing.T) {
			fact := `{"id":"a","text":"old label","revision":1}`
			result := fact
			args := `{"text":"old label"}`
			if name == "memory_search" {
				args = `{"query":"label"}`
				result = `{"entries":[` + fact + `,{"id":"b","text":"other","revision":1}]}`
			}
			history := []llm.Message{
				{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{Name: name, ID: "c", Arguments: json.RawMessage(args)}}},
				{Role: llm.RoleTool, ToolCallID: "c", Content: result, ToolFailed: new(bool)},
			}
			cfg := Config{Tools: NewRegistry(), RecalledMemory: MemoryRecall{Revisions: map[string]int64{"a": 1, "b": 1}}}
			a := New(cfg)
			before := samplePrompt(llm.ChatRequest{Messages: history, Tools: cfg.Tools.Defs()})
			if diff := comparePrompt(&before, samplePrompt(a.modelRequest(history))); diff.FirstChangedMessage != 0 || diff.ToolsChanged {
				t.Fatal("verified prefix changed")
			}
			a.cfg.RecalledMemory.observe("memory_update", `{"id":"a","text":"new label","revision":2}`)
			for _, reader := range []*Agent{a, New(Config{Tools: NewRegistry()})} {
				req := reader.modelRequest(history)
				diff := comparePrompt(&before, samplePrompt(req))
				if !memoryPrefixChange(diff, req.Messages) || strings.Contains(string(req.Messages[0].ToolCalls[0].Arguments), "old label") || req.Messages[1].Content != omittedMemory || req.Messages[1].ToolCallID != "c" {
					t.Fatalf("stale projection: %+v", req.Messages)
				}
			}
			if string(history[0].ToolCalls[0].Arguments) != args || history[1].Content != result || cfg.RecalledMemory.Revisions["a"] != 1 {
				t.Fatal("changed original archive or caller snapshot")
			}
		})
	}
}
