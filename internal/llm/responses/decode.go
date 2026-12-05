package responses

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/keshon/gektor/internal/llm"
)

func (w responseEnvelope) usage() llm.Usage {
	u := llm.Usage{PromptTokens: w.Usage.Input, CompletionTokens: w.Usage.Output, ServiceTier: w.ServiceTier}
	w.Usage.InputDetails.Apply(&u)
	return u
}

func (c *Client) decodeResponse(w responseEnvelope) (llm.ChatResponse, error) {
	out := llm.ChatResponse{
		Message:      llm.Message{Role: llm.RoleAssistant},
		FinishReason: "stop",
		Usage:        w.usage(),
	}
	seenCalls := map[string]bool{}

	for _, raw := range w.Output {
		var item responseItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return llm.ChatResponse{}, fmt.Errorf("invalid ChatGPT output item")
		}

		switch item.Type {
		case "reasoning":
			for _, s := range item.Summary {
				out.Message.Reasoning += s.Text
			}
		case "message":
			if item.Role != "assistant" {
				return llm.ChatResponse{}, fmt.Errorf("invalid ChatGPT message role")
			}

			for _, part := range item.Content {
				if part.Type != "output_text" && part.Type != "refusal" {
					return llm.ChatResponse{}, fmt.Errorf("unsupported ChatGPT content type %q", part.Type)
				}

				if part.Type == "output_text" {
					out.Message.Content += part.Text
				}

				if part.Type == "refusal" {
					out.Message.Content += part.Refusal
				}
			}
		case "function_call":
			if item.CallID == "" || item.Name == "" || seenCalls[item.CallID] || !json.Valid([]byte(item.Arguments)) {
				return llm.ChatResponse{}, fmt.Errorf("ChatGPT returned an incomplete tool call; nothing executed")
			}

			if item.Namespace != "" && item.Namespace != "gektor" {
				return llm.ChatResponse{}, fmt.Errorf("ChatGPT returned an unknown tool namespace")
			}

			seenCalls[item.CallID] = true
			out.Message.ToolCalls = append(out.Message.ToolCalls, llm.ToolCall{
				ID:        item.CallID,
				Name:      item.Name,
				Arguments: json.RawMessage(item.Arguments),
			})
		default:
			return llm.ChatResponse{}, fmt.Errorf("unsupported ChatGPT output item %q", item.Type)
		}
	}

	if c.replayScope != "" && len(w.Output) > 0 {
		raw, err := json.Marshal(w.Output)
		if err != nil {
			return llm.ChatResponse{}, err
		}

		out.Message.ProviderState = llm.CaptureReplay(out.Message, "chatgpt:"+strings.TrimRight(c.baseURL, "/"), c.model, c.replayScope, raw, w.Usage.OutputDetails.Reasoning)
	}

	if len(out.Message.ToolCalls) > 0 {
		out.FinishReason = "tool_calls"
	}

	return out, nil
}
