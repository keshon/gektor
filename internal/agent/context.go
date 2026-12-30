package agent

import (
	"strings"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
)

// StartupContext previews a fresh run without tools, network or state writes.
func (a *Agent) StartupContext(task string) llm.ContextReport {
	history := a.withDirective([]llm.Message{{Role: llm.RoleSystem, Content: a.cfg.System}, {Role: llm.RoleUser, Content: task}})
	history = a.withSkillIndex(history, history[1:2])
	history = a.withRecalledMemory(history)
	return llm.AnalyzeContext(llm.ChatRequest{Messages: llm.ModelMessages(history), Tools: a.previewTools()}, a.cfg.SystemSections)
}

// Keep the index beside its user turn so replay and tool follow-ups retain the
// same prefix. A new turn can get its own index without rewriting history.
func (a *Agent) withSkillIndex(history, inputs []llm.Message) []llm.Message {
	if a.cfg.SkillIndex == nil {
		return history
	}
	for i := len(inputs) - 1; i >= 0; i-- {
		input := inputs[i]
		if input.Role != llm.RoleUser || input.Harness != "" {
			continue
		}
		if prompts.IsResume(input.Content) {
			return history
		}
		index := a.cfg.SkillIndex(input.Content)
		if index == "" {
			return history
		}
		return append(history, llm.Message{
			Role: llm.RoleUser, Harness: string(llm.RuntimeSkillIndex), Runtime: llm.RuntimeSkillIndex,
			Content: harnessPrefix + index,
		})
	}
	return history
}

// reuseContext lets a tool shorten its own result in this request only.
// Copies keep the archive and resume state unchanged.
func (a *Agent) reuseContext(history []llm.Message) []llm.Message {
	out := append([]llm.Message(nil), history...)
	a.cfg.RecalledMemory.Project(out)
	calls := map[string]llm.ToolCall{}
	for i, msg := range out {
		if msg.Role == llm.RoleAssistant {
			for _, call := range msg.ToolCalls {
				calls[call.ID] = call
			}
		}
		if msg.Role != llm.RoleTool || msg.ToolFailed == nil || *msg.ToolFailed {
			continue
		}
		call, ok := calls[msg.ToolCallID]
		if !ok || call.InputError != "" {
			continue
		}
		if tool, ok := a.cfg.Tools.lookup(call.Name); ok {
			if reuser, ok := tool.(ContextReuser); ok {
				out[i].Content = reuser.ReuseInContext(call.Arguments, msg.Content, out[:i])
			}
		}
	}
	return out
}

func (a *Agent) previewTools() []llm.ToolDef {
	if a.cfg.Catalog != nil {
		return a.cfg.Catalog.PreviewDefs()
	}
	return a.cfg.Tools.Defs()
}

// Identity is derived from the saved archive, so compaction cannot substitute
// an assistant note or a tool image for the current operator request.
func (a *Agent) requestIdentity(req *llm.ChatRequest) {
	req.RunDirective = a.cfg.Directive
	req.UserRequest, req.UserRequestCount = operatorRequest(a.snapshot.History)
}

// ResumeQuery selects the operator's task for memory recall before a resumed run.
func ResumeQuery(history []llm.Message, note string) string {
	if strings.TrimSpace(note) != "" && !prompts.IsResume(note) {
		return note
	}
	request, _ := operatorRequest(history)
	return request
}

func operatorRequest(history []llm.Message) (string, int) {
	var request string
	count := 0
	for i, message := range history {
		// Older transcripts did not tag tool-image turns with Harness metadata.
		if i > 0 && history[i-1].Role == llm.RoleTool && len(message.Images) > 0 && message.Content == pictureNote(message.Images) {
			continue
		}
		// Old sessions stored automatic continuations as ordinary user turns.
		if message.Role == llm.RoleUser && message.Harness == "" && !prompts.IsResume(message.Content) {
			request = message.Content
			count++
		}
	}
	return request, count
}

func (a *Agent) modelRequest(history []llm.Message) llm.ChatRequest {
	history = a.withCapabilityInstructions(history)
	history = a.withRecalledMemory(history)
	req := llm.ChatRequest{Messages: a.reuseContext(history), Tools: a.cfg.Tools.Defs()}
	if len(req.Messages) > 2 && a.cfg.Tools != nil {
		notice := &req.Messages[2]
		body, marked := strings.CutPrefix(notice.Content, harnessPrefix)
		if marked {
			if _, ok := parseFacts(body); ok {
				if hint := a.cfg.Tools.ArchiveHint(); hint != "" {
					notice.Content += "\n" + hint
				}
			}
		}
	}
	a.requestIdentity(&req)
	return req
}

// hintResolver is the default Config.ToolHint: ask registered tools for advice.
func hintResolver(reg *Registry) func(string) string {
	return reg.NudgeAdvice
}

// hint asks the run's owner which registered tool suits this situation.
// Empty when nothing does, or when the run wired no resolver.
func (a *Agent) hint(situation string) string {
	if a.cfg.ToolHint == nil {
		return ""
	}
	if line := strings.TrimSpace(a.cfg.ToolHint(situation)); line != "" {
		return " " + line
	}
	return ""
}

// withDirective keeps the role's stance at the end of the conversation, where
// changing it cannot invalidate a cached System prompt. The turn is only
// appended when the conversation ended in a different stance.
func (a *Agent) withDirective(history []llm.Message) []llm.Message {
	if a.cfg.Directive == "" {
		return history
	}
	mine := harnessPrefix + a.cfg.Directive
	other := ""
	if a.cfg.Supersedes != "" {
		other = harnessPrefix + a.cfg.Supersedes
	}
	last := ""
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role != llm.RoleUser || history[i].Harness != HarnessDirective {
			continue
		}
		if history[i].Content == mine {
			last = mine
			break
		}
		if other != "" && history[i].Content == other {
			last = other
			break
		}
	}
	if last == mine {
		return history
	}
	return append(history, llm.Message{Role: llm.RoleUser, Content: mine, Harness: HarnessDirective, Runtime: llm.RuntimeRunMode})
}
