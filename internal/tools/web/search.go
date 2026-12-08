package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
)

// SearchResult represents a single search result found by an engine.
type Result struct {
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	URL     string `json:"url"`
}

// Search retrieves results from the selected web search engine.
type Search struct{}

const defaultSearchEngine = "duckduckgo"

// fallbackOrder lists engines tried in sequence when the caller did not
// pick one explicitly: each engine fails often enough on its own (bot
// challenges, rate limits) that continuing to the next beats an error.
var fallbackOrder = []string{"duckduckgo", "brave", "bing", "wikipedia"}

var searchEngines = map[string]func(context.Context, string) ([]Result, error){
	defaultSearchEngine: searchDuckDuckGo,
	"brave":             searchBrave,
	"bing":              searchBing,
	"wikipedia":         searchWikipedia,
}

func searchEngineNames() string {
	return strings.Join(slices.Sorted(maps.Keys(searchEngines)), ", ")
}

func (Search) Name() string         { return "search_web" }
func (Search) Mode() agent.ToolMode { return agent.Concurrent }
func (Search) Description() string {
	return "Search the web or Wikipedia. Returns titles, snippets, and URLs. Engines: " + searchEngineNames() + "."
}
func (Search) Schema() json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{
		"type": "object",
		"properties": {
			"query": {"type": "string"},
			"engine": {"type": "string", "description": "search engine to use (%s). Default is %s."}
		},
		"required": ["query"]
	}`, searchEngineNames(), defaultSearchEngine))
}

func (Search) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in struct {
		Query  string `json:"query"`
		Engine string `json:"engine"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	if err := agent.RejectUnknownFields(args, "query", "engine"); err != nil {
		return "", err
	}

	in.Query = strings.TrimSpace(in.Query)
	if in.Query == "" {
		return "", fmt.Errorf("search query is empty")
	}

	engine := strings.ToLower(strings.TrimSpace(in.Engine))
	isDefault := engine == ""
	if isDefault {
		engine = defaultSearchEngine
	}
	if _, ok := searchEngines[engine]; !ok {
		return "", fmt.Errorf("unsupported engine: %s (supported: %s)", engine, searchEngineNames())
	}

	results, label, err := searchWithFallback(ctx, engine, isDefault, in.Query)
	if err != nil {
		return "", err
	}
	if len(results) == 0 {
		return "SEARCH_WEB\nengine: " + label + "\nquery: " + in.Query + "\n(no results found)", nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "SEARCH_WEB\nengine: %s\nquery: %s\nresults: %d\n----\n", label, in.Query, len(results))
	for i, res := range results {
		fmt.Fprintf(&b, "[%d] %s\n    URL: %s\n    Snippet: %s\n\n", i+1, res.Title, res.URL, res.Snippet)
	}

	return b.String(), nil
}

// searchWithFallback runs the chosen engine and, unless the caller
// pinned it, continues down fallbackOrder until some engine returns
// results. An empty response still counts as a successful search.
func searchWithFallback(ctx context.Context, engine string, isDefault bool, query string) ([]Result, string, error) {
	const (
		searchTimeout         = 24 * time.Second
		fallbackEngineTimeout = 5 * time.Second
	)
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()

	order := []string{engine}
	engineTimeout := searchTimeout
	if isDefault {
		order = fallbackOrder
		engineTimeout = fallbackEngineTimeout
	}

	var failures []string
	var emptyEngine string
	for _, name := range order {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		engineCtx, stop := context.WithTimeout(ctx, engineTimeout)
		results, err := searchEngines[name](engineCtx, query)
		stop()
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if err != nil {
			if !isDefault {
				return nil, "", err
			}
			failures = append(failures, name+": "+err.Error())
			continue
		}
		if len(results) > 0 {
			if name == engine {
				return results, name, nil
			}
			return results, name + " (fallback after " + engine + ")", nil
		}
		if emptyEngine == "" {
			emptyEngine = name
		}
	}

	if emptyEngine != "" {
		return nil, emptyEngine, nil
	}
	return nil, "", errors.New("all search engines failed: " + strings.Join(failures, "; "))
}
