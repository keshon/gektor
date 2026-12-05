package llm

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

type flakyClient struct {
	failures int
	calls    int
	err      error
}

func (f *flakyClient) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	f.calls++
	if f.calls <= f.failures {
		return ChatResponse{}, f.err
	}
	return ChatResponse{Message: Message{Role: RoleAssistant, Content: "ok"}}, nil
}

func TestChatWithRetry_RetriesThenSucceeds(t *testing.T) {
	c := &flakyClient{failures: 2, err: &APIError{Status: 503, StatusText: "unavailable"}}
	policy := RetryPolicy{MaxRetries: 3, Initial: time.Millisecond, MaxDelay: 5 * time.Millisecond}
	resp, err := ChatWithRetry(context.Background(), c, ChatRequest{}, policy)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if resp.Message.Content != "ok" || c.calls != 3 {
		t.Fatalf("calls=%d content=%q", c.calls, resp.Message.Content)
	}
}

func TestChatWithRetryDoesNotShortenProviderDelay(t *testing.T) {
	limited := &APIError{Status: 429, RetryAfter: time.Minute}
	client := &flakyClient{failures: 1, err: limited}
	policy := RetryPolicy{MaxRetries: 1, Initial: time.Millisecond, MaxDelay: 5 * time.Millisecond}

	_, err := ChatWithRetry(t.Context(), client, ChatRequest{}, policy)
	if !errors.Is(err, limited) || client.calls != 1 {
		t.Fatalf("retried before the provider reset: calls=%d err=%v", client.calls, err)
	}
}

func TestRetry429WithTokenLimitTextKeepsBackoff(t *testing.T) {
	c := &flakyClient{failures: 2, err: &APIError{Status: 429, RetryAfter: time.Millisecond, Body: "token limit per minute reached"}}
	var waits []int64
	_, err := ChatWithRetry(t.Context(), c, ChatRequest{OnProgress: func(p Progress) {
		if p.RetryStatus == 429 && p.RetryReason == "rate_limit" {
			waits = append(waits, p.RetryDelayMS)
		}
	}}, RetryPolicy{MaxRetries: 2, Initial: 4 * time.Millisecond, MaxDelay: 20 * time.Millisecond})
	if err != nil || c.calls != 3 || len(waits) != 2 || waits[0] < 4 || waits[1] < 8 {
		t.Fatalf("calls=%d waits=%v err=%v", c.calls, waits, err)
	}
}

func TestChatWithRetry_NoRetryOn400(t *testing.T) {
	c := &flakyClient{failures: 5, err: &APIError{Status: 400, StatusText: "bad"}}
	policy := RetryPolicy{MaxRetries: 3, Initial: time.Millisecond, MaxDelay: 5 * time.Millisecond}
	if _, err := ChatWithRetry(context.Background(), c, ChatRequest{}, policy); err == nil {
		t.Fatal("expected error")
	}
	if c.calls != 1 {
		t.Fatalf("calls=%d, want 1", c.calls)
	}
}

func TestChatWithRetry_NoRetryOnOverflow(t *testing.T) {
	c := &flakyClient{failures: 5, err: &APIError{Status: 400, StatusText: "bad", Overflow: true}}
	policy := RetryPolicy{MaxRetries: 3, Initial: time.Millisecond, MaxDelay: 5 * time.Millisecond}
	_, err := ChatWithRetry(context.Background(), c, ChatRequest{}, policy)
	if !IsOverflow(err) {
		t.Fatalf("expected overflow, got %v", err)
	}
	if c.calls != 1 {
		t.Fatalf("calls=%d, want 1", c.calls)
	}
}

func TestChatWithRetry_AbortSurfaces(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ChatWithRetry(ctx, &flakyClient{}, ChatRequest{}, RetryPolicy{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancel, got %v", err)
	}
}

func TestRetryChatCountsInitialFailureAndHonorsCancellation(t *testing.T) {
	c := &flakyClient{failures: 5, err: &APIError{Status: 429}}
	_, err := RetryChat(t.Context(), c, ChatRequest{}, RetryPolicy{MaxRetries: 1, Initial: time.Millisecond, MaxDelay: time.Millisecond}, c.err)
	if err == nil || c.calls != 1 {
		t.Fatalf("seeded failure did not consume retry budget: %d %v", c.calls, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	c.calls = 0
	_, err = RetryChat(ctx, c, ChatRequest{}, DefaultRetryPolicy(), &APIError{Status: 429, RetryAfter: time.Second})
	if !errors.Is(err, context.DeadlineExceeded) || c.calls != 0 {
		t.Fatal("retry ignored cancellation/delay", c.calls, err)
	}
}

func TestAPIError_Retryable(t *testing.T) {
	if !(&APIError{Status: 429}).Retryable() {
		t.Error("429 must retry")
	}
	if (&APIError{Status: 400}).Retryable() {
		t.Error("400 must not retry")
	}
	if (&APIError{Status: 500, Overflow: true}).Retryable() {
		t.Error("overflow must not retry")
	}
}

func TestIsOverflowText(t *testing.T) {
	if !IsOverflow(fmt.Errorf("this exceeds the context window")) {
		t.Error("expected overflow")
	}
	if IsOverflow(fmt.Errorf("backend returned 500")) {
		t.Error("500 is not overflow")
	}
}

// A live kobold run died on this exact string; a dropped connection must
// retry, not end the mission.
func TestIsRetryableTransport_DroppedConnection(t *testing.T) {
	for _, msg := range []string{
		`Post "http://127.0.0.1:5001/v1/chat/completions": read tcp 127.0.0.1:51279->127.0.0.1:5001: wsarecv: An existing connection was forcibly closed by the remote host.`,
		"read: connection reset by peer",
		"unexpected EOF",
	} {
		if !IsRetryableTransport(fmt.Errorf("%s", msg)) {
			t.Errorf("want retry: %s", msg)
		}
	}
	if IsRetryableTransport(fmt.Errorf("decode response: invalid character")) {
		t.Error("decode errors must not retry")
	}
	if IsRetryableTransport(context.Canceled) {
		t.Error("cancel must not retry")
	}
}

type partialClient struct{ calls int }

func (c *partialClient) Chat(context.Context, ChatRequest) (ChatResponse, error) {
	c.calls++
	return ChatResponse{Message: Message{Role: RoleAssistant, Content: "visible"}}, fmt.Errorf("connection reset")
}
func TestRetryPreservesPartialResponse(t *testing.T) {
	c := &partialClient{}
	out, err := ChatWithRetry(t.Context(), c, ChatRequest{}, DefaultRetryPolicy())
	if err == nil || out.Message.Content != "visible" || c.calls != 1 {
		t.Fatal("partial reply lost or retried", out, err, c.calls)
	}
}
