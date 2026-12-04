package responses

import (
	"testing"

	"github.com/keshon/gektor/internal/llm"
)

func TestFailedResponseKeepsReportedUsage(t *testing.T) {
	client := &Client{}
	next := func() ([]byte, error) {
		return []byte(`{"type":"response.failed","response":{"service_tier":"default","error":{"message":"fixture failure"},"usage":{"input_tokens":12,"output_tokens":3,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":12,"cache_write_tokens_details":{"ttl_30m_tokens":0,"ttl_12h_tokens":12}}}}}`), nil
	}
	response, err := client.readResponses(t.Context(), llm.ChatRequest{}, "fixture", next, nil, nil, nil)
	if err == nil {
		t.Fatal("expected the terminal failure")
	}
	u := response.Usage
	if u.PromptTokens != 12 || u.CompletionTokens != 3 || !u.CacheReadKnown || u.CachedTokens != 0 || u.ServiceTier != "default" {
		t.Fatalf("usage on failed response: %+v", u)
	}
	if u.CacheWriteTokens == nil || *u.CacheWriteTokens != 12 || u.CacheWrite30mTokens == nil || *u.CacheWrite30mTokens != 0 || u.CacheWrite12hTokens == nil || *u.CacheWrite12hTokens != 12 {
		t.Fatalf("missing cache write breakdown: %+v", u)
	}
}
