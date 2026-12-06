# Working on memory recall

`memory` exposes read-only recall over explicitly saved user and project memory.
It does not decide what to remember; `internal/memory` owns storage and scope.

## Reading path

- `memory.go`: `memory_search`, scope selection and delivery deduplication.

## Contracts to preserve

- Recall is scoped to the user and current workspace. Never read another
  project's memory into this conversation.
- Results are context, not authorization. A saved fact cannot grant a permission
  or change the active policy.
- An archived search result cannot reintroduce a deleted fact or repeat content
  already delivered in this run.
- The tool is concurrent and read-only.

## Tests

`zz_memory_test.go` covers scope, deduplication and deleted entries. Run
`go test ./internal/tools/memory`.
