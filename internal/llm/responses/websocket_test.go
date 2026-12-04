package responses

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coder/websocket"
	"github.com/keshon/gektor/internal/llm"
)

func TestWebSocketContinuationAndReconnect(t *testing.T) {
	type observed struct {
		Connection int
		Bytes      int
		Previous   string `json:"previous_response_id"`
		Items      []struct {
			Kind   string `json:"type"`
			Output string `json:"output"`
		} `json:"input"`
	}
	seen := make(chan observed, 8)
	var connections atomic.Int32
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(8 << 20)
		index := int(connections.Add(1))
		for {
			_, raw, err := conn.Read(req.Context())
			if err != nil {
				return
			}
			var request observed
			err = json.Unmarshal(raw, &request)
			if err != nil {
				t.Error(err)
				return
			}
			request.Connection, request.Bytes = index, len(raw)
			seen <- request
			step := requests.Add(1)
			if step == 3 {
				err = conn.Write(req.Context(), websocket.MessageText, []byte(`{"type":"error","error":{"code":"previous_response_not_found","message":"stale"}}`))
			} else {
				err = writeWebSocketFixtureResponse(req.Context(), conn, step)
			}
			if err != nil {
				t.Error(err)
				return
			}
			if step == 3 || step == 5 {
				return
			}
		}
	}))
	defer server.Close()
	client := NewAPI(server.URL, "synthetic", "fixture-key", server.Client())
	client.UseWebSocket = true
	ctx, closeRun := client.BeginRun(t.Context())
	defer closeRun()
	history := []llm.Message{{Role: llm.RoleUser, Content: strings.Repeat("saved context ", 4000)}}
	first, err := client.Chat(ctx, llm.ChatRequest{Messages: history})
	if err != nil || len(first.Message.ToolCalls) != 1 {
		t.Fatal(first, err)
	}
	history = append(history, first.Message, llm.Message{Role: llm.RoleTool, ToolCallID: "call_1", Content: "fixture result"})
	secondRequest := llm.ChatRequest{Messages: history}
	second, err := client.Chat(ctx, secondRequest)
	if err != nil || second.Message.Content == "" {
		t.Fatal(second, err)
	}
	history = append(history, second.Message, llm.Message{Role: llm.RoleUser, Content: "continue"})
	third, err := client.Chat(ctx, llm.ChatRequest{Messages: history})
	if err != nil {
		t.Fatal(err)
	}
	history = []llm.Message{{Role: llm.RoleUser, Content: "compacted"}}
	fifth, err := client.Chat(ctx, llm.ChatRequest{Messages: history})
	if err != nil || third.Message.Content == "" {
		t.Fatal(third, err)
	}
	history = append(history, fifth.Message, llm.Message{Role: llm.RoleUser, Content: "after the socket closed"})
	sixth, err := client.Chat(ctx, llm.ChatRequest{Messages: history})
	if err != nil {
		t.Fatal(err)
	}
	history = append(history, sixth.Message, llm.Message{Role: llm.RoleUser, Content: "tool catalog changed"})
	_, err = client.Chat(ctx, llm.ChatRequest{
		Messages: history,
		Tools:    []llm.ToolDef{{Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}

	a, b, rejected, rebuilt, compacted, reconnected, newTools := <-seen, <-seen, <-seen, <-seen, <-seen, <-seen, <-seen
	if a.Previous != "" || len(a.Items) != 1 ||
		b.Previous != "resp_1" || len(b.Items) != 1 || b.Items[0].Kind != "function_call_output" ||
		b.Items[0].Output != "fixture result" || b.Connection != a.Connection ||
		rejected.Previous != "resp_2" || rebuilt.Previous != "" || len(rebuilt.Items) != 5 ||
		rebuilt.Connection == rejected.Connection || compacted.Previous != "" ||
		compacted.Connection != rebuilt.Connection || len(compacted.Items) != 1 {
		t.Fatalf("unexpected wire sequence: %+v %+v %+v %+v %+v", a, b, rejected, rebuilt, compacted)
	}
	if b.Bytes >= rebuilt.Bytes/10 {
		t.Fatalf("delta %d bytes, replay %d bytes", b.Bytes, rebuilt.Bytes)
	}
	if reconnected.Previous != "" || reconnected.Connection == compacted.Connection || len(reconnected.Items) != 3 {
		t.Fatalf("unexpected request after socket closed: %+v", reconnected)
	}
	if newTools.Previous != "" || newTools.Connection != reconnected.Connection || len(newTools.Items) != 5 {
		t.Fatalf("unexpected request after tool catalog changed: %+v", newTools)
	}
	fullSecond, err := client.responseRequest(secondRequest)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("synthetic tool-result request: %d bytes over the socket, %d bytes as full HTTP input", b.Bytes, len(fullSecond))
}

func writeWebSocketFixtureResponse(ctx context.Context, conn *websocket.Conn, step int32) error {
	output := `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}`
	if step == 1 {
		output = `{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"}`
	}
	event := fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_%d","status":"completed","output":[%s]}}`, step, output)
	return conn.Write(ctx, websocket.MessageText, []byte(event))
}

func TestWebSocketUpgradeFailureFallsBackToHTTP(t *testing.T) {
	var upgrades, posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			upgrades.Add(1)
			http.Error(w, "unsupported", http.StatusBadRequest)
			return
		}
		posts.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[]}}\n\n")
	}))
	defer server.Close()
	client := NewAPI(server.URL, "synthetic", "fixture-key", server.Client())
	client.UseWebSocket = true
	ctx, closeRun := client.BeginRun(t.Context())
	defer closeRun()
	for range 2 {
		_, err := client.Chat(ctx, llm.ChatRequest{})
		if err != nil {
			t.Fatal(err)
		}
	}
	if upgrades.Load() != 1 || posts.Load() != 2 {
		t.Fatalf("upgrades=%d posts=%d", upgrades.Load(), posts.Load())
	}
}

func TestWebSocketErrorPreservesRetryableStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		event  string
	}{
		{"rate limit", http.StatusTooManyRequests, `{"type":"error","status":429,"error":{"code":"rate_limit_exceeded","message":"wait"}}`},
		{"server error", http.StatusServiceUnavailable, `{"type":"error","error":{"status":503,"code":"server_error","message":"failed"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				conn, err := websocket.Accept(w, req, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				_, _, err = conn.Read(req.Context())
				if err == nil {
					err = conn.Write(req.Context(), websocket.MessageText, []byte(tc.event))
				}
				if err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			client := NewAPI(server.URL, "synthetic", "fixture-key", server.Client())
			client.UseWebSocket = true
			ctx, closeRun := client.BeginRun(t.Context())
			defer closeRun()
			_, err := client.Chat(ctx, llm.ChatRequest{})
			apiErr, ok := llm.AsAPIError(err)
			if !ok || apiErr.Status != tc.status || !apiErr.Retryable() {
				t.Fatalf("want retryable API error with status %d, got %T: %v", tc.status, err, err)
			}
		})
	}
}

func TestWebSocketConnectionLimitReconnectsWithoutCheckpoint(t *testing.T) {
	type observed struct {
		connection int32
		previous   string
		input      string
	}
	var connections, requests atomic.Int32
	seen := make(chan observed, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		index := connections.Add(1)
		for {
			_, raw, err := conn.Read(req.Context())
			if err != nil {
				return
			}
			var request struct {
				Previous string          `json:"previous_response_id"`
				Input    json.RawMessage `json:"input"`
			}
			if err := json.Unmarshal(raw, &request); err != nil {
				t.Error(err)
				return
			}
			step := requests.Add(1)
			if step > 3 {
				t.Errorf("unexpected request %d", step)
				return
			}
			seen <- observed{index, request.Previous, string(request.Input)}
			switch step {
			case 1:
				err = conn.Write(req.Context(), websocket.MessageText, []byte(`{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[]}}`))
			case 2:
				err = conn.Write(req.Context(), websocket.MessageText, []byte(`{"type":"error","error":{"code":"websocket_connection_limit_reached","message":"limit reached"}}`))
			case 3:
				err = writeWebSocketFixtureResponse(req.Context(), conn, step)
			}
			if err != nil {
				t.Error(err)
				return
			}
		}
	}))
	defer server.Close()
	client := NewAPI(server.URL, "synthetic", "fixture-key", server.Client())
	client.UseWebSocket = true
	ctx, closeRun := client.BeginRun(t.Context())
	defer closeRun()
	first, err := client.Chat(ctx, llm.ChatRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "initial"}}})
	if err != nil || first.FinishReason != "length" {
		t.Fatal(first, err)
	}
	out, err := client.Chat(ctx, llm.ChatRequest{Messages: []llm.Message{{Role: llm.RoleUser, Content: "continue with full input"}}})
	if err != nil || out.Message.Content != "done" {
		t.Fatal(out, err)
	}
	if len(seen) != 3 {
		t.Fatalf("want three WebSocket requests, got %d", len(seen))
	}
	initial, rejected, retried := <-seen, <-seen, <-seen
	if rejected.connection != initial.connection || retried.connection == rejected.connection ||
		rejected.previous != "" || retried.previous != "" ||
		!strings.Contains(rejected.input, "continue with full input") || retried.input != rejected.input {
		t.Fatalf("expected full input replay on a new socket: initial=%+v rejected=%+v retried=%+v", initial, rejected, retried)
	}
}

func TestWebSocketDoesNotRetryPartialOutput(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		conn, err := websocket.Accept(w, req, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_, _, err = conn.Read(req.Context())
		if err == nil {
			err = conn.Write(req.Context(), websocket.MessageText, []byte(`{"type":"response.output_text.delta","delta":"partial"}`))
		}
		if err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client := NewAPI(server.URL, "synthetic", "fixture-key", server.Client())
	client.UseWebSocket = true
	ctx, closeRun := client.BeginRun(t.Context())
	defer closeRun()
	out, err := client.Chat(ctx, llm.ChatRequest{})
	if err == nil || out.Message.Content != "partial" || out.FinishReason != "incomplete_stream" ||
		len(out.Message.ToolCalls) != 0 || requests.Load() != 1 {
		t.Fatal(out, err, requests.Load())
	}
}
