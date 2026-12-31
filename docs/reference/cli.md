# CLI reference

From the extracted application folder, run a task in your project:

```powershell
.\gektor.exe -workspace "D:\path\to\project" -verify-cmd "go test ./..." "Fix the failing test"
```

Put flags before the task text. `-verify-cmd` runs after Agent finishes and fails the run if the command fails. Use `.\gektor.exe -tui` for the interactive terminal. On Linux, use `./gektor`.

A completed turn alone does not establish that the task is correct. The JSON
`outcome` event includes `tools_executed`, observed files and a verification
receipt. Warnings can flag a claim of passing tests with zero tool calls,
unfinished checklist items or Go output that only reports missing tests.
Warnings do not change the command exit code.

## Invocation

Run from the extracted application folder. Use `gektor.exe` on Windows and
`./gektor` on Linux. The examples using `go run` require a source checkout;
see [building from source](../development/README.md).

```bash
go run ./cmd/gektor [flags] "task description"
./gektor.exe -tui
go run ./cmd/gektor -resume ~/.gektor/sessions/<id>
```

Put all flags before the task: Go's flag parser stops at the first positional
argument. Run `go run ./cmd/gektor -h` for the binary's registered flags.
Direct execution is the default. An empty task is allowed for `-tui`,
`-serve` and resume/fork; ordinary print mode needs one.

`-resume` restores the workspace recorded in the saved snapshot, even when
launched from a different directory. An explicit `-workspace DIR` overrides that
assignment. For example:

```bash
gektor -workspace /path/to/project -resume /path/to/session/state.json
```

If the saved workspace is missing or an older snapshot has no workspace metadata,
resume stops rather than silently using the current directory. Restore the saved
directory or pass `-workspace` explicitly. The selected workspace is recorded by
the resumed agent when it saves; merely resolving a resume path does not rewrite
the archive.

### Saved workflows

For the TUI, `-tui-screen agent|workflows` chooses the initial screen and
requires `-tui`. It keeps saved settings. The workflows screen starts idle;
it cannot be combined with an opening task, resume, fork or RPC service.

`workflow validate` and `workflow run` operate without a model backend. They
print a JSON result to stdout, diagnostics and permission prompts to stderr,
and exit nonzero on failure. A failed run can still print its saved record path.
Use `workflow validate -draft recipe.json` to check only the root schema,
graph, references and literal JavaScript. The result has `"scope":"draft"`.
The `-draft` flag skips child files and connection lookup. It excludes `-inputs`.
Run ordinary validation with real inputs before deployment.

When the validation service returns an error, `workflow validate` also prints
`{"valid":false,"recipe_path":"...","diagnostics":[...]}` to stdout. Each diagnostic
has a `message` and, when known, `recipe_path`, `step_id` and `pointer`.
The report's top-level `recipe_path` is the requested root recipe; each
diagnostic's `recipe_path` identifies the file that failed, including nested
recipes. A pointer is a JSON Pointer relative to the named step, or to that
recipe when no step is identified.
For example, `/args/code` locates a node argument and `/for_each/1/code` locates
a field in the second mapped item. Unknown locations are omitted. Read or
permission failures can also prevent validation; `valid:false` does not mean
that the recipe syntax was checked. Flag and input-file errors occur before
this report is available.

```powershell
.\gektor.exe workflow schema
.\gektor.exe workflow draft recipe.json -workspace . -backend-kind llama -backend http://127.0.0.1:9931 "Prepare a reusable image resize and comparison recipe"
.\gektor.exe workflow validate -workspace . -inputs inputs.json recipe.json
.\gektor.exe workflow run -workspace . -inputs inputs.json -yes recipe.json
.\gektor.exe workflow runs -workspace .
.\gektor.exe workflow inspect -workspace . <run-id>
.\gektor.exe workflow record -workspace . assets image
.\gektor.exe workflow register-schema -workspace . assets assets.schema.json
```

For validate/run, put flags before the recipe path. `-inputs` selects a JSON
object file inside the workspace, up to 64 KiB. Its read is permission-checked.

These commands support `-workspace`, `-allow`, `-ask`, `-deny`, `-yes` and
`-run-timeout` (default 5m, 0 disables). `-yes` denies Ask-gated operations;
it does not grant permission. Cancellation is cooperative during image encoding.
Model flags, profiles, browser and external adapters do not apply to execution.

