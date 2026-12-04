package browser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/agent"
)

func TestBrowserCursorLive(t *testing.T) {
	if os.Getenv("GEKTOR_BROWSER_CURSOR_SMOKE") != "1" {
		t.Skip("set GEKTOR_BROWSER_CURSOR_SMOKE=1 on a desktop with Chrome")
	}
	t.Setenv("USERPROFILE", browserHostHome)
	t.Setenv("HOME", browserUnixHome)

	frame := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "style-src 'nonce-fixture'; require-trusted-types-for 'script'")
		fmt.Fprint(w, `<!doctype html><style nonce="fixture">body{margin:0} #target{width:180px;height:120px;background:white}</style><div id="target"></div>`)
	}))
	defer frame.Close()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<!doctype html><style>body{margin:0} iframe{position:absolute;left:100px;top:80px;border:0}</style><iframe src=%q></iframe>`, frame.URL)
	}))
	defer page.Close()

	root := t.TempDir()
	err := PrepareBrowser(t.Context(), "chrome", root, func(message string) { t.Log(message) })
	if err != nil {
		t.Fatal(err)
	}
	options := browserLaunch{artifactDir: t.TempDir()}
	browser := &Browser{artifactDir: options.artifactDir}
	tools, client, err := startBrowser(t.Context(), "chrome", root, options)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	registry := agent.NewRegistry(tools...)
	call := func(name string, args map[string]any) string {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		out, err := registry.Run(t.Context(), "mcp__browser__"+name, raw)
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return out
	}
	call("browser_navigate", map[string]any{"url": page.URL})
	call("browser_run_code_unsafe", map[string]any{"code": `async page => {
		await page.mouse.move(20, 20);
		if (await page.locator("gektor-browser-cursor").count()) throw Error("cursor started enabled");
		await page.evaluate(() => { window.cursorTestTab = true; });
	}`})
	err = browser.SetCursorEnabled(true)
	if err != nil {
		t.Fatal(err)
	}
	locator := `page.frameLocator("iframe").locator("#target")`
	call("browser_run_code_unsafe", map[string]any{"code": `async page => {
		await ` + locator + `.screenshot({path:"element-before.png"});
	}`})
	call("browser_take_screenshot", map[string]any{"filename": "page-before.png", "scale": "css"})

	out := call("browser_run_code_unsafe", map[string]any{"code": `async page => {
		const target = ` + locator + `;
		const cursor = page.locator("gektor-browser-cursor");
		for (let attempt = 0; attempt < 10 && !await cursor.count(); attempt++) {
			await page.mouse.move(29, 30);
			await page.mouse.move(30, 30);
			await new Promise(resolve => setTimeout(resolve, 50));
		}
		await page.waitForFunction(() => document.querySelector("gektor-browser-cursor")?.style.transform === "translate(30px, 30px)");
		await target.click({position:{x:50,y:50}});
		await page.waitForFunction(() => {
			const marker = document.querySelector("gektor-browser-cursor");
			const [pulse] = marker.shadowRoot.querySelector("#ring").getAnimations();
			if (!pulse || marker.style.transform !== "translate(150px, 130px)") return false;
			if (!marker.shadowRoot.querySelector("#tip").getAnimations().length) throw Error("click press animation missing");
			const move = marker.getAnimations().find(animation => animation.transitionProperty === "transform");
			if (!move) throw Error("cursor jumped to the iframe without a transition");
			pulse.pause();
			pulse.currentTime = 230;
			return true;
		});
		await page.locator("body").dispatchEvent("pointerout");
		await target.screenshot({path:"element-after.png"});
		await cursor.evaluate(marker => {
			const style = getComputedStyle(marker);
			if (style.opacity !== "1" || style.visibility !== "visible") throw Error("cursor disappeared");
		});
		const input = await page.context().newCDPSession(page);
		try {
			await page.evaluate(() => {
				addEventListener("pointermove", event => {
					document.body.dataset.externalMove = String(event.isTrusted);
				}, { once: true });
			});
			await input.send("Input.dispatchMouseEvent", { type:"mouseMoved", x:40, y:40 });
			await page.waitForFunction(() => document.body.dataset.externalMove === "true", null, { timeout:2000 });
		} finally {
			await input.detach();
		}
		if (await cursor.evaluate(marker => marker.style.transform) !== "translate(150px, 130px)")
			throw Error("cursor followed input outside a Playwright pointer action");
		return "cross-origin cursor moved and pulsed";
	}`})
	if !strings.Contains(out, "cross-origin cursor moved and pulsed") {
		t.Fatal(out)
	}
	call("browser_take_screenshot", map[string]any{"filename": "page-after.png", "scale": "css"})
	for _, kind := range []string{"page", "element"} {
		before, err := os.ReadFile(filepath.Join(root, kind+"-before.png"))
		if err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(filepath.Join(root, kind+"-after.png"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("%s screenshot changed with the cursor visible", kind)
		}
	}
	err = browser.SetCursorEnabled(false)
	if err != nil {
		t.Fatal(err)
	}
	call("browser_run_code_unsafe", map[string]any{"code": `async page => {
		await page.locator("gektor-browser-cursor").waitFor({state:"detached"});
		await page.mouse.move(50, 50);
		if (!await page.evaluate(() => window.cursorTestTab)) throw Error("toggle replaced the document");
		if (await page.locator("gektor-browser-cursor").count()) throw Error("disabled cursor reappeared");
	}`})
	err = browser.SetCursorEnabled(true)
	if err != nil {
		t.Fatal(err)
	}
	call("browser_run_code_unsafe", map[string]any{"code": `async page => {
		await page.waitForFunction(() => document.querySelector("gektor-browser-cursor"));
	}`})
	call("browser_navigate", map[string]any{"url": frame.URL})
	call("browser_run_code_unsafe", map[string]any{"code": `async page => {
		await page.waitForFunction(() => document.querySelector("gektor-browser-cursor")?.style.transform === "translate(150px, 130px)");
	}`})
	call("browser_close", map[string]any{})
}
