package agent

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/agentrun"
)

// A command either acts on the run or it does not, and the registry is the
// only place that can say which. Anything not marked immediate queues, so a
// new command is safe by default.

func TestCommandRegistryDeclaresWhatRunsDuringARun(t *testing.T) {
	for _, c := range commands() {
		if c.immediate {
			continue
		}
		// These touch the run, the connected backend, or the saved
		// conversation. Running one mid-turn would either restart the
		// agent under it or rewrite a file the run is still writing.
		switch c.name {
		case "/new", "/mode", "/max-steps",
			"/rename", "/delete", "/compact", "/retry":
		default:
			t.Errorf("%s queues during a run but touches nothing in it", c.name)
		}
	}
}

// The bug this exists for: a command with an argument needs two Enters, and
// the second one has no picker left to run it, so it fell through to the
// queue. /theme is the one such command that acts on nothing in the run, and
// switching theme mid-answer is exactly when a user reaches for it.
func TestCommandsWithArgumentsStillRunDuringARun(t *testing.T) {
	for _, text := range []string{"/theme dark", "/theme light"} {
		m := runningModel(t)
		m.input.SetValue(text)
		// First Enter puts the name in the composer, the second runs it.
		m.handleEnter()
		m.handleEnter()
		if m.hasQueued() {
			t.Fatalf("%s queued behind the run instead of running", text)
		}
	}
}

// Anything that would restart the agent, replace the backend, or rewrite the
// saved conversation has to wait for the turn to finish.
func TestRunAffectingCommandsQueueDuringARun(t *testing.T) {
	for _, text := range []string{"/nudges full", "/mode act", "/max-steps 40", "/compact"} {
		m := runningModel(t)
		m.input.SetValue(text)
		m.handleEnter()
		m.handleEnter()
		if !m.hasQueued() {
			t.Fatalf("%s ran during a run; it should have queued", text)
		}
	}
}

// /stop must not queue behind the run it stops, and /quit must not either:
// queued, they were commands the user could type and nothing would happen.
func TestStopAndQuitAreNeverQueued(t *testing.T) {
	for _, text := range []string{"/stop", "/quit"} {
		m := runningModel(t)
		m.input.SetValue(text)
		m.handleEnter()
		m.handleEnter()
		if m.hasQueued() {
			t.Fatalf("%s was queued while running", text)
		}
	}
}

// A view toggle has to take effect immediately, or the reader toggles it and
// watches nothing happen until the answer arrives.
func TestViewTogglesApplyImmediatelyDuringARun(t *testing.T) {
	m := runningModel(t)
	before := m.transcript.compact
	m.input.SetValue("/details")
	m.handleEnter()
	m.handleEnter()
	if m.hasQueued() {
		t.Fatal("/details was queued")
	}
	if m.transcript.compact == before {
		t.Fatal("/details queued and so changed nothing")
	}
}

func runningModel(t *testing.T) *Model {
	t.Helper()
	m := sizeModel(t, testModel())
	m.state = stRunning
	m.send = func(tea.Msg) {}
	return m
}

func (m *Model) handleEnter() {
	m.testKey(tea.KeyPressMsg{Code: tea.KeyEnter})
}

func TestRunningInputSubmitsSeveralMessagesWithoutWaitingForCompletion(t *testing.T) {
	m := runningModel(t)
	m.sess = &agentrun.Session{}
	for _, text := range []string{"first update", "second update"} {
		m.input.SetValue(text)
		m.testKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		if m.input.Value() != "" || m.hasQueued() {
			t.Fatal("message remained in the completion queue")
		}
	}
	if m.pendingInputCount() != 2 {
		t.Fatalf("pending=%d", m.pendingInputCount())
	}
	if !strings.Contains(m.testView().Content, "Steer pending 2") || !strings.Contains(m.testView().Content, "second update") || !strings.Contains(m.testView().Content, "ALT+Q") {
		t.Fatal("pending messages have no visible feedback")
	}
}

func TestTabQueuesForNextRunWithoutBlockingEnterSteer(t *testing.T) {
	m := runningModel(t)
	m.sess = &agentrun.Session{}
	m.input.SetValue("Update the docs later")
	m.draftImages = []string{"shot.png"}
	m.testKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.pendingInputCount() != 0 || firstNext(m).Content != "Update the docs later" || len(firstNext(m).Images) != 1 || m.input.Value() != "" || len(m.draftImages) != 0 {
		t.Fatal("Tab did not move the draft and attachment into the next-run queue")
	}
	m.input.SetValue("Do not commit")
	m.handleEnter()
	pending := m.sess.PendingInputs()
	if len(pending) != 1 || pending[0].Message.Content != "Do not commit" || len(pending[0].Message.Images) != 0 || firstNext(m).Content != "Update the docs later" {
		t.Fatalf("Enter mixed next-run and current-run input: %+v, next=%+v", pending, m.nextRuns)
	}
	m.input.SetValue("Run checks after that")
	m.testKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if len(m.nextRuns) != 2 || m.nextRuns[0].Message.Content != "Update the docs later" || m.nextRuns[1].Message.Content != "Run checks after that" || m.input.Value() != "" {
		t.Fatal("second Tab did not append to the queue")
	}
	m.handleEvent(agentrun.Event{Name: "user_input", Fields: map[string]any{"text": "Do not commit"}})
	if !strings.Contains(m.testView().Content, "Clarification added to current run") {
		t.Fatal("accepted clarification has no visible acknowledgement")
	}
}

func TestPendingInputRecallPreservesDraftAndImages(t *testing.T) {
	m := runningModel(t)
	m.sess = &agentrun.Session{}
	if err := m.sess.Submit("first"); err != nil {
		t.Fatal(err)
	}
	if err := m.sess.Submit("latest\nline", "shot.png"); err != nil {
		t.Fatal(err)
	}
	m.input.SetValue("keep draft")
	m.testKey(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if m.pendingInputCount() != 2 || m.input.Value() != "keep draft" {
		t.Fatal("recall clobbered draft")
	}
	m.input.SetValue("")
	m.testKey(tea.KeyPressMsg{Code: 'e', Mod: tea.ModCtrl})
	if m.pendingInputCount() != 1 || m.input.Value() != "latest\nline" || len(m.draftImages) != 1 || m.draftImages[0] != "shot.png" {
		t.Fatal("recall lost pending input or attachment")
	}
	m.testKey(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if m.pendingInputCount() != 0 || m.input.Value() != "latest\nline" || len(m.draftImages) != 1 {
		t.Fatal("cancel changed draft")
	}
}
