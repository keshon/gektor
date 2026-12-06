package browser

import (
	"strings"

	"github.com/keshon/gektor/internal/agent"
)

func BrowserToolNames(list []agent.Tool) []string {
	var names []string
	for _, tool := range list {
		if remote, ok := tool.(interface{ RemoteName() string }); ok && strings.HasPrefix(remote.RemoteName(), "browser_") {
			names = append(names, tool.Name())
		}
	}
	return names
}

func BrowserContext(list []agent.Tool) string {
	if len(BrowserToolNames(list)) == 0 {
		return "\nBrowser automation: unavailable (no connected browser MCP tools). Report browser checks as unverified; do not improvise Chrome/headless shell commands. Discover and enable the browser capability; the operator can enable it in MCP management."
	}
	return "\nBrowser automation: connected over MCP. Use the provided browser tools; first navigation verifies launch. Check interactions and console before claiming the page works."
}
