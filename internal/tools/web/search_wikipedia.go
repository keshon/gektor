package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/keshon/gektor/internal/httptransport"
)

func searchWikipedia(ctx context.Context, query string) ([]Result, error) {
	return queryWikipedia(ctx, query, httptransport.NetworkClient(false))
}

func queryWikipedia(ctx context.Context, query string, client *http.Client) ([]Result, error) {
	const base = "https://en.wikipedia.org"
	params := url.Values{
		"action": {"query"}, "list": {"search"}, "format": {"json"}, "formatversion": {"2"},
		"srsearch": {query}, "srlimit": {"10"}, "srprop": {"snippet"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/w/api.php?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Gektor/1.0 (https://github.com/keshon/gektor)")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request Wikipedia: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Wikipedia search returned HTTP %d", resp.StatusCode)
	}

	const maxResponse = 256 * 1024
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("read Wikipedia search: %w", err)
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("Wikipedia search response exceeds 256 KiB")
	}
	var response struct {
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
		Query *struct {
			Search []struct {
				PageID  int    `json:"pageid"`
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
			} `json:"search"`
		} `json:"query"`
	}
	err = json.Unmarshal(body, &response)
	if err != nil {
		return nil, fmt.Errorf("decode Wikipedia search: %w", err)
	}
	if response.Error != nil {
		return nil, fmt.Errorf("Wikipedia search API error: %q", response.Error.Code)
	}
	if response.Query == nil {
		return nil, fmt.Errorf("Wikipedia search response is missing results")
	}

	var results []Result
	for _, page := range response.Query.Search {
		if page.PageID <= 0 || strings.TrimSpace(page.Title) == "" {
			continue
		}
		results = append(results, Result{
			Title: collapseSpace(page.Title), Snippet: collapseSpace(stripHTML(page.Snippet)),
			URL: fmt.Sprintf("%s/?curid=%d", base, page.PageID),
		})
		if len(results) == 10 {
			break
		}
	}
	return results, nil
}
