package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/roles"
	"github.com/keshon/gektor/internal/workspace"
)

func TestHistoryAuditToolFailureSurvivesReopen(t *testing.T) {
	history := []llm.Message{{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c1", Name: "run_shell", Arguments: []byte(`{}`)}}}, {Role: llm.RoleTool, ToolCallID: "c1", Content: "compiler output\nerror: exit status 1"}}
	blocks := renderHistory(history)
	if len(blocks) != 1 || !blocks[0].failed {
		t.Fatalf("failed tool restored as success: %+v", blocks)
	}
}

func TestHistoryAuditStoppingAcceptsFinalToolResult(t *testing.T) {
	m := sizeModel(t, testModel())
	m.state = stStopping
	m.transcript.blocks = []block{toolCardBlock("c1", "run_shell go test")}
	m.testUpdate(eventMsg(events.Event{Name: "tool_result", Fields: map[string]any{"call_id": "c1", "text": "cancelled", "failed": true}}))
	if m.transcript.blocks[0].open || !m.transcript.blocks[0].failed {
		t.Fatal("final result dropped; cancelled tool card remains running")
	}
}

func TestHistoryAuditFinalStepKeepsFullStreamedResponse(t *testing.T) {
	m := sizeModel(t, testModel())
	body := strings.Repeat("x", 17000)
	m.handleEvent(events.Event{Name: "delta", Fields: map[string]any{"text": body[:8500]}})
	m.handleEvent(events.Event{Name: "delta", Fields: map[string]any{"text": body[8500:]}})
	m.testUpdate(liveFlushMsg{})
	emitter := events.NewSink(eventVisitor(func(ev events.Event) { m.handleEvent(ev) }))
	runner.EmitStep(emitter, "", 0, llm.Message{Role: llm.RoleAssistant, Content: body}, false, 25)
	if len(m.transcript.blocks) != 1 || m.transcript.blocks[0].text != body {
		t.Fatal("complete streamed response replaced by truncated final step")
	}
}

func TestSteerAndLaterAcrossRealSessionRuns(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	const steer = "Do not create stale.txt."
	const later = "Report whether stale.txt exists."
	const last = "Summarize what changed."
	entered, release := make(chan struct{}), make(chan struct{})
	calls := 0
	client := scriptClient(func(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
		calls++
		switch calls {
		case 1:
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return llm.ChatResponse{}, ctx.Err()
			}
			return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
				{ID: "obsolete", Name: "write_file", Arguments: []byte(`{"path":"stale.txt","content":"old intent"}`)},
			}}}, nil
		case 2, 3, 4:
			hasSteer, hasLater, hasLast, withheld := false, false, false, false
			for _, msg := range req.Messages {
				hasSteer = hasSteer || (msg.Role == llm.RoleUser && msg.Content == steer)
				hasLater = hasLater || (msg.Role == llm.RoleUser && msg.Content == later)
				hasLast = hasLast || (msg.Role == llm.RoleUser && msg.Content == last)
				withheld = withheld || (msg.ToolCallID == "obsolete" && msg.ToolStatus == "skipped_for_input")
			}
			if !hasSteer || !withheld || hasLater != (calls >= 3) || hasLast != (calls == 4) {
				return llm.ChatResponse{}, fmt.Errorf("call %d: steer=%v later=%v last=%v withheld=%v", calls, hasSteer, hasLater, hasLast, withheld)
			}
			return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, Content: "Done."}}, nil
		default:
			return llm.ChatResponse{}, errors.New("unexpected additional model call")
		}
	})
	m := sizeModel(t, testModel())
	m.steering = true
	m.stateFile = filepath.Join(t.TempDir(), "state.json")
	m.newSession = func(task, path string, _ []string) (*runner.Session, error) {
		return runner.New(runner.Config{Task: task, StateFile: path, Env: roles.Env{Client: client, WS: ws}})
	}
	done := make(chan doneMsg, 2)
	m.send = func(msg tea.Msg) {
		if d, ok := msg.(doneMsg); ok {
			done <- d
		}
	}
	t.Cleanup(func() {
		m.cancel()
		m.workers.Wait()
	})
	if err := m.startInitial("Create stale.txt", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("initial model request never started")
	}
	m.input.SetValue("/comp")
	m.testKey(tea.KeyPressMsg{Code: tea.KeyTab})
	m.testKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if firstNext(m).Content != "/compact" {
		t.Fatalf("expected /compact at the head of the queue, got %q", firstNext(m).Content)
	}
	for _, text := range []string{later, last} {
		m.input.SetValue(text)
		m.testKey(tea.KeyPressMsg{Code: tea.KeyTab})
	}
	m.input.SetValue(steer)
	m.handleEnter()
	close(release)
	for run := 1; run <= 3; run++ {
		select {
		case d := <-done:
			if d.err != nil {
				t.Fatalf("run %d: %v", run, d.err)
			}
			m.testUpdate(d)
		case <-time.After(5 * time.Second):
			t.Fatalf("run %d never completed", run)
		}
	}
	if m.hasQueued() {
		t.Fatal("next-run queue did not drain")
	}
	compacted := false
	for _, block := range m.transcript.blocks {
		compacted = compacted || strings.Contains(block.text, "nothing to compact") || strings.Contains(block.text, "- compacted:")
	}
	if !compacted {
		t.Fatal("queued local command did not run")
	}
	if _, err := os.Stat(filepath.Join(root, "stale.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("obsolete write reached the workspace: %v", err)
	}
}

