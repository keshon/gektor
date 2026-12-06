package browser

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/keshon/gektor/internal/agent"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
)

// StartBrowser retains an isolated headless entry point for automated checks.
func StartBrowser(ctx context.Context, channel, dir string) ([]agent.Tool, *toolextension.Session, error) {
	return startBrowser(ctx, channel, dir, browserLaunch{headless: true})
}

type browserLaunch struct {
	profileDir  string
	artifactDir string
	headless    bool
	showCursor  bool
}

//go:embed cursor.cjs
var cursorScript []byte

func startBrowser(ctx context.Context, channel, dir string, options browserLaunch) ([]agent.Tool, *toolextension.Session, error) {
	if channel != "chrome" && channel != "msedge" {
		return nil, nil, fmt.Errorf("browser must be chrome or msedge")
	}
	command := "npx"
	args := browserArgs(channel, options.profileDir, options.headless)
	artifactDir := filepath.Join(dir, ".gektor", "browser")
	if options.artifactDir != "" {
		artifactDir = options.artifactDir
		for i, arg := range args {
			if arg == "--output-dir" {
				args[i+1] = artifactDir
				break
			}
		}
	}
	if !options.headless {
		script := filepath.Join(artifactDir, "cursor.cjs")
		err := os.MkdirAll(artifactDir, 0700)
		if err != nil {
			return nil, nil, fmt.Errorf("creating browser cursor directory: %w", err)
		}
		err = writeCursorSetting(artifactDir, options.showCursor)
		if err != nil {
			return nil, nil, err
		}
		err = os.WriteFile(script, cursorScript, 0600)
		if err != nil {
			return nil, nil, fmt.Errorf("writing browser cursor script: %w", err)
		}
		args = append(args, "--init-page", script)
	}
	if runtime.GOOS == "windows" {
		command = "cmd.exe"
		args = append([]string{"/d", "/c", "npx"}, args...)
	}
	list, client, err := toolextension.StartBrowserMCP(ctx, dir, artifactDir, command, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("browser connection failed: %w; see docs/browser.md or disable the browser integration in MCP management to run without it", err)
	}
	if len(BrowserToolNames(list)) == 0 {
		client.Close()
		return nil, nil, fmt.Errorf("browser MCP returned no browser tools")
	}
	registry := agent.NewRegistry(list...)
	if canObserveBrowser(registry.Defs()) {
		list = append(list, &BrowserObserve{Tools: registry})
	}
	if registry.HasAny("mcp__browser__browser_network_requests") {
		list = append(list, &browserDiagnostics{tools: registry})
	}
	return list, client, nil
}

func writeCursorSetting(dir string, enabled bool) error {
	path := filepath.Join(dir, "cursor-enabled")
	if enabled {
		err := os.WriteFile(path, nil, 0600)
		if err != nil {
			return fmt.Errorf("enabling browser cursor: %w", err)
		}
		return nil
	}
	err := os.Remove(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("disabling browser cursor: %w", err)
	}
	return nil
}

func browserArgs(channel, profileDir string, headless bool) []string {
	args := []string{"--no-install", browserPackage, "--browser", channel, "--image-responses", "allow", "--output-dir", ".gektor/browser"}
	if headless {
		args = append(args, "--headless")
	}
	if profileDir == "" {
		args = append(args, "--isolated")
	} else {
		args = append(args, "--user-data-dir", profileDir)
	}
	return args
}
