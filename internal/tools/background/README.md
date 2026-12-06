# Working on managed processes

`background` owns processes that outlive one tool call: servers, watchers and
finite commands that need polling or waiting. Each process has a manager-owned
ID, retained output and a session scope.

## Reading path

- `background.go`: the `Processes` manager, process state, start, notifications
  and stop.
- `start.go`: `start_background` and `start_program`, plus the shared launch and
  settle path.
- `check.go`: cursor-based output reads.
- `wait.go`: bounded waiting followed by a normal check.
- `stop.go`: ownership-checked termination.
- `background_inspect.go`: the copied `Process` view and `List`.

## Contracts to preserve

- IDs come from the manager. Never infer an ID from a command name or kill by
  application name.
- Output reads are session-scoped and cursor-based. A gap from buffer eviction
  must stay explicit in the result.
- A launch waits briefly for immediate failure, then reports both status and
  output. The process context is deliberately detached from the tool call.
- Adoption failure is non-fatal: an already-running or racing process keeps its
  manual `BeforeStart`/`Start`/`AfterStart` path instead of becoming invisible.
- Stop waits for reaping so a workspace is not left undeletable by an open file.

## Tests

`zz_background_test.go`, `zz_process_test.go` and `zz_program_test.go` cover the
manager, lifecycle and native process paths. Run
`go test ./internal/tools/background`; use `-race` when changing shared state.
