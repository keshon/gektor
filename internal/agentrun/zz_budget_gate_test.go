package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/roles"
	toolbackground "github.com/keshon/gektor/internal/tools/background"
	"github.com/keshon/gektor/internal/workspace"
)

// seqClient replays scripted responses in order.
type seqClient struct {
	calls int
	steps []llm.ChatResponse
}

func (s *seqClient) Chat(_ context.Context, _ llm.ChatRequest) (llm.ChatResponse, error) {
	r := s.steps[s.calls]
	s.calls++
	return r, nil
}

func budgetTodo(id, items string) llm.ChatResponse {
	return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
		{ID: id, Name: "todo", Arguments: json.RawMessage(`{"items":` + items + `}`)}}}}
}

func budgetRead(id, path string) llm.ChatResponse {
	return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
		{ID: id, Name: "read_file", Arguments: json.RawMessage(`{"path":"` + path + `"}`)}}}}
}

func budgetSay(text string) llm.ChatResponse {
	return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, Content: text}}
}

// gateAnswer scripts the operator side of the budget gate.
type gateAnswer struct {
	calls  int
	kinds  []agent.SuspendKind
	prompt string
	reply  string
	err    error
}

func (g *gateAnswer) answer(_ context.Context, req agent.SuspendRequest) (agent.SuspendReply, error) {
	g.calls++
	g.kinds = append(g.kinds, req.Kind)
	g.prompt = req.Prompt
	if g.err != nil {
		return agent.SuspendReply{}, g.err
	}
	return agent.SuspendReply{Answer: g.reply}, nil
}

func budgetEnv(t *testing.T, client llm.Client) (roles.Env, string) {
	t.Helper()
	dir := t.TempDir()
	ws, err := workspace.New(dir)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return roles.Env{
		Client: client, WS: ws, Procs: toolbackground.New(),
	}, dir
}

func stateFileIn(dir string) string {
	return filepath.Join(dir, "state.json")
}

// deathScript burns a full 25-step budget: one todo creating two open
// items, then 24 reads of distinct paths. The paths differ on purpose:
// identical calls are answered without tools after a few steps
// (maxRepeatedSteps), so reaching the budget now takes genuine variety.
func deathScript(extra ...llm.ChatResponse) []llm.ChatResponse {
	steps := []llm.ChatResponse{
		budgetTodo("t1", `[{"id":1,"state":"pending","text":"Alpha"},{"id":2,"state":"pending","text":"Beta"}]`),
	}
	for i := 0; i < 24; i++ {
		steps = append(steps, budgetRead("r", fmt.Sprintf("missing-%d.go", i)))
	}
	// Budget death always ends with one wrap-up turn.
	return append(steps, extra...)
}

func TestSession_BudgetGate_ApproveContinues(t *testing.T) {
	client := &seqClient{}
	env, dir := budgetEnv(t, client)
	ga := &gateAnswer{reply: "y"}
	sess, err := New(Config{
		Task: "audit", Env: env, StateFile: stateFileIn(dir), Answer: ga.answer,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	client.steps = append(deathScript(),
		budgetSay("done"))

	out, err := sess.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "done" {
		t.Fatalf("out = %q", out)
	}
	if ga.calls != 1 {
		t.Fatalf("gate asked %d times, want 1", ga.calls)
	}
	if len(ga.kinds) != 1 || ga.kinds[0] != agent.SuspendBudget {
		t.Fatalf("kinds = %v, want [budget]", ga.kinds)
	}
	for _, want := range []string{"Alpha", "25"} {
		if !strings.Contains(ga.prompt, want) {
			t.Fatalf("gate prompt missing %q:\n%s", want, ga.prompt)
		}
	}
	if client.calls != 26 {
		t.Fatalf("calls = %d, want 26 (25 to stop, 1 approved continuation)", client.calls)
	}
}

func TestSession_BudgetGate_DenyKeepsError(t *testing.T) {
	client := &seqClient{steps: deathScript()}
	env, dir := budgetEnv(t, client)
	ga := &gateAnswer{reply: "n"}
	sess, err := New(Config{
		Task: "audit", Env: env, StateFile: stateFileIn(dir), Answer: ga.answer,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = sess.Run(context.Background())
	if err == nil || !errors.Is(err, agent.ErrMaxSteps) {
		t.Fatalf("expected max-steps error, got %v", err)
	}
	if ga.calls != 1 {
		t.Fatalf("gate asked %d times, want 1", ga.calls)
	}
}

func TestSession_BudgetGate_SkipsWithoutStateFile(t *testing.T) {
	client := &seqClient{steps: deathScript()}
	env, _ := budgetEnv(t, client)
	ga := &gateAnswer{reply: "y"}
	sess, err := New(Config{Task: "audit", Env: env, Answer: ga.answer})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = sess.Run(context.Background())
	if err == nil || !errors.Is(err, agent.ErrMaxSteps) {
		t.Fatalf("expected max-steps error, got %v", err)
	}
	if ga.calls != 0 {
		t.Fatal("gate must not ask when resume is impossible")
	}
}

func TestSession_BudgetGate_AnswerErrorDeclines(t *testing.T) {
	client := &seqClient{steps: deathScript()}
	env, dir := budgetEnv(t, client)
	ga := &gateAnswer{err: errors.New("no operator")}
	sess, err := New(Config{
		Task: "audit", Env: env, StateFile: stateFileIn(dir), Answer: ga.answer,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = sess.Run(context.Background())
	if err == nil || !errors.Is(err, agent.ErrMaxSteps) {
		t.Fatalf("expected original max-steps error, got %v", err)
	}
}

func TestSession_BudgetGate_DoesNotRequireTodos(t *testing.T) {
	steps := make([]llm.ChatResponse, 0, 26)
	for i := 0; i < 25; i++ {
		steps = append(steps, budgetRead("r", fmt.Sprintf("missing-%d.go", i)))
	}
	steps = append(steps, budgetSay("done"))
	client := &seqClient{steps: steps}
	env, dir := budgetEnv(t, client)
	ga := &gateAnswer{reply: "y"}
	sess, err := New(Config{
		Task: "audit", Env: env, StateFile: stateFileIn(dir), Answer: ga.answer,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	_, err = sess.Run(context.Background())
	if err != nil {
		t.Fatalf("expected max-steps error, got %v", err)
	}
	if ga.calls != 1 {
		t.Fatal("budget approval must not depend on checklist state")
	}
}
