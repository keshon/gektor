# Conversation snapshots

`conversation` owns the saved session snapshot: original message history, the
compacted model view, run and verification records, request evidence, capability
and browser state, and display metadata. Start with `conversation.go`: `Snapshot`,
construction, context projection, and archive mapping. It is caller-owned data,
not a background session service.

## Reading path

- `storage.go`: load, validate, acquire a session write lease, and atomically
  replace snapshots; read archive or context.
- `inspection.go`: prompt revisions, section offsets, and the latest request
  manifest.
- `history.go`: bounded archive paging/search and archived message text.
- `display.go`: strip appended workspace-file snapshots from archived prompts.
- `children.go`: stable child archive paths.
- `failure.go`: bounded saved failure diagnostics.
- `verification.go`: measured verification receipt types.
- `session.go`: pin markers and deletion under a session write lease.
- `title.go`: session title shaping and storage.
- `workspace.go`: resolve the saved workspace without falling back to cwd.

## Contracts

The archive retains original messages; compaction changes the model projection.
Keep persisted field names, run ranges, prompt source labels, and inspection
validation intact. Source labels and the snapshot filename are exported because
tools and frontends read and write the same saved format; do not duplicate those
literals elsewhere. Construction and context projection copy message slices, not
every nested value; callers must not assume a deep copy of attachment or tool-call
data. Checkpoints hold a writer lease for the run, and metadata edits acquire the
same lease before loading the current snapshot. The lock is outside the session
directory so deletion can hold it too. Saving stages a complete candidate before
replacing the destination. Child
archive paths stay under the parent session directory and hash the parent filename
plus the opaque call ID.

## Tests

Behavior tests cover snapshot round-trips, compaction projection, run ranges,
prompt revision validation, archive paging/search, display cleanup, child path
confinement, diagnostic bounds, title storage, verification compatibility, and
workspace resolution. Test files carry a `zz_` prefix so they sort after
production files.

Follow [Go style](../../.agents/skills/go-style/SKILL.md) and
[Go architecture](../../.agents/skills/go-architecture/SKILL.md).
