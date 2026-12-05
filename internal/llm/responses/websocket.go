package responses

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/keshon/gektor/internal/llm"
)

type webSocketRunKey struct{}

var errWebSocketUnsupported = errors.New("provider declined the Responses WebSocket protocol")

type webSocketContinuationError struct{ code string }

func (e webSocketContinuationError) Error() string { return e.code }

type webSocketRun struct {
	client     *Client
	mu         sync.Mutex // Serializes requests and closes the socket at run end.
	conn       *websocket.Conn
	token      [sha256.Size]byte
	checkpoint webSocketCheckpoint
	disabled   bool
}

type webSocketCheckpoint struct {
	id       string
	settings []byte
	prefix   []json.RawMessage
}

func (c *Client) BeginRun(ctx context.Context) (context.Context, func()) {
	if !c.UseWebSocket {
		return ctx, func() {}
	}
	run := &webSocketRun{client: c}
	return context.WithValue(ctx, webSocketRunKey{}, run), func() {
		run.mu.Lock()
		defer run.mu.Unlock()
		run.disabled = true
		run.disconnect()
	}
}

func (r *webSocketRun) disconnect() {
	if r.conn != nil {
		// The peer may have disappeared. Do not wait for a close handshake.
		_ = r.conn.CloseNow()
		r.conn = nil
	}
	r.checkpoint = webSocketCheckpoint{}
}

func (r *webSocketRun) connect(ctx context.Context, token string) error {
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	endpoint := strings.TrimRight(r.client.baseURL, "/") + "/responses"
	headers := make(http.Header)
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	options := &websocket.DialOptions{HTTPClient: r.client.http, HTTPHeader: headers}
	conn, resp, err := websocket.Dial(dialCtx, endpoint, options)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
			var raw []byte
			if resp.Body != nil {
				raw, _ = io.ReadAll(io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
			}
			return r.client.httpFailure(resp, raw)
		}
		return err
	}
	conn.SetReadLimit(8 << 20)
	r.conn = conn
	r.token = sha256.Sum256([]byte(token))
	return nil
}

// TryWebSocket lets custom routes fall back to their Chat Completions client.
func (c *Client) TryWebSocket(ctx context.Context, req llm.ChatRequest, onReasoning, onContent func(string)) (llm.ChatResponse, bool, error) {
	run, _ := ctx.Value(webSocketRunKey{}).(*webSocketRun)
	if run == nil || run.client != c {
		return llm.ChatResponse{}, false, nil
	}
	run.mu.Lock()
	available := !run.disabled
	run.mu.Unlock()
	if !available || (req.Grammar != "" && req.JSONSchema == "") {
		return llm.ChatResponse{}, false, nil
	}
	body, _, err := c.buildRequest(req)
	if err != nil {
		return llm.ChatResponse{}, false, nil
	}
	token, err := c.tokenSource(ctx)
	if err != nil {
		return llm.ChatResponse{}, true, err
	}
	return run.send(ctx, req, body, token, onReasoning, onContent)
}

func (r *webSocketRun) send(ctx context.Context, req llm.ChatRequest, body []byte, token string, onReasoning, onContent func(string)) (llm.ChatResponse, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.disabled {
		return llm.ChatResponse{}, false, nil
	}
	if r.token != sha256.Sum256([]byte(token)) {
		r.disconnect()
	}

	var fields map[string]json.RawMessage
	err := json.Unmarshal(body, &fields)
	if err != nil {
		return llm.ChatResponse{}, true, err
	}
	var input []json.RawMessage
	err = json.Unmarshal(fields["input"], &input)
	if err != nil {
		return llm.ChatResponse{}, true, err
	}
	delete(fields, "stream")
	delete(fields, "input")
	fields["type"] = json.RawMessage(`"response.create"`)
	settings, err := json.Marshal(fields)
	if err != nil {
		return llm.ChatResponse{}, true, err
	}

	// A rejected chain, an expired socket or connection loss before the first
	// event can be retried once with full input. Once output arrives the caller owns recovery.
	fallback := "websocket_connection"
	for range 2 {
		if r.conn == nil {
			err = r.connect(ctx, token)
			if err != nil {
				if ctx.Err() != nil {
					return llm.ChatResponse{}, true, ctx.Err()
				}
				if _, ok := llm.AsAPIError(err); ok {
					return llm.ChatResponse{}, true, err
				}
				fallback = "websocket_upgrade_failed"
				break
			}
		}
		out, retry, err := r.exchange(ctx, req, fields, input, settings, onReasoning, onContent)
		if err == nil {
			return out, true, nil
		}
		r.disconnect()
		if errors.Is(err, errWebSocketUnsupported) {
			fallback = "websocket_protocol_unsupported"
			break
		}
		if !retry || ctx.Err() != nil {
			return out, true, err
		}
		var rejected webSocketContinuationError
		knownRejected := errors.As(err, &rejected)
		if !knownRejected && !llm.CanReplaceUnconfirmedAttempt(ctx) {
			return out, true, err
		}
		if req.OnProgress != nil {
			progress := llm.RetryProgress(err)
			progress.Transport = llm.TransportWebSocket
			progress.Subphase = "websocket_reconnect"
			if knownRejected {
				progress.RetryReason = "websocket_continuation_rejected"
				progress.RetryCode = rejected.code
			}
			req.OnProgress(progress)
		}
	}
	r.disabled = true
	if req.OnProgress != nil {
		req.OnProgress(llm.Progress{
			Phase: "waiting", Subphase: "transport_fallback",
			RetryReason: fallback, Detail: "Responses WebSocket unavailable; using HTTP",
		})
	}
	return llm.ChatResponse{}, false, nil
}

