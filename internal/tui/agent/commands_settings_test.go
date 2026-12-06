package agent

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/agentrun"
	"github.com/keshon/gektor/internal/roles"
)

// /max-steps, /budget-think and /nudges all set a model field and rebuild the
// session. The session is built from an env captured once at launch, so all
// three used to rebuild it with the values it started with: the command
// confirmed, restarted the session, and changed nothing.
//
// These assert the env the rebuilt session actually receives.

// runSlash drives a command and accepts any confirmation it raises.
func runSlash(t *testing.T, m *Model, text string) *Model {
	t.Helper()
	updated, _ := m.command(text)
	m = updated.(*Model)
	if m.chrome.DialogInfo().Kind != 0 && testFormOpen(m) && testFormSnapshot(m).Destructive {
		// The restart confirmation is a destructive form: pick Restart,
		// then commit it.
		m.testKey(tea.KeyPressMsg{Code: tea.KeyUp})
		next, _ := m.testKey(tea.KeyPressMsg{Code: tea.KeyEnter})
		m = next.(*Model)
	}
	return m
}

// sessionModel returns a model whose newSession records the env each
// rebuild is composed from, so the override is observed where it matters.
func sessionModel(t *testing.T) (*Model, *[]roles.Env) {
	t.Helper()
	m := sizeModel(t, testModel())
	m.state = stDone
	m.sess = &agentrun.Session{}
	m.limit = 16384
	var built []roles.Env
	m.newSession = func(task, stateFile string, images []string) (*agentrun.Session, error) {
		built = append(built, m.sessionEnv())
		return &agentrun.Session{}, nil
	}
	return m, &built
}

func TestSlashOverridesReachTheRebuiltSession(t *testing.T) {
	cases := []struct {
		command string
		check   func(*testing.T, roles.Env)
	}{
		{"/max-steps 12", func(t *testing.T, e roles.Env) {
			if e.MaxSteps != 12 {
				t.Fatalf("Env.MaxSteps = %d, want 12", e.MaxSteps)
			}
		}},
		{"/max-steps 0", func(t *testing.T, e roles.Env) {
			if e.MaxSteps != unlimitedSteps {
				t.Fatalf("Env.MaxSteps = %d, want %d for no limit", e.MaxSteps, unlimitedSteps)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			m, built := sessionModel(t)
			runSlash(t, m, tc.command)
			if len(*built) != 1 {
				t.Fatalf("session rebuilt %d times, want 1", len(*built))
			}
			tc.check(t, (*built)[0])
		})
	}
}

func TestUnlimitedStepsShowsAsNoLimit(t *testing.T) {
	m, _ := sessionModel(t)
	m.maxStepsOverride = noStepLimit
	m.steps = 3
	if got := m.stepBudget(); got != "∞" {
		t.Fatalf("stepBudget() = %q, want a no-limit marker", got)
	}
	if view := m.screenContent(m.composerLayout()); !strings.Contains(view, "STEP 3/∞") {
		t.Fatalf("header lost its step badge:\n%s", view)
	}
}

// The context window belongs to the model server; the harness only reports
// it. A command that pretended otherwise is gone, not merely defaulted.
func TestContextWindowIsNotSlashSettable(t *testing.T) {
	for _, row := range commandReference() {
		if strings.HasPrefix(row[0], "/budget-context") {
			t.Fatal("/budget-context is still offered: the window is the server's to report")
		}
	}
	m, _ := sessionModel(t)
	if _, _ = m.command("/budget-context 4096"); m.limit != 16384 {
		t.Fatalf("limit = %d, want the configured window 16384", m.limit)
	}
}

// Switching modes is not a restart: the system prompt and tool set do not
// change, so there is nothing to confirm and the backend keeps its cached
// prefix. The session is still rebuilt, because the mode decides what the
// loop refuses and which stance turn it appends.
func TestModeSwitchRebuildsWithoutConfirmation(t *testing.T) {
	m, built := sessionModel(t)
	updated, _ := m.command("/mode plan")
	m = updated.(*Model)
	if m.chrome.DialogInfo().Kind != 0 {
		t.Fatal("/mode still asks to restart")
	}
	if !m.plan {
		t.Fatal("plan mode not applied")
	}
	if len(*built) != 1 {
		t.Fatalf("session rebuilt %d times, want 1", len(*built))
	}

	updated, _ = m.command("/mode plan")
	m = updated.(*Model)
	if !m.plan {
		t.Fatal("repeating plan mode changed the mode")
	}
	if len(*built) != 1 {
		t.Fatalf("repeating the current mode rebuilt the session again (%d)", len(*built))
	}
}

// Replacing a session mid-run is still destructive, so that switch keeps the
// confirmation the idle one no longer needs.
func TestModeSwitchDuringARunStillConfirms(t *testing.T) {
	m, _ := sessionModel(t)
	m.state = stRunning
	updated, _ := m.command("/mode plan")
	m = updated.(*Model)
	if m.chrome.DialogInfo().Kind == 0 || !testFormOpen(m) || !testFormSnapshot(m).Destructive {
		t.Fatal("a mode switch that replaces a running session must confirm")
	}
}
