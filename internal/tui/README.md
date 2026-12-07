# Working on the TUI

The `tui` package coordinates two peer screens: Agent and Workflow.
Use the [Go style skill](../../.agents/skills/go-style/SKILL.md) when
changing their implementation or boundaries.

## Ownership

- **`tui` (this directory):** terminal lifetime, screen selection, application
  settings transactions, shared overlay lifecycle, quit/relaunch policy, and
  final composition.
- **`agent`:** conversation, composer, sessions, tool inspector, approval gates,
  and Agent execution.
- **`workflow`:** recipe editing, graph and inspector, scheduling, and Workflow
  execution.
- **`screen`:** shared control state, menus, overlays, layout, and composition.
  The parent owns the `screen.Controls` instance; features supply their actions
  and presentation data.
- **`settings`:** reusable settings editors and installation preference
  persistence. Application decisions about applying settings stay in `tui`.
- **`components`:** reusable terminal controls and layouts, with their own local
  state and interaction.
  `components/markdown` parses Markdown and renders terminal rows with explicit
  caller-owned styles. It has no application state, theme globals or I/O.
- **`clipboard`:** desktop image acquisition and bounded PNG/DIB normalization
  for user-requested attachments, including platform-specific clipboard access.

Agent and Workflow do not import each other. Coordinate cross-screen behavior
through the parent. Share behavior when its semantics agree; equivalent screen
responsibilities have matching file names, without requiring identical APIs.

## Reading path

1. Start at [`tui.go`](tui.go) (`Run`) and [`model.go`](model.go)
   (`newModel`) for terminal lifetime and construction.
2. Follow [`update.go`](update.go) for message and input routing, then
   [`controls.go`](controls.go) and [`presentation.go`](presentation.go) for
   shared controls and final composition.
3. Start each screen at [`agent/agent.go`](agent/agent.go) or
   [`workflow/workflow.go`](workflow/workflow.go). Both keep `Model`, `Config`,
   construction, `Init`, and `Close` together. `api.go` exposes the screen's
   operations to the application shell.
   Follow `update.go`, `keys.go`, or `mouse.go` for the interaction being changed.
   `presentation.go` supplies shared-control data; `view.go` renders local content.
   Continue into the feature file that owns the operation.
4. For application configuration, follow [`preferences.go`](preferences.go),
   [`appearance.go`](appearance.go), and [`relaunch.go`](relaunch.go).

## Contracts to preserve

- Hidden screens may receive asynchronous results. Keyboard, paste, and pointer
  input follow the parent's active-screen, overlay, and approval-gate routing.
  A delayed result must not take over another screen's input or overlays.
- The parent owns shared overlays and restores their focus owner on close.
  Screen-local behavior stays with the screen that supplies the operation.
- Settings is available in both modes. Appearance applies immediately;
  model settings affect subsequent requests, and identity/instructions affect
  subsequent Agent turns. Existing history and explicit recipe node settings
  are not rewritten.
- Service-changing settings require both screens to be idle. Relaunch preserves
  conversation history and drafts; retained unsaved Workflow work blocks it.
  Appearance does not require relaunch. When a saved session belongs to another
  workspace, Agent sends its retained state to the parent. The parent applies
  relaunch policy and builds the launch payload without reassigning that session.
- Agent sessions publish through `agent.sessionEventQueue`, an `events.Sink`
  over the existing screen queue. The screen owns its cancellation; closing a
  screen must release blocked publishers without closing a caller-owned queue.
- Trace startup, completion, cancellation, and close together when changing
  execution or lifetime ownership.
- Agent `Close` cancels event publication before joining its workers. Commands
  admitted after shutdown do no work; commands discarded by Bubble Tea do not
  leave pending worker counts.
- Packed tool badges retain independent inspection targets. Per-line and
  expanded tools remain separate presentation choices; rendering never changes
  the recorded call or its output.

## Tests and verification

Keep local tests beside their screen or component. Root tests exercise application
composition: navigation, shared controls, settings, relaunch, and lifecycle.
`zz_workflow_integration_test.go` belongs here because it tests the assembled parent.
Use production constructors and controls in fixtures; finish asynchronous work
before cleanup. Optional rendered previews live in `zz_previews_test.go`.
`agent/zz_chat_preview_test.go` covers conversation, streaming, failure, diff,
long-history and packed-badge views in light/dark themes at three terminal sizes.
Set `GEKTOR_TUI_PREVIEW_DIR` to export their ANSI frames.

Run from the repository root, choosing checks appropriate to the change:

```sh
go test ./internal/tui/... ./pkg/tui/...
go test -race ./internal/tui/... ./pkg/tui/...
go vet ./cmd/... ./internal/... ./pkg/tui/...
go build ./cmd/... ./internal/... ./pkg/tui/...
go run scripts/check-tui-package.go
```

For interaction and layout contracts, see [Terminal architecture](../../docs/development/tui.md).
