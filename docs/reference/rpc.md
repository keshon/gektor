# Agent stdio RPC

Use `gektor -serve` to run Agent from another program. Keep stdin open, send a
`run` request, and read events until that request receives its result or error.
If a gate asks for input, answer it with `respond`.

This page covers request methods, event handling and client lifecycle.
Workflow HTTP ingress has a [separate reference](http-api.md).

## RPC over stdio (`-serve`)

Send one JSON request per line on stdin. GEKTOR writes events and responses on
stdout; human-readable messages go to stderr, regardless of `-mode`.

Only one run and one pending gate are allowed at a time. Overlapping run or gate
requests return an error instead of entering a queue.

Launch settings apply to every RPC run: profile identity, generation settings,
permission rules, deterministic checks and `-plan`. Plan mode enforces read-only
tools just as it does in CLI and TUI. `-tui`, inline tasks, `-resume`, `-fork`,
`-answer` and `-image` are rejected with `-serve`: tasks and images arrive in run
requests, and answers arrive through `respond`.

The envelope is JSON-RPC-style, with these differences from full JSON-RPC 2.0:

- Requests use `id`, `method` and `params`; `jsonrpc` is not required.
- Errors contain `message` rather than a standard numeric code.
- Malformed lines receive `{"id": null, "error": ...}`.

## Methods

These lines show the basic run lifecycle. Send `respond` only after a gate asks
for input; send `cancel` when you intend to stop the active run.

```json
{"id": 1, "method": "run", "params": {"task": "add Bye() to sample.go"}}
{"id": 2, "method": "respond", "params": {"answer": "y"}}
{"id": 3, "method": "cancel"}
```

### Start a run

`run` accepts `task` and optional `images`. For example, `"images": ["shot.png"]`
attaches workspace-relative pictures, like CLI `-image`.

Each `run` creates a fresh task. The `run_start` event and successful result
include `session_id` for the transcript and `run_id` for this execution. The
result also contains `answer`. An error has an `error.message` instead.

### Saved sessions

```json
{"id":4,"method":"session.list"}
{"id":5,"method":"session.open","params":{"session_id":"abc12345","start":1,"count":8}}
{"id":6,"method":"session.resume","params":{"session_id":"abc12345","task":"Check the tests"}}
{"id":7,"method":"session.fork","params":{"session_id":"abc12345","task":"Explore another approach"}}
```

- List returns `session_id`, `title` and `updated` for readable CLI/RPC tasks and
  TUI sessions with a matching workspace, newest first. Treat IDs as opaque.
- Open reads the last saved archive. Use `rows`, `total`, `context_start` and
  `last_request` for history and context inspection. Row IDs start at 1.
  Request at most 10 rows. For a truncated row, repeat its ID as `start`
  with `count:1` and its `next_offset` as `offset` (characters).
- Set `structured: true` on every open request to render the conversation.
  Each row keeps its archive ID. Empty rows preserve positions for hidden
  prompts and recalled memory. Assistant rows separate `text`, `reasoning`
  and `tool_calls`. Append continuation text and reasoning to the same row.
  Append each call's `args` and `input_error` by array position. Pair results
  with the latest unmatched call by `call_id`. Offsets belong to one format.
- Add `attachments: true` to structured opens for user `images` (ID and name)
  instead of inline image labels. Keep the first excerpt's images on continuation.
  Fetch a preview with `session.image` using `session_id` and `attachment`
  (for example `attachment:1`). The result is a PNG data URL up to 420 pixels
  on the longest side. Pass `full: true` for the stored original. Missing
  snapshots and workspace-only paths are unavailable. Keep displaying the text.
- Resume writes to the original session. Fork starts a new task from the
  archived messages. Both take optional `task` and `images` and use the
  server's launch settings. Wait for one result before starting another run.

### Operator inspection

Use `gektor sessions list` for the local JSON index before choosing a workspace.
It includes the absolute session directory (`session_path`) without model startup.
Use the directory name for display and the full `session_id` for RPC calls. Start the server in the selected
workspace to open a session. RPC `session.list` stays workspace-scoped.

- `session.compact` uses the TUI compaction policy and keeps the archive.
  The result reports active message counts `before` and `after`. Equal counts mean no reduction.
- `agent.status`, `tools.list` and `memory.list` report the current launch,
  tool inventory and visible facts. Memory accepts an optional `query`.
- `memory.manage` with an empty object returns entries, the text limit and undo
  availability. Confirm changes with `confirm: true` and action `save`, `edit`,
  `delete` or `undo`. Edits and deletions require the original ID and revision.
  Changes require an idle Act launch. Undo lasts for one change in this launch.
