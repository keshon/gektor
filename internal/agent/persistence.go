package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

// LoadState reads a history previously written via Config.StateFile.
func LoadState(path string) ([]llm.Message, error) {
	return conversation.ReadContext(path)
}

// SaveState writes a checkpoint atomically without running an agent.
func SaveState(path string, history []llm.Message) error {
	return conversation.WriteSnapshot(path, history)
}

// saveState always updates runtime history. Disk persistence is best-effort.
func (a *Agent) saveState(history []llm.Message) {
	a.captureHistory(history)
	a.saveSnapshot()
}

func (a *Agent) saveSnapshot() {
	if a.cfg.StateFile == "" {
		return
	}
	if err := a.persistState(); err != nil {
		warning := "session persistence failed: " + err.Error()
		if !slices.Contains(a.report.Warnings, warning) {
			a.report.Warnings = append(a.report.Warnings, warning)
			if a.cfg.OnLocal != nil {
				a.cfg.OnLocal(warning)
			}
		}
	}
}

func (a *Agent) persistState() error {
	a.snapshot.Workspace = a.cfg.Workspace
	if a.cfg.Catalog != nil {
		a.snapshot.Capabilities = a.cfg.Catalog.Save()
	}
	if a.cfg.Browser != nil {
		a.snapshot.Browser = a.cfg.Browser.Reference()
	}
	return a.writeSnapshot()
}

func (a *Agent) openWriter() error {
	writer, err := conversation.OpenWriter(a.cfg.StateFile)
	if err != nil {
		return err
	}
	a.writer = writer
	return nil
}

func (a *Agent) closeWriter() {
	_ = a.writer.Close() // Checkpoint errors are reported by writeSnapshot.
	a.writer = nil
}

func (a *Agent) writeSnapshot() error {
	if a.writer == nil {
		return a.snapshot.Save(a.cfg.StateFile)
	}
	return a.writer.Save(a.snapshot)
}

