package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/llm/chatcompletions"
	"github.com/keshon/gektor/internal/memory"
	"github.com/keshon/gektor/internal/roles"
	"github.com/keshon/gektor/internal/userdirs"
	"github.com/keshon/gektor/internal/workspace"
)

type observedStreamClient struct {
	*chatcompletions.Client
	observe func(llm.ChatRequest)
}

func (c observedStreamClient) Stream(ctx context.Context, req llm.ChatRequest, reasoning, content func(string)) (llm.ChatResponse, error) {
	c.observe(req)
	return c.Client.Stream(ctx, req, reasoning, content)
}

func TestLiveMemoryRecallAcrossTurns(t *testing.T) {
	endpoint := os.Getenv("GEKTOR_MEMORY_LIVE_URL")
	if endpoint == "" {
		t.Skip("set GEKTOR_MEMORY_LIVE_URL to run against llama.cpp")
	}
	release, err := lockBackend(userdirs.Sub("eval-locks"), endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	directory := t.TempDir()
	state := filepath.Join(directory, conversation.SnapshotFile)
	memories, err := memory.Open(filepath.Join(directory, "memories"))
	if err != nil {
		t.Fatal(err)
	}
	add := func(text string) memory.Entry {
		t.Helper()
		entry, _, err := memories.Add(ctx, "", memory.Input{Scope: memory.User, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	deleted := add("The obsolete deployment label is VIOLET-491.")
	add("The release checklist format is TOML.")
	var boundaries []llm.Progress
	var latestRecall string
	client := observedStreamClient{Client: chatcompletions.NewLlamaClient(endpoint, "local"), observe: func(req llm.ChatRequest) {
		var facts strings.Builder
		for _, msg := range req.Messages {
			if msg.Runtime == llm.RuntimeRecalledMemory {
				facts.WriteString(msg.Content)
			}
		}
		latestRecall = facts.String()
	}}
	env := roles.Env{
		WS: ws, Client: client, Stream: true,
		MemoryDir: filepath.Join(directory, "memories"), MaxSteps: 5, MaxTokens: 1024,
		OnProgress: func(p llm.Progress) {
			if p.Phase == "request_done" && p.Prefix != nil && p.Prefix.TurnStart {
				boundaries = append(boundaries, p)
			}
		},
	}
	newSession := func(task string) *runner.Session {
		t.Helper()
		session, err := runner.New(runner.Config{Env: env, Task: task, StateFile: state})
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	load := func() []llm.Message {
		t.Helper()
		saved, err := conversation.Load(state)
		if err != nil {
			t.Fatal(err)
		}
		return saved.Context()
	}
	session := newSession("Reply READY. No tools needed.")
	if _, err := session.Run(ctx); err != nil {
		t.Fatal(err)
	}
	edited := add("The current deployment label is COPPER-723.")
	prompt := "What is the current deployment label? Answer with the label from recalled memory. No tools needed."
	answer, err := session.Continue(ctx, load(), prompt)
	if err != nil || !strings.Contains(answer, "COPPER-723") {
		t.Fatalf("new memory was not used: %q, %v", answer, err)
	}
	if len(boundaries) != 2 {
		t.Fatalf("recorded %d turn starts", len(boundaries))
	}
	before, after := boundaries[0], boundaries[1]
	t.Logf("added memory: %d/%d tokens cached, cache known=%t", after.CachedTokens, after.PromptTokens, after.CacheKnown)
	if after.Prefix.SystemChanged || after.Prefix.ToolsChanged || after.Prefix.FirstChangedMessage != 0 ||
		!after.CacheKnown || before.PromptTokens == 0 || after.CachedTokens < before.PromptTokens*3/4 {
		t.Fatalf("adding memory did not keep the previous prompt warm: %+v", after)
	}

	if _, err := memories.Update(ctx, "", edited.ID, edited.Revision, memory.Input{Scope: memory.User, Text: "The current deployment label is INDIGO-862."}); err != nil {
		t.Fatal(err)
	}
	if err := memories.Delete(ctx, "", deleted.ID, deleted.Revision); err != nil {
		t.Fatal(err)
	}
	original, compacted, history, err := agent.CompactFile(state, 1)
	if err != nil || compacted >= original {
		t.Fatalf("compaction = %d to %d: %v", original, compacted, err)
	}
	answer, err = newSession("").Continue(ctx, history, prompt)
	if !strings.Contains(latestRecall, "INDIGO-862") || strings.Contains(latestRecall, "COPPER-723") || strings.Contains(latestRecall, "VIOLET-491") {
		t.Fatal("compacted reopen replayed stale recall or omitted the updated fact")
	}
	current := strings.Index(answer, "INDIGO-862")
	old := strings.Index(answer, "COPPER-723")
	if err != nil || current < 0 || (old >= 0 && old < current) || strings.Contains(answer, "VIOLET-491") {
		t.Fatalf("compacted reopen did not report the updated label: %q, %v", answer, err)
	}
}
