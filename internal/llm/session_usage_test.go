package llm

import (
	"context"
	"errors"
	"testing"
)

func TestSessionUsageBlocksNextCallAndKeepsCachedInputInTotal(t *testing.T) {
	var usage SessionUsage
	usage.SetLimit(10)
	ctx := WithSessionUsage(context.Background(), &usage)
	calls := 0
	call := func() (ChatResponse, error) {
		calls++
		return ChatResponse{Usage: Usage{
			PromptTokens: 8, CompletionTokens: 4, CachedTokens: 3, Estimated: true,
		}}, ErrIncompleteStream
	}

	_, err := MeasureCall(ctx, call)
	if !errors.Is(err, ErrIncompleteStream) {
		t.Fatal(err)
	}
	_, err = MeasureCall(ctx, call)
	if !errors.Is(err, ErrSessionBudget) || calls != 1 {
		t.Fatalf("budget dispatched another call: %d, %v", calls, err)
	}
	got := usage.Snapshot()
	if got.Tokens() != 12 || got.CachedTokens != 3 || got.Requests != 1 || !got.Estimated {
		t.Fatalf("unexpected usage: %+v", got)
	}
}
