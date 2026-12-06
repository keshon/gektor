# Working on user questions

`askuser` owns the one tool that pauses a run for a consequential clarification.
It carries the question only; the frontend decides how to ask and read the answer.

## Reading path

- `askuser.go`: the `Tool` contract, input schema and the `AskFn` seam.

## Contracts to preserve

- The tool is `Exclusive`: the whole process waits, so it must never run beside
  another tool call.
- It is not available to subagents. A delegated task must be fully specified
  before it starts, and concurrent children sharing one input channel would race.
- `AskFn` is the only I/O seam. Tests and other frontends can replace it without
  changing the tool contract.

## Tests

`zz_askuser_test.go` covers argument validation and the result shape. Run
`go test ./internal/tools/askuser` from the repository root.
