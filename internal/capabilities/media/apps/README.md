# Working on media applications

`apps` owns the external applications media operations can use: the supported
catalog, saved paths, disabled state, bounded version probes and probe cache.
It installs nothing and does not decide whether an operation is authorized.

## Reading path

- `apps.go`: catalog, `Resolver`, `Load`, `Probe`, `Require` and `Status`.
- `preferences.go`: validated atomic saves to `applications.json`.
- `zz_apps_test.go`, `zz_preferences_test.go`: probe precedence, caching,
  cancellation, path validation and persisted settings.

## Contracts to preserve

- The catalog is the single ordered source for supported names and version
  arguments. Media status and the TUI must not keep a second copy.
- A configured path must be absolute and free of control characters. A blank
  path falls back to `PATH`; Windows accepts only a native `.exe`.
- Probes run one bounded version command through `process.Run` and return a
  state of `ready`, `missing`, `disabled` or `unusable`. Cache observations for
  one minute, keyed by application, configured path, disabled state and `PATH`.
- `Require` always refreshes before execution so a stale ready state cannot
  start a missing or replaced executable.
- `Save` validates the whole config, writes atomically and clears cached
  observations. Callers apply saved changes at an idle application boundary.

## Tests

Tests inject the process runner and use a temporary `applications.json`. Run
`go test ./internal/capabilities/media/apps`; use `-race` when changing the
cache. Test files carry a `zz_` prefix so production files sort first.

Follow the [Go architecture skill](../../../../.agents/skills/go-architecture/SKILL.md).
