package agent

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestMultilinePasteWaitsForEnterInConversationStates(t *testing.T) {
	text := "first line\n/quit\n/new another task\nUnicode: Привет 😀\nlast line\n"
	for _, state := range []runState{stDone, stRunning, stAsk} {
		m := sizeModel(t, testModel())
		m.state = state
		m.testUpdate(tea.PasteStartMsg{})
		m.testUpdate(tea.PasteMsg{Content: text})
		m.testUpdate(tea.PasteEndMsg{})
		if m.input.Value() != text || m.state != state || m.hasQueued() || m.quit {
			t.Fatalf("paste changed task in state %d: %q", state, m.input.Value())
		}
		if state == stRunning {
			m.testUpdate(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.input.Value() != "" || firstNext(m).Content != strings.TrimSpace(text) {
				t.Fatal("Enter did not submit pasted draft")
			}
		}
	}
}
