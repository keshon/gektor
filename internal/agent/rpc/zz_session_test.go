package rpc

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/permission"
)

func requestResult(t *testing.T, cfg Config, method string, params any) map[string]any {
	t.Helper()
	data, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	line := fmt.Sprintf(`{"id":1,"method":%q,"params":%s}`, method, data)
	out := runServe(t, cfg, []string{line})
	return out.waitFor(t, 5*time.Second, func(m map[string]any) bool { return m["id"] == float64(1) })
}

func TestOpenStructuredHistory(t *testing.T) {
	cfg := testServerConfig(t, &stubChat{responses: []llm.ChatResponse{{Message: llm.Message{
		Role: llm.RoleAssistant, Content: "example\nTool call a shell {}\nHistorical reasoning: literal", Reasoning: "real",
	}}}})
	run := requestResult(t, cfg, "run", map[string]string{"task": "example"})
	id := run["result"].(map[string]any)["session_id"]
	for _, structured := range []bool{false, true} {
		result := requestResult(t, cfg, "session.open", map[string]any{"session_id": id, "structured": structured})
		rows := result["result"].(map[string]any)["rows"].([]any)
		last := rows[len(rows)-1].(map[string]any)
		if structured {
			if last["reasoning"] != "real" || last["tool_calls"] != nil || last["text"] != "example\nTool call a shell {}\nHistorical reasoning: literal" {
				t.Fatal(last)
			}
		} else if !strings.Contains(last["text"].(string), "Historical reasoning: real") {
			t.Fatal(last)
		}
	}
}

