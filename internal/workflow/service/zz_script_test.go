package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/workflow"
	scriptnode "github.com/keshon/gektor/internal/workflow/nodes/script"
	"github.com/keshon/gektor/internal/workflow/script"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workspace"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "workflow" && os.Args[2] == "internal-script-worker" {
		err := script.Serve(os.Stdin, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestScriptWorkerPreservesDeadline(t *testing.T) {
	node := scriptnode.Definition()
	_, err := node.Execute(t.Context(), json.RawMessage(`{"input":0,"code":"while(true){}"}`))
	if !errors.Is(err, context.DeadlineExceeded) || workflow.OperationFailure(err) != nil {
		t.Fatalf("worker timeout became collectable: %v", err)
	}
	_, err = node.Execute(t.Context(), json.RawMessage(`{"input":0,"code":"throw Error('context deadline exceeded')"}`))
	if failure := workflow.OperationFailure(err); failure == nil || failure.Code != "script_failed" {
		t.Fatalf("script exception lost: %v", err)
	}
}

func TestScriptOperatorSize(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	registry, err := workflow.NewRegistry(scriptnode.Definition())
	if err != nil {
		t.Fatal(err)
	}
	s := service.Service{
		WS: ws, Registry: registry, StoreDir: t.TempDir(),
		AuthorizeResource: func(context.Context, string, string, json.RawMessage) error { return nil },
	}
	// The snapshot and worker would exceed their limits if each < took six bytes.
	raw := []byte(`{"version":4,"name":"Size","steps":[{"id":"js","tool":"script_transform","node_version":1,"args":{"code":"return '` + strings.Repeat("<", 24000) + `'.length;","input":0}}]}`)
	out, err := s.RunSource(t.Context(), raw, "size.json", nil)
	if err != nil || out.Status != "completed" {
		t.Fatalf("run status %q: %v", out.Status, err)
	}
}

func TestScriptSyntax(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	registry, err := workflow.NewRegistry(scriptnode.Definition())
	if err != nil {
		t.Fatal(err)
	}
	s := service.Service{WS: ws, Registry: registry, ValidateOnly: true}
	for _, tc := range []struct{ fields, pointer string }{
		{`"args":{"code":"throw new Error();","input":0}`, ""},
		{`"args":{"code":{"$step":"prev"},"input":0}`, ""},
		{`"args":{"code":"return (","input":{"$step":"prev"}}`, "/args/code"},
		{`"args":{},"for_each":[{"code":"return 1","input":0},{"code":"return (","input":{"$step":"prev"}}]`, "/for_each/1/code"},
		{`"args":{"code":"return 'a\nb';","input":0}`, "/args/code"},
		{`"args":{},"for_each":[{"code":"return (","input":0}]`, "/for_each/0/code"},
	} {
		raw := []byte(`{"version":4,"name":"Syntax","steps":[{"id":"prev","tool":"script_transform","node_version":1,"args":{"code":"return 1;","input":0}},{"id":"js","tool":"script_transform","node_version":1,` + tc.fields + `}]}`)
		_, err := s.RunSource(t.Context(), raw, "syntax.json", nil)
		if tc.pointer == "" && err == nil {
			continue
		}
		var located *workflow.StepError
		if tc.pointer == "" || !errors.As(err, &located) || located.StepID != "js" || located.Pointer != tc.pointer {
			t.Errorf("%s: %v", tc.fields, err)
		}
	}
}

func TestScriptSample(t *testing.T) {
	registry, err := workflow.NewRegistry(scriptnode.Definition())
	if err != nil {
		t.Fatal(err)
	}
	const code = `return [input.$step, typeof fetch, typeof require, typeof process];`
	sample := json.RawMessage(`{"$step":"literal"}`)
	denied := errors.New("denied")
	var decision error
	calls := 0
	s := service.Service{Registry: registry}
	s.AuthorizeResource = func(_ context.Context, name, resource string, args json.RawMessage) error {
		calls++
		if name != "script_transform" || resource != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(code))) {
			t.Fatalf("unexpected permission %s %s", name, resource)
		}
		return decision
	}

	for _, invalid := range []json.RawMessage{nil, {}, []byte("{")} {
		_, err = s.TestScript(t.Context(), code, invalid)
		if err == nil || calls != 0 {
			t.Fatal("invalid sample reached authorization")
		}
	}

	decision = denied
	_, err = s.TestScript(t.Context(), code, sample)
	if !errors.Is(err, denied) || calls != 1 {
		t.Fatalf("denial lost: %v", err)
	}

	decision = nil
	result, err := s.TestScript(t.Context(), code, sample)
	if err != nil || calls != 2 || string(result) != `["literal","undefined","undefined","undefined"]` {
		t.Fatalf("sample result %s, error %v", result, err)
	}
}
