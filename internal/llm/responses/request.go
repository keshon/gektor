package responses

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/keshon/gektor/internal/llm"
)

func (c *Client) responseRequest(req llm.ChatRequest) ([]byte, error) {
	body, _, err := c.buildRequest(req)
	return body, err
}

func (c *Client) buildRequest(req llm.ChatRequest) ([]byte, bool, error) {
	fallback := false
	input := []any{}

	for _, m := range llm.WireMessages(llm.ModelMessages(req.Messages)) {
		if state := m.ProviderState; m.Role == llm.RoleAssistant && state.Matches(m) && state.Integration == "chatgpt:"+strings.TrimRight(c.baseURL, "/") && state.Model == c.model && state.Scope == c.replayScope && c.replayScope != "" {
			var items []json.RawMessage
			if json.Unmarshal(state.Payload, &items) == nil {
				// Validate loaded snapshots too: the stored fingerprint is not authority.
				decoded, err := c.decodeResponse(responseEnvelope{Output: items})
				if err == nil && llm.ProjectionID(decoded.Message) == llm.ProjectionID(m) {
					for _, item := range items {
						input = append(input, item)
					}

					continue
				}
			}
		}

		if m.ProviderState != nil {
			fallback = true
		}

		if m.Role == llm.RoleTool {
			input = append(input, map[string]any{
				"type":    "function_call_output",
				"call_id": m.ToolCallID,
				"output":  m.Content,
			})
			if len(m.Images) > 0 {
				content := []any{map[string]any{"type": "input_text", "text": "Images returned by tool " + m.ToolCallID}}

				for _, path := range m.Images {
					image, err := encodeImage(path)
					if err != nil {
						return nil, fallback, err
					}

					content = append(content, map[string]any{"type": "input_image", "image_url": image})
				}

				input = append(input, map[string]any{"role": "user", "content": content})
			}

			continue
		}

		role := string(m.Role)
		if m.Role == llm.RoleSystem {
			role = "developer"
		}

		if m.Content != "" || len(m.Images) > 0 {
			msg := map[string]any{"role": role, "content": m.Content}
			if len(m.Images) > 0 {
				content := []any{}
				if m.Content != "" {
					content = append(content, map[string]any{"type": "input_text", "text": m.Content})
				}

				for _, path := range m.Images {
					image, err := encodeImage(path)
					if err != nil {
						return nil, fallback, err
					}

					content = append(content, map[string]any{"type": "input_image", "image_url": image})
				}

				msg["content"] = content
			}

			input = append(input, msg)
		}

		for _, call := range m.ToolCalls {
			item := map[string]any{
				"type":      "function_call",
				"call_id":   call.ID,
				"name":      call.Name,
				"arguments": string(call.Arguments),
			}
			if !c.compatible {
				item["namespace"] = "gektor"
			}
			input = append(input, item)
		}
	}

	wire := map[string]any{
		"model":   c.model,
		"input":   input,
		"store":   false,
		"stream":  true,
		"include": []string{"reasoning.encrypted_content"},
	}
	if c.compatible {
		delete(wire, "include")
		if req.Temperature > 0 {
			wire["temperature"] = req.Temperature
		}
	}
	if c.reasoningEffort != "" || c.reasoningSummary {
		reasoning := map[string]string{}
		if c.reasoningEffort != "" {
			reasoning["effort"] = c.reasoningEffort
		}

		if c.reasoningSummary {
			reasoning["summary"] = "auto"
		}

		wire["reasoning"] = reasoning
	}

	if len(req.Tools) > 0 {
		tools := []any{}

		for _, tool := range req.Tools {
			tools = append(tools, map[string]any{
				"type":        "function",
				"name":        tool.Name,
				"description": tool.Description,
				"parameters":  tool.Parameters,
				"strict":      false,
			})
		}

		if c.compatible {
			wire["tools"] = tools
		} else {
			wire["tools"] = []any{map[string]any{
				"type":        "namespace",
				"name":        "gektor",
				"description": "GEKTOR tools, executed locally under its permission policy.",
				"tools":       tools,
			}}
		}
	}

	if req.JSONSchema != "" {
		if !json.Valid([]byte(req.JSONSchema)) {
			return nil, fallback, fmt.Errorf("invalid structured response schema")
		}

		wire["text"] = map[string]any{"format": map[string]any{
			"type":   "json_schema",
			"name":   "gektor_result",
			"schema": json.RawMessage(req.JSONSchema),
			"strict": true,
		}}
	}

	// Only the project-key route accepts a server-side output limit.
	if c.apiKeyRoute && req.MaxTokens > 0 {
		limit := req.MaxTokens
		if !c.compatible {
			limit = max(limit, 16)
		}
		wire["max_output_tokens"] = limit
	}
	body, err := json.Marshal(wire)

	return body, fallback, err
}

func encodeImage(path string) (string, error) {
	if strings.EqualFold(filepath.Ext(path), ".bmp") {
		return "", fmt.Errorf("ChatGPT image input does not support BMP; convert %q to PNG", path)
	}

	return llm.EncodeImageFile(path)
}
