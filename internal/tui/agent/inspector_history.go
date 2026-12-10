package agent

import (
	"os"
	"strings"

	runtimeagent "github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

type childTranscript struct {
	history        []llm.Message
	live, thinking string
	phase          string
	status         string
	output         map[string]string
	revision       uint64
	loaded         bool
	notice         string
}

type childLoadedMsg struct {
	parent, callID string
	revision       uint64
	snapshot       conversation.Snapshot
	err            error
}

func (m *Model) child(id string) *childTranscript {
	if m.inspector.children == nil {
		m.inspector.children = map[string]*childTranscript{}
	}
	if m.inspector.children[id] == nil {
		m.inspector.children[id] = &childTranscript{output: map[string]string{}}
	}
	return m.inspector.children[id]
}
func (m *Model) acceptChildHistory(msg childLoadedMsg) {
	if msg.parent != m.stateFile {
		return
	}
	child := m.child(msg.callID)
	if child.revision != msg.revision {
		return
	}
	if msg.err != nil {
		if os.IsNotExist(msg.err) {
			child.notice = "Child history is not available for this call."
		} else {
			child.notice = "Cannot load child history: " + msg.err.Error()
		}
	} else {
		child.history = msg.snapshot.History
		child.loaded = true
		child.notice = ""
		if strings.HasPrefix(msg.callID, "worker-") {
			child.status = "interrupted"
			runs := msg.snapshot.Runs
			if len(runs) > 0 && runs[len(runs)-1].End == len(child.history) {
				last := runs[len(runs)-1]
				child.status = last.Outcome
				if strings.Contains(last.Error, runtimeagent.ErrMaxSteps.Error()) {
					child.status = "checkpoint"
				}
			}
		}
	}
	m.refreshInspector()
}
func (m *Model) acceptChildEvent(ev runner.Event) {
	id, _ := ev.Fields["call_id"].(string)
	kind, _ := ev.Fields["kind"].(string)
	fields, _ := ev.Fields["fields"].(map[string]any)
	if id == "" || fields == nil {
		return
	}
	child := m.child(id)
	child.revision++
	child.loaded = true
	child.notice = ""
	text, _ := fields["text"].(string)
	switch kind {
	case "status":
		child.status, child.phase = text, ""
		if text != "running" {
			child.live, child.thinking = "", ""
		}
	case "message_queued":
		child.phase = text
	case "progress":
		child.phase, _ = fields["detail"].(string)
		if child.phase == "" {
			child.phase, _ = fields["phase"].(string)
		}
	case "notice":
		child.history = append(child.history, llm.Message{Role: llm.RoleUser, Content: harnessPrefix + text})
	case "message":
		msg, ok := fields["message"].(llm.Message)
		if !ok {
			return
		}
		child.history = append(child.history, msg)
		if msg.Role == llm.RoleAssistant {
			child.live = ""
			child.thinking = ""
		}
		if msg.Role == llm.RoleTool {
			delete(child.output, msg.ToolCallID)
		}
	case "delta":
		child.live = boundedInspectorText(child.live + text)
	case "reasoning":
		child.thinking = boundedInspectorText(child.thinking + text)
	case "tool_output":
		id, _ := fields["tool_call_id"].(string)
		child.output[id] = boundedInspectorText(child.output[id] + text)
	}
}
func boundedInspectorText(text string) string {
	const limit = 256 << 10
	if len(text) > limit {
		return strings.ToValidUTF8(text[:limit], "") + "\n[Live preview limit reached; completed history follows.]"
	}
	return text
}
