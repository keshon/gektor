# Working on finite execution tools

`run` exposes finite shell and native-program execution. It adds tool schemas and
workspace resolution on top of the shared `command` package; it does not manage
long-running processes.

## Reading path

- `run.go`: `run_shell` and `run_program`, argument validation and workspace
  working-directory resolution.

## Contracts to preserve

- Both tools wait for exit. Servers and watchers belong to
  `internal/tools/background`.
- `run_shell` runs complete platform shell source; `run_program` passes a literal
  argv and never invokes a shell.
- Commands are exclusive: they can mutate files, hold locks or depend on order.
- Non-zero exit is reported as a normal result with the exit code and bounded
  output; interruption and timeout remain errors.
- Working directories are workspace-relative and resolved before start.

## Tests

`zz_shell_test.go`, `zz_program_test.go`, `zz_process_test.go`,
`zz_stream_test.go` and `zz_timeout_test.go` cover execution boundaries. Run
`go test ./internal/tools/run`; use `-race` when changing streaming.
