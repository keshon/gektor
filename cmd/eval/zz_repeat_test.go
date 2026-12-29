package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepeatStatsExcludeErrorsAndSeparateOrder(t *testing.T) {
	a := Result{Steps: 3, Passed: true, ToolSequence: []string{"read", "write"}, FinalAnswerSHA256: "a"}
	b := Result{Steps: 6, Passed: true, ToolSequence: []string{"write", "read"}, FinalAnswerSHA256: "b"}
	if compareRepeats([]Result{a, {Skipped: true}}) != nil {
		t.Fatal("one observation is not a repeat")
	}
	stats := compareRepeats([]Result{a, a})
	if !stats.AllPassed || stats.DistinctSequences != 1 || stats.DistinctAnswers != 1 {
		t.Fatal(stats)
	}
	stats = compareRepeats([]Result{a, b, {Errored: true, Steps: 99}})
	if stats.AllPassed || stats.MinSteps != 3 || stats.MaxSteps != 6 || stats.DistinctSequences != 2 || stats.DistinctAnswers != 2 {
		t.Fatal(stats)
	}
}

func TestSerialReplayKeepsInputAndResetsFiles(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "sampling.json")
	const data = `{"version":1,"provider":{"kind":"llama","url":"http://127.0.0.1:1","model":"ignored"},"generation":{"max_tokens":4096,"sampling":{"seed":0,"temperature":0,"thinking_budget_tokens":0}}}`
	err := os.WriteFile(profile, []byte(data), 0600)
	if err != nil {
		t.Fatal(err)
	}
	sampling, err := loadSampling(profile, "llama")
	if err != nil {
		t.Fatal(err)
	}
	_, err = loadSampling(profile, "openai")
	if err == nil {
		t.Fatal("ignored provider mismatch")
	}

	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Error(readErr)
		}
		select {
		case requests <- string(body):
		default:
			t.Error("unexpected extra request")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()

	settings := trialSettings{parent: t.TempDir(), sampling: sampling}
	dir := t.TempDir()
	probe := Probe{Name: "stable", Task: "say done", Verify: []Check{{Type: "file_absent", Path: "stamp"}, {Type: "shell", Cmd: "echo ok > stamp"}}}
	var first Result
	for i := 1; i <= 2; i++ {
		result := runOnce(t.Context(), probe, i, dir, "llama", server.URL, "local", 8192, 1024, false, "", "", false, "baseline", true, settings)
		if !result.Passed || result.Errored || result.FinalAnswerSHA256 == "" {
			t.Fatal(result.RunError, result.Failures)
		}
		if first.Workspace == result.Workspace {
			t.Fatal("reused evidence directory")
		}
		first = result
	}
	if len(requests) != 2 {
		t.Fatalf("got %d requests", len(requests))
	}
	body := <-requests
	if body != <-requests {
		t.Fatal("first wire request changed across repeats")
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal([]byte(body), &fields)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"temperature", "seed", "thinking_budget_tokens"} {
		if string(fields[key]) != "0" {
			t.Fatalf("%s not zero: %s", key, fields[key])
		}
	}
	if !strings.Contains(string(fields["chat_template_kwargs"]), `"enable_thinking":false`) || string(fields["max_tokens"]) != "1024" {
		t.Fatal("wrong template or response budget")
	}
}
