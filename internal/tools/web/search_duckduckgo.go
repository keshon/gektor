package web

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// ddgAttempts bounds retries on the bot challenge. Challenges are usually
// transient (IP + request rate), so a short pause with jitter often clears
// them without an operator-side proxy.
const ddgAttempts = 3

func searchDuckDuckGo(ctx context.Context, query string) ([]Result, error) {
	var content string
	for attempt := range ddgAttempts {
		var err error

		content, err = fetchDDGPage(ctx, query)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(content, `data-testid="anomaly-modal"`) {
			break
		}

		if attempt < ddgAttempts-1 {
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
	}
	if strings.Contains(content, `data-testid="anomaly-modal"`) {
		return nil, fmt.Errorf("DuckDuckGo returned a bot challenge after %d attempts", ddgAttempts)
	}
	return parseDuckDuckGo(content), nil
}

func fetchDDGPage(ctx context.Context, query string) (string, error) {
	searchURL := "https://duckduckgo.com/html/?q=" + url.QueryEscape(query)
	fetchArgs, err := json.Marshal(map[string]string{"url": searchURL})
	if err != nil {
		return "", fmt.Errorf("encoding search url: %w", err)
	}
	return (Raw{}).Run(ctx, fetchArgs)
}

// parseDuckDuckGo parses the duckduckgo.com/html/ endpoint. Its real
// structure (verified 2026-10): result links are
// <a class="result__a" href="//duckduckgo.com/l/?uddg=<real-url>...>,
// snippets are <a class="result__snippet">. The /l/ wrapper must be
// unwrapped, not filtered — dropping duckduckgo.com links drops every
// result, which is how this parser shipped returning nothing live.
func parseDuckDuckGo(content string) []Result {
	linkRe := regexp.MustCompile(`<a[^>]+class="result__a"[^>]+href="([^"]+)"[^>]*>(.*?)</a>`)
	snipRe := regexp.MustCompile(`<a[^>]+class="result__snippet"[^>]*>(.*?)</a>`)

	linkMatches := linkRe.FindAllStringSubmatch(content, -1)
	snipMatches := snipRe.FindAllStringSubmatch(content, -1)

	var results []Result
	for i, m := range linkMatches {
		urlStr := unwrapDDGLink(m[1])
		if urlStr == "" {
			continue
		}
		// stripHTML emits a newline at every tag boundary, so inline
		// markup ("Title <b>1</b>") comes out multiline — collapse to
		// one line for result display.
		title := collapseSpace(stripHTML(m[2]))
		if title == "" {
			continue
		}
		var snippet string
		if i < len(snipMatches) {
			snippet = collapseSpace(stripHTML(snipMatches[i][1]))
		}
		duplicate := false
		for _, r := range results {
			if r.URL == urlStr {
				duplicate = true
				break
			}
		}
		if !duplicate {
			results = append(results, Result{Title: title, URL: urlStr, Snippet: snippet})
		}
		if len(results) >= 10 {
			break
		}
	}

	return results
}

// unwrapDDGLink resolves a result href to the target URL: /l/?uddg=...
// wrappers decode to the real page, bare http(s) links pass through,
// anything else (internal DDG pages, nav) is rejected with "".
func unwrapDDGLink(href string) string {
	href = strings.ReplaceAll(href, "&amp;", "&")
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	if !strings.HasPrefix(href, "http") {
		return ""
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if strings.Contains(u.Host, "duckduckgo.com") {
		real := u.Query().Get("uddg")
		if real == "" || (!strings.HasPrefix(real, "http://") && !strings.HasPrefix(real, "https://")) {
			return ""
		}
		return real
	}
	return href
}
