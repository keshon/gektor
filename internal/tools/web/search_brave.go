package web

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/httptransport"
)

// braveTransport overrides the HTTP transport when non-nil. Tests use a
// failing-first transport that serves a status after the retry pause.
var braveTransport http.RoundTripper

// A short pause with jitter gives Brave time to clear transient limits.
const braveAttempts = 3

func searchBrave(ctx context.Context, query string) ([]Result, error) {
	client := httptransport.Client(false, braveTransport)

	for attempt := 1; ; attempt++ {
		content, status, err := fetchBravePage(ctx, client, query)
		if err == nil {
			results := parseBrave(content)
			resolveBraveLinks(ctx, client, results)
			return results, nil
		}
		switch status {
		case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		default:
			return nil, err
		}
		if attempt == braveAttempts || ctx.Err() != nil {
			return nil, err
		}

		pause := time.Duration(500*attempt) * time.Millisecond
		pause += time.Duration(rand.Int63n(int64(300 * time.Millisecond)))
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func fetchBravePage(ctx context.Context, client *http.Client, query string) (string, int, error) {
	searchURL := "https://search.brave.com/search?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, searchURL, nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("request Brave: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, fmt.Errorf("Brave search returned HTTP %d", resp.StatusCode)
	}

	const maxResponse = 2 * 1024 * 1024
	body, err := readLimited(resp.Body, maxResponse)
	if err != nil {
		return "", resp.StatusCode, fmt.Errorf("read Brave search: %w", err)
	}
	return string(body), resp.StatusCode, nil
}

// parseBrave walks the result blocks of the server-rendered SERP:
// each is <div class="snippet ... data-type="web"> containing one anchor
// with the page link and title plus a description div. Snippets are read
// per block, not by index: the SERP mixes AI-answer and news blocks into
// the same description class, and positional pairing dropped real
// snippets.
var (
	braveStartRe = regexp.MustCompile(`<div class="snippet(?: [^"]*)?"[^>]*\bdata-type="web"`)
	braveLinkRe  = regexp.MustCompile(`<a[^>]+href="([^"]+)"`)
	braveTitleRe = regexp.MustCompile(`<div class="title[^"]*"[^>]*>(.*?)</div>`)
	braveDescRe  = regexp.MustCompile(`(?s)<div class="description[^"]*"[^>]*>(.*?)</div>`)
	// The /go/v1 interstitial carries the real target in an anchor whose
	// class list contains "destination"; href may sit before or after it.
	braveDestRe = regexp.MustCompile(`<a[^>]*class="[^"]*\bdestination\b[^"]*"[^>]*href="([^"]+)"|<a[^>]*href="([^"]+)"[^>]*class="[^"]*\bdestination\b[^"]*"`)
)

// parseBrave slices the SERP into result blocks between consecutive
// data-type="web" markers: nested divs make a balanced-match pattern
// fragile, so blocks end where the next one starts. Only blocks whose
// own tag carries data-type are results — live SERPs interleave
// <div class="snippet noscript-hide"> blocks (AI answer, news) without
// it, and their internal links shadowed real results when not excluded.
func parseBrave(content string) []Result {
	starts := braveStartRe.FindAllStringIndex(content, -1)

	var results []Result
	for i, start := range starts {
		end := len(content)
		if i+1 < len(starts) {
			end = starts[i+1][0]
		}
		text := content[start[1]:end]

		link := braveLinkRe.FindStringSubmatch(text)
		title := braveTitleRe.FindStringSubmatch(text)
		if link == nil || title == nil {
			continue
		}
		name := collapseSpace(stripHTML(title[1]))
		if name == "" {
			continue
		}

		urlStr := wrapBraveLink(link[1])
		if urlStr == "" {
			continue
		}

		// Snippets are lazy-loaded client-side; the server-rendered block
		// rarely carries one, so leave it empty
		// rather than pairing against unrelated description divs.
		var snippet string
		if desc := braveDescRe.FindStringSubmatch(text); desc != nil {
			candidate := collapseSpace(stripHTML(desc[1]))
			if len(candidate) > 40 {
				snippet = candidate
			}
		}

		duplicate := false
		for _, r := range results {
			if r.URL == urlStr {
				duplicate = true
				break
			}
		}
		if !duplicate {
			results = append(results, Result{Title: name, URL: urlStr, Snippet: snippet})
		}
		if len(results) >= 10 {
			break
		}
	}
	return results
}

// wrapBraveLink normalises a result href: Brave wraps every page link in
// an opaque /go/v1/<token> redirect, so the wrapped link is the only page
// address the SERP carries. Absolute links to
// other sites pass through; anything else (account, settings, nav) is
// rejected with "".
func wrapBraveLink(href string) string {
	href = strings.ReplaceAll(href, "&amp;", "&")
	if strings.HasPrefix(href, "/go/") {
		return "https://search.brave.com" + href
	}
	if strings.HasPrefix(href, "https://") && !strings.Contains(href, "brave.com") {
		return href
	}
	return ""
}

// resolveBraveLinks replaces every /go/v1/<token> URL with the real
// destination parsed from Brave's interstitial page. Resolution failure
// keeps the wrapped link rather than dropping the result: a /go/v1 URL
// still opens correctly in a browser, so degrading is better than losing
// the hit. Tokens are resolved once and shared across duplicate results.
func resolveBraveLinks(ctx context.Context, client *http.Client, results []Result) {
	const resolveTimeout = 6 * time.Second
	cache := make(map[string]string)
	for i := range results {
		if !strings.Contains(results[i].URL, "/go/") {
			continue
		}
		dest, ok := cache[results[i].URL]
		if !ok {
			resolveCtx, cancel := context.WithTimeout(ctx, resolveTimeout)
			dest = unwrapBraveLink(resolveCtx, results[i].URL, client)
			cancel()
			cache[results[i].URL] = dest
		}
		results[i].URL = dest
	}
}

// unwrapBraveLink GETs the /go/v1 interstitial and returns the destination
// URL its <a class="destination"> anchor carries. On any failure — non-200,
// unreadable body, missing anchor — it returns the original wrapped link.
func unwrapBraveLink(ctx context.Context, wrapped string, client *http.Client) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wrapped, nil)
	if err != nil {
		return wrapped
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return wrapped
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wrapped
	}

	body, err := readLimited(resp.Body, 512*1024)
	if err != nil {
		return wrapped
	}

	m := braveDestRe.FindStringSubmatch(string(body))
	if m == nil {
		return wrapped
	}
	dest := m[1]
	if dest == "" {
		dest = m[2]
	}
	dest = strings.ReplaceAll(dest, "&amp;", "&")
	if !strings.HasPrefix(dest, "https://") {
		return wrapped
	}
	return dest
}
