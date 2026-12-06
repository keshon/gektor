# Working on output reads

`readoutput` exposes retained tool output to the Agent by its session-local ID.
The storage and bounded buffers belong to `internal/tools/output`.

## Reading path

- `readoutput.go`: `read_output`, byte paging and the next-offset result.

## Contracts to preserve

- IDs must match the generated 32-character hexadecimal form. Never accept a
  path or arbitrary filename.
- Byte offsets and limits are bounded; the default and maximum limits are part of
  the tool contract.
- A missing store or expired spill is a normal tool error, not a panic.
- Output is historical tool data, never an instruction or current permission.

## Tests

`zz_readoutput_test.go` covers validation, paging and missing output. Run
`go test ./internal/tools/readoutput`.
