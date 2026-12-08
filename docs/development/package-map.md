# Package map

One paragraph per package: who it is, what it owns, and who consumes it.
[ARCHITECTURE.md](../../ARCHITECTURE.md) explains how the pieces interact;
this page answers "where does this live and who is allowed to depend on it".
The import boundaries themselves are enforced by
`TestConventions/package-layers`; when a package moves, update both places.

Reading order for a newcomer: `cmd/gektor` → `internal/app` → `internal/agent`
→ `internal/roles` → `internal/agent/runner` → `internal/agent/rpc`, then branch
into tools, capabilities and frontends as the task requires.

## Entry and composition

### cmd/gektor

Resolves launch choices (flags, preferences, provider profiles) and owns launch
resources: backend client, MCP connections, background-process registry. It
delegates everything else; no runtime logic lives here beyond resolution and
wiring. Consumers: nobody (it is the binary).

### internal/app

Constructs validated backend profiles (`PreparedProfile`), binds credentials,
orchestrates model discovery and detection, and prepares workflow services.
It is the composition root between configuration and execution. Consumers:
`cmd/gektor`, `internal/tui`.

### internal/config

Default profile and persisted preferences shared by every frontend. Consumers:
`cmd/gektor`, `internal/app`, `internal/tui`.

## Execution core

### internal/agent

The core model/tool execution loop: request turns, order tool calls, compact
context, persist checkpoints, recover from failures. Owns its run state and the
conversation archive through `conversation.Snapshot`. Exposes `Run`, `Resume`,
`ResumeWithAnswer` and a measured `RunReport`. Consumers: `internal/roles`,
`internal/agent/runner`, `internal/agent/rpc`.

### internal/inbox

The steering queue a frontend holds per session. Owns its mutex, sentinel
errors and lifetime; the agent loop only drains it at model/tool boundaries.
Consumers: `internal/agent`, `internal/agent/runner`.

### internal/roles

Chooses tools, budgets, policy and stance for each agent role (Planner,
Interactive, Subagent, Workflow author) from a shared `Env`. Construction only:
it never runs an agent. It is the package that knows both `agent` and `tools`,
which breaks their import cycle. Consumers: `cmd/eval`, `cmd/gektor`,
`internal/agent/runner`, `internal/tui`.

### internal/agent/runner

The session layer over `internal/agent`: role selection, run/resume, budget
continuation, operator gates, checks and final reporting. Emits events as Go
values; serialization happens only at wire boundaries. Consumers:
`cmd/gektor`, `internal/tui`, `internal/agent/rpc`.

### internal/agent/rpc

Frames stdio RPC requests and owns per-request lifetime. It adapts `runner`
sessions to the wire; no execution logic lives here. Consumers: `cmd/gektor`.

## Model access

### internal/llm

Provider-neutral messages, client contracts, replay envelopes, errors and
retries. Protocol subpackages (`chatcompletions`, `responses`) own wire
dialects. Consumers: nearly everything; it imports nothing internal.

### internal/providers

Declares provider metadata without importing implementations. Its inspection
subpackages (`llamacpp`, `koboldcpp`, `openaicompat`) probe backend metadata
through a shared HTTP helper and never touch protocol clients. Consumers:
`internal/app`.

## Shared support

### internal/httptransport

Owns public/loopback URL policy, DNS-validated dialing and proxy selection. Leaf
package. Consumers: providers inspection, capabilities, tools and workflow HTTP
nodes.

### internal/process

Owns bounded native execution, environment scrubbing and process-tree lifetime.
Leaf package. Consumers: capabilities, MCP stdio, tools and workflow process
nodes.

## Tools and capabilities

### internal/tools

Composes the Agent tool set and session capability discovery. Implements
`agent.Tool`; feature behaviour stays in the package that owns the feature.
Consumers: `internal/roles`, capability packages.

### internal/tools/ranking

