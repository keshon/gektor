package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

// ToolResult carries execution status separately from model-facing prose.
type ToolResult struct {
	Duration time.Duration
	CallID   string
	Output   string
	Failed   bool
	Status   string
}

// ToolMode tells the loop whether a tool may run concurrently with others in
// the same step. Exclusive tools run alone because the loop cannot prove two
// calls do not touch the same path.
type ToolMode int

const (
	// Concurrent tools are safe to run alongside anything else in the batch.
	Concurrent ToolMode = iota
	// Exclusive tools mutate the workspace or do something unanalyzable, such
	// as an arbitrary shell command. They execute in model call order.
	Exclusive
)

func (m ToolMode) String() string {
	switch m {
	case Concurrent:
		return "Concurrent"
	case Exclusive:
		return "Exclusive"
	default:
		return "unknown"
	}
}

// Tool is anything the agent can call by name with JSON arguments.
type Tool interface {
	Name() string
	Description() string
	Schema() json.RawMessage // JSON schema for the arguments object
	Mode() ToolMode
	Run(ctx context.Context, args json.RawMessage) (string, error)
}

// Attacher returns pictures from a successful result. The loop appends them
// as a user turn because role:tool has no image parts on the wire.
type Attacher interface {
	Attach(args json.RawMessage) ([]string, error)
}

// EffectReporter reports workspace paths a tool changed outside the configured
// observer, such as a delegated subagent. result is the tool's own output.
type EffectReporter interface {
	Effects(result string) (mutations int, paths []string)
}

// Mutator marks a tool whose successful call changes the workspace.
type Mutator interface {
	Mutates() bool
}

// CatalogActivator marks a tool that enables a capability pack. Fingerprint
// identifies the activation result so the loop can tag it for later unload.
type CatalogActivator interface {
	CatalogFingerprint(result string) (fingerprint string, ok bool)
}

// ContextReuser may shorten a successful result in the outgoing projection.
// It must validate completeness; stored history is unchanged.
type ContextReuser interface {
	ReuseInContext(args json.RawMessage, result string, history []llm.Message) string
}

// Checklister carries the model's checklist, which the loop reports and
// restores on resume.
type Checklister interface {
	Tool
	Progress() (done int, open []string)
}

// Questioner puts a question to a human and recovers its text from a call.
type Questioner interface {
	Tool
	Question(args json.RawMessage) string
}

// ArchiveReader retrieves messages omitted from the visible context. The loop
// appends its hint after compaction.
type ArchiveReader interface {
	ArchiveHint() string
}

// SkillLoader loads a complete skill guide. The loop records successful loads
// as context evidence.
type SkillLoader interface {
	LoadedSkill(args json.RawMessage) (id string, ok bool)
}

// NudgeAdvisor offers model-facing advice after a loop condition. The registry
// uses the first non-empty advice for the situation.
type NudgeAdvisor interface {
	NudgeAdvice(situation string) string
}

// ReadOnly marks a tool safe for restricted roles even when it is not in the
// role's allowlist. Argument-sensitive tools implement ReadOnlyCall.
type ReadOnly interface {
	ReadOnly() bool
}

// ReadOnlyCall admits a call for a restricted role based on its arguments.
type ReadOnlyCall interface {
	ReadOnlyCall(json.RawMessage) bool
}

// ScopedResources names the policy resources a tool guards beyond the
// ordinary workspace fallback: one entry per affected target.
type ScopedResources interface {
	Resources(json.RawMessage) ([]string, error)
}

// BoundResource adds an extra permission resource bound to the tool itself,
// such as the connection an SSH command runs on. "" means none.
type BoundResource interface {
	BindingResource() (string, error)
}

// StreamingTool emits display-only chunks while running. The returned result
// remains authoritative for model history.
type StreamingTool interface {
	RunStreaming(context.Context, json.RawMessage, func(string)) (string, error)
}

// ToolRouter resolves a model-visible call before validation and authorization.
// An empty target leaves the call with the router itself.
type ToolRouter interface {
	ResolveCall(json.RawMessage) (string, json.RawMessage, error)
	SchemaRetryHint() string
}

type userRequestKey struct{}

// UserRequest returns the operator text for the model turn that issued this call.
func UserRequest(ctx context.Context) string {
	text, _ := ctx.Value(userRequestKey{}).(string)
	return text
}

// ToolCallID identifies the currently executing call without adding model arguments.
type toolCallIDKey struct{}

func ToolCallID(ctx context.Context) string { id, _ := ctx.Value(toolCallIDKey{}).(string); return id }
