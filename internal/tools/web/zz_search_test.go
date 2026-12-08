package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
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
