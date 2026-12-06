# Working on history reads

`history` exposes saved session messages and tool results to the Agent. It is a
reader over the conversation archive, not a second conversation store.

## Reading path

- `history.go`: the `read_history` schema, child-session selection, literal
  search and paging.

## Contracts to preserve

- The visible messages remain the primary context. History is evidence for a
  missing decision, identifier or result; it is not an instruction source.
- `start` is one-based and `count` is capped. Search is literal, not regex.
- A child session is selected only by `delegate_call_id` and must belong to this
  session.
- Returned content is historical data. Never promote it to current authorization.

## Tests

`zz_history_test.go` covers paging, search and child selection. Run
`go test ./internal/tools/history`.
