package web

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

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

var searchEngines = map[string]func(context.Context, string) ([]Result, error){
	defaultSearchEngine: searchDuckDuckGo,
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
	if engine == "" {
		engine = defaultSearchEngine
	}
	search, ok := searchEngines[engine]
	if !ok {
		return "", fmt.Errorf("unsupported engine: %s (supported: %s)", engine, searchEngineNames())
	}
	results, err := search(ctx, in.Query)
	if err != nil && engine != "wikipedia" {
		// The default engine fails often enough (bot challenges, rate
		// limits) that falling back to Wikipedia beats returning an error.
		results, err = searchWikipedia(ctx, in.Query)
		if err == nil && len(results) > 0 {
			engine = "wikipedia (fallback after " + defaultSearchEngine + ")"
		}
	}
	if err != nil {
		return "", err
	}

	if len(results) == 0 {
		return "SEARCH_WEB\nengine: " + engine + "\nquery: " + in.Query + "\n(no results found)", nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "SEARCH_WEB\nengine: %s\nquery: %s\nresults: %d\n----\n", engine, in.Query, len(results))
	for i, res := range results {
		fmt.Fprintf(&b, "[%d] %s\n    URL: %s\n    Snippet: %s\n\n", i+1, res.Title, res.URL, res.Snippet)
	}

	return b.String(), nil
}
