package responses

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

func (c *Client) complete(ctx context.Context, req llm.ChatRequest, onReasoning, onContent func(string)) (llm.ChatResponse, error) {
	body, fallback, err := c.buildRequest(req)
	if err != nil {
		return llm.ChatResponse{}, err
	}

	if c.tokenSource == nil {
		return llm.ChatResponse{}, fmt.Errorf("ChatGPT credentials were not configured")
	}

	if req.OnProgress != nil {
		req.OnProgress(llm.Progress{
			Phase:    "waiting",
			Subphase: "credentials",
			Detail:   "Preparing ChatGPT credentials",
		})
	}

	token, err := c.tokenSource(ctx)
	if err != nil {
		return llm.ChatResponse{}, err
	}

	run, _ := ctx.Value(webSocketRunKey{}).(*webSocketRun)
	if run != nil && run.client == c {
		result, handled, err := run.send(ctx, req, body, token, onReasoning, onContent)
		if handled {
			return result, err
		}
	}
	result, err := c.sendResponses(ctx, req, body, token, onReasoning, onContent)
	if api, ok := llm.AsAPIError(err); fallback && ok && api.Status == http.StatusBadRequest && !api.Overflow {
		err = fmt.Errorf("provider rejected normalized continuation after incompatible replay state was discarded; start a new session or restore the original connection, model and unchanged history: %w", err)
	}

	return result, err
}

// sendResponses is also used by protocol tests with a local SSE server.
func (c *Client) sendResponses(ctx context.Context, req llm.ChatRequest, body []byte, token string, onReasoning, onContent func(string)) (llm.ChatResponse, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	request, err := http.NewRequestWithContext(ctx, "POST", strings.TrimSuffix(c.baseURL, "/")+"/responses", bytes.NewReader(body))
	if err != nil {
		return llm.ChatResponse{}, err
	}

	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	if req.OnProgress != nil {
		req.OnProgress(llm.Progress{
			Phase:     "waiting",
			Subphase:  "sending",
			Transport: llm.TransportHTTP,
			Detail:    "Sending Responses request",
		})
	}

	var traceMu sync.Mutex
	traceFinished := false
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		traceMu.Lock()
		defer traceMu.Unlock()

		if traceFinished {
			return
		}

		if info.Err == nil && req.OnProgress != nil {
			req.OnProgress(llm.Progress{
				Phase:    "waiting",
				Subphase: "headers",
				Detail:   "Waiting for ChatGPT response headers (90s limit)",
			})
		}
	}}
	request = request.WithContext(httptrace.WithClientTrace(request.Context(), trace))
	llm.BeginRequestAttempt(ctx)
	resp, err := c.http.Do(request)
	// httptrace callbacks may outlive RoundTrip; finish delivery before the
	// request observer or its session log can close.
	traceMu.Lock()
	traceFinished = true
	traceMu.Unlock()
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("ChatGPT request: %w", err)
	}

	defer resp.Body.Close()

	idle := time.AfterFunc(c.idleTimeout(), func() {
		cancel(fmt.Errorf("ChatGPT stream idle for %s: %w", c.idleTimeout(), context.DeadlineExceeded))
	})
	defer idle.Stop()

	if req.OnProgress != nil {
		req.OnProgress(llm.Progress{
			Phase:      "waiting",
			Subphase:   "response_headers",
			HTTPStatus: resp.StatusCode,
			RequestID:  resp.Header.Get("x-request-id"),
			Detail:     "ChatGPT response headers received",
		})
	}

	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return llm.ChatResponse{}, c.httpFailure(resp, raw)
	}

	if contentType := resp.Header.Get("Content-Type"); contentType != "" && !strings.Contains(contentType, "text/event-stream") {
		return llm.ChatResponse{}, fmt.Errorf("ChatGPT returned a non-stream response")
	}

	if req.OnProgress != nil {
		req.OnProgress(llm.Progress{
			Phase:     "waiting",
			Subphase:  "stream",
			RequestID: resp.Header.Get("x-request-id"),
			Detail:    "ChatGPT connected; waiting for response",
		})
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 8192), 8<<20)
	next := func() ([]byte, error) {
		var eventData []string
		for scanner.Scan() {
			idle.Reset(c.idleTimeout())
			line := scanner.Text()
			if strings.HasPrefix(line, "data:") {
				eventData = append(eventData, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			}
			if line == "" && len(eventData) > 0 {
				return []byte(strings.Join(eventData, "\n")), nil
			}
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("ChatGPT stream: %w", err)
		}
		return nil, llm.ErrIncompleteStream
	}
	result, err := c.readResponses(ctx, req, resp.Header.Get("x-request-id"), next, onReasoning, onContent, nil)
	return result, withRetryHeaders(err, resp.Header)
}