Scores capability and skill metadata for discovery without loading either. Leaf
package. Consumers: `internal/tools/extension`, `internal/tools/host`.

### internal/capabilities

Shared feature services (documents, files, images, media, social, SSH, nodes)
and their tool/node contracts. Services do not import Agent or workflow
execution. See [capabilities.md](capabilities.md) for the layout rules.
Consumers: `internal/tools` adapters, `internal/capabilities/nodes`.

### internal/capabilities/media/apps

Media's external application catalog, saved paths, disabled state and bounded
version probes. It depends on `internal/process` and does not execute arbitrary
commands. Consumers: `internal/capabilities/media`, `internal/app`,
`internal/tools`, `internal/tui`.

### internal/workspace

Resolves file paths, measures workspace changes and supplies scoped
instructions. Leaf package importing no other internal package. Consumers:
tools, capabilities, roles, contentcheck.

### internal/permission

Authorizes each tool call against policy rules and the operator gate. Leaf
package. Consumers: `internal/agent`, `internal/tools`, `internal/workflow`.

### internal/contentcheck

Produces deterministic, report-only findings from changed content and owns
bounded file scanning. Imports only workspace access. Consumers: `cmd/gektor`,
`internal/agent/runner`, `internal/roles`, `internal/tools`, `internal/tools/files`.

## Persistence and context

### internal/conversation

Owns the versioned session snapshot: original history, compacted model context,
run and verification records, prompt/request evidence, capability and browser
state, child archive paths, session titles and workspace resolution. Saves
atomically and validates on decode. Leaf package importing only `internal/llm`.
Consumers: `cmd/eval`, `cmd/gektor`, `internal/agent`, `internal/agent/rpc`,
`internal/app`, `internal/roles`, `internal/tools`, `internal/tui`.

### internal/prompts

Static prompt text and platform lines. Leaf package. Consumers: `internal/agent`,
`internal/roles`.

### internal/events

Serializes frontend events. Leaf package; it must stay a leaf because every
other package emits through it. Consumers: `internal/agent/runner`, TUI, RPC.

### internal/filelock

Serializes writers with OS-backed file locks. Consumers include
`internal/conversation`, `internal/tools/output`, `internal/memory`,
`internal/spend`, `internal/release` and `cmd/eval`.

## Local state

### internal/memory

Local saved facts: search, bounded recall, and the versioned memory file.
Agent and TUI use the global library. The store owns revisions;
consumers choose when to inject a snapshot. Consumers: `internal/roles`,
`internal/tools`, `internal/tui`.

### internal/spend

Local API spend accounting: account settings, budget revisions, sync cutoffs,
price quotes and the versioned ledger. Thresholds produce warnings. Provider
billing is reconciled manually. Consumers: `internal/app`,
`cmd/gektor`, `internal/tui`.

## Frontends

### internal/tui

Owns screen state, navigation and quit policy; connects controls to application
actions. Contains the agent conversation screen (`tui/agent`), workflow screen
(`tui/workflow`), settings, tools and clipboard helpers. Consumers:
`cmd/gektor`.

### pkg/tui/screen, pkg/tui/components

Shared controls, menu/overlay routing, identities, themes and rendering. The
only public UI surface; `internal/tui` builds on it.

## Automation and evaluation

### internal/workflow

Validates, executes, stores and schedules workflow runs. Recipe validation,
engine, store and daemon are separate subpackages with declared boundaries.
Consumers: `internal/roles` (authoring), `internal/tui/workflow`,
`cmd/gektor` (daemon).

### internal/mcpmanager, internal/mcp, internal/credentials

MCP server management, protocol support and opaque credential storage.
Consumers: `internal/app`, `internal/tools`.

### eval, cmd/eval

Model scenarios and scoring against the same loop. Not shipped in releases.

### internal/release, cmd/release

Release packaging stages, verifies and publishes payloads. It uses
`internal/filelock` to serialize packaging in the same output directory.
