# Test and verify a change

Run focused tests for the change, then the required project checks. Model evals and real browser checks answer different questions from unit tests.

```sh
go test ./...
go vet ./...
go test -race ./...
go run ./cmd/eval -dry
```

On Windows, `build.cmd check` runs the local suite. See the [eval runner](../../eval/README.md) for model-backed scenarios and scoring. The CLI flag-coverage check reads [the canonical reference](../reference/cli.md); update it when adding a flag.

`build.cmd lint` runs golangci-lint over `cmd/` and `internal/` with the
repository configuration in `.golangci.yml`. Install the tool with
`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2`;
a missing or different version fails the command with installation instructions.
The combined check vets, builds and race-tests every package, then validates the
dry eval probes. Its race tests use the same ten-minute per-package timeout as CI.
The public TUI consumer check remains a separate CI check. If other builds are
competing for resources, run the local check with `GOFLAGS=-p=3` in its environment.

## Live web search

The race tests and dry eval in `check` ignore inherited `GEKTOR_*` settings.
Run live integrations separately with `go test`. The Brave diagnostic sends
real requests and may hit rate limits. To run it from PowerShell in a child
process with the opt-in scoped to that process, use

```powershell
cmd /c "set GEKTOR_WEB_LIVE=1&& go test ./internal/tools/web -run ^TestBraveLiveResolve$ -v -count=1"
```

## Windows Python launcher

With Python installed, run the following in a fresh PowerShell session to test
a real shell, Python launcher and loopback HTTP child. It checks the response
before stopping the managed process and attempts another connection afterwards.
The fixture exits on its own after 15 seconds if stopping fails.

```powershell
$env:GEKTOR_TEST_PYTHON_ALIAS = "1"
go test -race ./internal/tools/background -run TestWindowsPythonAliasStop -count=1
```

## Terminal screen checks

`go test ./internal/tui/... ./pkg/tui/...` covers the parent application, Agent,
Workflow and reusable controls. Parent integration tests exercise screen switching, retained
drafts, shared overlays and menus, terminal modes, run completion, and quit
protection. Native console decoding tests live beside the terminal runtime in
`internal/tui`; screen-local interactions remain in their feature packages.

## Browser integration checks

`GEKTOR_BROWSER_SMOKE=1 go test ./internal/tools/browser -run
TestBrowserMCPIntegration -v` runs an opt-in test against a local fixture:
navigation, button click, result assertion, console, screenshot and cleanup.
The test also measures mobile overflow, deliberately introduces overflow to
prove the check detects it, and exposes an import-map error on an HTTP 200 page.
Set that environment variable using your shell's syntax.
Add `GEKTOR_BROWSER_COLD=1` to use a fresh temporary npm cache and verify
first-use download and browser checks together; this requires internet.

`GEKTOR_BROWSER_SMOKE=1 go test ./internal/tools/browser -run
TestBrowserTaskObservationsLive -v` exercises article paging, live form controls,
successful and deliberately dropped saves, simulated operator login handoff,
and screenshot delivery through the agent loop. These use real Chrome with a
deterministic model driver; they test the harness, not an LLM success rate.

## Media compatibility checks

Media unit tests are offline. Optional checks exercise installed applications
and current YouTube behavior. Set these variables with your shell's syntax:

```text
GEKTOR_MEDIA_LIVE=1 go test ./internal/capabilities/media -run TestLiveMedia -v
```

This checks application discovery, ffprobe inspection and FFmpeg conversion,
clipping, frame extraction and merging using temporary generated fixtures.
Add `GEKTOR_MEDIA_LIVE_NETWORK=1` to check metadata and captions through native
YouTube and yt-dlp. Set `GEKTOR_MEDIA_LIVE_DOWNLOAD=1` and run
`TestLiveDownload` to download bounded audio through both backends. These
network checks can fail when upstream access or formats change. They do not
measure an LLM's ability to select tools.

