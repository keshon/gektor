# Working on media

`media` shares YouTube, FFmpeg and yt-dlp operations between Agent tools and
workflow nodes. It owns validation, staging, bounded execution and publishing;
callers authorize workspace paths and choose the operation.

## Reading path

- `media.go`: `Service`, request types, `RunVideo` and `RunLocal`.
- `status.go`: application probes and operation availability.
- `youtube.go`, `playlist.go`, `ytdlp.go`: native and external source paths.
- `ffmpeg.go`, `merge.go`, `validation.go`: local processing and input rules.
- `files.go`, `process.go`: staging, publishing, temporary data limits and
  command execution.
- `apps/`: saved application paths, version probes and the supported catalog.
- `contract/`: operation names and schemas shared with tools and nodes.

## Contracts to preserve

- `Service` borrows a workspace and an `ApplicationResolver`; callers own their
  lifetimes. The `apps` child owns the local executable catalog and preferences.
- Native YouTube handles metadata, captions and single streams. Auto mode retries
  source failures with yt-dlp inside the same deadline; explicit backends never
  switch.
- Validate and resolve every workspace path, stage inputs in a private temporary
  directory, bound output and remove temporary files on every return.
- FFmpeg arguments are literal and use restricted protocols and formats. A
  failed or truncated result is never published.
- Application checks are bounded version commands. They prove availability, not
  codec support or remote compatibility.

## Tests

Unit tests use real constructors and inject only process, transport and
application boundaries. Live tests are opt-in through the package's existing
environment checks. Run `go test ./internal/capabilities/media`; use
`go test -race ./internal/capabilities/media` when changing concurrent command
or temporary-file handling.

Follow the [Go architecture skill](../../../.agents/skills/go-architecture/SKILL.md).
