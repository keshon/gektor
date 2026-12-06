# Working on SSH tools

`ssh` adapts SSH capability operations and exposes connection metadata. It does
not resolve secrets or implement the SSH transport.

## Reading path

- `ssh.go`: the operation adapter and `ssh_connections`.

## Contracts to preserve

- Connection listing exposes names, endpoints, revisions and revocation state,
  never secret values.
- A revoked connection cannot run. Operations remain exclusive.
- Tool names and schemas come from the SSH contract so stored activations remain
  valid.
- `ssh_connections` is read-only and concurrent.

## Tests

`zz_ssh_test.go` covers metadata and operation modes. Run
`go test ./internal/tools/ssh`.
