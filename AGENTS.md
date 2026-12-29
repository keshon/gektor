# Repository instructions

- Follow the [review gates](docs/development/review.md) and
  [project verification guide](docs/development/testing.md).
- For Go changes, apply the [Go style](.agents/skills/go-style/SKILL.md) and
  the [Go architecture](.agents/skills/go-architecture/SKILL.md) rules where
  package boundaries or ownership change.
- Run focused tests during development. Before completing a Go change, run
  `build.cmd check` on Windows or `bash build.sh check` on Unix.
  Report the actual results and any checks that could not run.
- Keep existing lint and convention debt from increasing. Remove exceptions
  when their underlying findings are fixed.
- Use project-specific live or integration verification when changing the
  behavior it covers, and record which scenarios were actually exercised.

## Local package conventions

Keep the package README and `zz_<subject>_test.go` naming convention.
A feature's stable core does not import its child layers. Follow the layer map
in [convention tests](internal/conventions/zz_conventions_test.go). For moves,
update that map, package reading paths, [package map](docs/development/package-map.md),
[conventions](docs/development/conventions.md) and [architecture](ARCHITECTURE.md).

## Shared Go skills

Use a substantive `<package>.go` for new or restructured multi-file packages
and `cmd/<command>/main.go` for commands. Keep project-specific rules here. The two Go
skills are local copies maintained in OREM. From an OREM checkout alongside
this repository, run `python .agents/sync_go_skills.py gektor`
to check for drift. Pass `--write` to update clean copies from OREM.
