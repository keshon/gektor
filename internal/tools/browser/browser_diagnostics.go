package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
)

type browserDiagnostics struct{ tools *agent.Registry }

func (*browserDiagnostics) Name() string         { return "browser_diagnostics" }
func (*browserDiagnostics) Mode() agent.ToolMode { return agent.Exclusive }
func (*browserDiagnostics) Description() string {
	return "Summarize network failures, console errors and open dialogs. Capture next_since before an interaction and pass it as since afterward, within the same page. Use 0 after navigation."
}
func (*browserDiagnostics) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"since":{"type":"integer","minimum":0}},"additionalProperties":false}`)
}

func (d *browserDiagnostics) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct{ Since int }
	err := json.Unmarshal(args, &in)
	if err != nil || in.Since < 0 {
		return "", fmt.Errorf("since must be a nonnegative request index")
	}
	err = agent.RejectUnknownFields(args, "since")
	if err != nil {
		return "", err
	}
	network, err := d.tools.Run(ctx, "mcp__browser__browser_network_requests", json.RawMessage(fmt.Sprintf(`{"since":%d,"static":true}`, in.Since)))
	if err != nil {
		network = "Network diagnostics unavailable: " + err.Error() + "\n" + toolextension.TruncateBrowserOutput(network, 500)
	}
	console, err := d.tools.Run(ctx, "mcp__browser__browser_console_messages", json.RawMessage(`{"level":"error"}`))
	if err != nil {
		console = "Console diagnostics unavailable: " + err.Error()
	}
	snapshot, err := d.tools.Run(ctx, "mcp__browser__browser_snapshot", json.RawMessage(`{}`))
	dialog := "No browser dialog reported."
	if _, section, ok := strings.Cut(snapshot, "### Modal state"); ok {
		dialog, _, _ = strings.Cut(strings.TrimSpace(section), "\n### ")
	} else if err != nil {
		dialog = "Dialog state unavailable: " + err.Error() + "\n" + snapshot
	}
	return network + "\nConsole (current page):\n" + toolextension.TruncateBrowserOutput(console, 1500) +
		"\nDialogs:\n" + toolextension.TruncateBrowserOutput(dialog, 700), nil
}
