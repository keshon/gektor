package web

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/keshon/gektor/internal/httptransport"
)

func readLimited(r io.Reader, maxBytes int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBytes)
	}
	return body, nil
}

// bingTransport overrides the HTTP transport when non-nil, mirroring
// fetchRawTransport: tests serve canned bodies without dialing.
var bingTransport http.RoundTripper

// Bing serves a clean RSS endpoint alongside its HTML SERP; no bot
// challenge was observed on it (verified live 2026-12-08). The HTML page
// is mostly inline script, so RSS is the stable parse target.
func searchBing(ctx context.Context, query string) ([]Result, error) {
	return queryBing(ctx, query, httptransport.Client(false, bingTransport))
}

func queryBing(ctx context.Context, query string, client *http.Client) ([]Result, error) {
	params := url.Values{"q": {query}, "format": {"rss"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.bing.com/search?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request Bing: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Bing search returned HTTP %d", resp.StatusCode)
	}

	const maxResponse = 512 * 1024
	body, err := readLimited(resp.Body, maxResponse)
	if err != nil {
		return nil, err
	}

	var feed struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			Description string `xml:"description"`
		} `xml:"channel>item"`
	}
	err = xml.Unmarshal(body, &feed)
	if err != nil {
		return nil, fmt.Errorf("decode Bing RSS: %w", err)
	}

	var results []Result
	for _, item := range feed.Items {
		if item.Link == "" || collapseSpace(item.Title) == "" {
			continue
		}
		results = append(results, Result{
			Title:   collapseSpace(item.Title),
			Snippet: collapseSpace(stripHTML(item.Description)),
			URL:     item.Link,
		})
		if len(results) == 10 {
			break
		}
	}
	return results, nil
}
