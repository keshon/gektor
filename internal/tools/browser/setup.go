package browser

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
	commandrun "github.com/keshon/gektor/internal/tools/command"
	toolhost "github.com/keshon/gektor/internal/tools/host"
)

const browserPackage = "@playwright/mcp@0.0.83"

// PrepareBrowser makes first use explicit and keeps npm setup outside the MCP
// handshake timeout. Only the pinned package in npm's cache is installed.
func PrepareBrowser(ctx context.Context, channel, dir string, note func(string)) error {
	if channel != "chrome" && channel != "msedge" {
		return fmt.Errorf("browser must be chrome or msedge")
	}
	if _, err := exec.LookPath("node"); err != nil {
		return fmt.Errorf("browser requires Node.js 20+ with npm on PATH; install Node.js LTS from https://nodejs.org/en/download, reopen the terminal and retry")
	}
	if _, err := exec.LookPath("npx"); err != nil {
		return fmt.Errorf("browser requires npx from npm on PATH; repair the Node.js/npm installation and reopen the terminal")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	version, err := exec.CommandContext(probeCtx, "node", "-p", "process.versions.node").CombinedOutput()
	cancel()
	var major int
	if _, parseErr := fmt.Sscanf(strings.TrimSpace(string(version)), "%d.", &major); err != nil || parseErr != nil || major < 20 {
		return fmt.Errorf("browser requires working Node.js 20+; detected %q (%v); install Node.js LTS and reopen the terminal", strings.TrimSpace(string(version)), err)
	}
	found := false
	for _, path := range toolhost.InstalledBrowsers() {
		name := strings.ToLower(path)
		if channel == "chrome" && strings.Contains(name, "chrome") || channel == "msedge" && (strings.Contains(name, "msedge") || strings.Contains(name, "microsoft edge") || strings.Contains(name, "microsoft-edge")) {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("browser %s is not installed in a standard location or PATH; install it, select the other channel with -browser chrome/-browser msedge, or disable the browser integration in MCP management", channel)
	}
	return prepareBrowserPackage(ctx, note, func(ctx context.Context, install bool) (string, error) {
		mode := "--no-install"
		if install {
			mode = "--yes"
		}
		command := "npx"
		if runtime.GOOS == "windows" {
			command = "npx.cmd"
		}
		return commandrun.Streaming(ctx, command+" "+mode+" "+browserPackage+" --help", dir, 3*time.Minute, nil)
	})
}

func prepareBrowserPackage(ctx context.Context, note func(string), run func(context.Context, bool) (string, error)) error {
	if note == nil {
		note = func(string) {}
	}
	note("browser: checking cached " + browserPackage + "...")
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, err := run(probeCtx, false)
	cancel()
	if err == nil {
		note("browser: Playwright MCP is ready")
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	note("browser: preparing " + browserPackage + " in npm cache (first use needs internet; up to 3 minutes). Node.js and the browser are not installed or changed by this step.")
	setupCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	out, err := run(setupCtx, true)
	if err != nil {
		return fmt.Errorf("browser setup failed: %w\n%s\nCheck network/npm access and retry; disable the browser integration in MCP management to run without it", err, agent.TruncateMiddle(strings.TrimSpace(out), 2048))
	}
	note("browser: Playwright MCP prepared; connecting browser tools...")
	return nil
}
