# Model contracts

`llm` defines the shared contract between the agent and an external model backend.
Start with `llm.go`: `Client`, optional streaming, requests, responses, progress,
and usage. Concrete backends live in `chatcompletions` and `responses`.

- `message.go`: message roles, tool definitions/calls, and model-facing history.
- `context.go`: prompt sections, context reports, and fallback token estimation.
- `replay.go`: provider-specific replay state and its matching rules.
- `model_facts.go`: measured model facts shared with consumers.
- `runtime.go`: runtime envelope kinds and the projection from saved provenance.
- Attachment, argument, retry, usage, and reasoning files own their respective operations.

Keep provider encoding and transport quirks in concrete backends. Message values
contain slices and pointers; copying a value does not make it independently mutable.
Token estimates are approximations; backend usage reports remain authoritative.
This package defines no universal client cleanup or concurrency guarantee;
concrete implementations own those contracts. Test files carry a `zz_` prefix so
they sort after production files.

Follow [Go style](../../.agents/skills/go-style/SKILL.md) and
[Go architecture](../../.agents/skills/go-architecture/SKILL.md).
