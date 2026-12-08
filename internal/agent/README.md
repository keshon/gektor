# Working on Agent execution

`agent` owns the model/tool execution loop, its public contracts, and runtime
state. It does not assemble concrete tools or select providers. Task roles are
constructed in `internal/roles`. The session layer is `agent/runner`, and the
stdio transport is `agent/rpc`; both build on this package. Frontends coordinate
sessions through these owners.

## Reading path

1. Start with `agent.go`: configuration, construction, `Run`, `Resume`, and
   `ResumeWithAnswer`. `report.go` defines the observed outcome exposed to callers.
2. Follow `run.go` for the ordinary model/tool cycle. `run_lifecycle.go` owns
   preparation/finalization and per-run state; `budget.go` handles deadlines.
3. For tools, read the contracts in `tool.go`, then `registry.go` for registration,
   schemas, and invocation. `tool_execution.go` covers the whole pipeline in order:
   admission policy, argument validation, execution ordering, and result
   recording. `tool_args.go` interprets the shared argument shape for permissions
   and mutation accounting. Enabled capability tools use the same registry and
   call path.
4. For model context, read `context.go` (request projection, reuse, stance)
   and `capability_prompt.go`. `compact.go` holds the whole compaction pipeline:
   when to compact, response token headroom, complete history-group selection,
   carried extractive facts, and the explicit `/compact` entry point.
   Automatic compaction and overflow recovery size the recent tail by estimated
   tokens. Checkpoints carry recorded changed paths and verification receipts
   alongside archive references for command results.
   `checkpoint.go` handles model-produced checkpoints separately.
5. For persistence and continuation, read `persistence.go`, `questions.go` (which also
   owns the ask_user budget), `inbox.go`, and `suspend.go`.
   `conversation.Snapshot` owns archive/context representation;
   this package coordinates it with runtime state and pending tool calls.
   The steering queue itself lives in `internal/inbox`: the frontend owns one
   per session and the loop only drains it at model/tool boundaries.
6. For completion and recovery, follow `finish.go`, `repeat.go`,
   `run_lifecycle.go` (finalization and the verification receipt), and the
   error paths in `run.go`. Verification and measured effects determine the
   outcome; a model's final text is not itself evidence of successful work.

## Contracts to preserve

- Preserve the order of policy checks, argument validation, effects, result
  recording, and persistence. A refused or malformed call still needs a paired,
  recordable tool result without executing its operation.
- Concurrent read calls may overlap; exclusive calls separate those batches and
  remain in model order. Each batch entry keeps its call, result, and
  execution flags together. Workers update separate entries; completion previews
  follow finish order, and recording waits for all workers and follows model order.
- Working context may be shortened or compacted; the full execution archive
  remains evidence. Do not split tool calls from their results or lose standing
  user instructions, steering, images, or carried facts during continuation.
- Token projection, response headroom, compaction thresholds/cooldowns, and
  overflow recovery work together. Trace the actual outgoing request before
  changing one of these limits.
- Cancellation and budget exhaustion retain accepted input and observed effects.
  Partial model responses and failed tool calls must not become false success.
- `Config.Changes` supplies a stateful change observer. Agent calls `Begin` at
  run preparation and `Observe` during finalization and budget closing. The
  observer owns its baseline and must support bounded scans after cancellation.
- A tool that changes the workspace through another owner (a delegate)
  implements `EffectReporter`. The loop records the reported paths on the tool
  result so compaction keeps them, and counts them only when `Config.Changes`
  is absent. Do not infer those paths from the call arguments.
- A static registry needs only `Config.Tools`. Dynamic catalogs additionally
  supply `Config.Catalog`: the existing catalog owns activation and saved state.
  Startup restores browser selection, restores capabilities, establishes the run,
  then prepares eager tools. Preview must not activate or connect integrations.
  `Config.Browser` owns selection only; persistence captures both owners at
  checkpoints, including failed runs.
- `Config.Paths` supplies workspace argument interpretation. Tool-specific
  resources win; the fallback must authorize both ends of a move. Scoped
  instructions arrive before a mutation is admitted.
- `Config.Outputs` binds the same store to tool execution and result retention.
  Bind it before deriving run deadlines and preserve attachment grants and call
  identity. `Config.Notifications` polls an existing background owner; Agent
  limits the returned text and records it in history.
- `Verify` is one supplied execution operation. Its measured result is recorded
  after the final answer, including failure output, without another model turn.
  `VerifyCommand` identifies a shell check when configured. The report and saved
  run retain its structured receipt alongside the legacy verification text.
  A passed check describes that verifier's result, not task correctness.
  `ToolContext` remains a small adapter for context metadata such as probed vision.
  Neither operation needs a function-wrapping interface.
- Role restrictions apply at execution, including dynamically activated tools.
  Keep concrete tool decisions outside the loop and use its supplied contracts.
- Low-level observation hooks are adapted in `runner.sessionObserver` and
  `roles.childObserver`. Frontends receive the existing `events.Event` vocabulary
  through concrete sinks. Keep preview output, execution-finished, and recorded
  results distinct and ordered; observers must not alter execution outcomes.
- Keep related runtime state private. File organization provides reading paths;
  it does not require subpackages, exported internals, or forwarding layers.

## Tests and verification

Tests follow behavior: registry/validation, execution ordering, completion,
reports, observers, state/resume, questions, and compaction. Test files carry a
`zz_` prefix so they sort after production files. Shared model/tool stubs live
in `zz_test_helpers_test.go`; compaction fixtures live in
`zz_compact_helpers_test.go`. Prefer existing behavioral regressions over tests
that assert filenames or implementation shape.

From the repository root:

```sh
go test ./internal/agent
go test -race ./internal/agent
go test ./cmd/... ./internal/...
```

Changes to public contracts also require checking roles, tools, the runner, and
frontend callers. Follow the
[Go style skill](../../.agents/skills/go-style/SKILL.md).
