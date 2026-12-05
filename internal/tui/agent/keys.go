package agent

import (
	"errors"
	"github.com/keshon/gektor/internal/inbox"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	defer m.syncFocus()
	if m.chrome.DialogInfo().Kind == screen.TableDialog && msg.String() != "ctrl+c" && msg.String() != "ctrl+q" {
		return m, m.chrome.TableInput(msg)
	}
	if m.chrome.DialogInfo().Kind == screen.FormDialog && msg.String() != "ctrl+c" && msg.String() != "ctrl+q" {
		return m.formKey(msg)
	}
	if msg.String() == "ctrl+q" {
		return m.requestQuit()
	}
	if m.state == stPermission && m.chrome.DialogInfo().Kind == screen.NoDialog && msg.String() == "f4" && m.gatePreview != "" {
		return m.gateKey(msg)
	}
	switch msg.String() {
	case "ctrl+p":
		return m.footerKey(tea.KeyPressMsg{Code: tea.KeyF2})
	case "ctrl+n":
		return m.footerKey(tea.KeyPressMsg{Code: tea.KeyF4})
	}
	if handled, cmd := m.inspectorKey(msg); handled {
		return m, cmd
	}
	if m.activeInputOwner() == focusHeader {
		return m.headerKey(msg)
	}
	switch msg.String() {
	case "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10":
		return m.footerKey(msg)
	}
	if msg.String() == "ctrl+q" || msg.String() == "ctrl+c" {
		m.quit = true
		m.cancel()
		return m, tea.Quit
	}
	if m.chrome.DialogInfo().Kind == screen.NoDialog && (m.state == stPermission || m.state == stAsk) {
		if msg.String() == "pgup" || msg.String() == "pgdown" || msg.String() == "ctrl+end" {
			_, bounds := m.gateLayout()
			if bounds.Height > 0 {
				if msg.String() == "ctrl+end" {
					m.transcript.Viewport.GotoBottom()
					m.transcript.Follow = true
					return m, nil
				}
				return m.scrollViewport(msg)
			}
			var cmd tea.Cmd
			if msg.String() == "ctrl+end" {
				m.gateVP.GotoBottom()
				return m, nil
			}
			m.gateVP, cmd = m.gateVP.Update(msg)
			return m, cmd
		}
	}
	if m.activeInputOwner() == focusInput {
		if m.state != stAsk && msg.Mod == tea.ModAlt && msg.Code >= '1' && msg.Code <= '8' {
			m.detachImage(string(rune(msg.Code)))
			return m, nil
		}
		switch msg.String() {
		case "alt+v":
			m.input.Unfold()
			m.fitInput()
			m.fitBottom()
			return m, m.input.Focus()
		case "alt+q":
			if m.state != stAsk {
				m.openInputQueue()
			}
			return m, nil
		case "ctrl+v", "ctrl+alt+v":
			if m.state != stAsk {
				return m, m.pasteClipboard(msg.String() == "ctrl+alt+v")
			}
		case "ctrl+end":
			m.transcript.Viewport.GotoBottom()
			m.transcript.Follow = true
			return m, nil
		case "ctrl+u":
			m.input.SetValue("")
			if m.state != stAsk {
				m.attachmentEpoch++
				m.draftImages = nil
			}
			m.fitInput()
			m.fitBottom()
			return m, nil
		case "ctrl+x":
			if m.state != stAsk && m.sess != nil {
				if _, ok := m.sess.RecallInput(); ok {
					m.fitBottom()
					return m, nil
				}
			}
			if m.hasQueued() && m.state != stAsk {
				m.removeNext(len(m.nextRuns) - 1)
				m.fitBottom()
				return m, nil
			}
		case "ctrl+e":
			if m.state != stAsk && m.pendingInputCount() > 0 {
				if m.input.Value() != "" || len(m.draftImages) > 0 || m.clipboardBusy {
					m.appendBlock(markerBlock("Keep or clear the current draft before editing the queue."))
					return m, nil
				}
				if msg, ok := m.sess.RecallInput(); ok {
					m.attachmentEpoch++
					m.input.SetValue(msg.Content)
					m.draftImages = msg.Images
					m.fitInput()
					m.fitBottom()
					return m, m.input.Focus()
				}
				m.appendBlock(markerBlock("The agent already received that message."))
				return m, nil
			}
			if m.hasQueued() && m.state != stAsk {
				if m.input.Value() != "" || len(m.draftImages) > 0 || m.clipboardBusy {
					m.appendBlock(markerBlock("Keep or clear the current draft before editing the queue."))
					return m, nil
				}
				m.attachmentEpoch++
				next := m.removeNext(len(m.nextRuns) - 1)
				m.input.SetValue(next.Content)
				m.draftImages = next.Images
				m.fitInput()
				m.fitBottom()
				return m, m.input.Focus()
			}
		}
	}
	m.syncSuggestions()
	if cmd, ok := m.suggestionKey(msg); ok {
		// The popup owns this key: Enter either runs a bare command or
		// inserts one that still needs an argument.
		return m, cmd
	}
	if m.activeInputOwner() == focusInput && (m.state == stDone || m.state == stAsk || m.state == stRunning) && msg.Mod.Contains(tea.ModAlt) && (msg.Code == tea.KeyUp || msg.Code == tea.KeyDown) {
		m.input.Recall(msg.Code == tea.KeyUp)
		m.fitInput()
		m.fitBottom()
		return m, nil
	}
	if m.sessions != nil && m.state != stPermission {
		// The sessions screen owns its keys like a dialog — except
		// over a permission gate, which is always on top: its y/n/a
		// answers must never land in a list.
		return m.sessionsKey(msg)
	}
	if m.chrome.DialogInfo().Kind != screen.NoDialog {
		return m.infoDialogKey(msg)
	}

	if msg.String() == "ctrl+g" {
		return m.footerKey(tea.KeyPressMsg{Code: tea.KeyF3})
	}

	return m.conversationKey(msg)
}

