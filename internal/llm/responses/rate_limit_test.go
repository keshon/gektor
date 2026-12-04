package responses

import (
	"io"
	"net/http"
	"net/http/httptest"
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
