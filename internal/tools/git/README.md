# Working on Git tools

`git` exposes repository inspection, one-path staging and commits. Mutations have
separate tool names so Plan and read-only workers can exclude them before
execution.

## Reading path

- `git.go`: `git` inspection over status, log, diff, show, blame and ls-files.
- `add.go`: `git_add` for one literal workspace path.
- `commit.go`: `git_commit` with GEKTOR attribution.

## Contracts to preserve

- Paths are literal and workspace-relative. Do not accept globs or shell syntax.
- Inspection is concurrent. Staging and commit are exclusive and permission-gated.
- `git_add` passes paths after `--`; a leading dash can never become an option.
- `git_commit` commits only what is already staged and adds the fixed co-author
  line. Repository identity and hooks are left to Git.
- Output is bounded; log stops at the documented item cap.

## Tests

`zz_git_test.go` and `zz_write_test.go` cover inspection, staging and commit
construction. Run `go test ./internal/tools/git`.
