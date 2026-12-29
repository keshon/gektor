package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/keshon/gektor/internal/workflow"
	scriptnode "github.com/keshon/gektor/internal/workflow/nodes/script"
	"github.com/keshon/gektor/internal/workflow/script"
	"github.com/keshon/gektor/internal/workflow/service"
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
