# Working on explicit memory

`Store` owns one human-readable `memory.json` file for explicitly saved user and
project facts. Callers choose the directory and close the store. `DefaultDir`
resolves the user's `.gektor/memory` directory and rejects relative home-path
fallbacks. `Open` creates the directory and an empty store. `OpenExisting` returns
nil when no store file exists, without creating a directory.

The JSON store does not import `memory.sqlite`. If you need facts from an older
installation, keep a backup of the database, read it with the older GEKTOR
version, and re-add the facts you want in the JSON store.

`memory.go` contains scoped reads and expected-revision writes. `storage.go` owns
the versioned JSON file, project registry and cross-process lock. Writes replace
the file through a synced temporary file while `internal/filelock` serializes
writers through a hidden `.lock`, so readers never see a partial write. `recall.go`
renders bounded, deterministic context snapshots without cutting individual
entries.

Project records belong to a stable registry ID associated with the canonical
workspace directory. Branches in the same directory share memory; other checkouts
and worktrees do not. Git remotes are not consulted. `Reconnect` moves a missing
workspace's registration to an existing unregistered directory; it cannot merge
projects or link two existing workspaces.

Writes use expected revisions to reject stale edits, deletes and scope changes.
Exact active duplicates reuse the existing entry. Updates preserve the original
source references. Deletion removes the entry from the store file; it immediately
disappears from lists, search and recall, but does not erase the original
conversation or its archives.

`List` returns only user entries and the selected project's entries, with optional
case-insensitive substring search. `Snapshot` uses stable scope/creation/ID order,
a Unicode-character budget and complete JSON entries. Omitted entries stay stored
and can be searched. No model inference, automatic extraction or embeddings occur.

Test files carry a `zz_` prefix so they sort after production files. Run
`go test -race ./internal/memory` and `go vet ./internal/memory`. Tests cover
reopening storage, project isolation, user sharing, scope changes, stale
revisions, concurrent writers, deletion, bounded recall and moved-workspace
reconnection.
