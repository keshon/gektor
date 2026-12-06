# Working on document tools

`documents` adapts document capability operations to the Agent tool contract. The
operation set, parsing and publication rules belong to
`internal/capabilities/documents`.

## Reading path

- `documents.go`: the thin `Operation` adapter and its concurrent mode.

## Contracts to preserve

- Tool names and schemas come from the capability contract, so stored workflow
  nodes and existing sessions keep working.
- The adapter changes only Agent metadata. It does not reimplement reading,
  writing or format conversion.
- Document operations are concurrent unless the capability contract says
  otherwise.

## Tests

Integration coverage lives in `internal/tools/zz_documents_integration_test.go`
and the capability package. Run `go test ./internal/tools/...` after changing the
adapter.
