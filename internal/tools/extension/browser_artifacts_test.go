package extension

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/mcp"
	toolimages "github.com/keshon/gektor/internal/tools/images"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

func browserArtifactFixture(t *testing.T, name, text string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, ".gektor", "browser")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestBrowserArtifactsDeliverCurrentBoundedSnapshot(t *testing.T) {
	root := browserArtifactFixture(t, "page-current.yml", "- heading \"Article fact: 42\"\n"+strings.Repeat("я", 20000))
	_ = os.WriteFile(filepath.Join(root, ".gektor", "browser", "page-old.yml"), []byte("stale unrelated content"), 0600)
	tool := &MCPTool{browserWorkspace: root, def: mcp.ToolDefinition{Name: "browser_navigate"}, client: contractMCP(func(_ context.Context, _ string, _ any, out any) error {
		data, _ := json.Marshal(map[string]any{"content": []any{map[string]string{"type": "text", "text": "### Page\n- Page URL: https://fixture.test\n### Snapshot\n- [Snapshot](.gektor\\browser\\page-current.yml)"}}})
		return json.Unmarshal(data, out)
	})}
	out, err := tool.Run(t.Context(), json.RawMessage(`{}`))
	if err != nil || !strings.Contains(out, "Article fact: 42") || !strings.Contains(out, "truncated") || strings.Contains(out, "stale unrelated") || !utf8.ValidString(out) || len(out) > BrowserObservationLimit {
		t.Fatal(len(out), out, err)
	}
	// Generic MCP results cannot opt themselves into filesystem reads.
	tool.browserWorkspace = ""
	out, err = tool.Run(t.Context(), json.RawMessage(`{}`))
	if err != nil || strings.Contains(out, "Article fact: 42") {
		t.Fatal(out, err)
	}
}

func TestBrowserObservationsOmitEchoButKeepResultsAndErrors(t *testing.T) {
	root := browserArtifactFixture(t, "page-current.yml", "- button \"Save\" [ref=e1]")
	output := "### Result\nSaved successfully\n### Ran Playwright code\n```js\nawait page.click('Save');\n```\n### Page\n- Page URL: https://fixture.test\n### Errors\n- network failure\n- [Snapshot](.gektor/browser/page-current.yml)"
	out, _ := browserArtifacts(t.Context(), root, "browser_click", output, nil)
	if strings.Contains(out, "await page.click") || !strings.Contains(out, "Saved successfully") || !strings.Contains(out, "network failure") || !strings.Contains(out, "[ref=e1]") {
		t.Fatal(out)
	}
}

func TestBrowserArtifactsRejectEscapesAndMissingFiles(t *testing.T) {
	root := browserArtifactFixture(t, "page-current.yml", "legitimate")
	_ = os.WriteFile(filepath.Join(root, "page-secret.yml"), []byte("PRIVATE SECRET"), 0600)
	for _, path := range []string{".gektor/browser/../../page-secret.yml", ".gektor/browser/page-missing.yml", "file:///page-secret.yml", "https://site/page-secret.yml"} {
		out, _ := browserArtifacts(t.Context(), root, "browser_snapshot", "- [Snapshot]("+path+")", nil)
		if strings.Contains(out, "PRIVATE SECRET") {
			t.Fatal(out)
		}
		if strings.HasPrefix(path, ".gektor/") && !strings.Contains(out, "observation unavailable") {
			t.Fatal("failure was hidden", out)
		}
	}
	link := filepath.Join(root, ".gektor", "browser", "page-linked.yml")
	if err := os.Symlink(filepath.Join(root, "page-secret.yml"), link); err == nil {
		out, _ := browserArtifacts(t.Context(), root, "browser_snapshot", "- [Snapshot](.gektor/browser/page-linked.yml)", nil)
		if strings.Contains(out, "PRIVATE SECRET") || !strings.Contains(out, "unavailable") {
			t.Fatal(out)
		}
	}
}

func TestBrowserSavedScreenshotAttachesPixelsOnce(t *testing.T) {
	var pixels bytes.Buffer
	_ = png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	root := browserArtifactFixture(t, "capture.png", pixels.String())
	tool := &MCPTool{browserWorkspace: root, def: mcp.ToolDefinition{Name: "browser_take_screenshot"}, client: contractMCP(func(_ context.Context, _ string, _ any, out any) error {
		return json.Unmarshal([]byte(`{"content":[{"type":"text","text":"### Result\n- [Screenshot of viewport](.gektor/browser/capture.png)"}]}`), out)
	})}
	args := json.RawMessage(`{}`)
	out, err := tool.Run(toolimages.VisionContext(t.Context(), false), args)
	paths, _ := tool.Attach(args)
	if err != nil || len(paths) != 0 || !strings.Contains(out, "pixels were not delivered") {
		t.Fatal(out, paths, err)
	}
	out, err = tool.Run(toolimages.VisionContext(t.Context(), true), args)
	paths, _ = tool.Attach(args)
	if err != nil || len(paths) != 1 {
		t.Fatal(out, paths, err)
	}
	if err := llm.ValidateImage(paths[0]); err != nil {
		t.Fatal(err)
	}
	paths, _ = tool.Attach(args)
	if len(paths) != 0 {
		t.Fatal("replayed image", paths)
	}
}
func TestBrowserNetworkSummaryScopesFailuresToCursor(t *testing.T) {
	log := "1. [GET] https://fixture.test/old => [500] Error\n" +
		"2. [GET] https://fixture.test/pass => [200] OK\n" +
		"3. [POST] https://fixture.test/new => [FAILED] net::ERR_ABORTED"
	got := browserNetworkSummary(t.Context(), log, 1)
	if !strings.Contains(got, "2 since 1. Failures: 1. next_since: 3") ||
		!strings.Contains(got, "/new") || strings.Contains(got, "/old") || strings.Contains(got, "/pass") {
		t.Fatal(got)
	}
}

func TestBrowserNetworkSummaryRetainsOnlyNewRequests(t *testing.T) {
	store := tooloutput.New("")
	t.Cleanup(func() { _ = os.RemoveAll(store.Scope()) })
	ctx := store.Context(t.Context())
	log := "1. [GET] https://fixture.test/pass => [200] OK"
	first := browserNetworkSummary(ctx, log, 0)
	if !strings.Contains(first, "Full output:") {
		t.Fatal(first)
	}
	next := browserNetworkSummary(ctx, log, 1)
	if !strings.Contains(next, "0 since 1. Failures: 0. next_since: 1") || strings.Contains(next, "Full output:") {
		t.Fatal(next)
	}

	newRequest := "2. [GET] https://fixture.test/new => [404] Not Found"
	next = browserNetworkSummary(ctx, log+"\n"+newRequest, 1)
	_, receipt, found := strings.Cut(next, `read_output {"id":"`)
	id, _, closed := strings.Cut(receipt, `"`)
	if !found || !closed || !strings.Contains(next, "1 since 1. Failures: 1. next_since: 2") {
		t.Fatal(next)
	}
	page, err := store.Read(id, 0, 0)
	if err != nil || page.Text != newRequest+"\n" {
		t.Fatal(page, err)
	}
}
