# Working on file tools

`files` owns workspace reads, searches, edits, moves and approval evidence. It
also wraps successful writes with the content checker, without changing a tool's
result.

## Reading path

- `files.go`: package entry and directory listing.
- `read.go`: bounded text reads, paging and image attachments.
- `write.go` / `patch.go`: `write_file`, `patch_file` and their matching.
- `grep.go` / `grep_scan.go`: recursive search and its per-search output budget.
- `move.go`: atomic rename with a copy-and-delete fallback.
- `preview.go`: approval previews.
- `evidence.go`: approval evidence and proposals.
- `checked.go`: post-write content observation.
- `content.go`, `diff.go`, `write_guard.go`, `path_lock.go`, `utf16.go`:
  normalization, diffs, size guards, mutation coordination and encoding.
- `operations.go`: capability-operation adapter.

## Contracts to preserve

- Every path is resolved through `workspace.Workspace`; reads respect the
  caller's explicit read scope and mutations use workspace-relative paths.
- Reads and writes are bounded. A write over the cap is refused, never truncated.
- Patch matching is exact text after BOM and line-ending normalization, then
  re-encoded to the file's original ending. UTF-16 files are refused with a fix.
- Mutations of the same resolved path serialize. Symlinks are resolved before the
  lock key is chosen.
- Approval previews are advisory. A missing or wrong preview returns empty; the
  permission gate still asks with the tool name and resource.
- Content checking observes a completed write and never changes its result.
- `grep_files` skips binaries and keeps a single output budget across files.

## Tests

`zz_read_test.go`, `zz_edit_test.go`, `zz_patch_test.go`, `zz_grep_test.go`,
`zz_move_test.go`, `zz_preview_test.go` and `zz_path_access_test.go` cover the
main boundaries. Run `go test ./internal/tools/files`; use `-race` when changing
path locking.
