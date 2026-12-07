package agent

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/inbox"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// A queue window belongs to one session. Its rows keep their identity even
// after consumption; those rows remain readable until the window closes.
type inputQueue struct {
	session   *runner.Session
	view      screen.TableID
	stateFile string
	entries   map[string]queueEntry
	order     []string
}

// Missing rows remain inspectable, but disappearance alone does not prove receipt.
type queueEntry struct {
	inbox.QueuedInput
	missing bool
}

func (e queueEntry) readOnly() bool { return e.Received || e.missing }

type inputQueueReturn struct{ queue *inputQueue }
type inputQueueEdit struct {
	session   *runner.Session
	stateFile string
	dialog    screen.DialogID
	form      pendingForm
}

const nextRunPrefix = "next:"
const maxNextRuns = 64

func (m *Model) hasQueued() bool { return len(m.nextRuns) > 0 }

func (m *Model) enqueueNext(text string, images []string) {
	m.nextRunID++
	m.nextRuns = append(m.nextRuns, inbox.QueuedInput{ID: m.nextRunID, Message: llm.Message{Role: llm.RoleUser, Content: text, Images: images}})
}

func (m *Model) removeNext(index int) llm.Message {
	msg := m.nextRuns[index].Message
	m.nextRuns = slices.Delete(m.nextRuns, index, index+1)
	return msg
}

// Run local commands in order until one needs UI input or starts another turn.
func (m *Model) advanceNextRuns() tea.Cmd {
	m.nextRunsAfterDialog = false
	for m.hasQueued() && m.state == stDone {
		openingSession := slices.ContainsFunc(m.requests, func(msg tea.Msg) bool {
			switch msg.(type) {
			case OpenSavedSession, NewSessionWithDefault:
				return true
			}
			return false
		})
		canAdvance := !m.mcpBusy && !m.clipboardBusy && !m.quit && !openingSession &&
			strings.TrimSpace(m.input.Value()) == "" && len(m.draftImages) == 0
		if !canAdvance {
			break
		}

		if m.chrome.DialogInfo().Kind != screen.NoDialog {
			m.nextRunsAfterDialog = true
			return nil
		}

		stateFile := m.stateFile
		next := m.removeNext(0)
		m.input.SetValue(next.Content)
		m.draftImages = next.Images
		_, cmd := m.followUp()
		if m.stateFile != stateFile {
			return cmd
		}
		if m.chrome.DialogInfo().Kind != screen.NoDialog {
			m.nextRunsAfterDialog = m.hasQueued() && m.state == stDone
			return cmd
		}
		if cmd != nil {
			return cmd
		}
	}
	return nil
}

func (m *Model) queueSummary() (labels []string, preview string) {
	var latest llm.Message
	if m.sess != nil {
		msg, count, received := m.sess.InputPreview()
		if count > received {
			labels = append(labels, fmt.Sprintf("Steer pending %d", count-received))
		}
		if received > 0 {
			labels = append(labels, fmt.Sprintf("Steer accepted %d", received))
		}
		latest = msg
	}
	if m.hasQueued() {
		labels = append(labels, fmt.Sprintf("Next run %d", len(m.nextRuns)))
		latest = m.nextRuns[len(m.nextRuns)-1].Message
	}
	if len(labels) == 0 {
		return nil, ""
	}
	preview = strings.Join(strings.Fields(cleanText(latest.Content)), " ")
	if preview == "" && len(latest.Images) > 0 {
		preview = fmt.Sprintf("%d images", len(latest.Images))
	}
	return labels, preview
}

func (m *Model) openInputQueue() {
	if edit := m.suspendedInputEdit; edit != nil {
		m.suspendedInputEdit = nil
		if edit.session == m.sess && edit.stateFile == m.stateFile && m.chrome.ResumeID(edit.dialog) {
			m.form = edit.form
			m.fitBottom()
			return
		}
		delete(m.returnDialogs, edit.dialog)
	}
	q := &inputQueue{session: m.sess, stateFile: m.stateFile, view: m.chrome.NewTable(), entries: map[string]queueEntry{}}
	m.showInputQueue(q)
}
func (m *Model) showInputQueue(q *inputQueue) {
	m.chrome.PresentDialog(screen.Dialog{Title: "Message queue", Table: &screen.Table{
		State:        q.view,
		List:         true,
		EmptyMessage: "No messages waiting",
		Columns:      []table.Column{{Label: "Message"}},
	}})

	if m.queueDialogs == nil {
		m.queueDialogs = make(map[screen.DialogID]*inputQueue)
	}
	m.queueDialogs[m.chrome.DialogID()] = q
	m.refreshInputQueue(q)
	m.fitBottom()
}

func (m *Model) changeQueuedInput(q *inputQueue, id string, value *string) error {
	if m.sess != q.session || m.stateFile != q.stateFile {
		return fmt.Errorf("this session has changed; copy your edit before closing")
	}
	if raw, ok := strings.CutPrefix(id, nextRunPrefix); ok {
		inputID, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return inbox.ErrInputMissing
		}
		for i, input := range m.nextRuns {
			if input.ID != inputID {
				continue
			}
			if value == nil {
				m.removeNext(i)
			} else {
				if strings.TrimSpace(*value) == "" && len(input.Message.Images) == 0 {
					return fmt.Errorf("message is empty")
				}
				m.nextRuns[i].Message.Content = *value
			}
			return nil
		}
		return inbox.ErrInputMissing
	}
	inputID, err := strconv.ParseUint(id, 10, 64)
	if err != nil || q.session == nil {
		return inbox.ErrInputMissing
	}
	if value == nil {
		return q.session.RemoveInput(inputID)
	}
	if err := q.session.EditInput(inputID, *value); err != nil {
		return fmt.Errorf("%w. Your edit is still here; copy it before closing", err)
	}
	return nil
}
func (m *Model) returnToInputQueue(q *inputQueue) {
	m.rememberReturn(dialogReturn{queue: q})
}

