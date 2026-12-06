package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

func searchDuckDuckGo(ctx context.Context, query string) ([]Result, error) {
	searchURL := "https://duckduckgo.com/html/?q=" + url.QueryEscape(query)
	fetchArgs, _ := json.Marshal(map[string]string{"url": searchURL})
	content, err := (Raw{}).Run(ctx, fetchArgs)
	if err != nil {
		return nil, err
	}
	if strings.Contains(content, `data-testid="anomaly-modal"`) {
		return nil, fmt.Errorf("DuckDuckGo returned a bot challenge")
	}
	return parseDuckDuckGo(content), nil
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
