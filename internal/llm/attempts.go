package llm

import (
	"context"
	"time"
)

type requestAttemptsKey struct{}

// RequestAttempts records wire attempts within one metered model call.
// The transport reports synchronously on the call's context.
type RequestAttempts struct {
	allowUnconfirmedReplay bool
	started                time.Time
	unconfirmed            time.Time
	replaced               []time.Time
}

func TrackRequestAttempts(ctx context.Context, allowUnconfirmedReplay bool) (context.Context, *RequestAttempts) {
	attempts := &RequestAttempts{allowUnconfirmedReplay: allowUnconfirmedReplay}
	return context.WithValue(ctx, requestAttemptsKey{}, attempts), attempts
}

// BeginRequestAttempt promotes an unconfirmed attempt only once a replacement
// is about to be sent. A failed handshake alone does not count as a request.
func BeginRequestAttempt(ctx context.Context) {
	attempts, _ := ctx.Value(requestAttemptsKey{}).(*RequestAttempts)
	if attempts == nil {
		return
	}
	if !attempts.unconfirmed.IsZero() {
		attempts.replaced = append(attempts.replaced, attempts.unconfirmed)
		attempts.unconfirmed = time.Time{}
	}
	attempts.started = time.Now()
}

// CanReplaceUnconfirmedAttempt reports whether recovery may resend a request
// whose provider outcome is unknown. A capped call reserves only one such attempt.
func CanReplaceUnconfirmedAttempt(ctx context.Context) bool {
	attempts, _ := ctx.Value(requestAttemptsKey{}).(*RequestAttempts)
	if attempts == nil {
		return true
	}
	if !attempts.allowUnconfirmedReplay {
		return false
	}
	attempts.unconfirmed = attempts.started
	return true
}

// Replaced returns the starts of unconfirmed attempts followed by a new send,
// and the start of the final attempt.
func (a *RequestAttempts) Replaced() ([]time.Time, time.Time) {
	return a.replaced, a.started
}
