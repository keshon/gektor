package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/keshon/gektor/internal/conversation"
)

// PendingEdits belongs to one run. Its save and update tools execute exclusively.
type PendingEdits struct {
	rejected map[string]string
}

func (e *PendingEdits) reject(id, text string) {
	if e == nil {
		return
	}
	if e.rejected == nil {
		e.rejected = make(map[string]string)
	}
	e.rejected[editText(text)] = id
}

func (e *PendingEdits) resolve(id string) {
	if e == nil {
		return
	}
	for text, failedID := range e.rejected {
		if failedID == id {
			delete(e.rejected, text)
		}
	}
}

func editText(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func (e *PendingEdits) checkSave(session, text string) error {
	key := editText(text)
	if e != nil {
		if id := e.rejected[key]; id != "" {
			return rejectedEditError(id)
		}
	}
	if session == "" {
		return nil
	}

	history, err := conversation.ReadHistory(session)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("checking prior memory edits: %w", err)
	}
	results := make(map[string]bool)
	resolved := make(map[string]bool)
	for i := len(history) - 1; i >= 0; i-- {
		message := history[i]
		if message.ToolCallID != "" && message.ToolFailed != nil && message.ToolStatus != "skipped_for_input" {
			results[message.ToolCallID] = *message.ToolFailed
		}
		for j := len(message.ToolCalls) - 1; j >= 0; j-- {
			call := message.ToolCalls[j]
			failed, found := results[call.ID]
			delete(results, call.ID)
			if call.Name != "memory_update" || !found {
				continue
			}
			var edit updateInput
			err := json.Unmarshal(call.Arguments, &edit)
			if err != nil || edit.ID == "" || resolved[edit.ID] {
				continue
			}
			if !failed {
				resolved[edit.ID] = true
			} else if editText(edit.Text) == key {
				return rejectedEditError(edit.ID)
			}
		}
	}
	return nil
}

func rejectedEditError(id string) error {
	return fmt.Errorf("this text belongs to a failed edit of memory %s; retry memory_update with its current revision", id)
}
