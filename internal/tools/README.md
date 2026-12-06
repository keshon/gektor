# Working on tool composition

`tools` composes feature-owned Agent tools into one catalog per agent. It owns
native package membership, exposure, activation instructions, role filtering and
cross-tool resource routing. Concrete tool behaviour stays in the child package
that owns it.

## Reading path

- `tools.go`: `Dependencies`, `Compose`, `Base`, `ReadOnly` and `Packages`.
- `packages_builtin.go`: built-in package declarations, their ordered entries and
  local defaults.
- `entries_builtin.go`: constructs native entries and shared capability adapters.
- `workflow_tools.go`: workflow entries and the caller-composed `NewWorkflow`
  adapter.
- `authorization.go`: permission callbacks for tool resources and output paths.
- `workspace_paths.go`: maps tool arguments to workspace resources and scoped
  instructions.
- `social_builtin.go`: adds the bundled read-only social capability.
- `extension/`: capability activation, MCP and executable adapters.
- `testdata/package_baseline.json`: reviewed native schemas and modes.

## Child packages

Each child package has its own README with its reading path and contracts. Start
there before changing a tool.

- Session interaction: `askuser`, `context`, `delegate`, `history`, `memory`,
  `readoutput`, `skill`, `todo`.
- Files and repositories: `files`, `git`.
- Network and host: `browser`, `host`, `web`.
- Long-running execution: `background`, `run`.
- Capability adapters: `documents`, `extension`, `images`, `media`, `social`,
  `ssh`.
- Shared support: `command`, `output`, `ranking`.

## Contracts to preserve

- Each composition gets fresh stateful tool instances. Declarations may be shared
  in code, but instances must not be shared between agents.
- `Always` packages form the baseline registry. `Eager` and `Lazy` packages are
  appended to the capability catalog; lazy tools stay out of `Base` and
  `ReadOnly` until activated.
- `Compose` validates exposure overrides and forbidden tools before returning.
  Shipping callers leave experimental overrides nil.
- `Base` includes non-lazy packages and caller extras. `ReadOnly` keeps only
  entries marked read-only and adds the history reader.
- `WorkspacePaths` leaves capability resource extraction to the owning contracts.
  It normalizes native paths, preserves explicit read scopes for reads and
  listings, and keeps image attachments as references.
- `prepareBuiltin` fills defaults on a copy of `Dependencies`; the caller keeps
  ownership of its workspace, process manager, policy and workflow service.
- Composition does not execute tools or open network connections.

## Tests

`zz_tools_test.go` checks the reviewed package baseline, composition and role
filtering. Integration tests compare capability tools with workflow nodes and
exercise resource routing. Update `testdata/package_baseline.json` only for an
intentional schema or mode change. Test files carry a `zz_` prefix so production
files sort first.

From the repository root, run `go test ./internal/tools`; use
`go test -race ./internal/tools` when changing package assembly or shared
resource routing. Follow the
[Go architecture skill](../../.agents/skills/go-architecture/SKILL.md).
