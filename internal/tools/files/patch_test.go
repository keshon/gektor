package files

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/workspace"
)

func TestPatchBatchUsesOneProposalAndReportsEachEdit(t *testing.T) {
	ws, dir := testWS(t)
	gap := strings.Repeat("unchanged\n", 12)
	before := "first\n" + gap + "last"
	want := "FIRST\ninserted\n" + gap + "LAST\n"
	writeTmp(t, dir, "file.txt", before)
	args := json.RawMessage(`{"path":"file.txt","edits":[
		{"old_content":"last","new_content":"LAST\n"},
		{"old_content":"first","new_content":"FIRST\ninserted"}
	]}`)

	proposal := Proposal(ws, "patch_file", args)
	if !proposal.Current(ws) || strings.Count(proposal.Text, "\n@@ ") != 2 ||
		strings.Count(proposal.Text, "--- file.txt") != 1 || Preview(ws, "patch_file", args) != proposal.Text {
		t.Fatalf("unexpected approval evidence:\n%s", proposal.Text)
	}
	registry := agent.NewRegistry(Patch{WS: ws})
	result, err := registry.Run(t.Context(), "patch_file", args)
	if err != nil || !strings.Contains(result, "Edit 1: original lines 14-14") ||
		!strings.Contains(result, "Edit 2: original lines 1-1") ||
		!strings.HasSuffix(result, proposal.Text) || proposal.Current(ws) {
		t.Fatalf("%v\n%s", err, result)
	}
	got, err := os.ReadFile(filepath.Join(dir, "file.txt"))
	if err != nil || string(got) != want {
		t.Fatalf("got %q, want %q: %v", got, want, err)
	}

	if _, err := exec.LookPath("git"); err == nil {
		copyDir := t.TempDir()
		writeTmp(t, copyDir, "file.txt", before)
		cmd := exec.CommandContext(t.Context(), "git", "-c", "core.autocrlf=false", "apply", "-")
		cmd.Dir = copyDir
		cmd.Stdin = strings.NewReader(proposal.Text)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git apply: %v\n%s\n%s", err, out, proposal.Text)
		}
		got, err := os.ReadFile(filepath.Join(copyDir, "file.txt"))
		if err != nil || string(got) != want {
			t.Fatalf("diff produced %q, want %q: %v", got, want, err)
		}
	}
}

func TestPatchBatchRejectsEveryEditWhenOneFails(t *testing.T) {
	ws, dir := testWS(t)
	before := "first line\nsecond line\nsecond line\n"
	writeTmp(t, dir, "file.txt", before)
	tool := Patch{WS: ws}
	for _, tt := range []struct{ edit, reason string }{
		{`{"old_content":"missing","new_content":"x"}`, "not found"},
		{`{"old_content":"second line","new_content":"x"}`, "appears 2 times"},
		{`{"old_content":"first line","new_content":"x"}`, "overlap"},
	} {
		args := json.RawMessage(`{"path":"file.txt","edits":[{"old_content":"first","new_content":"FIRST"},` + tt.edit + `]}`)
		_, err := tool.Run(t.Context(), args)
		if err == nil || !strings.Contains(err.Error(), tt.reason) {
			t.Fatal(tt, err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "file.txt"))
		if err != nil || string(got) != before {
			t.Fatalf("rejected batch changed file: %q, %v", got, err)
		}
	}
}

func TestPatchFile_ReplacesUniqueOccurrence(t *testing.T) {
	dir := t.TempDir()
	ws, _ := workspace.New(dir)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	path := filepath.Join(dir, "game.js")
	if err := os.WriteFile(path, []byte("let score = 0;\nfunction draw() {}\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	tool := Patch{WS: ws}
	args, _ := json.Marshal(map[string]string{
		"path":        "game.js",
		"old_content": "let score = 0;",
		"new_content": "let score = 0;\nlet lives = 3;",
	})
	if _, err := tool.Run(context.Background(), args); err != nil {
		t.Fatalf("Run: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read result: %v", err)
	}
	want := "let score = 0;\nlet lives = 3;\nfunction draw() {}\n"
	if string(got) != want {
		t.Fatalf("content = %q, want %q", got, want)
	}
}

func TestPatchFile_MissingContentErrors(t *testing.T) {
	dir := t.TempDir()
	ws, _ := workspace.New(dir)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	os.WriteFile(filepath.Join(dir, "game.js"), []byte("let score = 0;\n"), 0o644)

	tool := Patch{WS: ws}
	args, _ := json.Marshal(map[string]string{
		"path":        "game.js",
		"old_content": "let lives = 3;",
		"new_content": "let lives = 5;",
	})
	if _, err := tool.Run(context.Background(), args); err == nil {
		t.Fatal("expected an error when old_content isn't found, got nil")
	}
}

func TestPatchFile_AmbiguousMatchErrors(t *testing.T) {
	dir := t.TempDir()
	ws, _ := workspace.New(dir)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	os.WriteFile(filepath.Join(dir, "game.js"), []byte("x = 1;\nx = 1;\n"), 0o644)

	tool := Patch{WS: ws}
	args, _ := json.Marshal(map[string]string{
		"path":        "game.js",
		"old_content": "x = 1;",
		"new_content": "x = 2;",
	})
	if _, err := tool.Run(context.Background(), args); err == nil {
		t.Fatal("expected an error when old_content matches more than once, got nil")
	}
}

func TestPatchFile_UnknownFieldErrors(t *testing.T) {
	dir := t.TempDir()
	ws, _ := workspace.New(dir)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	os.WriteFile(filepath.Join(dir, "game.js"), []byte("x\n"), 0o644)

	tool := Patch{WS: ws}
	args, _ := json.Marshal(map[string]string{"path": "game.js", "command": "sed"})
	if _, err := tool.Run(context.Background(), args); err == nil {
		t.Fatal("expected error for unknown field")
	}
}

func TestPatchPreservesCRLFReplacement(t *testing.T) {
	dir := t.TempDir()
	ws, _ := workspace.New(dir)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	path := filepath.Join(dir, "x.txt")
	os.WriteFile(path, []byte("alpha\r\nbeta\r\n"), 0600)
	_, err := (Patch{WS: ws}).Run(context.Background(), json.RawMessage(`{"path":"x.txt","old_content":"beta","new_content":"new\r\nline"}`))
	body, _ := os.ReadFile(path)
	if err != nil || strings.Contains(string(body), "\r\r\n") || string(body) != "alpha\r\nnew\r\nline\r\n" {
		t.Fatalf("repro failed %q %v", body, err)
	}

}
