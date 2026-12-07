package app_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/spend"
)

func TestSpendThresholdWarnsWithoutStoppingBackend(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r) // The compatible client falls back from Responses.
			return
		}
		const usage = `"usage":{"prompt_tokens":10000,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":10000,"cache_write_tokens_details":{"ttl_30m_tokens":10000}}}`
		w.Header().Set("Content-Type", "application/json")
		body := `{"choices":[{"message":{"role":"assistant","content":"ok"}}],` + usage + `}`
		if r.Header.Get("Accept") == "text/event-stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			body = `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}],` + usage + "}\n\ndata: [DONE]\n\n"
		}
		_, writeErr := fmt.Fprint(w, body)
		if writeErr != nil {
			t.Error(writeErr)
		}
	}))
	defer server.Close()

	endpoint := server.URL + "/v1"
	client, err := app.NewBackend(t.Context(), app.BackendOptions{Kind: "openai", URL: endpoint, Model: "model"})
	if err != nil {
		t.Fatal(err)
	}
	input, output, write := 1.0, 2.0, 3.0
	account := spend.Account{Endpoint: endpoint, LimitUSD: "5", Rates: map[string]spend.Rate{
		"model": {Input: &input, Output: &output, Write30m: &write},
	}}
	path := filepath.Join(t.TempDir(), "ledger.json")
	meter, err := spend.Open(path, "fixture", account)
	if err != nil {
		t.Fatal(err)
	}
	defer meter.Close()
	client.AttachSpend(meter)
	now := time.Now().UTC()
	cutoff := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	err = meter.Sync(t.Context(), "4.99", cutoff, now, false)
	if err != nil {
		t.Fatal(err)
	}

	req := llm.ChatRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "test"}}}
	out, err := client.Chat(t.Context(), req)
	if err != nil || out.Message.Content != "ok" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	n := requests.Load()
	_, err = client.Stream(t.Context(), req, nil, nil)
	if err != nil || requests.Load() <= n {
		t.Fatalf("estimated threshold blocked transport: count %d -> %d, err=%v", n, requests.Load(), err)
	}

	snapshot, err := meter.Snapshot(t.Context())
	if err != nil || snapshot.Delta != 60_040 || snapshot.Bounded != 0 {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
}

func TestMeterHandlesUnconfirmedWebSocketAttempt(t *testing.T) {
	for _, tt := range []struct {
		name, limit string
		attempts    int32
		delta       int64
	}{
		{name: "monitoring records the abandoned request", attempts: 2, delta: 1020},
		{name: "threshold does not change recovery", limit: "20", attempts: 2, delta: 1020},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				_, _, err = conn.Read(r.Context())
				if err != nil {
					t.Error(err)
					return
				}
				if attempts.Add(1) == 1 {
					return
				}
				event := []byte(`{"type":"response.completed","response":{"id":"fixture","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1000,"output_tokens":10,"input_tokens_details":{"cached_tokens":0}}}}`)
				err = conn.Write(r.Context(), websocket.MessageText, event)
				if err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()

			ctx := t.Context()
			endpoint := server.URL + "/v1"
			client, err := app.NewBackend(ctx, app.BackendOptions{Kind: "openai", URL: endpoint, Model: "model"})
			if err != nil {
				t.Fatal(err)
			}
			input, output := 1.0, 2.0
			account := spend.Account{Endpoint: endpoint, LimitUSD: tt.limit, Rates: map[string]spend.Rate{
				"model": {Input: &input, Output: &output},
			}}
			meter, err := spend.Open(filepath.Join(t.TempDir(), "ledger.json"), "fixture", account)
			if err != nil {
				t.Fatal(err)
			}
			defer meter.Close()
			client.AttachSpend(meter)
			now := time.Now()
			err = meter.Sync(ctx, "0", now.Add(-time.Second), now, false)
			if err != nil {
				t.Fatal(err)
			}

			run, closeRun := client.BeginRun(ctx)
			defer closeRun()
			req := llm.ChatRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "test"}}}
			out, err := client.Chat(run, req)
			if err != nil || out.Message.Content != "ok" {
				t.Fatal(out, err)
			}
			snapshot, err := meter.Snapshot(ctx)
			if err != nil || snapshot.Unpriced != 1 || snapshot.Pending != 0 ||
				snapshot.Delta != tt.delta || attempts.Load() != tt.attempts {
				t.Fatalf("snapshot=%+v attempts=%d err=%v", snapshot, attempts.Load(), err)
			}
		})
	}
}
