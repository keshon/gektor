# Working on host discovery

`host` exposes bounded host, executable, skill and browser setup information
through `system_info`. It installs and starts nothing.

## Reading path

- `host.go`: the tool dispatcher, argument validation and paging.
- `info.go`: OS and hardware probes.
- `path_tools.go`: PATH executable inventory and filtering.
- `browser.go`: installed browser paths and browser setup status.
- `probe.go`: proof that a binary actually runs.

## Contracts to preserve

- Every group is read-only and bounded. Tools and skills page with
  `next_offset`; results never imply that a package is absent just because PATH
  does not list it.
- Browser setup reports readiness, not launch success. The browser capability
  still verifies connection on first use.
- Hardware probes use platform utilities with short timeouts and degrade to an
  explicit unavailable field.
- Skill ranking reads metadata only and never activates a skill.

## Tests

`zz_host_test.go` and `zz_probe_test.go` cover groups, filtering and probe
classification. Run `go test ./internal/tools/host`.
