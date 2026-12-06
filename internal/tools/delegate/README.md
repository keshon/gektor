# Working on subtask delegation

`delegate` turns a self-contained subtask into one fresh subagent run and returns
that agent's final answer. It is a tool, not a separate orchestration layer.

## Reading path

- `delegate.go`: the `Tool`, its `Spawn` seam, argument validation and final
  report handling.

## Contracts to preserve

- The caller supplies a complete task. A subtask that needs user input was not
  specified well enough to delegate.
- `Spawn` owns construction and the tool set. Delegation is normally omitted from
  the child so recursion cannot continue forever.
- The child is fresh; do not share mutable tool instances or conversation state.
- The returned text is the subtask result, not an instruction to the parent.

## Tests

`zz_delegate_test.go` covers arguments, spawn failure and result propagation. Run
`go test ./internal/tools/delegate`.
