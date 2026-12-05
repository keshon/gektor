package responses

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

func (c *Client) httpFailure(resp *http.Response, raw []byte) error {
	failure := responseFailure(resp.StatusCode, raw, resp.Header.Get("x-request-id"), c.apiKeyRoute)
	if api, ok := llm.AsAPIError(failure); ok {
		api.RetryAfter = max(api.RetryAfter, llm.RetryAfterHeaders(resp.Header))
	}
	return failure
}

func responseFailure(status int, raw []byte, requestID string, apiKeyRoute bool) error {
	var detail struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Status  int    `json:"status"`
		Error   struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Status  int    `json:"status"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &detail)
	if detail.Error.Code != "" {
		detail.Code, detail.Message = detail.Error.Code, detail.Error.Message
	}

	if apiKeyRoute {
		// An event can supply a status when there is no HTTP error status.
		if status == 0 {
			status = detail.Error.Status
			if status == 0 {
				status = detail.Status
			}
		}
		message := detail.Message
		if message == "" {
			message = "OpenAI API request failed"
		}
		if detail.Code != "" {
			message += " (" + detail.Code + ")"
		}
		permanent := llm.PermanentQuotaCode(detail.Code)
		// WebSocket error events can carry an OpenAI code without a status.
		if status == 0 {
			switch {
			case detail.Code == "context_length_exceeded":
				status = http.StatusBadRequest
			case detail.Code == "rate_limit_exceeded" || permanent:
				status = http.StatusTooManyRequests
			default:
				return fmt.Errorf("%s", message)
			}
		}
		api := &llm.APIError{
			Status: status, Code: detail.Code, StatusText: http.StatusText(status), Body: message,
			Overflow: detail.Code == "context_length_exceeded", Permanent: permanent,
		}
		if detail.Code == "rate_limit_exceeded" {
			// A WebSocket event has no HTTP Retry-After. Some OpenAI errors
			// put a duration in the message; otherwise use ordinary backoff.
			_, tail, found := strings.Cut(detail.Message, "Please try again in ")
			if found {
				token, _, _ := strings.Cut(tail, " ")
				wait, err := time.ParseDuration(strings.TrimSuffix(token, "."))
				if err == nil && wait > 0 {
					api.RetryAfter = wait
				}
			}
		}
		return api
	}

	message := "ChatGPT request failed"

	switch detail.Code {
	case "subscription_sharing_user_not_eligible":
		message = "ChatGPT plan usage is unavailable for this account or workspace"
	case "subscription_sharing_usage_limit_exceeded":
		message = "ChatGPT usage limit reached; check ChatGPT Settings > Usage before retrying"
	case "subscription_sharing_usage_unavailable":
		message = "ChatGPT usage availability could not be checked; retry later"
	case "context_length_exceeded":
		return &llm.APIError{
			Status:   400,
			Code:     detail.Code,
			Body:     "ChatGPT context length exceeded",
			Overflow: true,
		}
	default:
		if status == 401 {
			message = "ChatGPT authorization expired or was revoked; run: gektor auth login"
		}
	}

	if detail.Code != "" {
		message += " (" + detail.Code + ")"
	}

	if requestID != "" {
		message += "; request " + requestID
	}

	// Plan limits must not trigger the generic 429 retry loop.
	if detail.Code == "subscription_sharing_usage_limit_exceeded" {
		return &llm.APIError{Status: http.StatusTooManyRequests, Code: detail.Code, Body: message, Permanent: true}
	}
	if status == 400 || status >= 500 || status == http.StatusTooManyRequests {
		return &llm.APIError{Status: status, Code: detail.Code, Body: message}
	}

	if status != 0 {
		message += fmt.Sprintf(" [HTTP %d]", status)
	}

	return fmt.Errorf("%s", message)
}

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

func encodeImage(path string) (string, error) {
	if strings.EqualFold(filepath.Ext(path), ".bmp") {
		return "", fmt.Errorf("ChatGPT image input does not support BMP; convert %q to PNG", path)
	}

	return llm.EncodeImageFile(path)
}
