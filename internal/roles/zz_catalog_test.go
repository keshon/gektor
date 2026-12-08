package roles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/tools"
	toolaskuser "github.com/keshon/gektor/internal/tools/askuser"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
)

func TestNativeWebActivationCompactResumeAndPlan(t *testing.T) {
	e := testEnv(t)
	e.NativeExposure = map[string]toolextension.Exposure{tools.NativeWeb: toolextension.Lazy}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("native fixture")) }))
	defer server.Close()
	args, _ := json.Marshal(map[string]string{"url": server.URL})
	routed, _ := json.Marshal(map[string]any{"id": tools.NativeWeb, "tool": "check_url", "arguments": json.RawMessage(args)})
	steps := &seqStub{steps: []llm.ChatResponse{
		extensionCall("enable", "enable_capability", `{"id":"native_web"}`),
		extensionCall("bad", "call_capability", `{"id":"native_web","tool":"check_url","arguments":{}}`),
		extensionCall("schema", "call_capability", `{"id":"native_web","tool":"check_url"}`),
		extensionCall("read", "call_capability", string(routed)), extensionAnswer(),
	}}
	var advertised []llm.ToolDef
	e.Client = extensionInspectClient(func(req llm.ChatRequest) llm.ChatResponse {
		if advertised == nil {
			advertised = req.Tools
		} else if !reflect.DeepEqual(advertised, req.Tools) {
			t.Error("lazy activation changed the advertised schemas")
		}
		for _, def := range req.Tools {
			if def.Name == "check_url" {
				t.Error("lazy definition leaked into provider tools")
			}
		}
		response, _ := steps.Chat(t.Context(), req)
		return response
	})
	var results []agent.ToolResult
	e.OnResult = func(r agent.ToolResult) { results = append(results, r) }
	state := filepath.Join(t.TempDir(), "state.json")
	a, aErr := Interactive(e, "", state, nil, nil)
	if aErr != nil {
		t.Fatal(aErr)
	}
	if hasTool(a, "check_url") {
		t.Fatal("lazy tools visible before activation")
	}
	if _, err := a.Run(t.Context(), "Check the fixture URL"); err != nil {
		t.Fatal(err)
	}
	saved, err := conversation.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Capabilities) != 1 || saved.Capabilities[0].ID != tools.NativeWeb || !saved.Capabilities[0].Routed {
		t.Fatal("native activation not saved")
	}
	if len(results) != 4 || !results[1].Failed || results[1].Status != "invalid_arguments" ||
		!strings.Contains(results[1].Output, "omitting arguments entirely to inspect the exact schema") ||
		results[2].Failed || !strings.Contains(results[2].Output, "Parameters") || results[3].Failed {
		t.Fatalf("routed results: %+v", results)
	}
	if _, _, _, err := agent.CompactFile(state, 1); err != nil {
		t.Fatal(err)
	}
	saved, err = conversation.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	// Restore before eager preparation, and enforce Plan on the same catalog.
	e.NativeExposure = nil
	e.Policy = permission.Default().WithExtra([]permission.Rule{{Tool: "check_url", Pattern: server.URL + "/protected", Effect: permission.Deny}})
	protected, _ := json.Marshal(map[string]any{
		"id": tools.NativeWeb, "tool": "check_url", "arguments": map[string]string{"url": server.URL + "/protected"},
	})
	results = nil
	e.Client = &seqStub{steps: []llm.ChatResponse{
		extensionCall("read-again", "call_capability", string(routed)),
		extensionCall("protected", "call_capability", string(protected)),
		extensionCall("escape", "call_capability", `{"id":"native_web","tool":"write_file","arguments":{"path":"forbidden.txt","content":"no"}}`),
		extensionAnswer(),
	}}
	plannerAgent, plannerAgentErr := Planner(e, "", state, nil)
	if plannerAgentErr != nil {
		t.Fatal(plannerAgentErr)
	}
	if _, err := plannerAgent.Resume(t.Context(), saved.Context(), "Inspect only"); err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 || results[0].Failed || !results[1].Failed || !strings.Contains(results[1].Output, "blocked by policy") ||
		!results[2].Failed || !strings.Contains(results[2].Output, "has no tool") {
		t.Fatalf("Plan outcomes: %v", results)
	}
	if _, err := os.Stat(filepath.Join(e.WS.Root(), "forbidden.txt")); !os.IsNotExist(err) {
		t.Fatal("Plan wrote a file", err)
	}
	// A fresh child does not inherit the parent's lazy activation.
	e.NativeExposure = map[string]toolextension.Exposure{tools.NativeWeb: toolextension.Lazy}
	subagentAgent, subagentAgentErr := Subagent(e, "explore")
	if subagentAgentErr != nil {
		t.Fatal(subagentAgentErr)
	}
	if hasTool(subagentAgent, "check_url") {
		t.Fatal("child inherited active web")
	}
}

func TestRolePackageCompositionAndExcludedActivation(t *testing.T) {
	e := testEnv(t)
	ask := func(context.Context, string) (string, error) { return "ok", nil }
	act, actErr := Interactive(e, "", "", ask, nil)
	if actErr != nil {
		t.Fatal(actErr)
	}
	plan, planErr := Planner(e, "", "", ask)
	if planErr != nil {
		t.Fatal(planErr)
	}
	if !reflect.DeepEqual(act.ToolNames(), plan.ToolNames()) {
		t.Fatal("Plan/Act catalogs diverged")
	}
	child, childErr := Subagent(e, "explore")
	if childErr != nil {
		t.Fatal(childErr)
	}
	if hasTool(child, "ask_user") || hasTool(child, "delegate_task") || !hasTool(child, "todo") {
		t.Fatal("child role changed")
	}
	e.Capabilities = []*toolextension.Capability{{ID: "questions", Description: "Ask", Load: func(context.Context, func(string)) ([]agent.Tool, error) {
		return []agent.Tool{toolaskuser.Tool{AskFn: ask}}, nil
	}}}
	var got llm.ChatRequest
	step := 0
	e.Client = extensionInspectClient(func(req llm.ChatRequest) llm.ChatResponse {
		step++
		got = req
		if step == 1 {
			return extensionCall("enable", "enable_capability", `{"id":"questions"}`)
		}
		return extensionAnswer()
	})
	subagentAgent, subagentAgentErr := Subagent(e, "explore")
	if subagentAgentErr != nil {
		t.Fatal(subagentAgentErr)
	}
	if _, err := subagentAgent.Run(t.Context(), "Try the configured pack"); err != nil {
		t.Fatal(err)
	}
	for _, def := range got.Tools {
		if def.Name == "ask_user" {
			t.Fatal("child acquired ask_user")
		}
	}
	found := false
	for _, m := range got.Messages {
		if m.Role == llm.RoleTool && strings.Contains(m.Content, "unavailable to this role") {
			found = true
		}
	}
	if !found {
		t.Fatal("missing role exclusion diagnostic")
	}
}
