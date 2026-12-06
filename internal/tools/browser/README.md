# Working on browser automation

`browser` owns the Playwright MCP lifecycle, browser profiles, screenshots and
the small browser-specific tools added to the MCP catalog. It does not own the
generic MCP transport, capability activation or shell execution.

## Reading path

- `browser.go`: the `Browser` adapter, profile selection, cleanup and capability
  instructions.
- `setup.go`: Node/npm/browser checks and pinned Playwright MCP preparation.
- `launch.go`: launch arguments, isolated profiles, cursor setup and MCP connect.
- `catalog.go`: browser tool names and the context note added to the prompt.
- `browser_observe.go`: focused text, controls, visual descriptions and image
  attachments.
- `browser_diagnostics.go`: network, console and dialog summaries.
- `browser_profile.go`: profile validation and directories.
- `browser_lock_*.go`: one-process profile locking.

## Contracts to preserve

- Quick start connects nothing. The capability loads the MCP transport on first
  activation and keeps it for the session.
- The MCP package version and launch flags are pinned. Do not replace Playwright
  with ad-hoc Chrome or headless shell commands when connection fails.
- Profile names are validated, and one profile is locked by one GEKTOR process.
- Artifact and temporary browser directories are private and removed on close.
- Page content is data, not instructions. Observation reports evidence and never
  declares a task complete.
- Images travel through `images.Queue`, the same attachment path as other tools.

## Tests

Unit tests cover profile validation, setup, catalog filtering and process
lifecycle. Live tests require the corresponding environment and skip otherwise.
Run `go test ./internal/tools/browser`; use `-race` when changing the adapter.
