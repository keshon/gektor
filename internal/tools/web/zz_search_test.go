package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/httptransport"
)

type mockTransport struct {
	body   string
	status int
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: m.status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(m.body)),
	}, nil
}

func TestFetchRaw(t *testing.T) {
	fetcher := Raw{}
	ctx := context.Background()

	cannedHTML := "<html><body>Hello World</body></html>"
	fetchRawTransport = &mockTransport{
		body:   cannedHTML,
		status: http.StatusOK,
	}
	defer func() { fetchRawTransport = nil }()

	args, _ := json.Marshal(map[string]string{"url": "https://example.com"})
	result, err := fetcher.Run(ctx, args)
	if err != nil {
		t.Fatalf("FetchRaw failed: %v", err)
	}

	if !strings.Contains(result, "Hello World") {
		t.Errorf("Expected content to contain 'Hello World', got: %s", result)
	}
}

func TestSearchWeb_DuckDuckGo(t *testing.T) {
	searcher := Search{}
	ctx := context.Background()

	// Real duckduckgo.com/html/ structure: result links carry
	// class="result__a" with an /l/?uddg= wrapper href, snippets are
	// class="result__snippet" anchors. A parser tested against anything
	// else passes its test and returns nothing live.
	cannedDDG := `
		<html>
			<body>
				<a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fpage1&amp;rut=abc">Title <b>1</b></a>
				<a class="result__snippet" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fpage1">This is snippet 1</a>

				<a rel="nofollow" class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fpage2">Title 2</a>
				<a class="result__snippet" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fexample.com%2Fpage2">This is snippet 2</a>

				<a class="result__a" href="https://duckduckgo.com/settings">Settings</a>
			</body>
		</html>
	`
	fetchRawTransport = &mockTransport{
		body:   cannedDDG,
		status: http.StatusOK,
	}
	defer func() { fetchRawTransport = nil }()

	args, _ := json.Marshal(map[string]string{
		"query":  "test query",
		"engine": "duckduckgo",
	})

	result, err := searcher.Run(ctx, args)
	if err != nil {
		t.Fatalf("SearchWeb DuckDuckGo failed: %v", err)
	}

	if !strings.Contains(result, "Title 1") || !strings.Contains(result, "This is snippet 1") {
		t.Errorf("Result missing Title 1 or Snippet 1. Got: %s", result)
	}
	if !strings.Contains(result, "https://example.com/page2") || !strings.Contains(result, "This is snippet 2") {
		t.Errorf("Result missing unwrapped page2 URL or Snippet 2. Got: %s", result)
	}
	// The /l/ wrapper must be unwrapped, never leaked; internal DDG
	// links (settings, nav) must not appear as results.
	if strings.Contains(result, "uddg=") || strings.Contains(result, "duckduckgo.com/settings") {
		t.Errorf("Result leaks wrapper or internal links. Got: %s", result)
	}
}

// No reddit engine: old.reddit.com redirects to the www.reddit.com
// login wall (verified live 2026-10-05 — "Welcome to Reddit" JS shell,
// zero server-rendered results), so there is nothing to parse. If
// Reddit becomes scrapable again, add the engine with a canned test in
// the real response shape, not an invented one.
func TestSearchWeb_UnsupportedEngineRejected(t *testing.T) {
	searcher := Search{}

	args, _ := json.Marshal(map[string]string{
		"query":  "reddit search",
		"engine": "reddit",
	})

	_, err := searcher.Run(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "unsupported engine") {
		t.Fatalf("engine reddit: err = %v, want unsupported-engine rejection", err)
	}
}

// A persistent challenge on all attempts must surface as an error naming
// the retry count, not as an empty result set. The fallback to Wikipedia
// cannot be exercised here because search_wikipedia dials its own client;
// this test pins the retry-exhaustion contract.
func TestDuckDuckGoChallengeIsNotAnEmptySearch(t *testing.T) {
	fetchRawTransport = &mockTransport{
		body:   `<html><div data-testid="anomaly-modal">Challenge</div></html>`,
		status: 202,
	}
	defer func() { fetchRawTransport = nil }()

	_, err := searchDuckDuckGo(context.Background(), "Go programming language")
	if err == nil || !strings.Contains(err.Error(), "bot challenge") || !strings.Contains(err.Error(), "3 attempts") {
		t.Fatalf("expected a challenge error after retries, got %v", err)
	}
}

// A challenge on the first attempt followed by a good page must yield the
// parsed results: the retry loop exists to clear transient challenges.
func TestDuckDuckGoRetriesPastTransientChallenge(t *testing.T) {
	fetchRawTransport = &retryThenOKTransport{
		failures: 1,
		good: `<html><body>
			<a rel="nofollow" class="result__a" href="https://example.com/after-retry">Title R</a>
			<a class="result__snippet" href="https://example.com/after-retry">Snippet R</a>
		</body></html>`,
	}
	defer func() { fetchRawTransport = nil }()

	results, err := searchDuckDuckGo(context.Background(), "retry test")
	if err != nil {
		t.Fatalf("searchDuckDuckGo failed: %v", err)
	}
	if len(results) != 1 || results[0].URL != "https://example.com/after-retry" {
		t.Fatalf("got %+v, want one unwrapped result", results)
	}
}

