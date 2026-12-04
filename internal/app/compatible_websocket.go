package app

import (
	"context"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/llm/chatcompletions"
	"github.com/keshon/gektor/internal/llm/responses"
)

// compatibleWebSocket keeps the existing Chat Completions client as the fallback.
type compatibleWebSocket struct {
	http   *chatcompletions.Client
	socket *responses.Client
}

func (c *compatibleWebSocket) BeginRun(ctx context.Context) (context.Context, func()) {
	if c.http.Debug != nil {
		return ctx, func() {}
	}
	return c.socket.BeginRun(ctx)
}

func (c *compatibleWebSocket) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	out, handled, err := c.socket.TryWebSocket(ctx, req, nil, nil)
	if handled {
		return out, err
	}
	return c.http.Chat(ctx, req)
}

func (c *compatibleWebSocket) Stream(ctx context.Context, req llm.ChatRequest, reasoning, text func(string)) (llm.ChatResponse, error) {
	out, handled, err := c.socket.TryWebSocket(ctx, req, reasoning, text)
	if handled {
		return out, err
	}
	return c.http.Stream(ctx, req, reasoning, text)
}

func (c *compatibleWebSocket) UsageTotals() (int, int, int) {
	prompt, output, calls := c.http.UsageTotals()
	socketPrompt, socketOutput, socketCalls := c.socket.UsageTotals()
	return prompt + socketPrompt, output + socketOutput, calls + socketCalls
}

func (c *compatibleWebSocket) CachedTotal() int {
	return c.http.CachedTotal() + c.socket.CachedTotal()
}