- `mcp.manage`, `tools.preferences` and `spend.manage` read the current server
  inventory, media executable settings and spend ledger at idle. Changes
  require confirmation. Restart the launch after saving executable or spend
  settings. A ledger refresh does not fetch a provider balance.
- `permission.list` returns rules in evaluation order. `permission.check` takes
  `tool` and `resource` and evaluates policy without executing the tool.
- `process.list` lists this launch's managed processes. `process.inspect` takes
  `id` and returns a snapshot with bounded output. To stop a process, confirm
  with the operator and send `process.stop` with `id`, the exact `started`
  timestamp from the snapshot, and `confirm: true`. OS PIDs are not accepted.

### Manage saved sessions

When a session has a saved profile, its summary includes `launch_profile`.
Resume and fork require an RPC process launched with that profile.
Older sessions without a binding use the current profile.

Use IDs returned by `session.list`. Pinned sessions have `pinned: true`.
While idle, rename a session, set its pinned state or permanently delete
its saved directory. Ask the operator before sending a confirmed deletion.

```json
{"id":11,"method":"session.rename","params":{"session_id":"abc12345","title":"Backup review"}}
{"id":12,"method":"session.pin","params":{"session_id":"abc12345","pinned":true}}
{"id":14,"method":"session.compact","params":{"session_id":"abc12345","confirm":true}}
{"id":13,"method":"session.delete","params":{"session_id":"abc12345","confirm":true}}
```

File permission events can carry a full operator-only `proposal` alongside
the abbreviated prompt. Discard it when the gate closes. Approval fails
if the source changed while the operator was reviewing it.

### Active input

```json
{"id":8,"method":"input.steering","params":{"run_id":"R","enabled":true}}
{"id":9,"method":"input.submit","params":{"run_id":"R","text":"Only review the changes"}}
{"id":10,"method":"input.list","params":{"run_id":"R"}}
{"id":11,"method":"input.edit","params":{"run_id":"R","id":1,"text":"Review tests first"}}
{"id":12,"method":"input.remove","params":{"run_id":"R","id":1}}
```

Use the current `run_id` in place of R. Each response contains the run ID and
pending `items` with `id`, `text` and `received`. Received items cannot be
edited or removed. Steering controls admission of new tools. It leaves running
tools alone. Keep drafts for a future turn in the client.

For the shared TUI preference, call `input.steering` with `{"persist":true}`.
It returns `enabled`. Include `enabled` to save a change and the current `run_id`
to apply it during a run. Run-only changes omit `persist` and do not write settings.

Include `params.run_id` with `respond` and `cancel` to reject stale controls
after switching sessions. Older clients may omit it.

### Workflow editor

```json
{"id":13,"method":"workflow.schema"}
{"id":14,"method":"workflow.schema","params":{"operations":["http_request","script_transform"]}}
{"id":15,"method":"workflow.validate","params":{"recipe":{"version":4,"name":"Double","steps":[{"id":"calc","tool":"script_transform","args":{"code":"return input * 2","input":3}}]}}}
```

Schema lists names by default. Request selected operations, `all_operations:true`
or `fixture:true` for contracts. Validate takes the unsaved recipe object and
returns `valid` plus diagnostics on failure. Use `step_id` and `pointer` when
present to highlight a field. This is the root-only `workflow validate -draft`
check. It neither writes files nor runs steps. Keep canvas positions and groups
outside the recipe.

### Workflow execution and history

```json
{"id":16,"method":"workflow.run","params":{"recipe_path":"numbers.json","inputs":{"numbers":[2,3,5]}}}
{"id":17,"method":"workflow.runs"}
{"id":18,"method":"workflow.inspect","params":{"run_id":"W","view":"step","step_id":"double"}}
{"id":19,"method":"workflow.review","params":{"run_id":"W","step_id":"double","decision":"approve"}}
```

- `workflow.run` reads a saved recipe. Add a `recipe` object to execute an
  unsaved draft at that logical workspace path without replacing the file.
  Both paths enforce permissions and freeze the recipe and its children.
- `workflow.runs` returns the workspace's run summaries. Pass a summary's
  `id` to `workflow.inspect` as `run_id`. Views are `summary` (default),
  `steps`, `step`, `attempts`, `invocations` and `full`. Use `step_id` for
  step or attempts, `pointer` for summary or step, and `offset` and `limit`
  for invocations. See [inspection](cli.md) for size limits.
- A `waiting_review` result ends the RPC request. Show the stored step and
  submit an explicit operator decision, `approve` or `reject`. Approval resumes
  the frozen run, even after a process restart. A permission gate during
  execution still requires a separate `respond`.

Each execution, review, history or test request occupies the same single
active slot as Agent. Wait for its response before sending another one.
Plan mode allows history and inspection, but blocks execution, tests and review.

