package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFollowUpReloadsHistoryAfterCheckedEdit(t *testing.T) {
	for _, original := range []string{"before", "unexpected"} {
		t.Run(original, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				if calls.Add(1) == 2 {
					for _, text := range []string{"first task", "first answer", "next task"} {
						if !strings.Contains(string(body), text) {
							t.Errorf("missing %s", text)
						}
					}
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"first answer"},"finish_reason":"stop"}]}`)
			}))
			defer server.Close()

			seed := t.TempDir()
			err := os.WriteFile(filepath.Join(seed, "file.txt"), []byte(original), 0600)
			if err != nil {
				t.Fatal(err)
			}
			check := Check{Type: "content_equals", Path: "file.txt", Content: "before"}
			turn := followUp{Task: "next task", Before: []Check{check}, EditPath: "file.txt", EditText: "after"}
			err = turn.validate()
			if err != nil {
				t.Fatal(err)
			}
			check.Content = "after"
			probe := Probe{Name: "follow", Task: "first task", Seed: seed, FollowUps: []followUp{turn}, Verify: []Check{check}}
			result := runOnce(t.Context(), probe, 1, t.TempDir(), "llama", server.URL, "local", 131072, 1024, false, "", "", false, "baseline", true)
			if original == "before" {
				if !result.Passed || result.Errored || result.Steps != 2 || calls.Load() != 2 {
					t.Fatalf("turns=%d, steps=%d: %s %v", calls.Load(), result.Steps, result.RunError, result.Failures)
				}
				return
			}

			if result.Passed || result.Errored || calls.Load() != 1 || !strings.Contains(result.RunError, "turn 1") {
				t.Fatalf("unexpected continuation: %d %s", calls.Load(), result.RunError)
			}
			data, err := os.ReadFile(filepath.Join(result.Workspace, "file.txt"))
			if err != nil || string(data) != original {
				t.Fatalf("overwrote prior failure: %s %v", data, err)
			}
		})
	}
}