func (c *Client) readResponses(ctx context.Context, req llm.ChatRequest, requestID string, next func() ([]byte, error), onReasoning, onContent func(string), completed func(responseEnvelope)) (result llm.ChatResponse, resultErr error) {
	partial := llm.Message{Role: llm.RoleAssistant}
	var terminalUsage llm.Usage
	defer func() {
		if resultErr != nil {
			if cause := context.Cause(ctx); cause != nil {
				resultErr = cause
			}

			// Keep what observers already saw, but never authorize a partial call.
			result = llm.ChatResponse{Message: partial, FinishReason: "incomplete_stream", Usage: terminalUsage}
		}
	}()

	completedItems := map[int]json.RawMessage{}
	firstEvent := true
	process := func(raw []byte) (llm.ChatResponse, bool, error) {
		var ev struct {
			Item        json.RawMessage  `json:"item"`
			OutputIndex int              `json:"output_index"`
			Type        string           `json:"type"`
			Delta       string           `json:"delta"`
			Response    responseEnvelope `json:"response"`
		}
		if string(raw) == "[DONE]" {
			return llm.ChatResponse{}, false, nil
		}

		if err := json.Unmarshal(raw, &ev); err != nil {
			return llm.ChatResponse{}, false, fmt.Errorf("invalid ChatGPT stream event")
		}

		if firstEvent {
			firstEvent = false
			if req.OnProgress != nil {
				req.OnProgress(llm.Progress{
					Phase:    "waiting",
					Subphase: "first_event",
					Detail:   "ChatGPT is processing the response",
				})
			}
		}

		switch ev.Type {
		case "response.completed", "response.incomplete", "response.failed":
			terminalUsage = ev.Response.usage()
		}
		switch ev.Type {
		case "response.output_item.done":
			if !json.Valid(ev.Item) {
				return llm.ChatResponse{}, false, fmt.Errorf("invalid completed ChatGPT output item")
			}

			completedItems[ev.OutputIndex] = append(json.RawMessage(nil), ev.Item...)
		case "response.output_text.delta":
			partial.Content += ev.Delta
			if onContent != nil {
				onContent(ev.Delta)
			}
		case "response.reasoning_summary_text.delta":
			partial.Reasoning += ev.Delta
			if onReasoning != nil {
				onReasoning(ev.Delta)
			}
		case "response.completed":
			if ev.Response.Status != "completed" {
				return llm.ChatResponse{}, true, fmt.Errorf("ChatGPT response did not complete")
			}

			if len(ev.Response.Output) == 0 && len(completedItems) > 0 {
				indexes := make([]int, 0, len(completedItems))

				for index := range completedItems {
					indexes = append(indexes, index)
				}

				sort.Ints(indexes)

				for _, index := range indexes {
					ev.Response.Output = append(ev.Response.Output, completedItems[index])
				}
			}

			out, err := c.decodeResponse(ev.Response)
			if err == nil && completed != nil {
				completed(ev.Response)
			}
			return out, true, err
		case "response.failed":
			raw, err := json.Marshal(ev.Response.Error)
			if err != nil {
				return llm.ChatResponse{}, true, fmt.Errorf("encode ChatGPT failure: %w", err)
			}
			return llm.ChatResponse{}, true, responseFailure(0, raw, requestID, c.apiKeyRoute)
		case "response.incomplete":
			if c.apiKeyRoute && ev.Response.Incomplete.Reason == "max_output_tokens" {
				out, err := c.decodeResponse(ev.Response)
				if err != nil {
					return llm.ChatResponse{}, true, err
				}
				if out.Message.Content == "" {
					out.Message.Content = partial.Content
				}
				if out.Message.Reasoning == "" {
					out.Message.Reasoning = partial.Reasoning
				}
				out.Message.ToolCalls = nil
				out.Message.ProviderState = nil
				out.FinishReason = "length"
				return out, true, nil
			}
			return llm.ChatResponse{FinishReason: "length"}, true, fmt.Errorf("ChatGPT response incomplete: %s", ev.Response.Incomplete.Reason)
		case "error":
			return llm.ChatResponse{}, true, responseFailure(0, raw, requestID, c.apiKeyRoute)
		}

		return llm.ChatResponse{}, false, nil
	}

	for {
		raw, err := next()
		if err != nil {
			return llm.ChatResponse{}, err
		}
		out, done, err := process(raw)
		if err != nil {
			return llm.ChatResponse{}, err
		}
		if done {
			c.usage.Record(out.Usage.PromptTokens, out.Usage.CompletionTokens, out.Usage.CachedTokens)
			return out, nil
		}
	}
}