func (a *Agent) restoreHistory(history []llm.Message) ([]llm.Message, error) {
	a.snapshot = conversation.New(history)
	a.snapshot.LaunchProfile = a.cfg.LaunchProfile
	if a.cfg.StateFile != "" {
		s, err := conversation.Load(a.cfg.StateFile)
		if err == nil {
			a.snapshot.LaunchProfile = s.LaunchProfile
			if sameHistory(history, s.History) || sameHistory(history, s.Context()) {
				a.snapshot = s
			} else if a.writer != nil && len(s.History) != 0 {
				return nil, fmt.Errorf("saved session changed; reopen it before continuing")
			}
			// A draft can save tool selections before it has a conversation.
			// Established sessions change attachment only by explicit selection.
			if len(s.History) == 0 && s.LaunchProfile == "" {
				a.snapshot.LaunchProfile = a.cfg.LaunchProfile
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	history = a.snapshot.Context()
	if a.snapshot.LastRequest != nil {
		a.requests = max(a.requests, a.snapshot.LastRequest.Number)
	}
	if a.snapshot.ContextStart > 0 {
		var err error
		history, err = retainArchivedInstructions(a.snapshot, history)
		if err != nil {
			return nil, err
		}
		a.snapshot.Summary = history[2].Content
		a.snapshot.SummaryRequest = history[2].Request
	}
	for _, msg := range history {
		a.requests = max(a.requests, msg.Request)
	}
	a.checkpointLen = len(history)
	return history, nil
}

func sameHistory(a, b []llm.Message) bool {
	if len(a) > 0 && len(b) > 0 && a[0].Role == llm.RoleSystem && b[0].Role == llm.RoleSystem {
		a, b = a[1:], b[1:]
	}
	if reflect.DeepEqual(a, b) {
		return true
	}
	if len(a) != len(b) {
		return false
	}
	// Writing a snapshot indents embedded tool arguments and provider JSON.
	left, leftErr := json.Marshal(a)
	right, rightErr := json.Marshal(b)
	return leftErr == nil && rightErr == nil && bytes.Equal(left, right)
}

func (a *Agent) captureHistory(history []llm.Message) {
	if a.snapshot.Version == 0 {
		a.snapshot = conversation.New(history)
		a.checkpointLen = len(history)
		return
	}
	if len(history) > a.checkpointLen {
		a.snapshot.History = append(a.snapshot.History, history[a.checkpointLen:]...)
	}
	if len(history) > 0 && len(a.snapshot.History) > 0 {
		if old := a.snapshot.History[0]; old.Role == llm.RoleSystem && old.Content != history[0].Content && len(a.snapshot.Prompts) == 0 {
			a.snapshot.RecordPrompt(old.Content, nil, 0)
		}
		a.snapshot.History[0] = history[0]
	}
	for i, msg := range history {
		if msg.Request == 0 {
			continue
		}
		index, archived := a.snapshot.ContextArchiveIndex(i)
		if !archived {
			a.snapshot.SummaryRequest = msg.Request
			continue
		}
		if index < len(a.snapshot.History) {
			a.snapshot.History[index].Harness = msg.Harness
			a.snapshot.History[index].Runtime = msg.Runtime
			a.snapshot.History[index].Request = msg.Request
		}
	}
	a.checkpointLen = len(history)
}

func (a *Agent) compactContext(previous, next []llm.Message) {
	a.captureHistory(previous)
	a.snapshot.Compact(next)
	a.checkpointLen = len(next)
}

// Never replay a tool whose completion is unknown: it may already have changed
// the workspace. Close only the interrupted trailing group with explicit results.
func (a *Agent) closePendingCalls(history []llm.Message, answerID, answer string) []llm.Message {
	start := len(history) - 1
	for start >= 0 && history[start].Role == llm.RoleTool {
		start--
	}
	if start < 0 || history[start].Role != llm.RoleAssistant {
		return history
	}
	answered := map[string]bool{}
	var rejected []string
	for _, msg := range history[start+1:] {
		answered[msg.ToolCallID] = true
	}
	for _, call := range history[start].ToolCalls {
		if call.InputError != "" {
			rejected = append(rejected, fmt.Sprintf("Call %s (%s) was rejected before execution: %s. Arguments were supplied and retained as text. Reissue valid complete arguments. Original input excerpt:\n%s", call.ID, call.Name, call.InputError, TruncateMiddle(call.RawArguments, 1800)))
			continue
		}
		if answered[call.ID] {
			continue
		}
		failed := true
		result := llm.Message{Role: llm.RoleTool, ToolCallID: call.ID, ToolFailed: &failed, Content: "error: execution interrupted; completion is unknown. Inspect the workspace before retrying this action."}
		if call.ID == answerID {
			result.Content = answer
			failed = false
		}
		history = append(history, result)
		if a.cfg.OnResult != nil {
			a.cfg.OnResult(ToolResult{CallID: call.ID, Output: result.Content, Failed: failed})
		}
	}
	for _, diagnostic := range rejected {
		history = a.nudge(history, "tool_input", diagnostic)
	}
	return history
}

func (a *Agent) resumeHistory(history []llm.Message) []llm.Message {
	history = append([]llm.Message(nil), history...)
	if len(history) > 0 && history[0].Role == llm.RoleSystem {
		history[0].Content = a.cfg.System
	}
	return history
}

// rehydrateTodo restores the latest accepted checklist from the full archive.
// Compaction can remove its call from context; attempted updates are not state.
func (a *Agent) rehydrateTodo(ctx context.Context) {
	cl := a.cfg.Tools.Checklist()
	if cl == nil {
		return
	}
	history := a.snapshot.History
	results := map[string]llm.Message{}
	for i := len(history) - 1; i >= 0; i-- {
		message := history[i]
		if message.Role == llm.RoleTool {
			results[message.ToolCallID] = message
			continue
		}
		if message.Role != llm.RoleAssistant {
			continue
		}
		calls := message.ToolCalls
		for j := len(calls) - 1; j >= 0; j-- {
			call := calls[j]
			if call.Name != cl.Name() || call.InputError != "" {
				continue
			}
			result, found := results[call.ID]
			if !found || (result.ToolFailed != nil && *result.ToolFailed) {
				continue
			}
			// Legacy results may lack a status but must still record success.
			if result.ToolStatus != "success" && (result.ToolStatus != "" || result.ToolFailed == nil) {
				continue
			}
			_, err := a.cfg.Tools.Run(ctx, cl.Name(), call.Arguments)
			if err != nil {
				a.report.Warnings = append(a.report.Warnings, "restore checklist: "+err.Error())
			}
			return
		}
		// Providers can reuse IDs in later turns; results belong to one group.
		clear(results)
	}
}
