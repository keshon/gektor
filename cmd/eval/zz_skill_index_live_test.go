package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/llm/chatcompletions"
	"github.com/keshon/gektor/internal/roles"
	"github.com/keshon/gektor/internal/userdirs"
	"github.com/keshon/gektor/internal/workspace"
)

func TestLiveSkillIndexSelectsOneReference(t *testing.T) {
	endpoint := os.Getenv("GEKTOR_SKILL_INDEX_LIVE_URL")
	if endpoint == "" {
		t.Skip("set GEKTOR_SKILL_INDEX_LIVE_URL to run against llama.cpp")
	}
	release, err := lockBackend(userdirs.Sub("eval-locks"), endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	root := t.TempDir()
	err = copyTree(filepath.Join("..", "..", "skills"), filepath.Join(root, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	catalog, err := ws.Skills()
	if err != nil {
		t.Fatal(err)
	}

	var calls []call
	var firstPrompt llm.ContextReport
	env := roles.Env{
		WS: ws, Client: chatcompletions.NewLlamaClient(endpoint, "local"),
		Stream: true, MaxSteps: 8, MaxTokens: 2048,
		OnStep: func(_ string, _ int, message llm.Message) {
			for _, tool := range message.ToolCalls {
				calls = append(calls, traceCall(tool))
			}
		},
		OnResult: func(result agent.ToolResult) {
			recordToolResult(calls, result)
		},
		OnPrompt: func(report llm.ContextReport) {
			if report.Request == 1 {
				firstPrompt = report
			}
		},
	}
	sess, err := roles.Interactive(env, "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	task := "I am designing a detective game. A player can carry three clues, spend one to unlock a room, or discard one to pick up another. Rooms never reopen after leaving. Saving only stores unlocked room IDs. Stress-test these mechanics for a softlock. Give one failing sequence and one prototype check in under 120 words."
	_, err = sess.Run(ctx, task)
	if err != nil {
		t.Fatal(err)
	}

	ok := true
	probe := Probe{Trace: []TraceCheck{
		{Tool: "load_skill", Mode: "required", Success: &ok, OutputRegex: "^Skill concept-teardown\n"},
		{Tool: "load_skill", Mode: "required", Success: &ok, OutputRegex: "^Skill concept-teardown resource references/systems[.]md\n"},
		{Tool: "*", MaxCalls: 2},
	}}
	failures := checkTrace(probe, calls)
	if len(failures) > 0 {
		t.Fatalf("skill navigation: %v", failures)
	}
	for _, section := range firstPrompt.Sections {
		if section.Name == "skill_index" && section.EstimatedTokens > 0 {
			t.Logf("%d skills, index %d bytes (~%d tokens), first backend prompt %d tokens", len(catalog), section.Bytes, section.EstimatedTokens, firstPrompt.BackendTokens)
			return
		}
	}
	t.Fatal("first prompt did not report a skill index")
}