func TestNextRunQueueResumesAfterQueuedDialogCloses(t *testing.T) {
	m := runningModel(t)
	m.enqueueNext("/usage", nil)
	m.enqueueNext("/budget 123", nil)
	m.testUpdate(doneMsg{})
	if m.chrome.DialogInfo().Title != "Session usage" || !m.hasQueued() || m.usageSnapshot().Limit != 0 {
		t.Fatal("queue should wait with the usage dialog open")
	}
	m.chrome.Close()
	m.syncControls()
	if m.hasQueued() || m.usageSnapshot().Limit != 123 {
		t.Fatal("queue did not continue after closing the usage dialog")
	}
}

func TestNextRunQueueDoesNotResumeAfterUnsuccessfulRun(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		m := runningModel(t)
		m.interrupted = interrupted
		m.enqueueNext("/budget 123", nil)
		m.openUsage()
		m.testUpdate(doneMsg{err: errors.New("run did not finish")})
		m.chrome.Close()
		m.syncControls()
		if !m.hasQueued() || m.usageSnapshot().Limit != 0 {
			t.Fatalf("closing dialog drained the queue after an unsuccessful run (interrupted=%t)", interrupted)
		}
	}
}

func TestRetryUsesCheckpointAfterSuccessfulToolAndBackendFailure(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := scriptClient(func(_ context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
		calls++
		switch calls {
		case 1:
			return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "write", Name: "write_file", Arguments: []byte(`{"path":"result.txt","content":"written"}`)}}}}, nil
		case 2:
			return llm.ChatResponse{}, errors.New("backend offline")
		case 3:
			found := false
			for _, msg := range req.Messages {
				if msg.Role == llm.RoleTool && msg.ToolCallID == "write" {
					found = true
				}
			}
			if !found {
				return llm.ChatResponse{}, errors.New("retry discarded completed tool checkpoint")
			}
			return llm.ChatResponse{Message: llm.Message{Role: llm.RoleAssistant, Content: "done"}}, nil
		default:
			return llm.ChatResponse{}, errors.New("unexpected replay")
		}
	})
	m := sizeModel(t, testModel())
	m.stateFile = filepath.Join(t.TempDir(), "state.json")
	m.newSession = func(task, path string, _ []string) (*runner.Session, error) {
		return runner.New(runner.Config{Task: task, StateFile: path, Env: roles.Env{Client: client, WS: ws}})
	}
	done := make(chan doneMsg, 1)
	m.send = func(msg tea.Msg) {
		if d, ok := msg.(doneMsg); ok {
			done <- d
		}
	}
	await := func() doneMsg {
		t.Helper()
		select {
		case d := <-done:
			return d
		case <-time.After(5 * time.Second):
			t.Fatal("run never completed")
			return doneMsg{}
		}
	}
	if err := m.startInitial("write result", nil); err != nil {
		t.Fatal(err)
	}
	failed := await()
	if failed.err == nil {
		t.Fatal("expected second-call backend failure")
	}
	m.testUpdate(failed)
	m.command("/retry")
	recovered := await()
	if recovered.err != nil || recovered.answer != "done" {
		t.Fatalf("retry failed: %+v", recovered)
	}
	archive, err := conversation.ReadHistory(m.stateFile)
	if err != nil {
		t.Fatal(err)
	}
	writes := 0
	for _, msg := range archive {
		for _, call := range msg.ToolCalls {
			if call.Name == "write_file" {
				writes++
			}
		}
	}
	if writes != 1 {
		t.Fatalf("write appeared %d times", writes)
	}
}

