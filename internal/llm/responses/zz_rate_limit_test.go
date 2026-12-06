package responses

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

func TestResponsesSocketRateLimitWithoutStatus(t *testing.T) {
	client := &Client{apiKeyRoute: true}
	read := func() ([]byte, error) {
		return []byte(`{"type":"error","error":{"code":"rate_limit_exceeded","message":"Rate limit reached. Please try again in 1.706s."}}`), nil
	}
	out, err := client.readResponses(t.Context(), llm.ChatRequest{}, "", read, nil, nil, nil)
	api, ok := llm.AsAPIError(err)
	if !ok || api.Status != 429 || api.Code != "rate_limit_exceeded" || !api.Retryable() ||
		api.RetryAfter != 1706*time.Millisecond || out.Message.Content != "" {
		t.Fatalf("out=%+v err=%+v", out, err)
	}

	err = responseFailure(0, []byte(`{"error":{"code":"insufficient_quota","message":"Try again later"}}`), "", true)
	api, ok = llm.AsAPIError(err)
	if !ok || api.Retryable() || llm.IsRetryableTransport(err) {
		t.Fatalf("billing denial should never retry: %v", err)
	}
}

func TestResponsesSocketUpgrade429DoesNotFallBackToHTTP(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Upgrade") != "websocket" {
			t.Error("rate-limited upgrade immediately fell back to HTTP")
		}
		w.Header().Set("Retry-After", "60")
		w.Header().Set("Retry-After-Ms", "1500")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","message":"Token limit per minute reached"}}`)
	}))
	defer server.Close()

	client := NewAPI(server.URL, "model", "fixture", server.Client())
	client.UseWebSocket = true
	ctx, end := client.BeginRun(t.Context())
	defer end()
	_, err := llm.ChatWithRetry(ctx, client, llm.ChatRequest{}, llm.DefaultRetryPolicy())
	api, ok := llm.AsAPIError(err)
	if !ok || !api.Retryable() || api.Code != "rate_limit_exceeded" || api.RetryAfter != time.Minute || llm.IsOverflow(err) || requests.Load() != 1 {
		t.Fatalf("upgrade 429 lost retry semantics: error=%v requests=%d", err, requests.Load())
	}
}

func TestChatGPTStream429KeepsPartialOutputAndLongestCooldown(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Retry-After", "45")
		w.Header().Set("X-RateLimit-Remaining-Tokens", "0")
		w.Header().Set("X-RateLimit-Reset-Tokens", "75s")
		w.Header().Set("X-RateLimit-Remaining-Requests", "3")
		w.Header().Set("X-RateLimit-Reset-Requests", "5m")
		_, err := io.WriteString(w, `data: {"type":"response.output_text.delta","delta":"partial"}

data: {"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","message":"Please try again in 1 minute."}}}

`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := New(server.URL, "model", "fixture", func(context.Context) (string, error) {
		return "fixture", nil
	})
	client.http = server.Client()
	out, err := llm.ChatWithRetry(t.Context(), client, llm.ChatRequest{}, llm.DefaultRetryPolicy())
	api, ok := llm.AsAPIError(err)
	if !ok || !api.Retryable() || api.RetryAfter != 75*time.Second || out.Message.Content != "partial" || requests.Load() != 1 {
		t.Fatalf("partial=%q err=%+v requests=%d", out.Message.Content, api, requests.Load())
	}
}

func TestChatGPTRateLimitEventParsesMessageCooldown(t *testing.T) {
	err := responseFailure(0, []byte(`{"error":{"code":"rate_limit_exceeded","message":"Please try again in 1.5 minutes."}}`), "", false)
	api, ok := llm.AsAPIError(err)
	if !ok || !api.Retryable() || api.RetryAfter != 90*time.Second {
		t.Fatalf("expected retryable 429 with message cooldown: %+v", api)
	}
}

func TestResponsesHTTPHonorsRetryAfter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
		_, err := io.WriteString(w, `{"error":{"code":"rate_limit_exceeded","message":"Slow down"}}`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := NewAPI(server.URL, "model", "fixture", server.Client())
	_, err := client.Chat(t.Context(), llm.ChatRequest{})
	api, ok := llm.AsAPIError(err)
	if !ok || !api.Retryable() || api.RetryAfter != 3*time.Second {
		t.Fatalf("expected retryable error with server delay: %+v", err)
	}
}