func isMouseClick(msg tea.MouseMsg) bool { _, ok := msg.(tea.MouseClickMsg); return ok }

func (m *Model) infoDialogKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		m.quit = true
		m.cancel()
		return m, tea.Quit
	}
	return m, m.chrome.InfoKey(msg)
}

func (m *Model) conversationKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch m.state {
	case stPermission:
		return m.gateKey(msg)
	case stAsk:
		switch msg.String() {
		case "esc":
			if answer := m.input.Value(); answer != "" {
				if m.gateDraft != "" {
					answer = m.gateDraft + "\n" + answer
				}
				m.input.SetValue(answer)
				m.gateDraft = ""
				m.fitInput()
			}
			m.interrupted = true
			m.cancel()
			m.state = stStopping
			m.fitBottom()
			return m, nil
		case "pgup", "pgdown":
			// Paging scrolls the transcript in every state; the
			// input keeps arrows and typing only.
			return m.scrollViewport(msg)
		case "enter":
			m.answerAsk(m.input.Value())
			return m, nil
		case "ctrl+c", "ctrl+q":
			m.quit = true
			m.cancel()
			return m, tea.Quit
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.fitInput()
		m.fitBottom()
		return m, cmd
	case stDone:
		switch msg.String() {
		case "pgup", "pgdown":
			// Same routing as ask: paging belongs to the transcript.
			return m.scrollViewport(msg)
		case "enter":
			return m.followUp()
		case "esc":
			return m, nil
		case "ctrl+c", "ctrl+q":
			// Quit lives on ctrl+q (and ctrl+c): a letter key must
			// never quit, or words starting with q ("queen") become
			// untypable on an empty box. Empty+enter still quits.
			m.quit = true
			m.cancel()
			return m, tea.Quit
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.fitInput()
		m.fitBottom()
		return m, cmd
	default:
		switch msg.String() {
		case "ctrl+c", "ctrl+q":
			m.quit = true
			m.cancel()
			return m, tea.Quit
		case "esc":
			if m.state != stStopping {
				m.interrupted = true
				m.cancel()
				m.state = stStopping
				m.fitBottom()
			}
			return m, nil
		case "enter", "tab":
			if m.state == stStopping || (msg.String() == "tab" && (m.state != stRunning || m.activeInputOwner() != focusInput)) {
				return m, nil
			}
			text := strings.TrimSpace(m.input.Value())
			if text == "" && len(m.draftImages) == 0 {
				return m, nil
			}
			// A command that acts on the view, or on the agent's own
			// services, runs now. Queuing it behind the run means the one
			// command you reach for mid-run - /stop, /latest, a theme
			// switch - waits for the run it acts on. Completeness is not
			// re-checked here: the picker already ran the commands that
			// were ready when it held Enter, so what reaches this branch
			// is text the user finished typing.
			nextRun := msg.String() == "tab"
			if runsImmediate(text) {
				if nextRun {
					m.appendBlock(markerBlock("Use Enter to run this command now."))
					return m, nil
				}
				m.input.SetValue("")
				m.fitInput()
				m.fitBottom()
				return m.command(text)
			}
			if !nextRun && !strings.HasPrefix(text, "/") && m.sess != nil {
				resolved, images, err := m.draftAttachments(text)
				if err == nil {
					err = m.sess.Submit(resolved, images...)
				}
				if err == nil {
					m.input.Push(text)
					m.draftImages = nil
					m.input.SetValue("")
					m.fitInput()
					m.fitBottom()
					m.transcript.Follow = true
					m.transcript.Viewport.GotoBottom()
					return m, nil
				}
				if !errors.Is(err, inbox.ErrInputClosed) {
					m.appendBlock(errorBlock("Cannot send message: " + err.Error()))
					return m, nil
				}
				// Completion raced this key: preserve the existing follow-up path.
			}
			if len(m.nextRuns) >= maxNextRuns {
				m.appendBlock(markerBlock("Next-run queue is full"))
				return m, nil
			}
			if m.clipboardBusy {
				m.appendBlock(errorBlock("wait for clipboard capture to finish"))
				return m, nil
			}
			label := strings.TrimSpace(text + imageSuffix(m.draftImages))
			m.enqueueNext(text, m.draftImages)
			m.draftImages = nil
			m.input.SetValue("")
			m.appendBlock(markerBlock("Queued for next run: " + truncate(label, 120)))
			m.fitInput()
			m.fitBottom()
			m.transcript.Follow = true
			m.transcript.Viewport.GotoBottom()
			return m, nil
		case "pgup", "pgdown":
			return m.scrollViewport(msg)
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.fitInput()
		m.fitBottom()
		return m, cmd
	}
}
