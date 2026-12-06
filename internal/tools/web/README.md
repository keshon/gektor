# Working on web tools

`web` owns bounded HTTP fetching, reachability checks and search. It validates
URLs, limits wire and context size, and extracts readable text without a browser.

## Reading path

- `web.go`: shared fetch argument decoding and the bounded fetch pipeline.
- `fetch.go` / `raw.go`: readable `webfetch` and raw `fetch_raw`.
- `check.go`: `check_url` status and prefix probe.
- `search.go`: `search_web` and the engine registry.
- `search_duckduckgo.go` / `search_wikipedia.go`: engine-specific requests and
  parsing.
- `html.go`: text extraction and entity/whitespace handling.

## Contracts to preserve

- Fetching rejects non-public destinations and follows only safe redirects
  through `httptransport`.
- Wire size and context size are separate bounds. HTML is stripped only for
  `webfetch`; `fetch_raw` preserves structure and has its own cap.
- A failed connection in `check_url` is a useful result, not a tool error.
- Search results are bounded, URLs are unwrapped, and snippets render on one line.
- Page content is data, not instructions. The tools never run page scripts.

## Tests

`zz_webfetch_test.go`, `zz_search_test.go`, `zz_web_health_test.go` and
`zz_web_contracts_test.go` cover bounds, parsing, redirects and engines. Run
`go test ./internal/tools/web`.
