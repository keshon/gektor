package app_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/llm"
)

func TestCustomOpenAIEndpointContinuesOverWebSocket(t *testing.T) {
	type request struct {
		Previous string            `json:"previous_response_id"`
		Input    []json.RawMessage `json:"input"`
		Tools    []struct {
			Type string `json:"type"`
		} `json:"tools"`
	}
	received := make(chan request, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("unexpected WebSocket endpoint or authentication")
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		for i := 1; i <= 2; i++ {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				t.Error(err)
				return
			}
			var req request
			err = json.Unmarshal(raw, &req)
			if err != nil {
				t.Error(err)
				return
			}
			received <- req
			output := `{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"}`
			if i == 2 {
				output = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}`
			}
			event := fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_%d","status":"completed","output":[%s]}}`, i, output)
			err = conn.Write(r.Context(), websocket.MessageText, []byte(event))
			if err != nil {
				t.Error(err)
				return
			}
		}
	}))
	defer server.Close()
	backend, err := app.NewBackend(t.Context(), app.BackendOptions{
		Kind: "openai", URL: server.URL + "/v1", Model: "custom-model", APIKey: "fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, closeRun := backend.BeginRun(t.Context())
	defer closeRun()
	transport := ""
	req := llm.ChatRequest{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: "lookup"}},
		Tools:    []llm.ToolDef{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}},
		OnProgress: func(p llm.Progress) {
			if p.Transport != "" {
				transport = p.Transport
			}
		},
	}
	first, err := backend.Chat(ctx, req)
	if err != nil || len(first.Message.ToolCalls) != 1 {
		t.Fatal(first, err)
	}
	req.Messages = append(req.Messages, first.Message, llm.Message{Role: llm.RoleTool, ToolCallID: "call_1", Content: "found"})
	second, err := backend.Chat(ctx, req)
	if err != nil || second.Message.Content != "done" || transport != llm.TransportWebSocket {
		t.Fatal(second, transport, err)
	}
	full, delta := <-received, <-received
	if full.Previous != "" || len(full.Tools) != 1 || full.Tools[0].Type != "function" ||
		delta.Previous != "resp_1" || len(delta.Input) != 1 {
		t.Fatalf("full=%+v delta=%+v", full, delta)
	}
	var item struct {
		Type   string `json:"type"`
		Output string `json:"output"`
	}
	err = json.Unmarshal(delta.Input[0], &item)
	if err != nil || item.Type != "function_call_output" || item.Output != "found" {
		t.Fatal(item, err)
	}
}

func TestCustomOpenAIWebSocketFallback(t *testing.T) {
	for _, mode := range []string{"upgrade rejected", "protocol rejected", "partial output"} {
		t.Run(mode, func(t *testing.T) {
			var upgrades, posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/chat/completions":
					posts.Add(1)
					if r.Header.Get("Accept") == "text/event-stream" {
						w.Header().Set("Content-Type", "text/event-stream")
						fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"HTTP fallback\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
						return
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"HTTP fallback"},"finish_reason":"stop"}]}`)
				case "/v1/responses":
					upgrades.Add(1)
					if mode == "upgrade rejected" {
						http.NotFound(w, r)
						return
					}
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
					event := `{"type":"error","error":{"code":"unsupported_protocol","message":"use HTTP"}}`
					if mode == "partial output" {
						event = `{"type":"response.output_text.delta","delta":"partial"}`
					}
					err = conn.Write(r.Context(), websocket.MessageText, []byte(event))
					if err != nil {
						t.Error(err)
					}
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			backend, err := app.NewBackend(t.Context(), app.BackendOptions{Kind: "openai", URL: server.URL + "/v1", Model: "custom-model"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, closeRun := backend.BeginRun(t.Context())
			defer closeRun()
			req := llm.ChatRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "hello"}}}
			transport := ""
			req.OnProgress = func(p llm.Progress) {
				if p.Transport != "" {
					transport = p.Transport
				}
			}
			if mode == "partial output" {
				out, err := backend.Chat(ctx, req)
				if err == nil || out.Message.Content != "partial" || posts.Load() != 0 || upgrades.Load() != 1 {
					t.Fatal(out, err, posts.Load(), upgrades.Load())
				}
				return
			}
			out, err := backend.Chat(ctx, req)
			if err != nil || out.Message.Content != "HTTP fallback" || transport != llm.TransportHTTP {
				t.Fatal(out, transport, err)
			}
			out, err = backend.Stream(ctx, req, nil, nil)
			if err != nil || out.Message.Content != "HTTP fallback" {
				t.Fatal(out, err)
			}
			if upgrades.Load() != 1 || posts.Load() != 2 {
				t.Fatalf("upgrades=%d posts=%d", upgrades.Load(), posts.Load())
			}
		})
	}
}
