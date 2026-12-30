package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

func samplePrompt(req llm.ChatRequest) conversation.PromptSample {
	digest := func(value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			return ""
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}

	var system []string
	sample := conversation.PromptSample{Tools: digest(req.Tools)}
	sample.Messages = make([]string, 0, len(req.Messages))
	for _, msg := range llm.WireMessages(req.Messages) {
		// Exclude archival annotations and opaque provider replay state.
		hash := digest(llm.Message{
			Role: msg.Role, Content: msg.Content, ToolCalls: msg.ToolCalls,
			ToolCallID: msg.ToolCallID, Images: msg.Images,
		})
		sample.Messages = append(sample.Messages, hash)
		if msg.Role == llm.RoleSystem {
			system = append(system, hash)
		}
	}
	sample.System = digest(system)
	return sample
}

func comparePrompt(previous *conversation.PromptSample, current conversation.PromptSample) llm.PromptPrefix {
	diff := llm.PromptPrefix{System: current.System, Tools: current.Tools, Messages: len(current.Messages)}
	if previous == nil {
		return diff
	}

	diff.PreviousRequest = previous.Request
	diff.PreviousMessages = len(previous.Messages)
	diff.SystemChanged = previous.System != current.System
	diff.ToolsChanged = previous.Tools != current.Tools
	shared := min(diff.Messages, diff.PreviousMessages)
	for i := range shared {
		if previous.Messages[i] != current.Messages[i] || current.Messages[i] == "" {
			diff.FirstChangedMessage = i + 1
			return diff
		}
	}
	if diff.Messages < diff.PreviousMessages {
		diff.FirstChangedMessage = shared + 1
	}
	return diff
}

func memoryPrefixChange(diff llm.PromptPrefix, messages []llm.Message) bool {
	if diff.SystemChanged || diff.ToolsChanged || diff.FirstChangedMessage < 1 || diff.FirstChangedMessage > len(messages) {
		return false
	}
	msg := messages[diff.FirstChangedMessage-1]
	if msg.Runtime == llm.RuntimeRecalledMemory || msg.Role == llm.RoleTool && msg.Content == omittedMemory {
		return true
	}
	for _, call := range msg.ToolCalls {
		if memoryTool(call.Name) && string(call.Arguments) == "{}" {
			return true
		}
	}
	return false
}
