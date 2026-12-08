# Working on extension adapters

`extension` owns capability discovery and activation, and adapts MCP servers and
executable packs into Agent tools. Concrete capability features remain in their
feature packages.

## Reading path

- `extension.go`: a launch-owned adapter source: discovery, connection, status,
  close and cached tool names.
- `capabilities.go`: one session's activation catalog, save/restore and unload.
- `capability_tools.go`: `discover_capabilities` and `enable_capability`.
- `capability_call.go`: schema inspection and routing for `call_capability`.
- `capability_config.go`: saved configuration types and validation.
- `capability_build.go`: builds adapters from validated configuration.
- `capability_id.go`: capability IDs and bounded tool names.
- `catalog.go`: native package publication, validation, previews and catalog
  projections.
- `native.go`: native packages bound to one agent's concrete tools.
- `mcp.go`, `mcp_http.go`, `mcp_tool.go`: transports, credential checks and remote
  tool adaptation.
- `executable.go`: one JSON request/response per native process.
- `mcp_files.go`, `mcp_flag.go`, `credentials.go`, `browser_artifacts.go`:
  supporting file, flag, credential and browser-result adapters.
- `context_reuse.go`: shortens repeated built-in workflow guidance in history.

## Contracts to preserve

- Discovery never executes a requested tool action. Activation publishes tools;
  only a later tool call performs work.
- Lazy tools stay in the execution registry. The fixed dispatcher resolves
  their calls before the agent applies schema validation and permissions.
- An adapter source is launch-owned; activation state is session-owned. Do not
  share concrete tool instances between agents.
- Saved catalogs reconnect only when used, and a changed schema or configuration
  invalidates the saved fingerprint instead of silently switching tools.
- Main-only sources stay out of child discovery, activation and restore.
- MCP calls check the saved server binding and credential version before every
  transport use. Credential values are redacted from results.
- Executable arguments are JSON, never shell source or command-line flags.
- Remote definitions are validated, named deterministically and attached through
  the shared `images.Queue`.

## Tests

The package has focused tests for configuration, MCP transport and lifecycle,
executable packs, context reuse and browser artifacts. Run
`go test ./internal/tools/extension`; use `-race` when changing activation or
cached adapter state.
