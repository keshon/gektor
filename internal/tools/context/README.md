# Working on request inspection

`context` exposes the model request built for the current call. It is a read-only
view for the Agent, not access to backend internals or another session.

## Reading path

- `context.go`: the tool schema and the switch over overview, instructions,
  tools, skills and revisions.

## Contracts to preserve

- The inspection object comes from `agent.InspectionFrom(ctx)`. A missing
  request is an error, never an empty successful result.
- Paging is bounded: character offsets for instruction text, item offsets for
  lists.
- The tool is concurrent and read-only; it never mutates the request.

## Tests

`zz_context_test.go` covers views and pagination. Run
`go test ./internal/tools/context`.
