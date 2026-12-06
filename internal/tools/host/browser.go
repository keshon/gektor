package host

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func InstalledBrowsers() []string {
	installed := []string{}
	paths := []string{}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome", "msedge", "microsoft-edge", "microsoft-edge-stable", "firefox"} {
		if path, err := exec.LookPath(name); err == nil {
			paths = append(paths, path)
		}
	}
	if runtime.GOOS == "windows" {
		for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")} {
			if base == "" {
				continue
			}
			for _, suffix := range []string{"Google/Chrome/Application/chrome.exe", "Microsoft/Edge/Application/msedge.exe", "Mozilla Firefox/firefox.exe"} {
				paths = append(paths, filepath.Join(base, filepath.FromSlash(suffix)))
			}
		}
	} else if runtime.GOOS == "darwin" {
		paths = append(paths, "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge", "/Applications/Firefox.app/Contents/MacOS/firefox")
	} else if runtime.GOOS == "linux" {
		paths = append(paths, "/opt/google/chrome/chrome", "/opt/microsoft/msedge/msedge")
	}
	seen := map[string]bool{}
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && !seen[path] {
			installed = append(installed, path)
			seen[path] = true
		}
	}
	return installed
}

func (t Tool) browserInfo(ctx context.Context) map[string]any {
	installed := InstalledBrowsers()
	executables, warnings, _ := pathTools(ctx, t.WS.Root(), "playwright")
	status := "not connected: no browser MCP tools discovered; do not assume npx means Playwright is installed"
	names := t.BrowserTools
	setup := "Discover the browser capability and enable it through enable_capability; see docs/guide/browser.md. Do not improvise browser shell commands when MCP is unavailable."
	if t.Capabilities != nil {
		status = "no active browser tools; discover_capabilities can check whether a browser integration is configured"
		setup = "Discover and enable a configured browser capability; check MCP management if it is disabled."
		for _, state := range t.Capabilities.Save() {
			if state.Unloaded {
				continue
			}
			for _, def := range state.Tools {
				if strings.HasPrefix(def.Name, "mcp__") && strings.Contains(def.Name, "__browser_") {
					names = append(names, def.Name)
				}
			}
		}
	}
	if len(names) > 0 {
		status = "browser tools available for this session; first use verifies connection and browser launch"
	}
	return map[string]any{"browser_paths": installed, "playwright_executables": executables, "mcp_tools": names, "status": status, "operator_setup": setup, "package_inventory": "PATH does not include every local/global/npm-cache package; absence here is not proof of absence. No installation or download attempted by system_info.", "warnings": warnings}
}
