package runner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/llm"
)

func TestDiagnosticsKeepsRetryCauseWithoutProviderText(t *testing.T) {
	dir := t.TempDir()
	s := &Session{cfg: Config{StateFile: filepath.Join(dir, "state.json")}}
	log := s.diagnostics()
	observer := sessionObserver{emitter: events.NewSink(s.cfg.Events)}
	limited := llm.RetryProgress(&llm.APIError{
		Status: http.StatusTooManyRequests, Code: "rate_limit_exceeded", Body: "SECRET provider body",
	})
	limited.Transport, limited.RetryDelayMS = llm.TransportWebSocket, 1706
	limited.Detail = "SECRET provider body"
	observer.progress(limited)
	dropped := llm.RetryProgress(io.ErrUnexpectedEOF)
	dropped.Transport, dropped.Subphase = llm.TransportWebSocket, "websocket_reconnect"
	observer.progress(dropped)
	log.Close()

	raw, err := os.ReadFile(filepath.Join(dir, "diagnostics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRET") {
		t.Fatal("provider text leaked into diagnostics")
	}
	for _, field := range []string{
		`"transport":"WS"`, `"retry_status":429`, `"retry_code":"rate_limit_exceeded"`,
		`"retry_delay_ms":1706`, `"retry_reason":"rate_limit"`,
		`"retry_reason":"connection_closed"`, `"subphase":"websocket_reconnect"`,
	} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("missing %s: %s", field, raw)
		}
	}
}

type bucketProgressClient struct{}

func (bucketProgressClient) Chat(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	for _, n := range []int{0, 1024, 2048} {
		req.OnProgress(llm.Progress{Phase: "prefill", ProcessedTokens: n})
	}
	return llm.ChatResponse{
		Message: llm.Message{Role: llm.RoleAssistant, Content: "done"},
		Usage:   llm.Usage{PromptTokens: 2048, CacheReadKnown: true},
	}, nil
}

func TestSessionDiagnosticsKeepsPrefillBuckets(t *testing.T) {
	dir := t.TempDir()
	s, err := New(Config{Env: testEnv(t, bucketProgressClient{}, nil), Task: "SECRET task", StateFile: filepath.Join(dir, "state.json")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "diagnostics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	var prefix map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record["event"] == "progress" && record["phase"] == "prefill" {
			n++
		}
		if record["phase"] == "request_done" {
			prefix, _ = record["prompt_prefix"].(map[string]any)
			if record["prompt"] != float64(2048) || record["cached"] != float64(0) || record["cache_known"] != true {
				t.Fatalf("known cache miss was not recorded: %v", record)
			}
		}
	}
	if n != 3 {
		t.Fatalf("prefill buckets=%d, want 3", n)
	}
	system, _ := prefix["system"].(string)
	tools, _ := prefix["tools"].(string)
	if prefix["turn_start"] != true || system == "" || tools == "" || strings.Contains(string(raw), "SECRET") {
		t.Fatalf("unsafe or missing prefix diagnostic: %v", prefix)
	}
}

func TestDiagnosticsPersistsBoundariesWithoutContent(t *testing.T) {
	dir := t.TempDir()
	seen := 0
	s := &Session{cfg: Config{StateFile: filepath.Join(dir, "state.json"), Events: eventVisitor(func(events.Event) { seen++ })}}
	log := s.diagnostics()
	s.cfg.Events.Handle(events.Event{Name: "progress", Fields: map[string]any{"phase": "waiting", "subphase": "headers", "request": 2, "detail": "SECRET"}})
	s.cfg.Events.Handle(events.Event{Name: "step", Fields: map[string]any{"text": "SECRET", "tool_calls": []any{map[string]any{"id": "call1", "name": "enable_capability", "args": "SECRET"}}}})
	s.cfg.Events.Handle(events.Event{Name: "tool_result", Fields: map[string]any{"call_id": "call1", "failed": false, "text": "SECRET"}})
	log.Close()
	raw, err := os.ReadFile(filepath.Join(dir, "diagnostics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "SECRET") || seen != 3 {
		t.Fatal(text, seen)
	}
	for _, want := range []string{"run_start", "run_end", "elapsed_ms", "headers", "enable_capability", "call1", "failed"} {
		if !strings.Contains(text, want) {
			t.Fatal("missing", want, text)
		}
	}
	s.cfg.Events.Handle(events.Event{})
	if seen != 4 {
		t.Fatal("sink not restored")
	}
}

func TestDiagnosticsRetainsCacheCountsWithoutPerTokenWrites(t *testing.T) {
	dir := t.TempDir()
	s := &Session{cfg: Config{StateFile: filepath.Join(dir, "state.json")}}
	log := s.diagnostics()
	for i := range 3000 {
		s.cfg.Events.Handle(events.Event{Name: "progress", Fields: map[string]any{
			"phase": "prefill", "request": 5, "prompt": 12000,
			"cached": 8000, "cache_known": true, "processed": 8000 + i,
			"completion": 0, "estimated": false, "detail": "SECRET",
		}})
	}
	for i := range 1000 {
		s.cfg.Events.Handle(events.Event{Name: "progress", Fields: map[string]any{
			"phase": "generating", "request": 5, "prompt": 12000,
			"cached": 8000, "cache_known": true, "processed": 12000,
			"completion": i, "estimated": false,
		}})
	}
	s.cfg.Events.Handle(events.Event{Name: "usage", Fields: map[string]any{
		"step": 4, "prompt": 12000, "completion": 1000, "cached": 8000, "estimated": false,
	}})
	log.Close()
	raw, err := os.ReadFile(filepath.Join(dir, "diagnostics.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) > 9 || strings.Contains(string(raw), "SECRET") {
		t.Fatal("unbounded or sensitive diagnostics", string(raw))
	}
	var usage map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-2]), &usage); err != nil {
		t.Fatal(err)
	}
	if usage["event"] != "usage" || usage["cached"] != float64(8000) || usage["completion"] != float64(1000) {
		t.Fatal(usage)
	}
	if !strings.Contains(string(raw), `"cache_known":true`) || !strings.Contains(string(raw), `"processed":`) {
		t.Fatal("missing cache telemetry", string(raw))
	}
}

func TestDiagnosticsRotatesAndCoalescesProgress(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "diagnostics.jsonl")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 2<<20)), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Session{cfg: Config{StateFile: filepath.Join(dir, "state.json")}}
	log := s.diagnostics()
	for range 100 {
		s.cfg.Events.Handle(events.Event{Name: "progress", Fields: map[string]any{"phase": "prefill", "request": 1}})
	}
	log.Close()
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(raw), `"event":"progress"`) != 1 {
		t.Fatal(string(raw))
	}
}
