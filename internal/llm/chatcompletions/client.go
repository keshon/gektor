// Package chatcompletions implements Chat Completions requests, responses and
// streaming. Request dialects adapt grammar and sampling fields; provider
// inspection and model discovery are composed separately by the application.
package chatcompletions

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/httptransport"
	"github.com/keshon/gektor/internal/llm"
)

// Client holds one route's configuration and usage totals. Set launch options
// before making requests; usage counters are synchronized separately.
type Client struct {
	baseURL string
	model   string
	dialect dialect
	http    *http.Client

	// Debug, if set, receives the raw JSON request and response bodies
	// for every call — the fastest way to find out whether something like
	// koboldcpp's own "[TOOLCALL REASONING]" console output actually rides
	// along in the HTTP response, or only ever exists in the server's own
	// terminal.
	Debug io.Writer

	// DRY enables the DRY sampler on every request. Off by default; see
	// the sampling defaults for why.
	DRY bool

	// Sampling opts into server defaults with explicit per-field overrides.
	Sampling *llm.Sampling

	// NoGrammar disables the backend's own content grammar. Set it to
	// find out whether that grammar is helping or getting in the way;
	// per-request structured grammars are unaffected.
	NoGrammar bool

	// Grammar, if set, is sent as a GBNF constraint on every response.
	// koboldcpp already grammar-constrains the arguments of a tool call it
	// decides to make; it does NOT constrain the plain-text path taken
	// when it decides not to call one — which is exactly where a model's
	// own native tool-call template tokens (e.g. "<|tool_call>...") can
	// leak into what should be a normal answer. See DefaultGrammar.
	Grammar string

	// APIKey, when set, is sent as a bearer token on every request. Local
	// servers ignore it; hosted OpenAI-compatible APIs require it. Prefer
	// WithAPIKey with a securely resolved secret.
	APIKey string

	// ExtraHeaders are sent on every chat request alongside auth, e.g.
	// the referrer headers OpenRouter asks for. Empty by default.
	ExtraHeaders map[string]string

	usage llm.UsageMeter
}

// ClientFor builds a wire client using the selected request dialect.
func ClientFor(kind, baseURL, model string) (*Client, error) {
	for _, k := range kinds {
		if k.kind == kind {
			return newClient(baseURL, model, k.dialect), nil
		}
	}

	return nil, fmt.Errorf("unknown backend kind %q, want one of %s",
		kind, strings.Join(Kinds(), " or "))
}

// UsageTotals returns cumulative tokens across all Chat/Stream calls.
func (c *Client) UsageTotals() (prompt, generated, calls int) {
	return c.usage.UsageTotals()
}

// CachedTotal returns cumulative prefix-cached prompt tokens. Zero on
// backends that do not report them.
func (c *Client) CachedTotal() int {
	return c.usage.CachedTotal()
}

func newClient(baseURL, model string, d dialect) *Client {
	return &Client{
		baseURL: baseURL,
		model:   model,
		dialect: d,
		// Long: a full context on a local model can take minutes to
		// process before a single token is generated.
		http: &http.Client{Timeout: 120 * time.Minute, Transport: httptransport.TrustedTransport()},
	}
}

// Backend names the server this client talks to, for recorded results.
func (c *Client) Backend() string { return c.dialect.name() }

// WithAPIKey attaches a bearer token to every chat request and returns
// the same client for chaining.
func (c *Client) WithAPIKey(key string) *Client {
	c.APIKey = key
	return c
}

// chatURL joins the configured base with the completions path. Local
// servers are configured as a bare origin ("http://localhost:5001") while
// hosted APIs hand out a root that already ends in /v1, so accept both
// plus a fully qualified path for gateways with deeper prefixes.
func (c *Client) chatURL() string {
	base := strings.TrimRight(c.baseURL, "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

// debugSyncer lets logDebug flush *os.File-backed Debug writers
// immediately, so agent-debug.log is readable while the agent is still
// running instead of only after it exits.
type debugSyncer interface{ Sync() error }

func (c *Client) logDebug(format string, args ...any) {
	if c.Debug == nil {
		return
	}

	fmt.Fprintf(c.Debug, format, args...)
	if f, ok := c.Debug.(debugSyncer); ok {
		_ = f.Sync()
	}
}

// WithHTTPClient installs the application-owned connection transport.
func (c *Client) WithHTTPClient(client *http.Client) { c.http = client }
