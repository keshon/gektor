package roles

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/keshon/gektor/internal/llm"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

func TestLazyMCPOversizedSchemaCanBeReadAndRetried(t *testing.T) {
	const target = "mcp__fixture__lookup"
	padding := strings.Repeat("Fixture documentation. ", 1500)
	schema := fmt.Sprintf(`{"description":%q,"type":"object","properties":{"lookup_key":{"const":"schema-only-value"}},"required":["lookup_key"],"additionalProperties":false,"$comment":%q}`, padding, padding)
	var executions atomic.Int32
	server := largeSchemaMCP(t, json.RawMessage(schema), &executions)
	defer server.Close()

	env := testEnv(t)
	var closeSources func()
	env.Capabilities, closeSources = toolextension.BuildCapabilities(toolextension.CapabilityConfig{
		Packs: []toolextension.CapabilityPack{{ID: "fixture", Description: "Fixture lookup", Type: "mcp", URL: server.URL}},
	}, env.WS.Root())
	defer closeSources()

	var advertised []llm.ToolDef
	var outputID string
	var recovered strings.Builder
	var offset, step int
	routedCall := func(id, arguments string) llm.ChatResponse {
		return extensionCall(id, "call_capability", `{"id":"fixture","tool":"lookup"`+arguments+`}`)
	}
	readPage := func() llm.ChatResponse {
		return extensionCall(fmt.Sprintf("schema-page-%d", offset), "read_output",
			fmt.Sprintf(`{"id":%q,"offset":%d,"limit":16384}`, outputID, offset))
	}
	env.Client = extensionInspectClient(func(req llm.ChatRequest) llm.ChatResponse {
		if advertised == nil {
			advertised = req.Tools
		} else if !reflect.DeepEqual(advertised, req.Tools) {
			t.Fatal("model-facing tool definitions changed")
		}
		for _, def := range req.Tools {
			if def.Name == target {
				t.Fatal("lazy MCP schema was advertised directly")
			}
		}

		step++
		last := req.Messages[len(req.Messages)-1].Content
		switch step {
		case 1:
			return extensionCall("enable", "enable_capability", `{"id":"fixture"}`)
		case 2:
			return routedCall("invalid", `,"arguments":{}`)
		case 3:
			if executions.Load() != 0 || !strings.Contains(last, "invalid_arguments") ||
				!strings.Contains(last, "omitting arguments entirely") {
				t.Fatalf("invalid call was not rejected with schema guidance: %q", last)
			}
			return routedCall("inspect", "")
		case 4:
			ref := regexp.MustCompile(`Full output: read_output \{"id":"([0-9a-f]{32})"\}`).FindStringSubmatch(last)
			if len(ref) != 2 || strings.Contains(last, "schema-only-value") {
				t.Fatalf("expected a schema preview and a saved-output reference (preview size %d)", len(last))
			}
			outputID = ref[1]
			return readPage()
		}

		if executions.Load() > 0 {
			if last != "lookup succeeded" {
				t.Fatalf("retry result = %q", last)
			}
			return extensionAnswer()
		}
		var page tooloutput.Page
		if err := json.Unmarshal([]byte(last), &page); err != nil || page.Next != offset+len(page.Text) || len(page.Text) == 0 {
			t.Fatalf("invalid read_output page at offset %d: %v", offset, err)
		}
		recovered.WriteString(page.Text)
		offset = page.Next
		if !page.EOF {
			return readPage()
		}

		var def llm.ToolDef
		if err := json.Unmarshal([]byte(recovered.String()), &def); err != nil || def.Name != target || !bytes.Equal(def.Parameters, []byte(schema)) {
			t.Fatalf("read_output did not reconstruct the exact MCP schema: %v", err)
		}
		var recoveredSchema struct {
			Required   []string
			Properties map[string]struct{ Const string }
		}
		if err := json.Unmarshal(def.Parameters, &recoveredSchema); err != nil || len(recoveredSchema.Required) != 1 {
			t.Fatalf("could not read the required argument from the recovered schema: %v", err)
		}
		key := recoveredSchema.Required[0]
		return routedCall("retry", fmt.Sprintf(`,"arguments":{%q:%q}`, key, recoveredSchema.Properties[key].Const))
	})

	a, err := Interactive(env, "", filepath.Join(t.TempDir(), "state.json"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := a.Run(t.Context(), "Look up the fixture value")
	if err != nil || answer != "done" || executions.Load() != 1 {
		t.Fatalf("answer = %q, MCP calls = %d, error = %v", answer, executions.Load(), err)
	}
}

func largeSchemaMCP(t *testing.T, schema json.RawMessage, executions *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name      string
				Arguments map[string]string
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var result string
		switch req.Method {
		case "initialize":
			result = `{"serverInfo":{"name":"fixture","version":"1"}}`
		case "tools/list":
			result = fmt.Sprintf(`{"tools":[{"name":"lookup","description":"Look up a fixture value","inputSchema":%s}]}`, schema)
		case "tools/call":
			executions.Add(1)
			if req.Params.Name != "lookup" || !reflect.DeepEqual(req.Params.Arguments, map[string]string{"lookup_key": "schema-only-value"}) {
				t.Errorf("unexpected MCP invocation: %+v", req.Params)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			result = `{"content":[{"type":"text","text":"lookup succeeded"}]}`
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}))
}
