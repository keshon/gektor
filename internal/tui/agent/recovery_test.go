package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/workspace"
)

func TestFailureRecoveryHints(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		err  error
		want string
	}{
		{agent.ErrMaxSteps, "/max-steps"}, {agent.ErrRunBudget, "follow-up"},
		{&llm.APIError{Status: 401}, "credentials"}, {&llm.APIError{Status: 400}, "request settings"},
		{&llm.APIError{Status: 503}, "saved checkpoint"},
		{&llm.APIError{Status: 429, Body: "token limit per minute", RetryAfter: 5622 * time.Millisecond}, "after the 5.622s cooldown"},
		{&llm.APIError{Status: 429}, "Provider rate limit"},
		{&llm.APIError{Status: 429, Permanent: true}, "quota, billing or spend"},
		{errors.New("checkpoint failed"), "try the summary again"},
	} {
		if got := recoveryHint(tc.err, now, now); !strings.Contains(got, tc.want) {
			t.Fatalf("%v: %s", tc.err, got)
		}
	}
}

func TestRateLimitRecoveryWaitDoesNotRestart(t *testing.T) {
	failedAt := time.Now()
	err := &llm.APIError{Status: 429, RetryAfter: 30 * time.Second}
	remaining := recoveryHint(err, failedAt, failedAt.Add(20*time.Second))
	if !strings.Contains(remaining, "after the 10s cooldown") {
		t.Fatal(remaining)
	}
	if wait := providerRetryDelay(err, failedAt, failedAt.Add(20*time.Second)); wait != 10*time.Second {
		t.Fatal(wait)
	}
	elapsed := recoveryHint(err, failedAt, failedAt.Add(time.Minute))
	if !strings.Contains(elapsed, "wait has elapsed") {
		t.Fatal(elapsed)
	}
}

func TestRetryWaitsForProviderCooldown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := testModel()
		done := make(chan doneMsg, 1)
		m.send = func(msg tea.Msg) { done <- msg.(doneMsg) }
		failedAt := time.Now()
		const cooldown = 25 * time.Second
		calls := 0
		m.startRun(func(context.Context) (string, error) {
			calls++
			if calls == 1 {
				return "", &llm.APIError{Status: 429, RetryAfter: cooldown}
			}
			if time.Since(failedAt) < cooldown {
				return "", errors.New("retried before provider cooldown")
			}
			return "recovered", nil
		})
		m.testUpdate(<-done)
		time.Sleep(5 * time.Second)
		m.retryRun()
		if result := <-done; result.err != nil || result.answer != "recovered" {
			t.Fatalf("retry did not recover: %+v", result)
		}
		if elapsed := time.Since(failedAt); elapsed != cooldown {
			t.Fatalf("retry did not wait only the remaining cooldown: %s", elapsed)
		}
		m.workers.Wait()
	})
}

func TestRateLimitProgressShowsCountdownAndClearsOnNextAttempt(t *testing.T) {
	m := sizeModelTo(t, runningModel(t), 120, 34)
	badge := func() string { return ansi.Strip(m.badgeLine(m.headerBadges())) }
	m.handleEvent(events.Event{Name: "progress", Fields: map[string]any{
		"phase": "retry", "retry_reason": "rate_limit", "retry_status": 429, "retry_delay_ms": int64(5622),
	}})
	m.progressStarted = time.Now().Add(-2 * time.Second)
	if got := badge(); !strings.Contains(got, "429 RETRY 4s") {
		t.Fatal(got)
	}
	m.handleEvent(events.Event{Name: "progress", Fields: map[string]any{"phase": "retry"}})
	if got := badge(); !strings.Contains(got, "RETRY") || strings.Contains(got, "429") || strings.Contains(got, "4s") {
		t.Fatal(got)
	}
	m.handleEvent(events.Event{Name: "progress", Fields: map[string]any{"phase": "waiting"}})
	if got := badge(); strings.Contains(got, "RETRY") {
		t.Fatal(got)
	}
}

func TestRunFailureAppearsOnceAndDoesNotShrinkComposer(t *testing.T) {
	m := sizeModelTo(t, testModel(), 120, 34)
	m.input.SetValue("preserved draft")
	m.fitBottom()
	height := m.transcript.Viewport.Height()
	m.testUpdate(doneMsg{err: errors.New("checkpoint failed: summary limit reached")})
	view := ansi.Strip(m.testView().Content)
	if strings.Count(view, "summary limit reached") != 1 || !strings.Contains(view, "try the summary again") {
		t.Fatal(view)
	}
	// Idle adds its normal shortcut row; the error itself stays in history.
	if m.transcript.Viewport.Height() != height-1 || m.input.Value() != "preserved draft" {
		t.Fatal("failure changed composer layout or draft")
	}
	if !strings.Contains(ansi.Strip(m.badgeLine(m.headerBadges())), "ERROR") {
		t.Fatal("persistent failure status is missing")
	}
}

