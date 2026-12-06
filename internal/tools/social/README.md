# Working on social tools

`social` adapts social capability operations to Agent tool names and modes. The
reader, page operations and authorization resources belong to
`internal/capabilities/social`.

## Reading path

- `social.go`: the bundled read-only operation and page-operation adapter.

## Contracts to preserve

- Keep the existing Agent name for the bundled operation so stored capability
  activations remain usable.
- Page operations expose the same reader and authorization resources as workflow
  nodes.
- The adapter is concurrent and does not duplicate the capability's parsing or
  network behavior.

## Tests

`zz_social_operation_test.go` covers names and tool metadata. Run
`go test ./internal/tools/social`.
