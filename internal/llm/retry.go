package llm

import (
	"context"
	"fmt"
	"math/rand"
	"time"
)

// RetryPolicy bounds chat retries. Zero values take defaults.
type RetryPolicy struct {
	MaxRetries int           // default 5
	Initial    time.Duration // default 2s
	MaxDelay   time.Duration // default 30s
}

const (
	defaultMaxRetries = 5
	defaultRetryDelay = 2 * time.Second
	defaultRetryLimit = 30 * time.Second
)

// DefaultRetryPolicy is 5 retries, 2s initial doubling with 25% jitter,
// capped at 30s — matching opencode's session/retry.ts shape.
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{MaxRetries: defaultMaxRetries, Initial: defaultRetryDelay, MaxDelay: defaultRetryLimit}
}

func (p RetryPolicy) withDefaults() RetryPolicy {
	if p.MaxRetries <= 0 {
		p.MaxRetries = defaultMaxRetries
	}
	if p.Initial <= 0 {
		p.Initial = defaultRetryDelay
	}
	if p.MaxDelay <= 0 {
		p.MaxDelay = defaultRetryLimit
	}
	return p
}

// ChatWithRetry calls Chat, retrying 429/5xx and transport failures with
// backoff. It honors the backend's Retry-After when larger than the
// computed delay. Aborts and overflows never retry: the first must surface
// immediately, the second needs compaction, not another attempt.
func ChatWithRetry(ctx context.Context, c Client, req ChatRequest, policy RetryPolicy) (ChatResponse, error) {
	return chatWithRetry(ctx, c, req, policy, nil)
}

// RetryChat continues after a failed attempt, including its backoff and retry
// budget. It is used when an untouched stream can safely retry as unary.
func RetryChat(ctx context.Context, c Client, req ChatRequest, policy RetryPolicy, cause error) (ChatResponse, error) {
	return chatWithRetry(ctx, c, req, policy, cause)
}

func chatWithRetry(ctx context.Context, c Client, req ChatRequest, policy RetryPolicy, cause error) (ChatResponse, error) {
	policy = policy.withDefaults()
	delay := policy.Initial
	var err error
	var resp ChatResponse
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return ChatResponse{}, ctx.Err()
		}
		if attempt == 0 && cause != nil {
			err = cause
		} else {
			resp, err = MeasureCall(ctx, func() (ChatResponse, error) {
				return c.Chat(ctx, req)
			})
		}
		if err == nil {
			return resp, nil
		}
		// Partial output belongs to history. Retrying would replace what was seen.
		if resp.Message.Content != "" || resp.Message.Reasoning != "" || len(resp.Message.ToolCalls) > 0 {
			return resp, err
		}
		if IsAbort(err) || IsOverflow(err) {
			return ChatResponse{}, err
		}
		retryable := IsRetryableTransport(err)
		var wait time.Duration
		if api, ok := AsAPIError(err); ok {
			if !api.Retryable() {
				return ChatResponse{}, err
			}
			retryable = true
			wait = api.RetryAfter
		}
		if !retryable || attempt >= policy.MaxRetries {
			return ChatResponse{}, err
		}
		// If the server asks us to wait beyond the automatic retry budget,
		// surface the failure instead of retrying before the reset.
		if wait > policy.MaxDelay {
			return resp, err
		}
		wait = max(wait, min(delay, policy.MaxDelay))
		// 25% jitter so parallel workers don't march in lockstep.
		jitter := time.Duration(rand.Int63n(max(1, int64(wait)/4)))
		wait = min(wait+jitter, policy.MaxDelay)
		if req.OnProgress != nil {
			progress := RetryProgress(err)
			progress.RetryDelayMS = wait.Milliseconds()
			progress.Detail = fmt.Sprintf("attempt %d/%d in %s: %v", attempt+1, policy.MaxRetries, wait.Round(time.Millisecond), err)
			req.OnProgress(progress)
		}
		select {
		case <-ctx.Done():
			return ChatResponse{}, ctx.Err()
		case <-time.After(wait):
		}
		delay *= 2
		if delay > policy.MaxDelay {
			delay = policy.MaxDelay
		}
	}
}