| Event | Desktop action |
| --- | --- |
| `workflow_start` | Keep its temporary `run_id` for `cancel` and `respond`. |
| `workflow_run` | Save `workflow_run_id` when a new persistent run starts, even if execution later fails. |
| `workflow_step` | Update a root node by `step_id` and `status` after a saved checkpoint. Review can re-emit the initial state. |

Use the **persistent** ID (`workflow_run_id` in events, `run_id` in the
execution result) for history and review. Use the **temporary** ID only
for controls on the active request.

### Test Step and Pin

```json
{"id":20,"method":"workflow.test","params":{"recipe_path":"feed.json","fixture_path":"success.json"}}
{"id":21,"method":"workflow.test_step","params":{"recipe_path":"feed.json","step_id":"format","pins":{"fetch":{"status_code":200,"headers":{},"body":"ok"}}}}
```

Both methods accept an optional unsaved `recipe` and run in memory.
`workflow.test` checks the whole [fixture](recipes.md), including expectations
and unused responses. `workflow.test_step` previews one root step and its
dependencies. Send `inputs` or an inline `fixture` containing its own inputs.
Preview uses the fixture's calls without checking whole-run expectations.
External operations need a matching response or a pin. Pure steps execute
locally under their normal permissions.

A pin maps a root step ID to literal JSON output. It replaces that step
and cuts off its upstream execution. The client owns pins. Remove a key
to unpin. Real runs reject pins. The recipe and children must still compile,
and required recipe inputs must be supplied. Unpinned reviews and durable
waits in the selected branch require a real run.

The preview returns overall `status`, step summaries in `steps`, the target's
resolved `input` and `output` when available, and the IDs actually `pinned`.
Check the target's own status and `skip_reason` before offering to pin it.
A completed graph can contain skipped steps.

### Answer a gate

`respond` sends raw answer text to the currently suspended gate. The server
interprets permission and approve/reject answers. A reply with no pending gate
is refused.

For permission requests:

| Answer | Effect |
|---|---|
| `y` or `yes` | Allow the pending call |
| `a` or `always` | Allow the pending call and the same tool and target for this session (one RPC `run`); SSH commands share their endpoint, other resources stay exact |
| `n: <note>` | Deny and attach the operator's redirect note to the refusal the model sees |
| Other text | Deny |

### Cancel a run

`cancel` aborts the active run. Its acknowledgement does not mean cleanup has
finished. Wait for the original `run` response before starting another run.

## Events (no id)

Events share the vocabulary used by CLI `-mode json`, so a client can use the
same parser for both. These are representative event lines:

```json
{"seq": 1, "event": "run_start", "task": "..."}
{"seq": 2, "event": "step", "label": "", "step": 0, "tool_calls": [{"name": "read_file", "args": "{...}"}]}
{"seq": 3, "event": "tool_result", "call_id": "call_1", "text": "...", "failed": false}
{"seq": 4, "event": "usage", "step": 0, "prompt": 2100, "completion": 120, "cached": 0}
{"seq": 5, "event": "awaiting_input", "kind": "permission", "id": "", "tool": "read_file", "resource": ".env", "prompt": "[permission] read_file on \".env\""}
{"seq": 6, "event": "input_answered", "kind": "permission", "id": ""}
{"seq": 8, "event": "result", "answer": "..."}
{"seq": 9, "event": "finding", "scope": "per-edit", "rule": "secret-aws", "path": "settings.txt", "line": 3, "summary": "possible secret (secret-aws)"}
{"seq": 10, "event": "nudge", "kind": "truncated", "text": "[harness] ..."}
{"seq": 11, "event": "delta", "text": "partial answer..."}
{"seq": 12, "event": "reasoning", "text": "partial deliberation..."}
```

Use the sections below to decide which events update the display, require an
answer or carry the final result. Events are separate from the response to the
original request ID.

## Permissions and questions

`awaiting_input` pauses for an answer. Its `kind` is `ask_user`, `permission` or
`budget`. `input_answered` reports that an answer was supplied.

Permission gates carry `tool`, `resource` and the operator-facing `prompt`, so
the client can show the requested action without reconstructing gate state.
Ask gates carry `prompt` only. Send the answer through `respond`.

## Post-write findings

`finding` reports a deterministic check after a write. Findings are reports,
never approval gates.

| `scope` | Content checked |
|---|---|
| `per-edit` | Content a tool addressed by `path` |
| `session-end` | Every path changed by the run, including changes from shell redirections, MCP writes and background jobs |

Both scopes are produced by every frontend that reports findings: TUI, print
and json. They share a deduplication cache within a run. A file that stays dirty
is reported once rather than once per pass.

## Harness notices and saved history

`nudge` reports a queued harness notice. Its `kind` is `overflow`, `truncated`,
`leak`, `compact`, `repeating` or `verification`. The text includes the same
`[harness]` marker used in the model-facing notice.

