# Working on command execution

`command` is the shared bounded-execution layer for tools that run a shell or a
native program. It resolves the platform shell, starts process groups, enforces
timeouts, retains bounded output and formats a result.

## Reading path

- `command.go`: `Execute`, output capture and the common start path.
- `result.go`: timeout parsing, `Result` formatting and the default timeout.
- `native.go`: direct program execution and start diagnostics.
- `shell_unix.go` / `shell_windows.go`: the one platform shell choice.

## Contracts to preserve

- Callers get one bounded result; never stream raw unbounded output into context.
- Timeout values are validated by `Timeout`; the default is two minutes.
- Native programs are started with literal argument vectors, never by
  interpolating arguments into shell source.
- Process-group startup belongs to `internal/process`. Do not duplicate its
  signal or cancellation policy here.
- Shell selection is process-wide and consistent with the description shown to
  the model.

## Tests

`zz_command_test.go`, `zz_result_test.go` and `zz_native_test.go` cover parsing,
execution and diagnostics; Windows-specific cases are build-tagged. Run
`go test ./internal/tools/command`.
