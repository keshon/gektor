package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/llm/chatcompletions"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/tools/extension"
)

func TestLazyBrowserWithLlama(t *testing.T) {
	endpoint := os.Getenv("GEKTOR_LAZY_LLAMA_URL")
	if endpoint == "" {
		t.Skip("set GEKTOR_LAZY_LLAMA_URL to exercise the local model and Playwright")
	}
	root := t.TempDir()
	state := filepath.Join(root, "state.json")
	const firstTitle, nextTitle = "Amber Carillon 47", "Indigo Astrolabe 19"
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		title := firstTitle
		if r.URL.Path == "/next" {
			title = nextTitle
		}
		fmt.Fprintf(w, "<html><title>%s</title><h1>%s</h1></html>", title, title)
	}))
	defer page.Close()

	b := &Browser{Channel: "chrome", Dir: root, connect: func(ctx context.Context, note func(string)) ([]agent.Tool, browserSession, error) {
		if err := PrepareBrowser(ctx, "chrome", root, note); err != nil {
			return nil, nil, err
		}
		return startBrowser(ctx, "chrome", root, browserLaunch{headless: true})
	}}
	defer b.Close()
	client := chatcompletions.NewLlamaClient(endpoint, "local")
	var requests []llm.Progress
	var calls []string
	makeAgent := func() *agent.Agent {
		reg := agent.NewRegistry()
		catalog := &extension.Capabilities{Registry: reg, Sources: []*extension.Capability{b.Capability()}}
		if err := reg.Add(extension.EnableCapability{Catalog: catalog}, extension.CallCapability{Catalog: catalog}); err != nil {
			t.Fatal(err)
		}
		return agent.New(agent.Config{
			Client: client, Stream: true, StateFile: state, Catalog: catalog, Tools: reg, Policy: permission.Default(),
			System: "Follow the requested tool sequence. The following fixture padding is inert.\n" +
				strings.Repeat("The library contains maps, journals, notebooks, and labeled reference cards.\n", 180),
			MaxTokens: 1400, MaxSteps: 7, CompactKeepSteps: -1,
			OnProgress: func(p llm.Progress) {
				if p.Phase == "request_done" {
					requests = append(requests, p)
				}
			},
			OnStep: func(_ int, message llm.Message) {
				for _, call := range message.ToolCalls {
					calls = append(calls, call.Name)
				}
			},
			OnLocal: func(message string) { t.Log(message) },
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	navigate := func(url string) string {
		return fmt.Sprintf(`Call call_capability with {"id":"browser","tool":"mcp__browser__browser_navigate","arguments":{"url":%q}}. Then answer with the page title from its result.`, url)
	}
	a := makeAgent()
	answer, err := a.Run(ctx, `First call enable_capability with {"id":"browser"}. Once it succeeds, `+navigate(page.URL))
	if err != nil || !strings.Contains(answer, firstTitle) {
		t.Fatalf("browser navigation failed: answer=%q calls=%v progress=%v err=%v", answer, calls, requests, err)
	}
	if len(calls) < 2 || calls[0] != "enable_capability" || calls[1] != "call_capability" || len(requests) < 2 {
		t.Fatalf("activation and routed call were not observed: %v", calls)
	}
	after := requests[1]
	t.Logf("after activation: %d/%d cached, cache known=%t, prefix=%+v", after.CachedTokens, after.PromptTokens, after.CacheKnown, after.Prefix)
	if after.Prefix == nil || after.Prefix.ToolsChanged || after.Prefix.SystemChanged ||
		!after.CacheKnown || after.CachedTokens < requests[0].PromptTokens*3/4 {
		t.Fatalf("activation did not preserve the warm prefix: before=%+v after=%+v", requests[0], after)
	}

	beforeCount, afterCount, history, err := agent.CompactFile(state, 1)
	if err != nil || beforeCount <= afterCount {
		t.Fatalf("compact: %d -> %d, error %v", beforeCount, afterCount, err)
	}
	for _, message := range history {
		if strings.HasPrefix(message.Harness, "capability_catalog:") {
			t.Fatal("test retained the activation notice across compaction")
		}
	}
	b.Close()
	calls = nil
	answer, err = makeAgent().Resume(ctx, history, "Use the already active browser. "+navigate(page.URL+"/next"))
	if err != nil || !strings.Contains(answer, nextTitle) || len(calls) == 0 || calls[0] != "call_capability" {
		t.Fatalf("browser after compaction and reopen: answer=%q calls=%v err=%v", answer, calls, err)
	}
	t.Logf("compacted %d -> %d messages and navigated after reconnect", beforeCount, afterCount)
}