func (m *Model) refreshInputQueue(q *inputQueue) {
	dialog := m.chrome.DialogID()
	if m.queueDialogs[dialog] != q {
		return
	}

	active := map[string]queueEntry{}
	ids := []string{}
	if m.sess == q.session && m.stateFile == q.stateFile && q.session != nil {
		for _, input := range q.session.PendingInputs() {
			id := strconv.FormatUint(input.ID, 10)
			active[id] = queueEntry{QueuedInput: input}
			ids = append(ids, id)
		}
	}
	if m.sess == q.session && m.stateFile == q.stateFile {
		for _, input := range m.nextRuns {
			id := nextRunPrefix + strconv.FormatUint(input.ID, 10)
			active[id] = queueEntry{QueuedInput: input}
			ids = append(ids, id)
		}
	}
	for _, id := range q.order {
		input := q.entries[id]
		input.missing = true
		q.entries[id] = input
	}
	// Snapshot order follows send order, never map iteration order.
	for _, id := range ids {
		if _, exists := q.entries[id]; !exists {
			q.order = append(q.order, id)
		}
		q.entries[id] = active[id]
	}
	queued, received, missing := 0, 0, 0
	rows := []table.Row{}
	for n, id := range q.order {
		input := q.entries[id]
		status := "Current run" + screen.Separator() + "pending"
		if strings.HasPrefix(id, nextRunPrefix) {
			status = "Next run"
		}
		if input.Received {
			status = "Received by agent" + screen.Separator() + "read only"
			received++
		} else if input.missing {
			status = "No longer queued" + screen.Separator() + "read only"
			missing++
		} else {
			queued++
		}
		if len(input.Message.Images) > 0 {
			status += fmt.Sprintf(screen.Separator()+"%d image", len(input.Message.Images))
			if len(input.Message.Images) > 1 {
				status += "s"
			}
		}
		text := cleanText(input.Message.Content)
		if strings.TrimSpace(text) == "" {
			text = "Image message"
		}
		rows = append(rows, table.Row{ID: id, Cells: []string{fmt.Sprintf("%d  %s", n+1, text)}, Detail: status})
	}
	description := fmt.Sprintf("%d queued"+screen.Separator()+"oldest first", queued)
	if queued == 0 && received+missing > 0 {
		description = "No messages waiting. These rows are read only."
	}
	if received > 0 && queued > 0 {
		description += fmt.Sprintf(screen.Separator()+"%d received", received)
	}
	if m.chrome.UpdateTable(dialog, description, rows, nil) {
		m.chrome.SetTableActions(dialog, m.inputQueueActions(q))
	}
}

func (m *Model) inputQueueActions(q *inputQueue) []table.Action {
	input, ok := q.entries[m.chrome.TableSelection(q.view)]
	return []table.Action{
		{ID: "details", Label: "Read", Key: "enter", Enabled: ok},
		{ID: "edit", Label: "Edit", Key: "ctrl+e", Enabled: ok && !input.readOnly()},
		{ID: "remove", Label: "Remove", Key: "delete", Enabled: ok && !input.readOnly(), Destructive: true},
		{ID: "close", Label: "Close", Key: "esc", Enabled: true},
	}
}

func (m *Model) inputQueueAction(q *inputQueue, action, id string) tea.Cmd {
	input, ok := q.entries[id]
	if !ok {
		return nil
	}
	switch action {
	case "details":
		lines := []string{input.Message.Content}
		if len(input.Message.Images) > 0 {
			lines = append(lines, "", "Images")
			for _, image := range input.Message.Images {
				lines = append(lines, filepath.Base(image))
			}
		}
		title := "Queued message"
		if input.Received {
			title = "Received message"
		} else if input.missing {
			title = "Message no longer queued"
		}
		m.chrome.Open(title, lines)
		m.returnToInputQueue(q)
	case "edit":
		if input.readOnly() {
			return nil
		}
		fields := []form.Field{{Key: "message", Label: "Message", Value: input.Message.Content, Multiline: true}}
		if len(input.Message.Images) > 0 {
			names := make([]string, len(input.Message.Images))
			for n, image := range input.Message.Images {
				names[n] = filepath.Base(image)
			}
			fields = append(fields, form.Field{Key: "images", Label: "Images", Value: strings.Join(names, "\n"), Multiline: true, ReadOnly: true})
		}
		m.openForm(screen.Form{
			Title:      "Edit queued message",
			Hint:       "Save keeps its place and images.",
			ApplyLabel: "Save",
			Fields:     fields,
		}, func(v map[string]string) error {
			text := v["message"]
			return m.changeQueuedInput(q, id, &text)
		})
		m.returnToInputQueue(q)

	case "remove":
		if err := m.changeQueuedInput(q, id, nil); err != nil {
			m.chrome.Open("Cannot remove message", []string{err.Error()})
			m.returnToInputQueue(q)
			return nil
		}
		delete(q.entries, id)
		for n, key := range q.order {
			if key == id {
				q.order = append(q.order[:n], q.order[n+1:]...)
				break
			}
		}
		m.refreshInputQueue(q)
		m.fitBottom()
	}
	return nil
}