Use `go run ./cmd/eval -suite media -runs 3 -jobs 1 -backend-kind llama -backend http://127.0.0.1:9931` for model-backed checks. See [media eval criteria](../../eval/prompts/media.md) for network and application requirements.

Session diagnostics retain per-request prompt/cache/processed counts and final usage, with `estimated` and `cache_known` flags. Prefill samples are grouped by 1024 tokens; generation logs phase boundaries rather than every token. A missing cache count is not evidence of a cache miss.

## Session recovery smoke check

Use a real terminal. The helper starts a local fake backend and gives the child
process a temporary home directory. It creates two workspaces and four saved
sessions: A, B, an unassigned session, and a session whose folder is missing.
No personal sessions or real model service are used.

```text
go build -o bin/gektor.exe ./cmd/gektor
go run scripts/tui-smoke.go -binary bin/gektor.exe
```

On Linux or macOS, build `bin/gektor` and pass that path instead. Add `-keep`
to retain the printed temporary directory for inspection. Otherwise the helper
removes its fixtures after closing GEKTOR.

1. Open `/sessions`. Open B and type an unsent draft.
2. Open A. Confirm the header changes to workspace A and B's draft is absent.
3. Reopen B. Confirm its draft returns. Clear it before sending anything.
4. Reopen A, start `/new`, and send a short message. The fake backend answers
   `Local smoke reply.`. Reopen that new session from B and check the A header.
5. In the session list, use CTRL+F to switch between all and current workspaces.
6. Open the missing and unassigned sessions. Both must stay in the current
   workspace and offer CTRL+W to assign one.
7. Press CTRL+W. Check the destination, cancel with N, and confirm nothing
   changed. Repeat and confirm with Y. The selected session must now open.
8. Repeat the session-list checks at 40 columns. OPEN, CLOSE and navigation
   must remain visible. The assignment must show the end of the folder path.

Quit with CTRL+Q. The helper prints the number of mock model requests. Opening,
filtering and reassigning saved sessions should make none; sending a message
should increase it. This counter does not include model-list discovery.

Automated coverage in `internal/tui/agent/zz_session_workspace_test.go` checks 40- and
80-column rendering, scope filters, missing and unassigned roots, draft transfer,
confirmation cancellation, and a refresh that removes or reorders a session.
These tests exercise state and layout, not native terminal input.

## Native interaction review with a scripted backend

The same helper also provides deterministic interaction cases. Run it manually
in a native terminal after building GEKTOR. It uses ordinary production chat
streaming, `read_file`, permission gates, message queues and workflow execution;
the helper supplies only local backend responses and temporary fixture data.
The child starts in temporary workspace B. No real model endpoint is contacted.

```text
go run scripts/tui-smoke.go -binary bin/gektor.exe -delay 1s
```

`smoke stream` emits 20 flushed chunks, taking approximately 20 seconds at this
delay. Other messages retain the immediate `Local smoke reply.` behavior. The
tool cases select responses from the latest user turn, so they can be repeated
or used in different sessions. After tool results arrive, the backend ends the
turn without repeating the tool calls. Its final text does not assert that a
permission was allowed; inspect the actual result.

Perform each check at 120×40 and 80×24, then at 40×20. Include dark and light
themes with minimal and outlined frames using Appearance. Repeat palette-specific
checks for One Half and Solarized where those palettes are part of the release
review. Resizing during an open dialog is part of the check.

1. Send `smoke stream`. Confirm text arrives incrementally and transcript scrolling
   remains responsive. Scroll away from the bottom and return with Ctrl+End.
2. During another stream, send a plain follow-up such as `queued smoke message`.
   Open the message queue with Alt+Q while the stream is still active. Inspect its
   waiting/received state; edit or remove only a waiting message. Close the queue
   and verify the actual submitted follow-up appears once when received. Repeat
   with a removed follow-up and verify it is never received.
3. Start another stream and stop it with Esc. Confirm generation stops and a new
   message can run. Repeat while a queue inspection dialog is open: close the
   dialog first, then stop the run. Test quit protection separately with Ctrl+Q.
