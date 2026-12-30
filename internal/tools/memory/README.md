# Memory tools

`memory_search` reads the global library by exact ID or literal text and
limits how much text it returns.
`memory_save` writes one concise fact and records the originating session and
tool call. The model sees a target of five sixths of the storage limit to leave
room for counting errors. `internal/memory` enforces the full limit and checks
revisions.
`memory_update` corrects a fact using its current ID and revision. Conflicts
direct the model to refresh that ID. A run tracks rejected replacements in
memory, and the session archive preserves the duplicate-save guard on reopen.

Search results are context. Current instructions and permission rules still apply.
The Agent checks the revisions of saved facts before replaying a search page.
An unchanged page can stay in the prompt prefix. It describes the earlier search.
Run a new search to discover additional matches.

Run `go test ./internal/tools/memory` for tool tests.
