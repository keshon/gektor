# Working on subtask delegation

`delegate` turns a self-contained subtask into one fresh subagent run and returns
that agent's final answer. It is a tool, not a separate orchestration layer.

## Reading path

- `delegate.go`: the `Tool`, its `Spawn` seam, argument validation and final
  report handling.

## Contracts to preserve

- Both delegate modes receive the latest operator request and the assigned task.
  The caller supplies earlier constraints and any required context. A subtask that needs user input was not
  specified well enough to delegate.
- `Spawn` owns construction and the tool set. Delegation is normally omitted from
  the child so recursion cannot continue forever.
- The child is fresh; do not share mutable tool instances or conversation state.
- The returned text is the subtask result, not an instruction to the parent.

## Tests

`zz_delegate_test.go` covers arguments, spawn failure and result propagation. Run
`go test ./internal/tools/delegate`.
