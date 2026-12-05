package chatcompletions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

func (c *Client) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	httpReq, err := c.request(ctx, req, false)
	if err != nil {
		return llm.ChatResponse{}, err
	}

	llm.BeginRequestAttempt(ctx)
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("call backend: %w", err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return llm.ChatResponse{}, responseError(resp)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("read response body: %w", err)
	}

	c.logDebug("[%s] --- response (status %s) ---\n%s\n\n", time.Now().Format(time.RFC3339), resp.Status, bodyBytes)

	var wresp wireResponse
	if err := json.Unmarshal(bodyBytes, &wresp); err != nil {
		snippet := string(bodyBytes)
		if len(snippet) > 500 {
			snippet = snippet[:500] + "...(truncated)"
		}

		return llm.ChatResponse{}, fmt.Errorf("decode response: %w — backend said: %s", err, snippet)
	}

	if len(wresp.Choices) == 0 {
		return llm.ChatResponse{}, fmt.Errorf("backend returned no choices")
	}

	wm := wresp.Choices[0].Message
	out := llm.Message{
		Role:      llm.Role(wm.Role),
		Content:   decodeContent(wm.Content),
		Reasoning: wm.Reasoning,
	}

	for _, tc := range wm.ToolCalls {
		out.ToolCalls = append(out.ToolCalls, llm.ToolCall{
			ID:   tc.ID,
			Name: tc.Function.Name,
			// Arguments reach tools as the backend sent them, including a
			// bare string or invalid bytes, so the tool's own schema error
			// is what the model sees. Wrapping them here would hide it.
			Arguments: llm.NormalizeArguments(tc.Function.Arguments),
		})
	}

	usage := wresp.Usage.usage(wresp.ServiceTier)
	if usage.PromptTokens == 0 {
		usage.PromptTokens = llm.EstimatePromptTokens(req)
		usage.Estimated = true
	}

	c.usage.Record(usage.PromptTokens, usage.CompletionTokens, usage.CachedTokens)
	p, g, n := c.UsageTotals()
	c.logDebug("[%s] --- usage (this call: %d prompt (%d cached) + %d generated; run totals: %d prompt + %d generated over %d calls) ---\n\n",
		time.Now().Format(time.RFC3339), usage.PromptTokens, usage.CachedTokens, usage.CompletionTokens, p, g, n)

	return llm.ChatResponse{
		Message:      out,
		FinishReason: wresp.Choices[0].FinishReason,
		Usage:        usage,
	}, nil
}
