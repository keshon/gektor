package llm

import (
	"context"
	"errors"
	"sync"
)

var ErrSessionBudget = errors.New("session token budget reached")

// SessionUsage counts model calls made with one active conversation's context.
type SessionUsage struct {
	mu       sync.Mutex
	snapshot UsageSnapshot
}

type UsageSnapshot struct {
	Usage
	Requests   int
	Unreported int
	Limit      int
}

func (u UsageSnapshot) Tokens() int { return u.PromptTokens + u.CompletionTokens }

func (s *SessionUsage) Snapshot() UsageSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot
}

func (s *SessionUsage) SetLimit(limit int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Limit = limit
}

type sessionUsageKey struct{}

func WithSessionUsage(ctx context.Context, usage *SessionUsage) context.Context {
	return context.WithValue(ctx, sessionUsageKey{}, usage)
}

// MeasureCall applies the local budget before dispatch and records whatever
// usage the backend returns, including usage on an incomplete response.
func MeasureCall(ctx context.Context, call func() (ChatResponse, error)) (ChatResponse, error) {
	s, _ := ctx.Value(sessionUsageKey{}).(*SessionUsage)
	if s == nil {
		return call()
	}

	s.mu.Lock()
	exhausted := s.snapshot.Limit > 0 && s.snapshot.Tokens() >= s.snapshot.Limit
	s.mu.Unlock()
	if exhausted {
		return ChatResponse{}, ErrSessionBudget
	}

	response, err := call()
	if errors.Is(err, ErrStreamUnsupported) {
		return response, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Requests++
	if response.Usage.PromptTokens == 0 && response.Usage.CompletionTokens == 0 {
		s.snapshot.Unreported++
	}
	s.snapshot.PromptTokens += response.Usage.PromptTokens
	s.snapshot.CompletionTokens += response.Usage.CompletionTokens
	s.snapshot.CachedTokens += response.Usage.CachedTokens
	s.snapshot.Estimated = s.snapshot.Estimated || response.Usage.Estimated
	return response, err
}
