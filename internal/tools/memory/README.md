# Memory tools

`memory_search` reads the global library and limits how much text it returns.
`memory_save` writes one concise fact and records the originating session and
tool call. The storage and revision checks live in `internal/memory`.
`memory_update` corrects a fact using its current ID and revision.

Search results are context. Current instructions and permission rules still apply.
Older search results are omitted from later model requests so they cannot bring
back a deleted or edited fact.

Run `go test ./internal/tools/memory` for tool tests.
