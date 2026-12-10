# Working on agent runs

`runner` is the session layer under `internal/agent`. It runs prepared task roles
for CLI, TUI, and RPC. It owns run/resume coordination and reporting; callers own
the workspace, model client, frontend, and operator transport. Service composition
stays in `internal/app`.

## Reading path

- `runner.go`: public configuration, `Session`, and construction; start here.
  Each session owns its inbox and question budget.
- `session.go`: select a role, run or resume, then report the measured outcome.
- `workers.go` and `worker_control.go`: run-scoped read-only workers,
  mailboxes, step checkpoints, and completion collection.
- `frontend_events.go`: adapt agent facts into outcome, step, and usage events.
- `observer.go`: translate low-level Agent observations into existing events,
  attribute nudge replies, and invoke launch observers after event delivery.
- `diagnostics.go`: open a metadata-only run log, coalesce progress, rotate it,
  and restore the frontend sink when the run ends.
- Gate and suspension files: operator questions and permissions; keep their
  execution decisions separate from observation.

## Contracts

`Config.Events` borrows an `events.Sink`. Delivery is synchronous and ordered.
A sink must not call back into its publishing emitter or mutate published nested
payloads. CLI/RPC emit directly; the TUI uses its existing cancellable queue.
No additional event-delivery goroutine is needed.

Transient tool output precedes execution-finished and recorded-result events.
Child envelopes are addressed by the blocking call ID or the live worker ID.
Worker findings enter the parent through collection. Child activity stays
separate from parent usage. `sessionObserver` owns nudge-reply state for one run.

Diagnostics failures are best effort. The run owns `diagnosticLog.Close`, called
after publishers have stopped; closing restores the original frontend sink.
Keep sensitive text and arguments out of the metadata log.

Run `go test ./internal/agent/runner` and use `-race` for delivery or lifetime changes.
API changes also require CLI, TUI, RPC, roles, and event tests. Follow the updated
[Go style skill](../../../.agents/skills/go-style/SKILL.md).
