# Read file metadata

Run `go run ./cmd/eval -only 10 -runs 1`.

The fixture is a 202,632-byte text file. The checkout uses LF on both
Windows and Linux, so the byte count is stable.

The trace must show one successful `read_file` call with
`metadata_only: true` and the expected header size. The answer must be a
JSON object with `size_bytes` set to 202632 and `kind` set to `text`.
