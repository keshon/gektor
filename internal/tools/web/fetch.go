package web

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/keshon/gektor/internal/agent"
)

// webfetchMaxBytes caps a fetched page: 5MB on the wire, 48KB in context.
const (
	webfetchMaxBytes   = 5 * 1024 * 1024
	webfetchContextMax = 48 * 1024
	webfetchTimeout    = 30 * time.Second
)

// webfetchTransport overrides the HTTP transport when non-nil. It is a
// test seam: unit tests serve canned bodies for public-looking URLs that
// must validate but can never be dialed in a sandbox.
var webfetchTransport http.RoundTripper

// Fetch fetches a URL and returns its readable text. Unlike check_url
// (status + 512B prefix for reachability), this extracts readable content
// so the model can reason about a page. HTML is stripped to text; other
// content types pass through truncated.
type Fetch struct{}

func (Fetch) Name() string         { return "webfetch" }
func (Fetch) Mode() agent.ToolMode { return agent.Concurrent }
func (Fetch) Description() string {
	return "Fetch a URL and return its readable text content (HTML is stripped to text). " +
		"Use this to read web pages; use check_url only to test whether a server is up."
}
func (Fetch) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"url": {"type": "string"},
			"max_bytes": {"type": "integer", "description": "optional cap on returned text bytes; omit for the default"}
		},
		"required": ["url"]
	}`)
}

func (t Fetch) Run(ctx context.Context, args json.RawMessage) (string, error) {
	in, err := decodeFetchArgs(args)
	if err != nil {
		return "", err
	}
	return fetch(ctx, in, fetchSpec{
		label:   "WEBFETCH",
		wireCap: webfetchMaxBytes,
		ctxCap:  webfetchContextMax,
		timeout: webfetchTimeout,
		seam:    webfetchTransport,
		extract: extractReadable,
		empty:   "empty after text extraction",
	})
}
