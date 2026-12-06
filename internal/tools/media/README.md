# Working on media tools

`media` adapts media capability operations to the Agent tool contract. Media
processing and provider choice belong to `internal/capabilities/media`.

## Reading path

- `media.go`: the thin `Operation` adapter and read-only/exclusive mode choice.

## Contracts to preserve

- Tool names and schemas come from the media contract. Do not rename them here.
- Read-only media operations are concurrent; mutating ones are exclusive.
- The adapter does not call applications, providers or the network directly.

## Tests

Integration coverage lives in `internal/tools/zz_media_integration_test.go` and
the capability package. Run `go test ./internal/tools/...` after changing media
tool metadata.