func TestSavedSessionRoundTrip(t *testing.T) {
	stub := &stubChat{responses: []llm.ChatResponse{{Message: llm.Message{Role: llm.RoleAssistant, Content: "done"}}}}
	cfg := testServerConfig(t, stub)
	call := func(method string, params map[string]string) map[string]any {
		t.Helper()
		reply := requestResult(t, cfg, method, params)
		result, ok := reply["result"].(map[string]any)
		if !ok {
			t.Fatal(reply)
		}
		return result
	}
	a := call("run", map[string]string{"task": "first"})
	id := a["session_id"].(string)
	p := map[string]string{"session_id": id}
	hits, err := SearchSessions(t.Context(), cfg.Directory, cfg.Sessions, "DONE")
	if err != nil || len(hits) != 1 || hits[0] != id {
		t.Fatal(hits, err)
	}
	before := call("session.open", p)
	p["task"] = "next"
	b := call("session.resume", p)
	if b["session_id"] != id || b["run_id"] == a["run_id"] {
		t.Fatal(b)
	}
	after := call("session.open", p)
	if after["total"].(float64) <= before["total"].(float64) {
		t.Fatal(after)
	}
	fork := call("session.fork", p)
	if fork["session_id"] == id || call("session.open", p)["total"] != after["total"] {
		t.Fatal(fork)
	}
	listed := requestResult(t, cfg, "session.list", nil)
	if len(listed["result"].([]any)) != 2 {
		t.Fatal(listed)
	}
	cfg.Sessions = t.TempDir()
	if err := os.Rename(filepath.Join(cfg.Directory, fork["session_id"].(string)), filepath.Join(cfg.Sessions, id)); err != nil {
		t.Fatal(err)
	}
	pin, err := json.Marshal(map[string]any{"session_id": "tui:" + id, "pinned": true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ManageSession(cfg.Directory, cfg.Sessions, "other", "session.pin", pin); err == nil {
		t.Fatal("accepted wrong workspace")
	}
	if _, err := ManageSession(cfg.Directory, cfg.Sessions, cfg.Run.Env.WS.Root(), "session.compact", pin); err == nil {
		t.Fatal("allowed compaction through library")
	}
	if _, err := ManageSession(cfg.Directory, cfg.Sessions, cfg.Run.Env.WS.Root(), "session.pin", pin); err != nil {
		t.Fatal(err)
	}
	tui := map[string]string{"session_id": "tui:" + id, "task": "from desktop"}
	if call("session.resume", tui)["session_id"] != "tui:"+id || call("session.open", p)["total"] != after["total"] {
		t.Fatal("session roots collided")
	}
	index, err := SessionIndex(t.Context(), cfg.Directory, cfg.Sessions)
	if err != nil || !strings.Contains(string(index), "tui:"+id) || strings.Contains(string(index), "archive_messages") {
		t.Fatal(string(index), err)
	}
	var saved []struct {
		ID   string `json:"session_id"`
		Path string `json:"session_path"`
	}
	if err := json.Unmarshal(index, &saved); err != nil {
		t.Fatal(err)
	}
	for key, root := range map[string]string{id: cfg.Directory, "tui:" + id: cfg.Sessions} {
		var path string
		for _, row := range saved {
			if row.ID == key {
				path = row.Path
			}
		}
		if path != filepath.Join(root, id) {
			t.Fatalf("session %q path = %q", key, path)
		}
	}
	other := testServerConfig(t, stub)
	other.Directory = cfg.Directory
	other.Sessions = cfg.Sessions
	if got := requestResult(t, other, "session.list", nil); len(got["result"].([]any)) != 0 {
		t.Fatal(got)
	}
	for _, method := range []string{"session.open", "session.resume", "session.fork"} {
		if got := requestResult(t, other, method, p); got["error"] == nil {
			t.Fatal(got)
		}
		if got := requestResult(t, cfg, method, map[string]string{"session_id": "../" + id}); got["error"] == nil {
			t.Fatal(got)
		}
	}
}

func TestSteeringPreference(t *testing.T) {
	cfg := testServerConfig(t, &hangForever{})
	enabled := true
	cfg.Steering = func(next *bool) (bool, error) {
		if next != nil {
			enabled = *next
		}
		return enabled, nil
	}
	params := map[string]any{"persist": true, "enabled": false, "run_id": "stale"}
	stale := requestResult(t, cfg, "input.steering", params)
	if stale["error"] == nil || !enabled {
		t.Fatal(stale)
	}
	delete(params, "run_id")
	saved := requestResult(t, cfg, "input.steering", params)
	if saved["error"] != nil || enabled {
		t.Fatal(saved)
	}
	delete(params, "enabled")
	read := requestResult(t, cfg, "input.steering", params)
	data, _ := read["result"].(map[string]any)
	if data["enabled"] != false {
		t.Fatal(read)
	}
}

func TestLiveQueueTargetsOnlyCurrentRun(t *testing.T) {
	cfg := testServerConfig(t, &hangForever{})
	in, w := io.Pipe()
	out := &outLines{ch: make(chan string, 256)}
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	go func() { done <- Serve(ctx, cfg, in, out) }()
	defer func() { cancel(); w.Close(); <-done }()
	if _, err := fmt.Fprintln(w, `{"id":1,"method":"run","params":{"task":"wait"}}`); err != nil {
		t.Fatal(err)
	}
	start := out.waitFor(t, 5*time.Second, func(m map[string]any) bool { return m["event"] == "run_start" })
	id := start["run_id"].(string)
	for i, method := range []string{"input.submit", "respond", "cancel"} {
		n := 100 + i
		if _, err := fmt.Fprintf(w, `{"id":%d,"method":%q,"params":{"run_id":"stale","text":"old"}}`+"\n", n, method); err != nil {
			t.Fatal(err)
		}
		reply := out.waitFor(t, 5*time.Second, func(m map[string]any) bool { return m["id"] == float64(n) })
		if reply["error"] == nil {
			t.Fatal(reply)
		}
	}
	for i, c := range []struct{ method, extra, want string }{
		{"input.submit", `,"text":"hello"`, "hello"},
		{"input.edit", `,"id":1,"text":"changed"`, "changed"},
		{"input.steering", `,"enabled":true`, "changed"},
		{"input.list", "", "changed"},
		{"input.remove", `,"id":1`, `"items":[]`},
		{"cancel", "", `"ok":true`},
	} {
		n := i + 2
		if _, err := fmt.Fprintf(w, "{\"id\":%d,\"method\":%q,\"params\":{\"run_id\":%q%s}}\n", n, c.method, id, c.extra); err != nil {
			t.Fatal(err)
		}
		m := out.waitFor(t, 5*time.Second, func(m map[string]any) bool { return m["id"] == float64(n) })
		raw, err := json.Marshal(m["result"])
		if err != nil || !strings.Contains(string(raw), c.want) {
			t.Fatal(m)
		}
	}
}

func TestWorkflowRPCPlanAndCancellation(t *testing.T) {
	cfg := testServerConfig(t, &hangForever{})
	cfg.Workflow = func(ctx context.Context, method string, raw json.RawMessage, gate permission.Gate, emit func(string, map[string]any)) (any, error) {
		if method == "workflow.runs" {
			return []string{}, nil
		}
		emit("workflow_run", map[string]any{"workflow_run_id": "stored"})
		<-ctx.Done()
		return nil, ctx.Err()
	}
	cfg.Run.Plan = true
	if got := requestResult(t, cfg, "workflow.runs", nil); got["error"] != nil {
		t.Fatal(got)
	}
	for _, method := range []string{"workflow.run", "workflow.review", "workflow.test_step", "workflow.test"} {
		if got := requestResult(t, cfg, method, nil); got["error"] == nil {
			t.Fatal(got)
		}
	}
	cfg.Run.Plan = false
	in, w := io.Pipe()
	out := &outLines{ch: make(chan string, 256)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, cfg, in, out) }()
	defer func() { cancel(); w.Close(); <-done }()
	if _, err := fmt.Fprintln(w, `{"id":1,"method":"workflow.run","params":{}}`); err != nil {
		t.Fatal(err)
	}
	event := out.waitFor(t, 5*time.Second, func(m map[string]any) bool { return m["event"] == "workflow_run" })
	if event["workflow_run_id"] != "stored" {
		t.Fatal(event)
	}
	for i, method := range []string{"input.submit", "run", "cancel"} {
		id := i + 2
		if _, err := fmt.Fprintf(w, `{"id":%d,"method":%q,"params":{"run_id":%q,"text":"wrong","task":"other"}}`+"\n", id, method, event["run_id"]); err != nil {
			t.Fatal(err)
		}
		reply := out.waitFor(t, 5*time.Second, func(m map[string]any) bool { return m["id"] == float64(id) })
		if (reply["error"] == nil) != (method == "cancel") {
			t.Fatal(reply)
		}
	}
	out.waitFor(t, 5*time.Second, func(m map[string]any) bool { return m["id"] == float64(1) && m["error"] != nil })
}

func TestSessionManagement(t *testing.T) {
	stub := &stubChat{responses: []llm.ChatResponse{{Message: llm.Message{Role: llm.RoleAssistant, Content: "done"}}}}
	cfg := testServerConfig(t, stub)
	run := requestResult(t, cfg, "run", map[string]string{"task": "start"})
	id := run["result"].(map[string]any)["session_id"].(string)
	other := testServerConfig(t, stub)
	other.Directory = cfg.Directory
	p := map[string]any{"session_id": id, "title": "Updated", "pinned": true}
	for _, method := range []string{"session.rename", "session.pin", "session.delete"} {
		if requestResult(t, other, method, p)["error"] == nil {
			t.Fatalf("%s crossed workspaces", method)
		}
	}
	for _, method := range []string{"session.rename", "session.pin", "session.pin"} {
		if reply := requestResult(t, cfg, method, p); reply["error"] != nil {
			t.Fatal(reply)
		}
	}
	row := requestResult(t, cfg, "session.list", nil)["result"].([]any)[0].(map[string]any)
	if row["title"] != "Updated" || row["pinned"] != true {
		t.Fatal(row)
	}
	if requestResult(t, cfg, "session.compact", p)["error"] == nil {
		t.Fatal("compacted without confirmation")
	}
	if requestResult(t, cfg, "session.delete", p)["error"] == nil {
		t.Fatal("missing confirmation")
	}
	p["confirm"] = true
	reply := requestResult(t, cfg, "session.compact", p)
	counts, _ := reply["result"].(map[string]any)
	if counts["before"] == nil || counts["after"] != counts["before"] {
		t.Fatal("short session must report unchanged context size", reply)
	}
	if requestResult(t, other, "session.delete", p)["error"] == nil {
		t.Fatal("deleted across workspaces")
	}
	if reply := requestResult(t, cfg, "session.delete", p); reply["error"] != nil {
		t.Fatal(reply)
	}
	if len(requestResult(t, cfg, "session.list", nil)["result"].([]any)) != 0 {
		t.Fatal("not deleted")
	}
}

func TestBoundProfileMismatch(t *testing.T) {
	cfg := testServerConfig(t, &stubChat{responses: []llm.ChatResponse{{Message: llm.Message{Role: llm.RoleAssistant, Content: "done"}}}})
	cfg.Run.Env.LaunchProfile = "local.json"
	reply := requestResult(t, cfg, "run", map[string]string{"task": "private"})
	id := reply["result"].(map[string]any)["session_id"].(string)
	index, err := SessionIndex(t.Context(), cfg.Directory, cfg.Sessions)
	if err != nil || !strings.Contains(string(index), "local.json") {
		t.Fatal(string(index), err)
	}
	cfg.Run.Env.LaunchProfile = "other.json"
	for _, method := range []string{"session.resume", "session.fork"} {
		reply = requestResult(t, cfg, method, map[string]string{"session_id": id, "task": "next"})
		if !strings.Contains(fmt.Sprint(reply["error"]), "profile") {
			t.Errorf("%s ignored profile: %v", method, reply)
		}
	}
}

func TestSessionImage(t *testing.T) {
	cfg := testServerConfig(t, &stubChat{responses: []llm.ChatResponse{{Message: llm.Message{Role: llm.RoleAssistant, Content: "ok"}}}})
	cfg.Sessions = filepath.Join(t.TempDir(), "sessions")
	cfg.Run.Env.Vision = true
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 800, 400))); err != nil {
		t.Fatal(err)
	}
	src := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data.Bytes())
	run := requestResult(t, cfg, "run", map[string]any{"task": "photo", "images": []string{src}})
	id := run["result"].(map[string]any)["session_id"]
	opened := requestResult(t, cfg, "session.open", map[string]any{"session_id": id, "structured": true, "attachments": true})
	rows := opened["result"].(map[string]any)["rows"].([]any)
	var found bool
	for _, item := range rows {
		row := item.(map[string]any)
		if refs, ok := row["images"].([]any); ok {
			found = row["text"] == "photo" && refs[0].(map[string]any)["id"] == "attachment:1"
		}
	}
	if !found {
		t.Fatal("missing image", rows)
	}
	get := func(ref string, full bool) map[string]any {
		return requestResult(t, cfg, "session.image", map[string]any{"session_id": id, "attachment": ref, "full": full})
	}
	if get("attachment:1", true)["result"] != src {
		t.Fatal("original not restored")
	}
	thumb := get("attachment:1", false)["result"].(string)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(thumb, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	size, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || size.Width >= 800 || size.Width != size.Height*2 {
		t.Fatal(size, err)
	}
	for _, bad := range []string{"attachment:2", "../secret.png", "attachment:0"} {
		if get(bad, false)["error"] == nil {
			t.Fatal("accepted", bad)
		}
	}

	other := testServerConfig(t, &stubChat{})
	other.Directory, other.Sessions = cfg.Directory, cfg.Sessions
	denied := requestResult(t, other, "session.image", map[string]any{"session_id": id, "attachment": "attachment:1"})
	if denied["error"] == nil {
		t.Fatal("image crossed workspaces")
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(cfg.Sessions), "images", "clipboard-*.png"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	if get("attachment:1", false)["error"] == nil {
		t.Fatal("missing image returned")
	}
}
