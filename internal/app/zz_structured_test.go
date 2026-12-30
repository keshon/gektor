package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/llm/chatcompletions"
	"github.com/keshon/gektor/internal/llm/responses"
	"github.com/keshon/gektor/internal/providers"
	"github.com/keshon/gektor/internal/workflow/authoring"
	"github.com/keshon/gektor/internal/workflow/nodes/model"
)

func TestStructuredOutputRoutes(t *testing.T) {
	for _, kind := range providers.Kinds() {
		t.Run(kind, func(t *testing.T) {
			d, err := providers.Lookup(kind)
			if err != nil {
				t.Fatal(err)
			}
			for _, op := range []string{"checkpoint", "title", "proposal", "generate"} {
				t.Run(op, func(t *testing.T) {
					runStructuredCall(t, d, op)
				})
			}
		})
	}
}

func runStructuredCall(t *testing.T, d providers.Descriptor, op string) {
	t.Helper()
	fields := map[string]string{"checkpoint": "goal", "title": "title", "proposal": "recipe_json", "generate": "value"}
	replies := map[string]string{
		"checkpoint": `{"goal":"deliver","decisions":[],"completed":[],"remaining":[],"evidence":[]}`,
		"title":      `{"title":"Local test"}`,
		"proposal":   `{"recipe_json":"{}","note":"test"}`,
		"generate":   `{"value":42}`,
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		reply := replies[op]
		switch calls.Add(1) {
		case 1:
			checkStructuredRequest(t, d, op, fields[op], raw)
		case 2:
			if op != "checkpoint" || !strings.Contains(string(raw), "deliver") {
				t.Error("unexpected follow-up or missing checkpoint goal")
			}
			reply = "done"
		default:
			t.Error("unexpected retry")
			http.Error(w, "unexpected retry", http.StatusBadRequest)
			return
		}
		content, _ := json.Marshal(reply)
		if d.Protocol == providers.Responses {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":%s}]}]}}`+"\n\n", content)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%s},"finish_reason":"stop"}]}`, content)
	}))
	defer srv.Close()

	var client llm.Client
	var err error
	if d.Protocol == providers.Responses {
		client = responses.New(srv.URL, "local", "test", func(context.Context) (string, error) { return "test", nil })
	} else {
		client, err = chatcompletions.ClientFor(d.Dialect, srv.URL, "local")
		if err != nil {
			t.Fatal(err)
		}
	}
	switch op {
	case "checkpoint":
		a := agent.New(agent.Config{Client: client, System: "sys", Tools: agent.NewRegistry(), ContextLimit: 8192, MaxTokens: 1024, CompactAtPercent: 10, CompactKeepSteps: 1, Summarize: true})
		h := []llm.Message{{Role: llm.RoleSystem, Content: "sys"}, {Role: llm.RoleUser, Content: "task"}}
		for range 4 {
			h = append(h, llm.Message{Role: llm.RoleAssistant, Content: strings.Repeat("previous ", 500)})
		}
		var answer string
		answer, err = a.Resume(t.Context(), h, "continue")
		if answer != "done" {
			t.Errorf("missing follow-up: %q", answer)
		}
	case "title":
		_, err = GenerateSessionTitle(t.Context(), client, "name this")
	case "proposal":
		_, err = authoring.Propose(t.Context(), client, authoring.Request{Source: "{}", Change: "test"})
	case "generate":
		n := model.Definition(func(context.Context, string) (model.Connection, error) { return model.Connection{Client: client}, nil })
		_, err = n.Execute(t.Context(), json.RawMessage(`{"profile":"test","prompt":"Return a number","output_schema":{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"],"additionalProperties":false}}`))
	}
	if err != nil || calls.Load() == 0 {
		t.Fatalf("requests=%d err=%v", calls.Load(), err)
	}
}

func checkStructuredRequest(t *testing.T, d providers.Descriptor, op, field string, raw []byte) {
	t.Helper()
	var body struct {
		Grammar        string
		ResponseFormat struct {
			Type       string
			Schema     json.RawMessage
			JSONSchema struct {
				Schema json.RawMessage
				Strict bool
			} `json:"json_schema"`
		} `json:"response_format"`
		Text struct {
			Format struct {
				Type   string
				Schema json.RawMessage
				Strict bool
			}
		}
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Error(err)
		return
	}
	f := body.ResponseFormat
	schema := f.JSONSchema.Schema
	switch {
	case d.Protocol == providers.Responses:
		if body.Text.Format.Type != "json_schema" || !body.Text.Format.Strict || f.Type != "" {
			t.Error("wrong Responses format")
		}
		schema = body.Text.Format.Schema
	case d.Dialect == "llama":
		if f.Type != "json_object" {
			t.Error("missing inline format")
		}
		schema = f.Schema
	case d.Dialect == "kobold" && op != "generate":
		if !strings.HasPrefix(body.Grammar, "root ::=") || !strings.Contains(body.Grammar, field) || f.Type != "" {
			t.Errorf("expected explicit GBNF, got %q", body.Grammar)
		}
	default:
		if f.Type != "json_schema" || !f.JSONSchema.Strict {
			t.Errorf("format=%q grammar=%q", f.Type, body.Grammar)
		}
	}
	if d.Dialect != "kobold" || op == "generate" {
		if body.Grammar != "" || !strings.Contains(string(schema), `"`+field+`"`) {
			t.Errorf("schema=%s grammar=%q", schema, body.Grammar)
		}
	}
}