Runs are stored outside the workspace under `~/.gektor/workflows`, scoped to
the workspace's canonical path. Inspect by run ID; `database_path` is absolute.

`inspect` defaults to the full stored record. Use `-view summary`, `-view steps`,
`-view step -step-id <scoped-id>`, `-view invocations`, or
`-view attempts -step-id <scoped-id>` for smaller projections. The `-step-id` flag accepts a scoped ID returned by invocation inspection.
Invocation pages accept `-offset` and `-limit` (default 50, maximum 100). Summary and step output
can be narrowed with `-pointer`; values over 8 KiB are omitted with their size.
Put these flags before the run ID. For example:

```powershell
.\gektor.exe workflow inspect -workspace . -view invocations -limit 20 <run-id>
.\gektor.exe workflow inspect -workspace . -view attempts -step-id 'batch[0]' <run-id>
.\gektor.exe workflow inspect -workspace . -view step -step-id 'call/fetch' -pointer /status_code <run-id>
```

`workflow schema -fixture` prints the fixture schema, a success example and
a typed failure example. Use `workflow test -h` and `workflow capture -h`
for flags.

`workflow capture -workspace . <run-id>` exports a fixture JSON object to stdout
from a completed run without operator recovery. The export contains recorded
inputs, arguments and outputs. Save it as a UTF-8 file in the workspace.
`workflow test -workspace . -fixture fixture.json recipe.json` tests the current
recipe against that data; `-fixture` is required. Its JSON report identifies
`mode: "fixture"`, `passed`, workflow `status` and declared `outputs`. A passing
test exits zero, including a fixture that correctly expects a typed operation
failure. Test errors exit nonzero.