func TestApplicationHistorySearchUsesSameOpeningPath(t *testing.T) {
	m := settingsModel(t)
	history := []llm.Message{{Role: llm.RoleSystem, Content: "sys"}, {Role: llm.RoleUser, Content: "title"}}
	for i := 0; i < 30; i++ {
		history = append(history, llm.Message{Role: llm.RoleAssistant, Content: fmt.Sprint("Earlier message ", i)})
	}
	target := len(history)
	history = append(history, llm.Message{Role: llm.RoleUser, Content: "UNIQUE_HISTORY_MATCH"})
	for i := 0; i < 20; i++ {
		history = append(history, llm.Message{Role: llm.RoleAssistant, Content: fmt.Sprint("Later message ", i)})
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err := agent.SaveState(path, history); err != nil {
		t.Fatal(err)
	}
	assignSavedWorkspace(t, path, m.wsRoot)
	m.sessions = &sessionsState{entries: []sessionEntry{{dir: filepath.Dir(path), title: "title", historyMatch: true, matchMessage: target}}}
	m.openSelected()
	if len(m.TakeRequests()) != 0 || m.sess == nil || m.transcript.Follow || !strings.Contains(ansi.Strip(m.transcript.Viewport.View()), "UNIQUE_HISTORY_MATCH") {
		t.Fatal("application opening lost match or restarted services")
	}
}

func TestExplicitSuccessfulToolStatusSurvivesErrorText(t *testing.T) {
	failed := false
	blocks := renderHistory([]llm.Message{{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "c", Name: "read_file"}}}, {Role: llm.RoleTool, ToolCallID: "c", Content: "a log example\nerror: printed text", ToolFailed: &failed}})
	if len(blocks) != 1 || blocks[0].failed {
		t.Fatal("successful result inferred as error despite saved status")
	}
}

func TestToolPreviewUpdatesPendingCardAndIsReplacedOnCompletion(t *testing.T) {
	for _, compact := range []bool{true, false} {
		m := sizeModel(t, testModel())
		m.transcript.compact = compact
		m.appendBlock(toolCardBlock("call", "run_shell {}"))
		m.appendBlock(toolCardBlock("other", "read_file {}"))
		for _, text := range []string{"first line\n", "second line"} {
			m.handleEvent(events.Event{Name: "tool_output", Fields: map[string]any{"call_id": "call", "text": text}})
		}
		first := m.transcript.blocks[0]
		if !first.open || first.result != "first line\nsecond line" || m.transcript.blocks[1].result != "" {
			t.Fatalf("preview attached incorrectly: %+v", m.transcript.blocks)
		}
		if !strings.Contains(ansi.Strip(m.testView().Content), "second line") {
			t.Fatal("pending output not visible")
		}
		m.handleEvent(events.Event{Name: "tool_result", Fields: map[string]any{"call_id": "call", "text": "authoritative result", "failed": true}})
		m.handleEvent(events.Event{Name: "tool_output", Fields: map[string]any{"call_id": "call", "text": "late chunk"}})
		first = m.transcript.blocks[0]
		if first.open || !first.failed || first.result != "authoritative result" || len(m.transcript.blocks) != 2 {
			t.Fatalf("result duplicated or corrupted: %+v", m.transcript.blocks)
		}
	}
}