func TestReceiptShowsRunnerWarningsAndRemainingWork(t *testing.T) {
	m := sizeModel(t, testModel())
	m.handleEvent(events.Event{Name: "outcome", Fields: map[string]any{
		"outcome": "incomplete", "warnings": []string{"boundary save failed"}, "open_todos": []string{"verify changes"}, "summary": "Budget expired after editing",
	}})
	b := m.transcript.blocks[len(m.transcript.blocks)-1]
	text := ansi.Strip(strings.Join(receiptText(b, defaultStyles(), 80), "\n"))
	for _, want := range []string{"boundary save failed", "verify changes", "Budget expired after editing"} {
		if !strings.Contains(text, want) {
			t.Fatal("receipt lost", want, text)
		}
	}
}

func TestFailedToolRespectsCompactView(t *testing.T) {
	b := block{role: roleTool, text: `run_program {"program":"go","args":["test"]}`, failed: true, result: "exit_code: 1\ncompile failed at main.go:9"}
	opts := tagged()
	opts.hideTools = true
	text := ansi.Strip(renderBlock(b, defaultStyles(), opts, 80))
	if strings.Contains(text, "compile failed at main.go:9") || !strings.Contains(text, "×") {
		t.Fatal(text)
	}
	opts.hideTools = false
	if text := ansi.Strip(renderBlock(b, defaultStyles(), opts, 80)); !strings.Contains(text, "compile failed at main.go:9") {
		t.Fatal(text)
	}
}

func TestSessionScanDistinguishesMissingBrokenAndOversize(t *testing.T) {
	root := t.TempDir()
	if _, _, err := scanSessions(filepath.Join(root, "missing"), nil, false); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(root, "file")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := scanSessions(blocker, nil, false); err == nil {
		t.Fatal("store error hidden")
	}
	for _, id := range []string{"bad", "large"} {
		dir := filepath.Join(root, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Truncate(filepath.Join(root, "large", "state.json"), 64<<20); err != nil {
		t.Fatal(err)
	}
	entries, _, err := scanSessions(root, nil, false)
	if err != nil || len(entries) != 2 {
		t.Fatalf("%v %v", entries, err)
	}
	for _, e := range entries {
		if e.preview == "" {
			t.Fatal("missing reason", e)
		}
		if e.id == "large" && e.status != "Too large to index" {
			t.Fatal(e)
		}
		if e.id == "bad" && e.status != "Unreadable" {
			t.Fatal(e)
		}
	}
}

func TestMissingImagePreservesDraft(t *testing.T) {
	m := sizeModel(t, testModel())
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	m.ws, m.state = ws, stDone
	m.input.SetValue("inspect @missing.png")
	m.followUp()
	if m.input.Value() != "inspect @missing.png" || m.state != stDone {
		t.Fatal("draft lost or model started")
	}
}

func TestSavedRunFailureAppearsInSessionIndex(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "failed")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s := conversation.New([]llm.Message{{Role: llm.RoleSystem, Content: "sys"}, {Role: llm.RoleUser, Content: "task"}})
	s.Runs = []conversation.Run{{Start: 1, End: 2, Outcome: "failed", Error: "backend disconnected"}}
	if err := s.Save(filepath.Join(dir, "state.json")); err != nil {
		t.Fatal(err)
	}
	entries, _, err := scanSessions(root, nil, false)
	if err != nil || len(entries) != 1 || entries[0].status != "failed" || entries[0].preview != "backend disconnected" {
		t.Fatalf("%+v %v", entries, err)
	}
	m := sizeModel(t, testModel())
	m.appendSavedRun(s)
	text := m.transcript.blocks[len(m.transcript.blocks)-1].text
	if m.transcript.blocks[len(m.transcript.blocks)-1].role != roleError {
		t.Fatal("failure can be hidden with system notices")
	}
	if !strings.Contains(text, "backend disconnected") || !strings.Contains(text, "follow-up") {
		t.Fatal(text)
	}
}

func TestSessionScanErrorPreservesExistingEntries(t *testing.T) {
	m := sizeModel(t, testModel())
	old := []sessionEntry{{id: "kept", title: "saved work"}}
	m.savedSessions = old
	m.sessions = &sessionsState{entries: old, all: old, loading: true}
	m.acceptSessions(sessionsLoadedMsg{revision: m.sessionRevision, root: m.sessionRoot(), err: errors.New("store unavailable")})
	if len(m.savedSessions) != 1 || len(m.sessions.entries) != 1 || m.sessions.loading || m.sessions.flash != "store unavailable" {
		t.Fatal("scan failure hid existing sessions or its error")
	}
}
