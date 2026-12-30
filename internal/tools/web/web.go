// Package web owns bounded HTTP fetching, reachability checks and search.
package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/httptransport"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

// userAgent is a browser-shaped UA string. The generic "gektor-agent/1.0"
// was a reliable bot-challenge trigger on duckduckgo.com/html/; a plain
// desktop-browser UA plus Accept-Language keeps fetches looking human.
const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

const fetchSchema = `{
		"type": "object",
		"properties": {
			"url": {"type": "string"},
			"max_bytes": {"type": "integer", "description": "optional cap on returned text bytes; omit for the default"}
		},
		"required": ["url"]
	}`

type fetchArgs struct {
	URL      string `json:"url"`
	MaxBytes *int   `json:"max_bytes"`
}

func decodeFetchArgs(args json.RawMessage) (fetchArgs, error) {
	var in fetchArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return in, fmt.Errorf("bad arguments: %w", err)
	}
	if err := agent.RejectUnknownFields(args, "url", "max_bytes"); err != nil {
		return in, err
	}
	return in, nil
}

// fetchSpec is the whole difference between the two tools.
type fetchSpec struct {
	label   string // header the model sees
	wireCap int64
	ctxCap  int
	timeout time.Duration
	seam    http.RoundTripper // test transport override
	// extract turns the wire body into the text the model reads. It gets
	// the Content-Type because only webfetch uses it, to decide whether
	// the body is HTML.
	extract func(contentType, text string) string
	// empty is returned when extract yields nothing. Empty means "render
	// the empty result normally", which is what a raw body wants.
	empty string
}

// fetch performs the whole request: validate the URL, GET it under a
// timeout, cap the wire body, extract text, and format the result the
// model reads -- spilling the full text to disk when the context cap bites.
func fetch(ctx context.Context, in fetchArgs, spec fetchSpec) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, spec.timeout)
	defer cancel()
	clean, err := httptransport.Normalize(in.URL, false)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clean, nil)
	if err != nil {
		return "", fmt.Errorf("bad url: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/*;q=0.8,*/*;q=0.1")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := httptransport.Client(false, spec.seam).Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch failed: %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, spec.wireCap+1))
	if err != nil {
		return "", fmt.Errorf("read failed: %w", err)
	}
	truncatedWire := int64(len(body)) > spec.wireCap
	if truncatedWire {
		body = body[:spec.wireCap]
	}

	text := spec.extract(resp.Header.Get("Content-Type"), string(body))
	if text == "" && spec.empty != "" {
		return fmt.Sprintf("%s\nurl: %s\nstatus: %s\n(%s)", spec.label, in.URL, resp.Status, spec.empty), nil
	}

	limit := spec.ctxCap
	if in.MaxBytes != nil && *in.MaxBytes > 0 && *in.MaxBytes < limit {
		limit = *in.MaxBytes
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\nurl: %s\nstatus: %s\n", spec.label, in.URL, resp.Status)
	if truncatedWire {
		b.WriteString("(page truncated on the wire)\n")
	}
	b.WriteString("----\n")
	if len(text) > limit {
		b.WriteString(tooloutput.Limit(ctx, text, limit))
	} else {
		b.WriteString(text)
	}
	return b.String(), nil
}

// extractReadable is webfetch's transform: HTML becomes plain text, and
// runs of blank lines collapse so a page does not arrive as mostly
// whitespace.
func extractReadable(contentType, text string) string {
	if isHTML(contentType, text) {
		text = stripHTML(text)
	}
	return strings.TrimSpace(collapseBlankLines(text))
}