4. Send `smoke tools`. This produces two adjacent ordinary `read_file` calls for
   `smoke-one.txt` and `smoke-two.txt`. Retain the single packed badge row at normal
   widths, and inspect each badge separately. Each target must open its own file
   path and result; closing inspection must return to the same chat position.
   At narrow widths, verify both targets remain reachable without clipping controls.
5. Send `smoke allow`. The read targets `smoke-allow.env`, whose contents are only
   `SMOKE_VALUE=allow-fixture-only`. Shipping policy asks because its name ends in
   `.env`. Choose Allow once; inspect the successful read result.
6. Send `smoke deny`. Deny the analogous harmless read of `smoke-deny.env`; inspect
   its permission-denied result. Repeat and cancel the prompt to verify denial
   and recovery. Keep Ask permission selected; Full access or an Allow for session
   grant can bypass later prompts and invalidate this check.
7. Open `/workflows`, then Ctrl+O and enter `smoke-workflow.json`. Inspect and edit
   its transform node, cancel an edit, and confirm the draft is preserved. Validate
   and run the fixture through the normal forms. Its sole script operation returns
   `input + 1` for input 2; it has no external operation or model dependency.
8. Open saved workflow runs with H, inspect the completed run, and return to the
   draft with D. Check form focus, inspector scrolling and dialog cancellation
   while resizing, then return to chat and confirm its position is retained.

Record terminal application/version, OS, binary revision, dimensions, theme/frame,
case, expected/observed behavior and pass/fail for each native attempt. Unperformed
cases remain pending. The helper prints request counts for troubleshooting; those
counts and its protocol tests do not establish native acceptance or LLM performance.

The helper is excluded from ordinary package discovery by its build constraint.
Run its offline protocol/service tests explicitly:

```text
go test -race scripts/tui-smoke.go scripts/zz_tui-smoke_test.go
go build -o work/tui-smoke.exe scripts/tui-smoke.go
```

These tests exercise the production OpenAI-compatible client with streaming and
nonstreaming tool calls, tool-result termination, default Ask policy, stream
cancellation and the fixture's real workflow service. They do not operate a
terminal or record a native visual/input verdict.

## Lazy calls and request attribution

Activated tools expose their schemas directly and use the ordinary registry
validation, permissions, concurrency, attachment and mutation paths. Test
malformed arguments, inactive tools, Plan-mode writes, catalog restoration and
request attribution.

Activation changes the leading tool definitions and can require a new prefill of
existing context. Later requests can reuse that prefix until another activation
changes it. Check outgoing definitions and reported cached tokens separately;
context reuse does not imply a cache hit. See the
[capability contract](capabilities.md#lazy-exposure-and-prompt-caching).

For llama-server, a transient request footer repeats at most 2048 characters of
the latest real user message, the host's user-message count and the current run
directive. It is not saved as a user turn. Test attribution after compaction,
exclude tool images and notices, and preserve earlier wire messages. The footer
uses a bounded context allowance; native provider replay is unchanged.

Run `45-assistant-role` against the actual local model. Explicit role labels
alone did not fix the Ornith failure. The footer passed two targeted runs;
these are calibration results, not a guarantee across models and tasks.


## Isolated controls package preparation

Run from the repository root:

```text
go test scripts/check-tui-package.go scripts/zz_check-tui-package_test.go
go run scripts/check-tui-package.go
```

This copies the public controls and components, including package assets,
licenses and test fixtures, into a temporary snapshot of the root module, and
the workbench into a separate consumer module. Public import
paths are unchanged. Application imports are rejected. The command tidies, tests,
vets and builds both modules, then deletes the temporary workspace. Add `-keep`
to inspect it. The printed source hash identifies the copied input files.
CI runs the checker and its embedded-asset regression test on Windows and Linux.

The consumer replaces `github.com/keshon/gektor` with that local snapshot. It
checks consumption through the real package paths; it does not verify a released
version, launch a terminal or contact a model server. Native terminal review for the
2026-11-20 audit continuation was waived by the user and remains unverified.
