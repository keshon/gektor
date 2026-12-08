package agent

import (
	"path/filepath"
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
