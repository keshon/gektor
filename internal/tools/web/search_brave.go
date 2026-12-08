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

// Brave rate-limits aggressively (429 per IP); a short pause with jitter
// usually clears it (verified live 2026-12-08), so retry briefly before
// falling through to the next engine.
const braveAttempts = 3

func searchBrave(ctx context.Context, query string) ([]Result, error) {
	client := httptransport.Client(false, braveTransport)

	var content string
	var lastErr error
	for attempt := range braveAttempts {
		content, lastErr = fetchBravePage(ctx, client, query)
		if lastErr == nil && strings.Contains(content, "search-snippet-title") {
			return parseBrave(content), nil
		}

		if attempt == braveAttempts-1 {
			break
		}
		if ctx.Err() != nil {
			break
		}
		pause := time.Duration(500*(attempt+1)) * time.Millisecond
		pause += time.Duration(rand.Int63n(int64(300 * time.Millisecond)))
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return parseBrave(content), nil
}

func fetchBravePage(ctx context.Context, client *http.Client, query string) (string, error) {
	searchURL := "https://search.brave.com/search?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, searchURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("request Brave: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Brave search returned HTTP %d", resp.StatusCode)
	}

	const maxResponse = 2 * 1024 * 1024
	body, err := readLimited(resp.Body, maxResponse)
	if err != nil {
		return "", fmt.Errorf("read Brave search: %w", err)
	}
	return string(body), nil
}

// parseBrave walks the result blocks of the server-rendered SERP:
// each is <div class="snippet ... data-type="web"> containing one anchor
// with the page link and title plus a description div. Snippets are read
// per block, not by index: the SERP mixes AI-answer and news blocks into
// the same description class, and positional pairing dropped real
// snippets live (verified 2026-12-08).
var (
	braveStartRe = regexp.MustCompile(`<div class="snippet(?: [^"]*)?"[^>]*\bdata-type="web"`)
	braveLinkRe  = regexp.MustCompile(`<a[^>]+href="([^"]+)"`)
	braveTitleRe = regexp.MustCompile(`<div class="title[^"]*"[^>]*>(.*?)</div>`)
	braveDescRe  = regexp.MustCompile(`(?s)<div class="description[^"]*"[^>]*>(.*?)</div>`)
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

		urlStr := unwrapBraveLink(link[1])
		if urlStr == "" {
			continue
		}

		// Snippets are lazy-loaded client-side; the server-rendered block
		// rarely carries one (verified live 2026-12-08), so leave it empty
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

// unwrapBraveLink resolves a result href: Brave wraps every page link in
// an opaque /go/v1/<token> redirect, so the wrapped link is the only page
// address the SERP carries (verified live 2026-12-08). Absolute links to
// other sites pass through; anything else (account, settings, nav) is
// rejected with "".
func unwrapBraveLink(href string) string {
	href = strings.ReplaceAll(href, "&amp;", "&")
	if strings.HasPrefix(href, "/go/") {
		return "https://search.brave.com" + href
	}
	if strings.HasPrefix(href, "https://") && !strings.Contains(href, "brave.com") {
		return href
	}
	return ""
}