// retryThenOKTransport serves the anomaly modal for the first `failures`
// requests, then the canned good body.
type retryThenOKTransport struct {
	failures int
	good     string
	served   int
}

func (r *retryThenOKTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := r.good
	status := http.StatusOK
	if r.served < r.failures {
		body = `<html><div data-testid="anomaly-modal">Challenge</div></html>`
		status = 202
	}
	r.served++
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

// The canned body mirrors the real search.brave.com SERP shape captured
// live on 2026-12-08: every page link is wrapped in an opaque /go/v1/
// <token> redirect, blocks carry data-type="web", and an internal account
// link must be dropped. A parser tested against an invented shape passes
// its test and returns nothing live.
// The /go/v1 interstitial is a server-rendered page whose <a
// class="destination"> carries the real target URL. This mirrors the
// live interstitial captured on 2026-10-05 (TechPowerUp review).
const cannedBraveInterstitial = `
	<html><body><main>
		<h1>Check this link before continuing</h1>
		<p>The link you followed is sending you to <strong class="host">www.example.com</strong>:
		<a class="destination svelte-abc" href="https://example.com/review/page">https://example.com/review/page</a></p>
		<div class="actions"><a href="https://example.com/review/page" rel="noopener" class="button kind--filled">Continue to this site</a></div>
	</main></body></html>`

// interstitialTransport serves a canned interstitial for any /go/ request
// and a canned SERP for everything else, so the unwrap path is exercised
// without dialing.
type interstitialTransport struct {
	serp    string
	dest    string
	served  int
}

func (m *interstitialTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := m.serp
	if strings.Contains(req.URL.Path, "/go/") {
		body = strings.ReplaceAll(cannedBraveInterstitial, "https://example.com/review/page", m.dest)
	}
	m.served++
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

const cannedBraveSERP = `
	<html><body>
		<div class="snippet svelte-jmfu5f" data-pos="0" data-type="web">
			<a href="/go/v1/token-one">
				<div class="title search-snippet-title line-clamp-1 svelte-14r20fy">Brave Title One</div>
			</a>
			<div class="description svelte-x">Brave snippet one text</div>
		</div>
		<div class="snippet svelte-jmfu5f" data-pos="13" data-type="web">
			<a href="/go/v1/token-two">
				<div class="title search-snippet-title line-clamp-1 svelte-14r20fy">Brave Title Two</div>
			</a>
			<div class="description svelte-x">Brave snippet two text</div>
		</div>
		<div class="snippet svelte-jmfu5f" data-pos="99" data-type="web">
			<a href="https://account.brave.com/?intent=checkout">
				<div class="title search-snippet-title line-clamp-1 svelte-14r20fy">Internal Link</div>
			</a>
		</div>
	</body></html>`

func TestBraveParseCannedSERP(t *testing.T) {
	braveTransport = &interstitialTransport{
		serp: cannedBraveSERP,
		dest: "https://example.com/review/page",
	}
	defer func() { braveTransport = nil }()

	results, err := searchBrave(t.Context(), "test")
	if err != nil {
		t.Fatalf("searchBrave failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("internal links must be dropped, got %d results: %+v", len(results), results)
	}
	// Live SERPs lazy-load snippets, so short canned descriptions are
	// dropped; title and resolved destination URL are asserted here.
	if results[0].URL != "https://example.com/review/page" || results[0].Title != "Brave Title One" {
		t.Fatalf("first result mismatch: %+v", results[0])
	}
}

// When the interstitial cannot be resolved (non-200, no destination
// anchor), the result keeps its /go/v1/<token> form rather than being
// dropped — a wrapped link still opens in a browser.
func TestBraveUnwrapDegradesToWrappedLink(t *testing.T) {
	braveTransport = &mockTransport{status: http.StatusForbidden, body: "blocked"}
	defer func() { braveTransport = nil }()

	client := httptransport.Client(false, braveTransport)
	urlStr := unwrapBraveLink(t.Context(), "https://search.brave.com/go/v1/tok", client)
	if urlStr != "https://search.brave.com/go/v1/tok" {
		t.Fatalf("degraded unwrap = %q, want the original wrapped link", urlStr)
	}
}

func TestBraveRetriesPastRateLimit(t *testing.T) {
	// The first response is a 429 with an unparseable body; only the
	// retried request may carry the canned SERP.
	braveTransport = &statusThenBodyTransport{
		failStatus: http.StatusTooManyRequests,
		good:       cannedBraveSERP,
	}
	defer func() { braveTransport = nil }()

	results, err := searchBrave(context.Background(), "retry test")
	if err != nil {
		t.Fatalf("searchBrave failed: %v", err)
	}
	if len(results) != 2 || results[0].Title != "Brave Title One" {
		t.Fatalf("got %+v, want two parsed results", results)
	}
}

func TestBraveDoesNotRetryForbidden(t *testing.T) {
	transport := &statusThenBodyTransport{failStatus: http.StatusForbidden, good: cannedBraveSERP}
	braveTransport = transport
	t.Cleanup(func() { braveTransport = nil })

	if _, err := searchBrave(t.Context(), "forbidden"); err == nil || transport.served != 1 {
		t.Fatalf("attempts = %d, error = %v", transport.served, err)
	}
}

const cannedBingRSS = `<?xml version="1.0" encoding="utf-8" ?><rss version="2.0"><channel><title>Bing: test</title><item><title>Bing Title</title><link>https://example.com/bing</link><description>Bing <b>snippet</b> text</description></item></channel></rss>`

func TestBingRSSResults(t *testing.T) {
	client := &http.Client{Transport: &mockTransport{status: http.StatusOK, body: cannedBingRSS}}
	results, err := queryBing(t.Context(), "test", client)
	if err != nil {
		t.Fatalf("queryBing failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1: %+v", len(results), results)
	}
	if results[0].URL != "https://example.com/bing" || !strings.Contains(results[0].Snippet, "Bing") {
		t.Fatalf("result mismatch: %+v", results[0])
	}
}

// statusThenBodyTransport answers the first request with failStatus and
// an empty body, then the canned good body.
type statusThenBodyTransport struct {
	failStatus int
	good       string
	served     int
}

func (s *statusThenBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := s.good
	status := http.StatusOK
	if s.served == 0 {
		body = ""
		status = s.failStatus
	}
	s.served++
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

// A default search must walk the chain: DuckDuckGo dead (challenge),
// Brave dead (rate limit), Bing alive. The label must name Bing and note
// the fallback so the model knows the primary engine did not answer.
func TestSearchWebChainFallbackToBing(t *testing.T) {
	searcher := Search{}

	fetchRawTransport = &mockTransport{
		status: http.StatusOK,
		body:   `<html><div data-testid="anomaly-modal">Challenge</div></html>`,
	}
	braveTransport = &mockTransport{status: http.StatusTooManyRequests, body: "rate limited"}
	bingTransport = &mockTransport{status: http.StatusOK, body: cannedBingRSS}
	defer func() {
		fetchRawTransport = nil
		braveTransport = nil
		bingTransport = nil
	}()

	args, _ := json.Marshal(map[string]string{"query": "chain test"})
	result, err := searcher.Run(t.Context(), args)
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if !strings.Contains(result, "engine: bing (fallback after ") {
		t.Errorf("expected a Bing fallback label, got: %s", result)
	}
	if !strings.Contains(result, "https://example.com/bing") {
		t.Errorf("missing Bing result in output: %s", result)
	}
}

func TestSearchWebEmptyResultsAndCancellation(t *testing.T) {
	old := searchEngines
	t.Cleanup(func() { searchEngines = old })
	empty := func(context.Context, string) ([]Result, error) { return nil, nil }
	failed := func(ctx context.Context, _ string) ([]Result, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 5*time.Second {
			t.Errorf("fallback engine deadline = %v, present = %t", deadline, ok)
		}
		return nil, errors.New("unavailable")
	}
	searchEngines = map[string]func(context.Context, string) ([]Result, error){
		"duckduckgo": failed, "brave": failed, "bing": failed, "wikipedia": empty,
	}
	for _, args := range []string{
		`{"query":"no match"}`, `{"query":"no match","engine":"  "}`,
		`{"query":"no match","engine":"wikipedia"}`,
	} {
		result, err := (Search{}).Run(t.Context(), json.RawMessage(args))
		if err != nil || !strings.Contains(result, "engine: wikipedia") || !strings.Contains(result, "(no results found)") {
			t.Fatalf("args %s, result %q, error %v", args, result, err)
		}
	}

	searchEngines["wikipedia"] = failed
	_, err := (Search{}).Run(t.Context(), json.RawMessage(`{"query":"no match"}`))
	if err == nil || !strings.Contains(err.Error(), "all search engines failed") {
		t.Fatalf("all failed error = %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = (Search{}).Run(ctx, json.RawMessage(`{"query":"cancelled"}`))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled search error = %v", err)
	}
}

func TestWikipediaSearchResults(t *testing.T) {
	client := &http.Client{Transport: &mockTransport{
		status: http.StatusOK,
		body:   `{"query":{"search":[{"pageid":42,"title":"Apocalypse Now","snippet":"A <span class=\"searchmatch\">film</span> &amp; adaptation"}]}}`,
	}}
	results, err := queryWikipedia(t.Context(), "Apocalypse Now", client)
	if err != nil || len(results) != 1 {
		t.Fatal(results, err)
	}
	want := Result{Title: "Apocalypse Now", Snippet: "A film & adaptation", URL: "https://en.wikipedia.org/?curid=42"}
	if results[0] != want {
		t.Fatalf("got %+v, want %+v", results[0], want)
	}

	client.Transport = &mockTransport{status: http.StatusOK, body: `{"error":{"code":"search-disabled"}}`}
	_, err = queryWikipedia(t.Context(), "Apocalypse Now", client)
	if err == nil || !strings.Contains(err.Error(), "search-disabled") {
		t.Fatal("expected an API error", err)
	}
}
