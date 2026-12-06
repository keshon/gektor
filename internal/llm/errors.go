package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// APIError is a backend HTTP failure with its status. RetryAfter, when
// positive, is what the backend asked us to wait (parsed from Retry-After).
// Overflow marks "context window exceeded" responses, which must compact,
// not retry.
type APIError struct {
	Status     int
	Code       string
	StatusText string
	Body       string
	RetryAfter time.Duration
	Overflow   bool
	Permanent  bool
}

func (e *APIError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("backend returned %d %s — backend said: %s", e.Status, e.StatusText, e.Body)
	}
	return fmt.Sprintf("backend returned %d %s", e.Status, e.StatusText)
}

// Retryable reports whether this failure is worth retrying: 429 and 5xx,
// never overflow (retrying a full context fills nothing) and never 4xx
// otherwise.
func (e *APIError) Retryable() bool {
	if e.Overflow || e.Permanent {
		return false
	}
	return e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// AsAPIError unwraps err to an *APIError, if it is one.
func AsAPIError(err error) (*APIError, bool) {
	var api *APIError
	if errors.As(err, &api) {
		return api, true
	}
	return nil, false
}

var diagnosticErrorCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// RetryProgress describes a failure without copying arbitrary error text.
func RetryProgress(err error) Progress {
	progress := Progress{Phase: "retry", RetryReason: "transport_error"}
	if api, ok := AsAPIError(err); ok {
		progress.RetryReason = "provider_error"
		progress.RetryStatus = api.Status
		if diagnosticErrorCode.MatchString(api.Code) {
			progress.RetryCode = api.Code
		}
		if api.Status == http.StatusTooManyRequests {
			progress.RetryReason = "rate_limit"
		}
		return progress
	}

	var timeout net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		progress.RetryReason = "timeout"
	case errors.Is(err, ErrIncompleteStream):
		progress.RetryReason = "incomplete_stream"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		progress.RetryReason = "connection_closed"
	}
	return progress
}

// IsAbort reports context cancellation by the operator.
func IsAbort(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// IsOverflow reports a context-window-exceeded failure, typed or textual.
func IsOverflow(err error) bool {
	if api, ok := AsAPIError(err); ok {
		// A provider's token-per-minute error is not a full context window.
		if api.Overflow || api.Status == http.StatusTooManyRequests {
			return api.Overflow
		}
	}
	return isOverflowText(err)
}

func isOverflowText(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, m := range []string{
		"context window", "context length", "context_length",
		"maximum context", "too many tokens", "token limit",
		"ctx size", "n_ctx",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// IsRetryableTransport reports temporary network failures worth retrying.
func IsRetryableTransport(err error) bool {
	if err == nil || IsAbort(err) {
		return false
	}
	if _, ok := AsAPIError(err); ok {
		return false // API errors judge themselves
	}
	s := strings.ToLower(err.Error())
	for _, m := range []string{
		"connection reset", "connection refused", "broken pipe",
		"timeout", "timed out", "temporary", "try again",
		"service unavailable", "overloaded", "too many requests", "429",
		// Found by a live run: the backend dropped the connection mid-step
		// and the run died on it. Windows words this "forcibly closed by
		// the remote host", Unix "reset by peer" — both are the same
		// transient transport failure and both must retry.
		"forcibly closed", "wsarecv", "reset by peer", "unexpected eof",
		"eof", "server closed", "connection closed",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// ParseRetryAfterMs reads milliseconds from a retry-after-ms value.
func ParseRetryAfterMs(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	return parseRetryCount(v, time.Millisecond)
}

// ParseRetryAfter reads seconds or HTTP-date from a Retry-After value.
func ParseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if wait := parseRetryCount(v, time.Second); wait > 0 {
		return wait
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func parseRetryCount(value string, unit time.Duration) time.Duration {
	n, err := strconv.ParseUint(value, 10, 64)
	const maxWait = time.Duration(1<<63 - 1)
	if errors.Is(err, strconv.ErrRange) || err == nil && n > uint64(maxWait/unit) {
		return maxWait
	}
	if err != nil {
		return 0
	}
	return time.Duration(n) * unit
}

// RetryAfterMessage reads the cooldown in provider errors without a Retry-After header.
func RetryAfterMessage(message string) time.Duration {
	_, tail, found := strings.Cut(strings.ToLower(message), "please try again in ")
	if !found {
		return 0
	}
	fields := strings.Fields(tail)
	if len(fields) == 0 {
		return 0
	}
	value := strings.TrimRight(fields[0], ".,;")
	wait, err := time.ParseDuration(value)
	if err == nil {
		return max(wait, 0)
	}
	if len(fields) < 2 {
		return 0
	}
	unit := strings.TrimRight(fields[1], ".,;")
	switch unit {
	case "ms", "millisecond", "milliseconds":
		unit = "ms"
	case "s", "second", "seconds":
		unit = "s"
	case "m", "minute", "minutes":
		unit = "m"
	case "h", "hour", "hours":
		unit = "h"
	default:
		return 0
	}
	wait, err = time.ParseDuration(value + unit)
	if err != nil {
		return 0
	}
	return max(wait, 0)
}

// RetryAfterHeaders uses the longest provider hint when both headers are set.
func RetryAfterHeaders(headers http.Header) time.Duration {
	return max(ParseRetryAfterMs(headers.Get("retry-after-ms")), ParseRetryAfter(headers.Get("Retry-After")))
}

// RateLimitRetryAfter also respects reset headers for explicitly exhausted buckets.
func RateLimitRetryAfter(headers http.Header) time.Duration {
	wait := RetryAfterHeaders(headers)
	for _, bucket := range []string{"requests", "tokens"} {
		if strings.TrimSpace(headers.Get("X-RateLimit-Remaining-"+bucket)) != "0" {
			continue
		}
		reset := strings.TrimSpace(headers.Get("X-RateLimit-Reset-" + bucket))
		delay, err := time.ParseDuration(reset)
		if err == nil {
			wait = max(wait, delay)
		}
	}
	return wait
}

// PermanentQuotaCode distinguishes billing and hard quota errors from throttling.
func PermanentQuotaCode(code string) bool {
	switch code {
	case "credit_balance_exhausted",
		"insufficient_quota",
		"billing_hard_limit_reached",
		"project_spend_limit_exceeded",
		"organization_spend_limit_exceeded",
		"organization_usage_limit_exceeded":
		return true
	}
	return false
}

// ErrIncompleteStream reports a stream the backend ended early. A caller
// that has not shown any of the text yet can retry the turn unary; the
// same failure mid-request is retryable transport on that path.
var ErrIncompleteStream = errors.New("incomplete stream")

// ErrStreamUnsupported reports a backend with no streaming endpoint, so a
// caller can fall back to a unary call instead of failing the turn.
var ErrStreamUnsupported = errors.New("streaming unsupported")
