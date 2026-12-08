package chatcompletions

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/llm"
)

func TestPromptProgressDistinguishesUnknownAndZeroCache(t *testing.T) {
	for _, tc := range []struct {
		name, cache, timing string
		known               bool
		cached              int
	}{
		{name: "unknown"},
		{name: "zero", cache: `,"cache":0`, known: true},
		{name: "cached", cache: `,"cache":600`, known: true, cached: 600},
		{name: "timing only", timing: `,"timings":{"prompt_n":400,"cache_n":600}`, known: true, cached: 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: {\"prompt_progress\":{\"total\":1000,\"processed\":800%s},\"choices\":[]}\n\n", tc.cache)
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]%s}\n\ndata: [DONE]\n\n", tc.timing)
			}))
			defer srv.Close()
			var got llm.Progress
			resp, err := NewLlamaClient(srv.URL, "test").Stream(t.Context(), llm.ChatRequest{OnProgress: func(p llm.Progress) {
				if p.Phase == "prefill" {
					got = p
				}
			}}, nil, nil)
			if err != nil || got.CacheKnown != (tc.cache != "") || got.ProcessedTokens != 800 {
				t.Fatalf("%+v %v", got, err)
			}
			if resp.Usage.CacheReadKnown != tc.known || resp.Usage.CachedTokens != tc.cached || resp.Usage.PromptTokens != 1000 {
				t.Fatalf("final cache usage = %+v, progress = %+v", resp.Usage, got)
			}
		})
	}
}

func TestInterruptedToolStreamRetainsOriginalInput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"cut\",\"function\":{\"name\":\"write_file\",\"arguments\":\"{\\\"path\\\":\\\"cut\"}}]}}]}\n\n"))
	}))
	defer srv.Close()
	c := NewLlamaClient(srv.URL, "test")
	resp, err := c.Stream(t.Context(), llm.ChatRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "task"}}}, nil, nil)
	if !errors.Is(err, llm.ErrIncompleteStream) || len(resp.Message.ToolCalls) != 1 || !strings.Contains(string(resp.Message.ToolCalls[0].Arguments), "cut") {
		t.Fatalf("partial tool input disappeared: %+v %v", resp, err)
	}
}
