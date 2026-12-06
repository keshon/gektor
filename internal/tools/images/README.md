# Working on image tools

`images` owns Agent image grants, session attachment listing, image viewing,
downloads and image-operation adapters. Images stay in session storage or as
references; tools do not write project files for viewing.

## Reading path

- `images.go`: the capability-operation adapter and image input seam.
- `view.go`: `image_view`, resizing and attachment queueing.
- `download.go`: bounded public image download.
- `image_mcp.go`: vision context and MCP image saving.
- `queue.go`: the shared Run-to-Attach handoff used by image-producing tools.

## Contracts to preserve

- Vision is required before an image is returned to the model. Context carries
  that grant explicitly.
- Image bytes and dimensions stay bounded. Unsupported formats and oversized
  payloads are rejected.
- A tool may produce several attachments for one call; `Queue` preserves order
  and attaches each result once.
- Session image IDs remain valid for later `image_attachments` lookups.
- Downloads are read-only with respect to the workspace.

## Tests

`zz_view_test.go` covers resizing, IDs and attachment queueing. Run
`go test ./internal/tools/images`.