func (r *webSocketRun) exchange(ctx context.Context, req llm.ChatRequest, fields map[string]json.RawMessage, input []json.RawMessage, settings []byte, onReasoning, onContent func(string)) (llm.ChatResponse, bool, error) {
	checkpoint := r.checkpoint
	delta := input
	canContinue := checkpoint.id != "" && bytes.Equal(settings, checkpoint.settings) &&
		len(input) > len(checkpoint.prefix) &&
		slices.EqualFunc(input[:len(checkpoint.prefix)], checkpoint.prefix, func(a, b json.RawMessage) bool {
			return bytes.Equal(a, b)
		})
	delete(fields, "previous_response_id")
	if canContinue {
		delta = input[len(checkpoint.prefix):]
		id, err := json.Marshal(checkpoint.id)
		if err != nil {
			return llm.ChatResponse{}, false, err
		}
		fields["previous_response_id"] = id
	}
	encoded, err := json.Marshal(delta)
	if err != nil {
		return llm.ChatResponse{}, false, err
	}
	fields["input"] = encoded
	payload, err := json.Marshal(fields)
	if err != nil {
		return llm.ChatResponse{}, false, err
	}
	if req.OnProgress != nil {
		mode := "full"
		if canContinue {
			mode = "incremental"
		}
		req.OnProgress(llm.Progress{
			Phase: "waiting", Subphase: "sending", Transport: llm.TransportWebSocket,
			Detail: fmt.Sprintf("Sending %s Responses WebSocket input (%d bytes)", mode, len(payload)),
		})
	}
	writeCtx, cancel := context.WithTimeout(ctx, r.client.idleTimeout())
	llm.BeginRequestAttempt(ctx)
	err = r.conn.Write(writeCtx, websocket.MessageText, payload)
	cancel()
	if err != nil {
		return llm.ChatResponse{}, true, fmt.Errorf("writing Responses WebSocket request: %w", err)
	}

	received, retry := false, false
	next := func() ([]byte, error) {
		readCtx, cancel := context.WithTimeout(ctx, r.client.idleTimeout())
		defer cancel()
		_, raw, err := r.conn.Read(readCtx)
		if err != nil {
			retry = !received
			return nil, fmt.Errorf("%w: reading Responses WebSocket: %w", llm.ErrIncompleteStream, err)
		}
		if !received {
			code, status := webSocketRejection(raw)
			retry = code == "websocket_connection_limit_reached" || (canContinue && code == "previous_response_not_found")
			if retry {
				return nil, webSocketContinuationError{code: code}
			}
			if !retry && r.client.compatible && incompatibleWebSocket(code, status) {
				return nil, errWebSocketUnsupported
			}
		}
		received = true
		return raw, nil
	}
	r.checkpoint = webSocketCheckpoint{}
	out, err := r.client.readResponses(ctx, req, "", next, onReasoning, onContent, func(response responseEnvelope) {
		prefix := slices.Clone(input)
		for _, raw := range response.Output {
			var compact bytes.Buffer
			if json.Compact(&compact, raw) != nil {
				return
			}
			prefix = append(prefix, compact.Bytes())
		}
		r.checkpoint = webSocketCheckpoint{id: response.ID, settings: settings, prefix: prefix}
	})
	return out, retry, err
}

func webSocketRejection(raw []byte) (string, int) {
	var event struct {
		Type   string `json:"type"`
		Code   string `json:"code"`
		Status int    `json:"status"`
		Error  struct {
			Code   string `json:"code"`
			Status int    `json:"status"`
		} `json:"error"`
	}
	err := json.Unmarshal(raw, &event)
	if err != nil || event.Type != "error" {
		return "", 0
	}
	code := event.Code
	if event.Error.Code != "" {
		code = event.Error.Code
	}
	if event.Error.Status != 0 {
		return code, event.Error.Status
	}
	return code, event.Status
}

func incompatibleWebSocket(code string, status int) bool {
	switch status {
	case 404, 405, 415, 426, 501:
		return true
	}
	switch code {
	case "unknown_parameter", "unsupported_parameter", "unsupported_protocol",
		"unsupported_operation", "unsupported_transport", "unsupported_value", "not_implemented":
		return true
	}
	return false
}