A queued notice is not proof that a request included it. The `context` event
confirms inclusion and carries `text`, `role`, `request` and `kind`.

Local persistence warnings use `local_warning`. They are not model messages.

Rejected malformed calls retain `raw_arguments` in the archive. They are omitted
from replayed tool_calls and replaced by an explicit model-facing diagnostic.

## Streaming and tool lifecycle

Treat streamed chunks as previews. Replace them with authoritative content when
it arrives:

| Event | Client action |
|---|---|
| `reasoning` | Display streamed deliberation; thinking models emit it before `delta` |
| `delta` | Display streamed answer text |
| `step` | Replace live reasoning/answer previews with the authoritative text |
| `tool_output` | Append a foreground shell output preview to the pending call identified by `call_id` |
| `tool_finished` | Mark execution as returned; this is not a success verdict |
| `tool_result` | Replace that call's preview with its authoritative result |

`tool_output` carries a UTF-8 chunk in `text`. Previews are capped at 48 KiB per
call, followed by a limit notice if needed. They are not added to model history.
Output buffered by a child process appears only when that process flushes it.

`tool_finished` carries `call_id` before ordered result processing.

The first background `child` status links the worker ID in `call_id` to
the original tool call in `fields.parent_call_id`. Inline children use the parent call ID.

`tool_result` carries `status` and a boolean `failed` independent of its text;
older producers may omit `failed`. A status of `skipped_for_input` means new
user input prevented the tool from starting (`failed: false`).

Direct runs also emit `outcome`: `completed`, `failed`, `cancelled` or `incomplete`,
with observed `files`, text `verification`, persistence `warnings`, `open_todos`,
`summary` and the `resume` target. Completion is separate from verification.

`verification_receipt` records the configured check as a structured object:

| Field | Meaning |
|---|---|
| `disposition` | `not_requested`, `not_run`, `passed`, `failed`, `cancelled` or `error` |
| `command` | Configured command, when present |
| `exit_code` | Observed exit code; omitted when unavailable |
| `duration_ms` | Check duration in milliseconds; zero when no check ran |
| `output` | Retained check output, when present |
| `error` | Check execution error, when present |

`not_requested` means no check was configured; `not_run` means a configured check
did not run before the task stopped. A passed check does not establish overall
task correctness. Older records or producers may omit the receipt or send null;
treat that as unknown verification, without inferring a verdict from text.

## Context budgets

`prompt_budget` carries a `report` before each request. It contains
character-based section/tool estimates, followed by backend prompt/cached counts
when available. Reports contain sizes and names, not instruction or conversation
contents.

Backend tokenization can differ from these estimates. Cached tokens still
occupy context.

## Launch configuration

Serve mode shares the CLI's backend, authentication, context configuration,
workspace, permissions, MCP discovery, response/step budgets, streaming, audit
logging and verification settings. `-yes` auto-denies permission Ask requests.

Plan mode is fixed at launch. The client handles slash commands and inline
`@` expansion. Stdout remains protocol output regardless of `-mode`.

## Client behavior

For interactive runs:

1. Keep stdin open while GEKTOR may ask for permission, clarification or budget approval.
2. Send `run` and read the event stream.
3. Answer only after `awaiting_input`. A `respond` request receives its own
   `{"ok": true}` result.
4. To stop, send `cancel`. It also receives a separate `{"ok": true}` result.
5. Continue reading until the original run ID receives its result or error.
   Only then start another run.

### EOF and process shutdown

When stdin closes, GEKTOR drains the active run before exiting. If the run is
already suspended on a gate, it is cancelled because its answer can no longer
arrive. Future gates fail closed; an already-submitted answer is preserved.

Ctrl+C cancels the run and drains process cleanup before exit.

### Input delivery

In-process sessions accept steering through `Session.Submit(text, images...)`.
A `user_input` event acknowledges insertion into saved history and carries
`text` and `images`. Inputs never split tool calls from their results.

RPC `input.submit` uses the same queue and accepts text.

## Example

These one-shot examples require a source checkout and a running local model.
They close stdin after one request, so future gates are denied. Use a persistent
client for interactive runs.

```bash
printf '%s\n' \
  '{"id":1,"method":"run","params":{"task":"what files are here?"}}' |
  go run ./cmd/gektor -serve -backend-kind llama -backend http://127.0.0.1:9931 -workspace ./site |
  while IFS= read -r line; do echo "$line" | jq -c '{event, id, result}'; done
```

PowerShell one-shot (read-only, no interactive replies):

```powershell
'{"id":1,"method":"run","params":{"task":"what files are here?"}}' |
  go run ./cmd/gektor -serve -backend-kind llama -backend http://127.0.0.1:9931 -workspace .
```
