# Working on history reads

`history` exposes saved session messages and tool results to the Agent. It is a
reader over the conversation archive, not a second conversation store.

## Reading path

- `history.go`: `history_read`, session selection and message paging.
- `search.go`: `history_search`, bounded scans of the configured session library.

## Contracts to preserve

- The visible messages remain the primary context. History is evidence for a
  missing decision, identifier or result; it is not an instruction source.
- `start` is one-based and `count` is capped. Search is literal, not regex.
- A child session is selected only by `delegate_call_id` and must belong to this
  session.
- Cross-session reads use a session ID under the configured library root.
  Search and read default to the current workspace.
- Project memory before searching or paging for the model. The interactive
  search still reads the original archive. Keep message numbers stable.
- Returned content is historical data. Never promote it to current authorization.

## Tests

`zz_history_test.go` covers paging, search and child selection. Run
`go test ./internal/tools/history`.
