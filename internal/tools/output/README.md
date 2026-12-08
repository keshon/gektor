# Working on retained output

`output` owns bounded capture buffers, session-scoped retained logs and compact
JSON formatting. It stores tool output; it is not the Agent tool that reads it
back (`readoutput`).

## Reading path

- `output.go`: `Store`, spill IDs, session limits and context lookup.
- `search.go`: bounded matching excerpts from retained logs.
- `buffer.go`: the concurrency-safe head/tail buffer and cursor reads.
- `format.go`: middle truncation and structured JSON reduction.

## Contracts to preserve

- Capture is bounded in memory and on disk: per-file and per-session limits are
  enforced before a spill can exhaust storage. A directory lock serializes
  reservations across stores, and each open writer holds its own reservation.
- A buffer is safe for a running process to write while another tool reads it.
- Cursor reads are explicit about eviction gaps and never split an unfinished
  UTF-8 rune in a live stream.
- Spill IDs are session-local and validated before a file is opened.
- Reduction keeps whole JSON values and says what it dropped; it never leaves a
  half-parsed structure.

## Tests

`zz_buffer_test.go`, `zz_format_test.go` and `zz_output_test.go` cover bounds,
cursors, spill lifetime and reductions. Run
`go test ./internal/tools/output`; use `-race` when changing buffer reads.
