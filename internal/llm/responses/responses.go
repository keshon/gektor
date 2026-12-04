// Package responses implements the Responses protocol for ChatGPT and the API.
package responses

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

// Client retains its authentication source and launch options. Configure
// reasoning before making requests; usage totals have their own lock.
type Client struct {
	UseWebSocket bool // Set before starting a run.

	reasoningEffort   string
	reasoningSummary  bool
	streamIdleTimeout time.Duration

	baseURL, model string
	http           *http.Client
	tokenSource    func(context.Context) (string, error)
	replayScope    string
	apiKeyRoute    bool
	compatible     bool

	mu          sync.Mutex // guards usage totals
	totalPrompt int
	totalGen    int
	totalCached int
	totalCalls  int
}

// NewAPI uses a project key and the connection's HTTP transport.
func NewAPI(baseURL, model, key string, client *http.Client) *Client {
	scope := fmt.Sprintf("api:%x", sha256.Sum256([]byte(key)))
	c := New(baseURL, model, scope, func(context.Context) (string, error) {
		return key, nil
	})
	c.apiKeyRoute = true
	c.http = client
	return c
}

// NewCompatibleWebSocket probes a custom route and leaves HTTP to its caller.
func NewCompatibleWebSocket(baseURL, model, key string, client *http.Client) *Client {
	c := NewAPI(baseURL, model, key, client)
	c.UseWebSocket = true
	c.compatible = true
	return c
}

// New constructs the client and retains token for authentication on requests.
func New(baseURL, model, scope string, token func(context.Context) (string, error)) *Client {
	return &Client{
		baseURL:     baseURL,
		model:       model,
		replayScope: scope,
		tokenSource: token,
		http:        responseHTTPClient(),
	}
}

func (c *Client) Chat(ctx context.Context, req llm.ChatRequest) (llm.ChatResponse, error) {
	return c.responses(ctx, req, nil, nil)
}

func (c *Client) Stream(ctx context.Context, req llm.ChatRequest, r, t func(string)) (llm.ChatResponse, error) {
	return c.responses(ctx, req, r, t)
}

func (c *Client) recordUsage(p, g, cached int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.totalPrompt += p
	c.totalGen += g
	c.totalCached += cached
	c.totalCalls++
}

func (c *Client) UsageTotals() (int, int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.totalPrompt, c.totalGen, c.totalCalls
}

func (c *Client) CachedTotal() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.totalCached
}

// ConfigureReasoning sets launch-scoped options before the client is used.
func (c *Client) ConfigureReasoning(effort string, summary bool) {
	c.reasoningEffort, c.reasoningSummary = effort, summary
}
