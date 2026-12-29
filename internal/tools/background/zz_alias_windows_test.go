package background

import (
	"os"
	"testing"
	"time"

	tooloutput "github.com/keshon/gektor/internal/tools/output"
	"github.com/keshon/gektor/internal/workspace"
)

func TestWindowsPythonAliasStop(t *testing.T) {
	if os.Getenv("GEKTOR_TEST_PYTHON_ALIAS") != "1" {
		t.Skip("requires a configured Windows python command")
	}

	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	// Bound the lifetime even if the Python launcher escapes the job.
	const script = `import http.server, os, threading
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"managed server works")

server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
threading.Timer(15, os._exit, args=[0]).start()
print("url: http://127.0.0.1:%d/" % server.server_port, flush=True)
server.serve_forever()
`
	err = ws.WriteFile("serve.py", []byte(script), 0600)
	if err != nil {
		t.Fatal(err)
	}

	procs := New()
	defer procs.StopAll()
	ctx := tooloutput.New(t.TempDir()).Context(t.Context())
	start := StartShell{WS: ws, Procs: procs, SettleTime: time.Second}
	out, err := start.Run(ctx, []byte(`{"command":"python serve.py"}`))
	if err != nil {
		t.Fatal(err)
	}
	checkHTTPStop(t, procs, ctx, out)
}
