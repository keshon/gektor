# Recipe format and execution

Look up recipe structure, data mappings, conditions, reviews and reusable calls. The [workflow guide](../guide/workflows.md) covers opening and running a recipe.

## Recipes and storage

A recipe is a JSON file that describes steps, their inputs and their connections.
A run is one execution of that recipe. It records the input values, results and
status separately from the recipe file.

Recipes live inside the selected workspace. Runs and other workflow state live
under `~/.gektor/workflows/`, separated by workspace. See
[saved data](configuration.md#saved-data) for the locations.
There is no shared template library yet. Copy a recipe into another workspace
to use it as a starting point, then check its paths and profiles.

Schedules start workflows at set times. Manage them in the
[TUI editor](../guide/automation.md#schedule-a-workflow), through agent tools or with the
[CLI and service](cli.md#workflow-queue-and-service). The workflow service must
be running for scheduled jobs to execute.

## Inputs and data flow

Set `version` to `4`. Use `$input` for a declared input and `$step` for
another step's result.

```json
{
  "version": 4,
  "name": "Resize and compare",
  "inputs": {
    "source": {"type": "string", "required": true},
    "destination": {"type": "string", "default": "web-images"}
  },
  "steps": [
    {"id": "write", "tool": "image_variants", "args": {
      "paths": [{"$input": "source"}], "widths": [320],
      "out_dir": {"$input": "destination"}
    }},
    {"id": "compare", "tool": "image_compare", "args": {
      "paths": [{"$input": "source"}, {"$step": "write", "pointer": "/items/0/output"}]
    }}
  ]
}
```

Validate and execute with the same inputs:
`{"recipe_path":"recipe.json","inputs":{"source":"input.png"}}`.
Each run independently reads the saved recipe and binds its inputs.

Input types are `string`, `integer` (signed 64-bit JSON integer), `number`,
`boolean`, `array` and `object`. Unknown inputs, invalid defaults and missing
required values fail before execution. An omitted optional input cannot be
referenced unless it has a default. Input values cannot contain the reserved
`$input` or `$step` reference objects. No string interpolation or code evaluation
is performed.
Reference-like strings such as `"{$input:source}"` are rejected in
image paths; use `{"$input":"source"}` as the entire value instead.

`pointer` uses JSON Pointer syntax: `/items/0/output` selects a field in an
earlier result; `~1` escapes `/` and `~0` escapes `~`. An omitted or empty pointer
selects the whole result. References determine execution order regardless of array position. Self references,
unknown references and dependency cycles are rejected.
Missing output fields and wrong resolved argument types fail the dependent step;
remaining steps are skipped. Validation checks templates, not future output
values or file existence.

There are at most 32 inputs, 64 KiB of bound inputs or resolved step arguments,
64 levels of argument nesting and at most 1 MiB (1,048,576 bytes) per step
result. Count the complete JSON returned by the step, including escaping,
metadata and the collection wrapper. Model results include both `text` and
`data` when a schema is supplied. Node-specific overflow errors are listed
below. If a node returns oversized output anyway, the engine rejects the
result and records only a diagnostic prefix. Run records retain the original
definition, bound inputs and each step's resolved arguments. The user store is
outside ordinary workspace file access, but programs running as the operator
can still change it. Do not pass secrets as inputs.

## Graphs, iteration and reviews

### Ordering and conditions

Use `depends_on: ["prepare"]` to wait for a step without reading its output.
A `$step` reference adds a dependency automatically. The validator rejects
cycles and unknown dependencies. The runner executes steps sequentially and
uses array order to choose among ready steps. Within a collection step,
items can run concurrently when the operation supports it.

`when` accepts a boolean or a typed input/output reference resolving to one.
False skips that node. `merge: "all"` (default) requires all dependencies to
complete; `merge: "any"` requires at least one. A reference to a skipped output
still fails; merges do not invent missing values. The run stops on failure.
Check `skip_reason` in `workflow run` or `workflow inspect -view steps` for
a false condition or an unmet dependency. For skipped collection items,
use `workflow inspect -view invocations` to see why dispatch stopped.
If only one branch can run,
keep references to its results inside that branch.

### Collection steps

`for_each` accepts up to 10,000 complete argument objects, or a reference resolving
to that array. The ordinary 64 KiB argument limit also applies. Set `args` to `{}`.
For `workflow_call`, use the child input mapping described under reusable subworkflows.
Every item is validated and authorized separately. `concurrency` defaults to 1
and accepts 1–32. Values greater than 1 require the operation's explicit
`concurrent` contract; this is independent of read-only and retry-safe status.
The bundled script and HTTP operations support concurrent invocations.

A run has at most 100,000 invocation slots, counting recipe steps and all
collection items. A collection reserves its entire array before any of its
items execute. If it does not fit, that step fails even with `on_error: "collect"`;
earlier effects remain recorded. Failed and skipped items retain their slots,
and review continuation retains the same budget. Retries reuse an item's slot
and remain subject to the separate attempt limit.

Results retain input order, even when items finish out of order. Each item has
`index`, `status`, optional `output` and optional `error`. For example:

```json
{"items":[{"index":0,"status":"completed","output":4},{"index":1,"status":"failed","error":"site unavailable"}]}
```

`on_error` defaults to `stop`, which cancels and joins in-flight work after the
first observed failure. `on_error: "collect"` retains operation failures and
continues other items so a report can inspect both successes and failures.
Operations classify their own collectable failures. The bundled script and HTTP
nodes do this; unclassified errors from other operations remain terminal.
Permission, validation, malformed-output and checkpoint failures still stop the
run. Cancellation is never collected as success. A completed map can contain
failed items; inspect their statuses. Total collection output is bounded to 1 MiB.
The runner checkpoints before effects and retains partial outcomes. It waits
for all started workers before returning. Completed effects survive cancellation. `concurrency` and `on_error` apply only to `for_each` steps.

The [collection report example](../../examples/workflows/collection-report/README.md)
runs this behavior without a model or network.

### Review before execution

`review: true` pauses before an operation, after resolving its arguments.
Use `workflow inspect` to examine it, then `workflow review -decision approve
<run-id> <step-id>` to continue the saved snapshot. Completed steps are not
repeated. `-decision reject` cancels the remaining work. Permissions are checked
again when continuing. The agent cannot approve its own run.

### Retry an operation

`retry: {"max_attempts": 2, "delay_ms": 250}` is allowed only for nodes explicitly
declared retry-safe. There are at most three attempts and a ten-second delay.
Optional `codes` restricts retries to exact operation failure codes, for example
`retry: {"max_attempts": 2, "delay_ms": 250, "codes": ["http_request_failed"]}`.
Omitted or empty `codes` accepts any typed operation failure. Codes are
case-sensitive, unique, at most 32 entries of 1–64 bytes, without surrounding
whitespace. Unknown codes match nothing; they do not grant retry safety.
An operation without a code uses `operation_failed`. `http_status` covers all
unsuccessful HTTP statuses, so it does not distinguish a 404 from a 503.
Every attempt records its error and typed failure code, including attempts before
a later success. Error routes run only after retry exhaustion or a nonmatching
failure; finalizers follow the settled result. Cancellation (including typed
context cancellation/deadline errors) and checkpoint failures stop retries.
Permission and output-contract failures are not
retried. Record writes and model calls are not automatically
retried. A crash during an operation remains interrupted; the service does not
infer whether an external effect happened.

`node_version` defaults to 1. A recipe requesting another version fails unless
that exact version is registered. This is separate from the recipe format version.

## Keyed joins

`workflow_join` joins two arrays using `left_key` and `right_key` JSON Pointers.
An empty pointer selects the item itself. Supply `mode` as `inner`, `left` or `full`:

- Inner returns matching pairs.
- Left also retains unmatched left items with a null right side.
- Full also appends unmatched right items with a null left side.

Output is an array of `{"left": ..., "right": ...}` objects. Fields are kept on
their own sides, so equal field names never overwrite each other. Matches follow
left input order, then right input order for each left item. Duplicate keys produce
all matching pairs; unmatched right items follow their input order.

Keys must be strings or integer literals. Values are never coerced: `"1"` differs
from `1`, and integers keep their precision. Decimal/exponent notation, booleans,
objects, arrays, null and missing keys are rejected, even when the opposite input
is empty. Integers compare by value, including negative zero. Encoded keys and
pointers are limited to 1,024 bytes. Both arrays are validated before any output
is returned; an empty join result is `[]`.

Each side permits at most 10,000 items, subject to the existing combined 64 KiB
resolved-argument limit. Duplicate expansion is bounded to 10,000 output pairs
and 1 MiB; exceeding either limit fails instead of truncating. Runtime data/key
and expansion errors use `join_failed` and can be handled by an error route.
Schema, permission and cancellation failures retain their normal handling.

The node uses ordinary data dependencies and checkpoints. With the default
`merge: "all"`, a skipped source skips the join; it is not treated as an empty
array. `merge: "any"` does not supply missing outputs either. Supply an explicit
empty array or arrange an executed fallback source when that is what you mean.
Completed joins are retained across continuation. The same operation is available
in the editor and executes for real in fixture mode.

The [keyed join example](../../examples/workflows/keyed-join/README.md) includes a
left join and a fixture that detects changes to its result.

## Error routes and finalizers

An error route names the ordinary step whose operation failure should trigger it:

```json
{
  "id": "notify",
  "tool": "artifact_write",
  "on_failure": "fetch",
  "args": {
    "name": "failure.txt",
    "text": {"$step": "fetch", "pointer": "/error/message"}
  }
}
```

`on_failure` adds an ordering dependency on `fetch`. The route runs only when
that step has a typed operation failure; success or skipping leaves the route
skipped. Additional dependencies still follow the normal `merge` rules. Routes
may have conditions, reviews, waits, collections or child calls. A route targets
an ordinary step, not another error route or finalizer. Several routes may
observe the same source failure. For a multi-step error-handling graph, use a
child recipe as the route's operation.

A typed failure is recorded separately as `failure:{"code":"…","message":"…"}`.
For references, the failed step exposes `{"error":{"code":"…","message":"…"}}`.
The original partial operation output remains in the stored invocation's
`output` for inspection; it is not returned as a successful `$step` value.
Collection item records and outcome arrays also retain typed `failure` metadata.
`on_error: collect` requires a typed operation failure, including on resume.
Cancellation and deadline expiry stop collection even inside a wrapped error.

Native operation failures use these codes:

| Node | Codes |
| --- | --- |
| HTTP | `http_status`, `http_request_failed`, `http_response_failed`, `http_response_too_large`, `http_response_invalid_json`, `http_response_encoding`, `http_redirect_limit` |
| [SSH](ssh.md) | `ssh_connect_failed` (TCP dial), `ssh_exit` and `ssh_output_too_large` (commands only) |
| Isolated script | `script_failed` |
| Keyed join | `join_failed` |
| Callback wait | `callback_expired` |
| Native process | `process_exit`, `process_output_too_large` |
| Model generation | `model_request_failed`, `model_incomplete`, `model_response_too_large` |

Process exit/overflow failures are routable only after stdout/stderr artifacts
are saved. Failed artifact writes remain immediate stops. Startup failures,
process supervision errors and timeouts are not classified as operation failures.
Model profile resolution, request limits and structured-output validation also
remain immediate stops. A provider error, incomplete generation or oversized
response is routable, but model/process nodes still forbid automatic retries.
Authenticated HTTP requests require both `credential` and `credential_revision`.
Use the non-secret revision from `workflow inspect-credential <name>`; it pins
the origin/header/source binding while resolving the current secret at dispatch.
Revocation or metadata drift stops before the request, even after review/waits.
See [credential commands](cli.md#workflow-credential-references).

HTTP URL/DNS destination policy denials remain immediate stops. Context
cancellation and deadline errors retain their identity through HTTP redaction.

Nodes without a specific code use `operation_failed` when explicitly marking an
operation failure. Only explicitly typed failures are routable; other nodes'
plain errors stop execution. This boundary prevents a permission, schema, path,
artifact-store or checkpoint failure from silently becoming ordinary error-branch
data. Record/artifact nodes retain this conservative boundary; no blanket error
wrapping is applied. A typed failure does not establish whether an external effect
happened and does not grant permission to retry it.

After a typed operation failure, remaining ordinary work in that scope is
skipped. Matching error routes may execute, followed by finalizers. Neither an
error route nor successful finalization turns the run into success: the scope
finishes `failed` and reports its first operation failure. Later route/finalizer
failures remain inspectable without replacing that primary cause. Successful
`on_error:"collect"` collections still return their item outcomes normally; they
do not trigger an error route on the collection container.

A finalizer is an ordinary operation marked `finally:true`:

```json
{"id":"finish","tool":"artifact_write","finally":true,"args":{"name":"finished.txt","text":"finished"}}
```

Finalizers run after ordinary steps and error routes settle, on success or typed
operation failure. Their position in the saved file does not move them ahead of
that work. Explicit dependencies and references can order finalizers relative to
each other; ordinary work and error routes cannot depend on a finalizer. A step
cannot combine `finally` and `on_failure`. `depends_on` on a finalizer orders
settled work rather than requiring success. A reference still needs a value:
referencing a skipped step or a nonexistent field is a contract error. Prefer
static finalizer arguments or references known to exist on both paths.

Each route and finalizer keeps its own permission and argument/output checks.
Cancellation, permission denial, invalid contracts and checkpoint failures stop
execution immediately; they do not dispatch more routes or finalizers. Such an
immediate-stop error takes precedence in the returned error; earlier operation
failures remain in inspection. Finalizers are not process-exit cleanup and do not run while a process is stopped.

Reviews and durable waits retain the original failure until continuation.
Completed routes/finalizers are not repeated. A process stopped during their
active effects remains interrupted and needs explicit operator recovery. Known
typed failures can be retained during that recovery while remaining uncertain
operations still require decisions. Frozen child scopes use the same rules;
an uncollected child failure reaches its caller as a typed operation failure.
Declared output collection is skipped when the scope fails.

See the [error-routing example](../../examples/workflows/error-routing/README.md)
for a model-free recipe that writes failure and finalization artifacts.

## HTTP requests

`http_request` uses public HTTP(S) destinations. URL and DNS checks apply to every
request. The default method is GET, timeout is 30 seconds (maximum 120), and
redirects are disabled. The timeout covers the complete redirect chain.

`query` is an object of string arrays, for example `{"tag":["go","tui"]}`.
Its keys replace matching query keys in `url`; other keys remain. Values are URL
encoded before authorization, so permissions check the URL that is sent.

| `body_format` | Input | Content type |
| --- | --- | --- |
| `json` (default) | Any JSON value in `body`; omit it for no body | `application/json` |
| `text` | A string in `body` | `text/plain; charset=utf-8` |
| `form` | Object of string arrays in `body` | `application/x-www-form-urlencoded` |
| `artifact` | `body_artifact` ID from this run, without `body` | Artifact's detected media type |

Inline request bodies are limited to 64 KiB. Artifact uploads read and verify up
to 16 MiB from the existing run store before sending. `headers` accepts `Accept`
and `Content-Type`; an explicit content type overrides the format's default.
Credentials still use named, revision-pinned bindings, never literal headers.

| `response_format` | Output |
| --- | --- |
| `auto` (default) | UTF-8 `body`, plus `data` when the body is valid JSON |
| `text` | UTF-8 `body`, without parsed `data` |
| `json` | UTF-8 `body` and `data`; invalid JSON fails even on a 2xx status |
| `artifact` | Stream into run storage; return `artifact` metadata and an empty `body` |

Inline responses default to a 256 KiB limit. Artifact responses require an
`artifact_name` filename and default to 16 MiB. `max_response_bytes` can lower
either limit. Use artifact mode to preserve binary data; non-UTF-8 inline bodies
are rejected. The existing artifact store
owns publication, integrity, per-run quotas and cleanup; no workspace file is
created. Reference `/artifact/id` in a later request's `body_artifact` to upload
those bytes, including after review. See the [download example](../../examples/workflows/http-artifact/README.md).

Results include `status_code` and selected `headers`. Defaults are Content-Type,
Retry-After and X-RateLimit-Limit/Remaining/Reset. `response_headers` adds up to
16 named headers; Cookie, Set-Cookie, Authorization and Proxy-Authorization are
refused.
Each selected value is limited to 4 KiB, with 32 KiB in total.

`max_redirects` accepts 0–5. Each destination requires current workflow policy
authorization before dispatch. Relative locations are resolved against the current
URL; private destinations remain blocked. Credentialed redirects must stay on the
same HTTPS origin and re-resolve the pinned source before each request. A redirect
URL containing that source credential is rejected. HTTP 301/302 change POST to
GET; 303 changes non-HEAD requests to GET; 307/308 retain method and body.

Inline output redacts literal, JSON-escaped and URL-encoded source credentials.
Artifact output preserves bytes, so a stream containing any of those values is
rejected and its incomplete artifact discarded. Artifact/store errors, credential
failures and redirect permission denials stop execution; they are not error-route
data. Cancellation retains its identity. Only the typed HTTP failures listed
above are routable.

`status_as_data: true` returns non-2xx statuses without `http_status`; it does not
hide transport errors, invalid JSON in JSON mode, limits or policy denials. A 2xx
body containing a business error remains data: inspect the fields explicitly.
There are no internal retries or rate-limit sleeps. Use visible workflow branches
and waits for those decisions.

## Durable deadline waits

`workflow_wait` persists a deadline and returns control to its caller:

```json
{"id":"delay","tool":"workflow_wait","args":{"delay_ms":60000}}
```

`delay_ms` is required and accepts integer values from zero to 604,800,000
(seven days). The deadline is recorded once with millisecond precision. The run
and step become `waiting`; summaries and inspection expose `resume_at`. No worker
or run lease is retained while waiting. Even a zero delay yields through the
persisted wait state rather than sleeping inside the operation.

Keep `gektor workflow serve -workspace <workspace>` running to continue due waits.
This applies to manual runs as well as queued or scheduled jobs. The worker
prioritizes queued jobs and checks due waits when that queue is empty; a deadline
is eligibility to resume, not a precise delivery-time guarantee. Without the
worker, the run stays waiting until a worker starts. The worker's current policy
must permit `workflow_run` and the remaining operations. Continuation rechecks
those permissions and uses the frozen recipe; completed operations are preserved.

The wait and its deadline commit in one SQLite transaction. Claiming a due run
holds its existing execution lease. Starting continuation consumes the wake-up
before further effects. A process exiting while waiting leaves it resumable;
exiting after execution starts leaves an interrupted run requiring inspection.
No unknown external effect is automatically replayed. The CLI run timeout governs
that active CLI invocation; it is not a stored wall-clock deadline for later
worker continuations.

Waits work inside ordinary child calls, serial child maps and repeated child
workflows. `workflow_wait` cannot use `for_each` or `retry`; place the wait inside
a child recipe instead. A review may precede a wait or occur after it. Cancelling
a waiting queued job makes it claimable immediately so the worker can persist
cancellation without executing remaining operations. Waiting jobs remain active
for queue retention and schedule-overlap rules. At most 1,000 runs may wait in a
workspace store. Waiting-run artifacts are retained.

See the [durable wait example](../../examples/workflows/durable-wait/README.md).

## Callback waits

```json
{"id":"approval","tool":"workflow_wait_callback","args":{"channel":"approval","timeout_ms":60000}}
```

`channel` is an operator-configured HTTP callback channel; `timeout_ms` is a
required integer from 1 to 604,800,000 (seven days). The run becomes `waiting`
and releases execution. Inspection and run summaries expose a `callback` receipt
with `wait_id`, qualified `step_id`, `channel` and `expires_at`. The wait ID is
public routing identity; the channel bearer token grants delivery access.

The worker resumes after an event is accepted, or fails the wait on expiry
without an event. Completed output is `{"event_id":"…","payload":…}`. Bind a
following step with `{"$step":"approval","pointer":"/payload/approved"}`.
Treat payloads as untrusted JSON data. They cannot replace the frozen recipe.

Child calls, serial maps, repeats and preceding reviews use the same continuation
path as deadline waits. The wait node itself cannot use `for_each` or `retry`.
Current worker permissions must allow the callback wait and remaining operations.
The same waiting-run limits and job cancellation rules apply. `resume_at` is the
next worker eligibility time: initially expiry, then immediate after acceptance.
The receipt's `expires_at` remains the original delivery deadline.

See [callback delivery](http-api.md#callback-waits) for authentication, limits,
duplicate responses and the early-delivery restriction. No event is buffered
before its wait checkpoint exists.

## Recovering interrupted execution

A process that stops during active work, or a checkpoint that fails to save, can
leave the run `interrupted`. GEKTOR cannot know whether an SSH command, request
or write finished remotely. Inspect the run, artifacts and external target before
choosing a recovery action. A failed completion checkpoint is not a completed run;
recovery retains already committed effects without executing them again.

`workflow inspect <run-id>` lists uncertain invocation IDs in `uncertain`; child
and collection IDs keep their full scope, for example `call/batch[1]`. Agent
inspection also exposes uncertain operations and recovery history. Inspection
never retries anything.

Only the operator CLI can recover a run. Create a workspace-relative JSON file:

```json
{
  "note": "Checked the target: the request completed successfully",
  "decisions": [
    {
      "step_id": "send",
      "action": "complete",
      "output": {"accepted": true}
    }
  ]
}
```

Then run:

```text
gektor workflow recover -workspace work -recovery recovery.json <run-id>
```

Each uncertain invocation needs exactly one decision:

- `complete` records the verified JSON output without executing the operation.
  The output must satisfy the registered node's output schema. This does not
  create missing artifacts or verify remote success for you.
- `retry` explicitly permits another execution, which may repeat an external
  effect. Omit `output`. Current permissions still apply.

Completed steps and collection items retain their outputs. Child scopes, maps,
repeats, reserved invocation slots and attempt history are preserved. Pure call
binding and wait bookkeeping resume through the existing executor. If a process
stopped between effects and no invocation is uncertain, use an empty `decisions`
array with a note to continue pending work.

The entire decisions document is limited to 64 KiB. A nonblank note of at most
2,000 bytes is required; a run supports at most 32 recovery records. The time,
note, actions and supplied-output SHA-256 digests persist before resumed effects.
Full outputs stay on their invocation, outside the audit history. If execution
stops again, inspect the new checkpoint before making further decisions.

Recovery takes the existing exclusive run lease and rechecks frozen recipe
identity, current registry contracts and permissions. Completed, failed,
cancelled, waiting and actively owned runs cannot be recovered this way. An
unfinished scope containing an untyped failed or cancelled operation is also
rejected. Known typed failures remain settled so pending error routes and
finalizers can continue; this command does not retry those failures. A linked job
with pending cancellation cannot be recovered. Linked jobs retain their original
run ID and cancellation monitor during continuation. A failed recovery commit
prevents dispatch. Recovery is not available to Agent tools or HTTP callers.

## Reusable subworkflows

`workflow_call` invokes a saved recipe using a literal workspace-relative
`recipe_path` and an explicit `inputs` object. Values may use the caller's `$input`
and `$step` references. Called recipes declare an `outputs` object; these named
values become the call step's output. Internal step outputs stay private to the
child's namespace. A top-level recipe may also declare `outputs`, returned in the
completed CLI summary.

Calls instantiate separate execution scopes at runtime from their frozen
definitions. A skipped call creates no child scope. References inside the child
resolve against its own inputs and results. Inspection and artifact ownership use
qualified IDs (`daily/save`); artifacts belong to the parent run. Each child
operation keeps its own permission check. Calling the recipe checks
`workflow_call` against its normalized path, including when continuing a review;
reading its source checks `read_file`. Allowing a call does not override denials
on its operations. A call's `review: true` gates entry at `daily`; reviews inside
the child use their qualified step IDs. Inspection includes call containers,
child operations and output collectors. Rejecting a pending review cancels the
whole run and its paused scopes. Completed child work is preserved on approval.

Scope metadata, invocation state and attempts have separate SQLite rows.
A nested item checkpoint updates that item and enclosing execution statuses
without rewriting frozen scope definitions or unrelated items. All scopes share
the run's 100,000 invocation slots. Calls execute serially; leaf collections inside
the active scope retain their 1–32 worker limit.

Queue submission and scheduling freeze the root recipe and its dependency closure.
Manual runs freeze them at startup. The run hash covers that bundle; the compiled
definition is persisted for review continuation, which does not reread recipe files.
Other workspace inputs, programs and profiles remain live unless captured as artifacts.
Paths inside child recipes remain relative to the workspace, not the child file's
directory. Validation never executes a child. Static inputs are type-checked before
execution; values from earlier steps are checked at the call boundary.

Call limits:

- Four nested calls.
- 16 authored steps per recipe.
- 128 authored step occurrences across the root and called recipes.
- A 64 KiB serialized recipe bundle.
- No recursive calls.

Step IDs cannot contain `/` or begin with `@`; those namespaces belong to composition.
Each local step ID has a 64-byte limit; qualified inspection IDs include its
enclosing call path.

A call can use `for_each` to invoke the same frozen recipe for each child input
object. Keep the literal destination in `args` and put inputs in the array:

```json
{"id":"batch","tool":"workflow_call","args":{"recipe_path":"child.json"},"for_each":[{"text":"first"},{"text":"second"}],"on_error":"collect"}
```

Mapped calls reserve all item slots before starting and instantiate each child
scope when its turn arrives. Child steps consume the same remaining invocation
budget; exhaustion stops execution and preserves earlier effects. Duplicate input
objects have separate identities. Outcomes use the ordinary ordered `items`
envelope. Inspection and artifact ownership use IDs such as `batch[0]/save`.

Calls accept concurrency 1. Each child finishes or pauses before another starts;
leaf collections inside it retain their own concurrency limit. A map's `review`
gates the whole array once. Reviews inside a child pause that item and preserve
earlier completed or collected-failure items. Approval rechecks permissions and
continues the saved child. Rejection cancels pending items and paused scopes.
Calls cannot use `retry`; ordinary nodes inside a child retain their retry rules.
`on_error: "collect"` retains only explicitly classified execution failures;
permission, validation, output-contract, budget and persistence errors remain terminal.

A call can instead use `repeat` for pagination or short polling:

```json
{"id":"pages","tool":"workflow_call","args":{"recipe_path":"page.json","inputs":{"cursor":0}},"repeat":{"max_iterations":100,"until":"/done","next_inputs":"/next","delay_ms":100}}
```

The first iteration uses `args.inputs`. After each child completes, `until`
selects a boolean using a JSON Pointer into its declared output. `true` ends the
repeat and returns that entire final child output. Otherwise, `next_inputs`
selects a complete input object for the next call, replacing the previous inputs.
Missing/null values and wrong types fail explicitly. The next-input pointer is
not read after `until` becomes true. Reaching the limit while it is false fails;
it is not a successful partial result.

All three fields `max_iterations`, `until` and `next_inputs` are required.
The iteration limit is 1–10,000, subject to the shared run invocation budget.
`delay_ms` defaults to zero and accepts 0–10,000 ms between iterations. This delay
occupies the execution slot and is cancelled with the run; it is not durable
and does not provide restart recovery. Repeats cannot combine with `for_each`,
`concurrency`, `on_error` or `retry`. Child operations retain their own retry rules.

Each iteration has its own checkpoint, child scope, permissions and artifact
ownership (`pages[0]/save`). A repeat's `review` gates entry once; child reviews
pause the current iteration. Approval retains completed iterations and rejection
cancels the paused scopes. Interrupted effects are never automatically replayed.
Only the final child output becomes the repeat's output; inspect iteration history
or publish artifacts when earlier pages must remain available.

The [repeated subworkflow example](../../examples/workflows/repeated-subworkflow/README.md)
uses deterministic local pages without a model or remote service.

The [mapped subworkflow example](../../examples/workflows/mapped-subworkflow/README.md)
runs mixed outcomes and duplicate inputs without a model.

Every declared output must resolve. `workflow validate` warns when a declared
output relies on a step that may be skipped. Use an unconditional source or
omit that output. The same check applies to references in finalizers and
`merge: "any"` steps with multiple dependencies. One completed dependency lets
the step start, but cannot supply another branch's missing value. A warning
leaves `valid` true.

If `@outputs` fails, earlier writes still stand. Inspect the run and its
artifacts before starting another run. A new run can repeat those writes.
Constant and input-only outputs are still collected when all effect steps skip.
A skipped call does not collect its child's outputs.

See [the reusable report example](../../examples/workflows/subworkflow/README.md).

## Run records and inspection

Runs, invocations, attempts, queued jobs and schedules are stored transactionally
in `~/.gektor/workflows/<workspace-hash>/workflow.sqlite`.
The workspace hash uses its absolute, symlink-resolved path (case-folded on
Windows). Moving a workspace starts a separate history. The store must be outside
the workspace. `database_path` is absolute; `run_id` is the inspection handle.
The pure-Go SQLite driver builds with `CGO_ENABLED=0`. Collection checkpoints
update the changed invocation. Artifact payloads live in per-run files. GEKTOR does not import old JSON histories or queue files.

Use `gektor workflow runs -workspace .` to list runs, and
`gektor workflow inspect -workspace . <run-id>` for the full record. The model
can use `workflow_inspect` with `{"run_id":"..."}` for a compact summary.
The summary includes execution status, timing, step counts, failures and declared
outputs. The run status `completed` reports execution. A recipe output such as
`status: stale` describes the recipe's own result.

Use `view: "steps"` for a step list, or `view: "step"` with `step_id` for one
step's resolved arguments and output. `view: "full"` returns the full stored
record. Summary and step values use `{value, bytes, omitted}`: `value` contains
the JSON value when present; values over 8 KiB are omitted with their byte size.
Use `pointer` to select a small field before that limit is applied. In summary
view it selects inside the declared outputs; in step view it selects inside
that step's output. For example:

```json
{"run_id":"...","pointer":"/summary/status"}
```

Use `view: "invocations"` to page through invocation metadata without copying
arguments or outputs. `offset` defaults to 0 and `limit` to 50 (maximum 100).
The result includes `total` and, when more entries remain, `next_offset`.
Entries include containers, child scopes and mapped/repeated items, with their
scoped IDs, statuses and attempt/iteration counts. Use that exact ID with
`view: "step"` for values or `view: "attempts"` for retry history. For example:

```json
{"run_id":"...","view":"attempts","step_id":"batch[0]"}
```

Attempt history contains attempt numbers, start/finish times, errors and typed
failure codes, including failures before a later success. It does not contain
separate argument/output snapshots for every attempt; step view shows the
invocation's recorded values. An unfinished attempt stays unfinished in the
record; inspection does not retry it. Pages reflect the current saved run;
inspect a settled run for a stable list while paging.

Inspection reports
`interrupted` when a persisted running run no longer holds its OS process lock;
the recorded status remains unchanged. A crash can leave partial step effects.
Each completed step is saved before the next step is prepared. If saving fails,
execution stops; an effect may have happened even when its result could not be
persisted. Run checkpoints commit transactionally in SQLite. A failed checkpoint
leaves the last committed record for inspection; it does not roll back workspace
or remote effects.

Inspect outputs before rerunning. Earlier writes can survive a failed step.
Use fresh output directories when a recipe creates them. For an interrupted
run, see [Recovering interrupted execution](#recovering-interrupted-execution).

The tool response contains step outcomes, item results and source hashes; full
outputs and recipe source remain in the run record. Start a fresh GEKTOR session
when an update changes tool schemas: old saved activations may be incompatible.

## Image recipe example

Ask GEKTOR:

> Create a recipe for input.png: inspect it, preview 320px and 800px variants,
> then write those variants to a new directory called web-images. Save the
> recipe as recipe.json, validate that file, then run it once and report the saved record path.

```json
{
  "version": 4,
  "name": "Prepare web images",
  "steps": [
    {"id": "inspect", "tool": "image_inspect", "args": {"paths": ["input.png"]}},
    {"id": "preview", "tool": "image_preview", "args": {"paths": ["input.png"], "widths": [320, 800]}},
    {"id": "write", "tool": "image_variants", "args": {"paths": ["input.png"], "widths": [320, 800], "out_dir": "web-images"}}
  ]
}
```

## Fixture tests

Use `workflow test -fixture fixture.json recipe.json` to check captured inputs,
resolved operation arguments, routing and declared outputs with the normal
workflow engine. `script_transform`, `workflow_join`, `workflow_call` input binding and internal
output collection execute their registered pure implementations. Every other
operation uses a fixture response; there is no fallback to real tool execution.
Fixture tests validate the root and child recipes, argument schemas, paths
and recorded responses without resolving live connections. SSH calls still
require an exact `connection_revision` match with the fixture. You can replay
them without `ssh.json`, keys or a reachable server. Use ordinary validation
to check local bindings and a real run to verify external effects.

`workflow capture -workspace . <run-id>` exports inputs and external operation
responses from a completed saved run. Redirect its stdout to a UTF-8 fixture
file, then test the current recipe. The export contains the saved input,
argument and output values. Capture rejects unfinished runs, operator recovery,
reviews and durable waits. Earlier retries need stored typed failure data;
capture does not infer missing attempt outcomes or per-attempt outputs.

Get the format and examples from `gektor workflow schema -fixture` or
`workflow_schema` with `{"fixture":true}`. Real script and join execution
uses normal node permissions. Mocked calls need no live authorization.

A fixture is a separate version 1 JSON object, at most 4 MiB:

```json
{
  "version": 1,
  "inputs": {},
  "calls": [
    {
      "step_id": "fetch",
      "operation": "http_request",
      "node_version": 1,
      "args": {"url": "https://example.com/"},
      "responses": [
        {"output": {"status_code": 200, "headers": {}, "body": "ok"}}
      ]
    }
  ],
  "expect": {"status": "completed", "outputs": null}
}
```

Each call uses an exact scoped invocation ID, operation name, node version and
resolved JSON arguments. Supply 1–3 responses in attempt order. A response has
an `output` JSON value, a typed `failure`, or both. For example, an HTTP 404
can return a response body alongside an `http_status` failure. With
`on_error: "collect"`, replay retains both in the failed item. The engine applies
the recipe's retry and error-routing rules; fixture mismatches are terminal test
errors. Missing, exhausted and unused entries all fail the test. Pure operations
cannot be replaced by fixtures, so changed script logic is actually tested.
Arguments and expected outputs ignore object property order and whitespace;
array order and numeric literals are exact, preserving large integers.

`expect.status` is `completed` or `failed`. Expected failures must be typed
operation failures, with every supplied response consumed. An omitted or null
`expect.outputs` expects no completed declared outputs. Output values are
checked against current node schemas and the expected declared outputs.

Tests run in memory, create no saved run or jobs, and do not approve reviews or
continue durable waits. Those controls are rejected before executing test steps.
Fixtures can exercise child calls, maps and repeats using their scoped IDs.
To require a particular failed invocation, add `failure` to `expect`.
Use the scoped step ID and the final operation code. A different failure
alone will not pass this assertion.

```json
{"expect":{"status":"failed","failure":{"step_id":"fetch","code":"http_request_failed"}}}
```

The [fixture example](../../examples/workflows/fixture-test/README.md) combines
a recorded HTTP response with an actual isolated script.