Test mode supports `-allow`, `-ask`, `-deny`, `-yes` and `-run-timeout` (default 5m).
Read permissions apply to fixture and recipe files, including child recipes.
Local operations such as `script_transform` and `workflow_join` follow their
normal permissions. Mocked external calls require an exact fixture match and
never request permission to contact a live service. It creates no saved run or jobs. Reviews and durable
waits require continuation events and are rejected by this fixture version.
See [fixture tests](recipes.md#fixture-tests) for the format and limits.

`runs`, `inspect` and `record` support `-workspace`. `record <kind> <id>`
reads a stored entry, including its revision and schema hash, without a model.

`register-schema` takes a kind and a
workspace schema file after its `-workspace` flag; existing schemas cannot change.

For draft, put the destination immediately after `draft`, followed by ordinary
agent flags and the task. It uses the selected model/profile but a restricted
role: read files, inspect/preview images, fetch workflow schemas, validate and
save only the selected recipe.

There is no shell, delegation, external adapter
activation, image writing or workflow execution. The model budget is at most
16 steps. It cannot resume/fork sessions or use TUI/serve/Plan mode, attached
images, browser/MCP/capability flags, verification commands or inspection-only
startup flags.

Its history is saved, but resuming it as a generic coding session
does not preserve these restrictions. Use `workflow draft` again to revise it.

Saved definitions, input binding, supported operations and execution limits are
documented in [Workflows](recipes.md).

Local llama-server example:

```bash
./gektor.exe -tui -backend-kind llama -backend http://127.0.0.1:9931 -stream
```

Select **LM Studio** or **OpenRouter** under Settings → Model connection,
then open the model picker or enter a model ID directly. Choose **Authentication**
to set a key source. LM Studio can connect without a key.

Use `openai` for other OpenAI-compatible endpoints.

```powershell
./gektor.exe -tui -backend-kind lmstudio -model your-model -context-limit 16384
```

For a hosted service, set a key in the environment or select its variable
with `-api-key-env`; supply the provider's model ID.
The terminal controls and local slash commands are in [tui.md](terminal.md).

### ChatGPT account

Use `auth login`, `auth models` and `auth test <model-id>` before running a task.
`auth status`, `auth accounts`, `auth select <id>` and `auth logout` manage the
connection. `auth login --new` adds another registration.
See [Connect a model](../guide/models.md#chatgpt-account) for setup and limitations.
`-reasoning-effort` selects a supported level; `-reasoning-summary` requests a
provider summary. These controls currently apply only to ChatGPT.

## Backend

| Flag | Default | Meaning |
|---|---|---|
| `-backend URL` | `http://127.0.0.1:9931` | Backend base URL: bare origin for a local server, API root for an OpenAI-compatible provider |
| `-backend-kind KIND` | `llama` | `llama`, `openai`, `kobold`, `lmstudio`, `openrouter`, or `chatgpt`. `chatgpt` uses browser OAuth and Responses |
| `-model NAME` | `local` | Model name. Ignored by most local servers (they serve whatever weights they started with); required for remote providers |
| `-context-limit N` | `0` | Working context cap. Use `0` for the reported model window or an estimate. A cap cannot exceed a reported window |
| `-grammar` | `true` | Apply the backend's own content grammar (blocks a model writing its native tool-call tags as plain text on koboldcpp) |
| `-max-tokens N` | `8192` | Generation budget per response. Too low truncates large outputs mid-JSON, which looks like a model failure |
| `-context-report` | off | Print a fresh-run context breakdown as JSON and exit; no model, adapters or workspace writes. Lists estimated sections and tool costs |
| `-max-steps N` | saved limit or 25 | Fixed direct-run step limit; explicit `0` means unlimited. Todo cannot extend it. Delegates have separate finite limits |
| `-delegate-steps N` | saved TUI setting or 12 | Default model requests per delegate, including its final answer; must be positive |
| `-delegate-max-steps N` | saved TUI setting or at least 24 | Maximum cumulative steps for a live worker, or the ceiling for a blocking delegate's requested allowance. Must be at least `-delegate-steps` |
| `-run-timeout D` | disabled | Total duration such as `5m`. Reserves up to 30 seconds (20%) for a tool-free incomplete-work report. A timed-out task still fails; cancellation does not request a closing answer |

The TUI saves delegate limits in `application.json`, under
`harness.delegate_steps` and `harness.delegate_max_steps`. Omitted or zero saved
values use the defaults; explicit CLI limits must be positive. For example,
`-delegate-steps 12 -delegate-max-steps 24` lets a task request up to 24 steps.
The model cannot raise this maximum. Increasing the direct-run limit does not
increase delegate limits.

The agent can use `delegate_start` to investigate independent questions in
parallel. Workers have read-only tools. A parent run can start up to eight, with
two active at a time. Each worker has up to ten minutes, within the parent's
work deadline.
`delegate_control` lists workers, sends follow-ups, waits for a result, extends a
step checkpoint, or cancels work. Sending or waiting does not grant steps.
An extension keeps the existing transcript and the cumulative limit of 16 tool
calls. Worker controls are scoped to the parent run. Saved worker transcripts
remain available after reopening the session. `delegate_task` handles blocking
assignments, including edits, in the shared workspace.

Both kinds of delegates receive the latest user request and their assignment.
Earlier turns and attachments stay with the parent. Include any earlier
constraints in the assignment. Text instructions do not replace tool permissions.

Reports include the termination reason, steps used, elapsed time, token counts
when available, and recent tool-result references. Blocking delegates also
report observed changed paths. The TUI inspector shows the live worker transcript
and reopens its saved history. The parent can page or search the archive with
`history_read` by passing the worker ID or the blocking call ID as
`delegate_call_id`.

## Authentication (remote providers)

An explicit CLI key flag overrides the profile's key source. Without a flag,
GEKTOR uses the profile's **Authentication** setting. Saved keys are scoped to
the provider and server address. Profiles without an explicit setting use a
named `api_key_env` when present. At OpenRouter's default address they can also
use `OPENROUTER_API_KEY` or a saved key. Other unconfigured connections send no key.

| Flag | Default | Meaning |
|---|---|---|
| `-api-key KEY` | — | Bearer token. Prefer env vars: a flag lands in shell history |
| `-api-key-env NAME` | — | Env var holding the bearer token, e.g. `OPENROUTER_API_KEY` |

## Task and modes

| Flag | Default | Meaning |
|---|---|---|
| `-workspace DIR` | `.` | Workspace root the agent may read and write |
| `-plan` | `false` | Plan mode: proposes a plan and changes nothing; mutating tool calls are refused |
| `-yes` | `false` | Print/RPC permission Ask calls are denied instead of prompting. TUI permissions remain interactive |
| `-audit PATH` | - | Append operator gate decisions as JSONL to PATH (off when empty) |
| `-verify-cmd CMD` | - | Final command. Record output and fail on a command error without another model call |
| `-resume PATH` | - | Continue an interrupted run from its saved state. For a new CLI task with history use `-fork PATH "task"`. Use `-answer` for pending questions |
| `-fork PATH` | — | Branch from a prior transcript file but write to a fresh task id |
| `-answer TEXT` | — | Answer to supply with `-resume` when the run paused on `ask_user` |

## Safety and permissions

Policy allows ordinary calls, asks for sensitive reads (`*.env`, credentials,
secrets) and known destructive shell/background command shapes, and applies
CLI overrides afterward. Deny is terminal; Ask without an approval handler
fails closed. Rules are pattern tripwires, not process isolation. See
[SECURITY.md](../../SECURITY.md) for the trust boundary.

| Flag | Default | Meaning |
|---|---|---|
| `-allow RULES` | — | Comma-separated `tool=pattern` rules to allow, e.g. `"run_shell=go *,read_file=*.go"`. Wins over defaults |
| `-ask RULES` | - | Ask before matching calls, e.g. `"patch_file=*,write_file=*"`. Overrides `-allow`. Without an interactive gate the call is denied |
| `-deny RULES` | — | Comma-separated `tool=pattern` rules to deny, e.g. `"run_shell=rm *,read_file=.env"`. Wins over `-ask` and `-allow` |
| `-mcp SERVERS` | - | MCP servers as `"name=cmd args...;name2=https://host/mcp"` over stdio JSON-RPC or Streamable HTTP. Tools appear as `mcp__name__tool`. A server that fails to start is skipped with a warning |
| `-capabilities FILE` | — | Explicit JSON configuration for optional tool packs and extra skill roots. See [Extensions](../guide/extensions.md) |
| `-browser CHANNEL` | `chrome` | Select `chrome` or `msedge` for the bundled browser integration, always discoverable on demand through `enable_capability` with `id=browser`. Check prerequisites, prepare pinned Playwright MCP and load its tools only on activation. Setup failures are tool results. See [browser setup](../guide/browser.md) |
| `-browser-profile NAME` | `default` | Dedicated persistent browser profile. Saved conversations restore their profile unless this flag explicitly overrides it. Browser files stay under `~/.gektor/browser-profiles/` |
| `-browser-headless` | `false` | Hide the browser window for unattended checks. Interactive login uses the visible default mode |
| `-browser-cursor` | Saved preference, on by default | Override the visible browser cursor for this launch. Use `-browser-cursor=false` to hide it |

## Output and debugging

| Flag | Default | Meaning |
|---|---|---|
| `-mode MODE` | `print` | `print` (human-readable) or `json` (one JSON object per line on stdout; human chatter goes to stderr so the stream pipes cleanly) |
| `-serve` | `false` | Serve JSON-RPC over stdio instead of running one task: methods `run`/`respond`/`cancel`, events on stdout. See [stdio RPC](rpc.md) |
| `-image PATHS` | — | Attach pictures to the task (comma-separated, e.g. `-image shot.png,plan.webp`). In the TUI use `@path` inline instead (`@"my shot.png"` when the name has spaces). Text references are also supported in the TUI; `-image` remains image-only. Supports ChatGPT models with image input, a vision-capable OpenAI-compatible provider, or llama-server with `--mmproj` and VL weights. Koboldcpp refuses loudly; a text-only model on a vision server fails at the backend, not silently |
| `-stream` | `false` | Enable streaming in print, JSON and RPC modes. JSON/RPC carry chunks as delta events; the TUI enables streaming automatically. Supports OpenAI, llama and KoboldCPP |
| `-debug` | `false` | Log raw request/response JSON plus per-call token usage to `agent-debug.log` |
| `-log-max N` | `300` | Max characters per line in step console output. `0` means no limit. The final answer always prints whole |

## Mode-specific limits

The TUI honors Act/Plan/resume/fork modes. Slash commands and inline
text-file references are UI features, not special syntax in print mode.
Streaming is automatic in the TUI and opt-in with `-stream` in print, JSON and RPC
modes. JSON/RPC carry streamed chunks as events. Server support is still required.

The RPC server takes tasks and images from each request.
It supports saved sessions, steering, workflow schemas and draft validation.
Plan/Act is fixed at launch. Slash commands belong to the client. See the
[stdio contract](rpc.md) for methods, events and limits.

## Profiles

`-profile <path>` loads a versioned JSON provider, generation and identity
profile. Explicit CLI flags override profile values. Existing commands without a
profile retain their defaults. `-check-profile` validates and prints the effective
configuration without creating a workspace, contacting a backend, or starting any
process.
Secrets remain environment references; the printed profile contains no API key.
This checks configuration, not backend availability or model capacity.

```cmd
gektor.exe -profile profiles\llama-external.json -check-profile
gektor.exe -profile profiles\llama-external.json -tui
```

See [profile files](configuration.md#profile-files) for the schema and bundled profiles.

## Identity flags

`-user-name` sets who the assistant addresses you by (default `User`).
`-system-prompt` sets the base instruction, and `-post-history` a directive
placed after the latest turn. `-temperature` accepts a positive override up to
2. Passing 0 clears the profile override. For llama.cpp, blank sampling fields
in **Response settings** inherit the server values. Enter a number to override
temperature, top P, top K, min P, presence penalty, or repetition penalty. A
literal 0 in a field that accepts it is sent as 0.

The agent's own Plan/Act operational instructions are added on top of these and
are not configurable — they are the part that makes it an agent rather than a
chat completion.

Prompt presets (`prompt_preset`) add response style on top. `coding`,
`investigation`, `explanation` and `concise` suit coding work; `conversation`,
`roleplay` and `storytelling` are for a plain assistant and will read oddly in a
tool-using loop. Preset text may reference `{{char}}`, `{{user}}` and
`{{persona}}`, which are substituted at compile time. A macro that is left
unfilled is reported as a warning in the transcript rather than shipped to the
model as literal text.

```cmd
gektor.exe -profile profiles\llama-external.json -user-name Alex -system-prompt "be terse"
```

## SSH credentials

For SSH passwords and private keys, see
[supplying SSH credentials](ssh.md#supplying-credentials-in-the-cli-and-tui).
SSH currently uses named user profiles and environment references; there is no
dedicated SSH credential CLI flag or TUI editor.

## Workflow queue and service

`workflow submit [-workspace dir] [-inputs inputs.json] recipe.json` validates
and queues a snapshot. `workflow jobs` lists jobs; `workflow job <id>` shows one;
`workflow cancel <id>` cancels pending work or requests cancellation of a running job.
These commands accept `-workspace`.

`workflow status [-workspace dir]` returns retained job/run counts by saved status,
the oldest queued timestamp, total/paused schedules, due waits and artifact counts
and bytes by publication state. `writing` bytes are reservations; `deleting` bytes
remain charged until cleanup finishes. Counts omit absent states and are not
lifetime totals. Saved `running` records can belong to interrupted processes until
reconciliation; they are not an active-execution count.

The same response includes `worker_lease_held` and `last_worker_tick` (null before
the first successful scheduler pass). Startup clears the previous worker's tick;
shutdown retains its last tick. Lease ownership is sampled separately from the
database snapshot at `observed_at`. A held lease and a recent tick show ownership
and scheduler progress, not successful operations or external service health.
Status does not execute, reconcile or cancel work.

`workflow serve [-workspace dir] [-allow tool=pattern] [-deny tool=pattern]
[-max-jobs 1] [-max-operations 32]` runs one local worker process until Ctrl+C. Run it under your OS process supervisor for
unattended use. Permissions belong to this process, not to queued recipes.
Requests that need interactive approval are denied.

`-max-jobs` sets simultaneous queued jobs and due wait continuations (1–32,
default 1). Waiting and review states release their slot. `-max-operations`
limits active node executions shared by those jobs (1–32, default 32), including
mapped items. Operations without a concurrent contract are serialized by name.
Per-map concurrency remains a separate limit. Both flags are accepted only by
`serve`; neither limit governs independent CLI runs or operator continuations.
One workspace worker lease still excludes a second worker process. Shutdown
cancels and joins all worker jobs before releasing that lease. Due continuations
and queued jobs alternate when both backlogs are present.

Add `-listen 127.0.0.1:9841 -api-config api.json` to enable authenticated HTTP
submission, webhook and callback routes alongside the worker. Both flags are required
together and are accepted only by `serve`: `-listen` selects the loopback address,
and `-api-config` names a workspace-relative route configuration file.
See [HTTP API and webhooks](http-api.md#http-api-and-webhooks).

`workflow recover [-workspace dir] [-allow tool=pattern] [-deny tool=pattern]
-recovery recovery.json <run-id>` applies operator decisions to interrupted
execution and continues the same run. Flags precede the run ID. The decisions
file supplied by `-recovery` is workspace-relative, strict JSON and at most 64 KiB. Every uncertain
invocation needs `retry` or `complete` with verified output; a note is required.
See [recovery decisions and limits](recipes.md#recovering-interrupted-execution).
This command does not resume terminal failures or bypass permissions.

`workflow schedule -cron "0 9 * * 1-5" -timezone Europe/Moscow -missed once
-overlap skip daily recipe.json` saves a schedule and recipe snapshot.
All flags must precede the schedule ID and recipe path. `-inputs` binds a saved
input object. `-cron` uses five fields (minute, hour, day, month, weekday);
`-timezone` is an IANA name, default UTC. `-missed` is `skip` (default) or `once`;
`-overlap` is `skip` (default) or `queue`. Missed `skip` triggers older than one
minute are discarded. `once` queues one catch-up job, never a burst.

`workflow schedules`, `workflow pause <id>`, `workflow resume <id>`, and
`workflow unschedule <id>` inspect and manage schedules. Resume starts from the
next future occurrence. The service must be running to process triggers.
The queue retains 1000 jobs, evicting the oldest terminal job when needed;
active jobs are never evicted. Run records remain available through `workflow inspect`.
A service restart marks unfinished jobs interrupted; inspect their effects before resubmitting.

`workflow review -decision approve|reject [-workspace dir] [-allow tool=pattern]
<run-id> <step-id>` records an operator decision and, on approval, continues the
saved run. `-decision` is required. Completed steps are not repeated. Inspect
resolved arguments with `workflow inspect` before approving. Agent tools cannot
approve their own runs. Reject a waiting run through this command rather than `cancel`.



## Workflow credential references

`workflow register-credential -origin https://api.example.com -env EXAMPLE_TOKEN
-header Authorization -prefix "Bearer " example` registers a named HTTP binding.
The final argument is the name. `-origin` pins an exact HTTPS origin; `-header`
accepts `Authorization` or `X-API-Key`. `-prefix` defaults to `Bearer ` (use an
empty prefix for an API key). Registration refuses to overwrite an existing entry.

Use `-secret-stdin` instead of `-env` to store a secret in the shared protected
store. Input is at most 8 KiB, with one optional trailing newline. Secrets cannot
contain embedded CR/LF. Do not pass a secret as a command argument. Stored values
use Windows DPAPI on Windows; Unix uses owner-only files, without encryption.

Registration and `workflow inspect-credential <name>` return non-secret JSON:
name, origin, header, prefix, source, protection, revocation status and binding
revision. They never return the environment name, opaque reference or secret.
`workflow revoke-credential <name>` permanently disables the name. It is
idempotent and does not delete the secret or cancel requests already resolved.
`workflow update-credential -revision <current-revision> -origin
https://api.example.com -env REPLACEMENT_TOKEN -header Authorization -prefix
"Bearer " example` replaces an existing binding. Inspect it first and supply the
complete replacement configuration, using `-env` or `-secret-stdin` just as for
registration. An update never creates a missing binding or restores a revoked name.
`-revision` is required; stale revisions and competing updates are rejected.
Successful updates return current metadata and the resulting revision; update and reauthorize affected recipes
explicitly. Old stored values are retained because other bindings may share them.
There is no unrevoke command.

Recipes supply both `"credential":"example"` and `"credential_revision":"<revision>"`.
The revision is a SHA-256 fingerprint of the validated binding metadata, including
its secret source reference. Whitespace/formatting changes do not change it.
Changing the origin, header, prefix or source changes the revision. The secret
value is not fingerprinted: environment rotation keeps the same binding, and
the executing process resolves its current value immediately before the request.
A running service must already have that environment variable.

Permission checks cover both `METHOD URL` and
`credential:example@https://api.example.com#<revision>` under `http_request`.
A missing/stale revision, origin mismatch or revoked binding stops before network
dispatch, including after a review or wait. Update and reauthorize the recipe
when selecting a changed binding. Existing authenticated recipes need the revision
field; unpinned credential references are rejected. Public requests need neither
credential field.

The HTTP binding metadata stays in `~/.gektor/credentials/<name>.json`. Stored
secret bytes live separately behind opaque references, with an HTTP purpose,
origin and header binding checked at resolution. Revocation uses a durable
`http-revoked/<name>.revoked` marker. Local filesystem edits/removing markers are outside this
operator API; the store does not defend against the owning OS account.

## Workflow artifacts

`workflow artifacts [-workspace dir] <run-id>` lists immutable artifact metadata.
`workflow export-artifact [-workspace dir] <run-id> <artifact-id> <destination>`
verifies the saved bytes and copies them to an explicit workspace-relative path.
The destination parent must exist. Export refuses existing files and paths outside
the workspace. These operator commands acquire the run lease; a currently executing
run reports that it is in use. Paused and completed runs are available.

`workflow prune-artifacts [-workspace dir] -older-than 168h` deletes artifacts of
completed, failed or cancelled runs whose finish time is older than seven days.
`-older-than` is required and must be positive. Active, interrupted and waiting-review
runs are retained. This command preserves run history and structured records.

`workflow prune-runs [-workspace dir] -older-than 168h` removes old completed,
failed or cancelled runs, their artifacts and linked terminal jobs. The finish
time must be strictly older than the positive `-older-than` age. Live run leases,
waiting/review/interrupted states, missing finish times and linked non-terminal
jobs prevent removal. Recipes, schedules and structured records are preserved.
Removing a run also removes its invocation/attempt history and callback receipts;
removing a job ends its submission deduplication window. Both commands return
`pruned_runs`. Retention is explicit; no background cleanup runs automatically.

Artifact deletion finishes before quota is released. Run/job history deletion
commits together afterward. If history deletion fails, artifacts may already be
gone; retry the command to finish. Tiny persistent run lease files remain.
Deleted SQLite pages can be reused; pruning does not shrink the database file.

The shared artifact budget is 1 GiB and 4,096 artifacts per workspace in the same
workflow store, across workers and independent CLI processes. Published bytes,
writing reservations and pending deletions count toward it. Per-artifact 16 MiB
and per-run 256 MiB/256-artifact limits still apply. Temporary reservations wait
with cancellation; published capacity requires explicit pruning. These limits
cover stored artifacts, not total filesystem usage, database size, CPU or memory.

Reusable recipes use the `workflow_call` node and declare named `outputs`.
Completed run/review summaries include those outputs. Nested reviews use qualified
step IDs such as `daily/save`; the CLI prints the exact pending ID. Submit and
schedule snapshot the root recipe and all called recipes together. See
[subworkflows](recipes.md#reusable-subworkflows) for syntax and limits.

## Create and run from the command line

Use `gektor workflow draft recipe.json [agent flags] "task"` for a constrained
authoring session. It can read documents, inspect or preview images, list archive
contents and save only that recipe; it cannot execute the recipe, write image variants or launch processes. Schema
details are loaded through `workflow_schema`, rather than added to every prompt.
For known nodes, `workflow_schema {"operations":["run_program"]}` returns only
their schemas and contracts. With no arguments the tool returns a compact list
of operation names. Use `all_operations: true` for the full catalog. These
operation queries cannot be combined with `record_kind`.

The author must actually save and successfully validate the selected recipe
before its run can report success. Verification revalidates the current file
with the same input arguments, so a later edit cannot reuse stale validation.

A save alone checks only the definition's structure. Validation does not establish
image compatibility or execute any operation. When inputs or profiles are unavailable, the author can explicitly verify
the root draft with `workflow_validate` and `"draft":true`. The verification
report states that runtime checks are pending.

Run `gektor workflow validate [flags] recipe.json` and
`gektor workflow run [flags] recipe.json` to execute without an agent session. Only `model_generate` constructs a model client.
`-inputs inputs.json` supplies a workspace JSON object. See the
[CLI reference](cli.md#saved-workflows) for permissions, flags and drafting limits.

## CLI review guidance

When `workflow run` or `workflow review` pauses for review, stderr shows inspection,
approval and rejection commands with the actual run ID and pending step. Commands
retain the workspace and existing allow/deny rules; approval does not grant additional
permissions. Stdout remains JSON. Use the run ID, not a step name, for `inspect` and
`review`; `workflow runs -workspace <dir>` lists runs for that workspace.

## Windows launchers

`start-tui-agent.cmd` opens Agent; `start-tui-workflows.cmd` opens Workflows.
Both restore saved settings. Browser access is optional with `-browser chrome`.
In a source checkout it rebuilds the binary first; release archives use the
included executable without requiring Go.

The root also has `run-cli-agent.cmd`, `run-cli-workflow.cmd` and
`serve-workflows.cmd` for CLI use. Relative paths use the caller's folder.
See [launchers and helpers](../../scripts/README.md) and [demos](../../examples/demos/README.md).
No backend launchers are included.

| Launcher | Purpose |
|---|---|
| `start-tui-agent.cmd` | Open Agent with saved settings |
| `start-tui-workflows.cmd` | Open Workflows with saved settings |
| `run-cli-agent.cmd [flags] "task"` | Run one Agent task |
| `run-cli-workflow.cmd [flags] recipe.json` | Run one saved recipe |
| `serve-workflows.cmd [flags]` | Run the workflow worker until stopped |

Relative paths use the caller's current directory, even when the launcher is
installed elsewhere. Keep flags before task text or the recipe path. Launchers
do not choose a backend or grant permissions. Agent CLI uses normal flag/profile
defaults; workflows use the profiles named by their model nodes.

### Git Bash and Linux

Each application launcher above has a `.sh` counterpart beside it. In Git Bash
on Windows, run `bash ./start-tui-agent.sh`; on Linux, run
`./start-tui-agent.sh`. Use `./run-cli-agent.sh [flags] "task"`,
`./run-cli-workflow.sh [flags] recipe.json`, or `./serve-workflows.sh [flags]`
for CLI use. Arguments and exit codes pass through unchanged; relative paths
use the caller's directory. Source checkouts build first; extracted releases use
the included binary. Bash launchers return immediately on failure without a pause.

## Saved MCP binding management

`mcp inspect ID` prints non-secret current endpoint metadata, revision and
revocation status without connecting. `mcp revoke ID` permanently disables the
saved name, including retained sessions. `mcp disable ID` remains reversible.
See [MCP management](../guide/extensions.md#saved-mcp-servers) for setup and
other management commands.

## SSH connection management

```powershell
.\gektor.exe ssh list
.\gektor.exe ssh save staging staging-profile.json
.\gektor.exe ssh check staging
.\gektor.exe ssh inspect staging
.\gektor.exe ssh revoke staging
.\gektor.exe ssh delete staging
```

`save` reads one reference-only profile JSON object and adds or replaces the named
connection, preserving other entries. `check` verifies host key and authentication
with a 30-second limit; it does not run a command or test SFTP. These commands need
no model backend. Services read current bindings on each call. `inspect` returns
non-secret endpoint metadata, revision and revocation status. `revoke` permanently
disables that name, including in running services; deleting and saving the name
again does not restore access.
See [SSH setup and credentials](ssh.md#supplying-credentials-in-the-cli-and-tui).

SSH profiles may use `password_ref` or `passphrase_ref` IDs created through the
Windows TUI's masked prompt. They are alternatives to the corresponding `_env`
fields. `ssh list` shows IDs, never the saved values. There are no raw-secret CLI
flags. See [saved credential storage](ssh.md#saved-passwords-and-key-passphrases).

## Read-only references

Repeat `-read-reference <absolute-directory>` to grant `list_files` and
`read_file` access to reference folders for this launch. Each folder may be
on a different drive. Use absolute paths when asking Agent to read a reference.

In the TUI, run `/reference <absolute-directory>` once per folder. Use
`/reference` to see the current list. TUI grants clear when you switch or
start a chat. Reference folders do not supply automatic instructions or skills.
