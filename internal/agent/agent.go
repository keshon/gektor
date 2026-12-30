// Package agent executes model conversations and tool calls with bounded
// context, persisted checkpoints, and archived history. Callers supply the
// model client, tools, permissions, and observers; concrete providers and
// tool implementations live outside this package.
package agent

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/inbox"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/permission"
)

// Config supplies services, limits, and observers for an Agent's sequential runs.
type Config struct {
	// Model.
	Client       llm.Client
	MaxTokens    int
	Temperature  float64
	ContextLimit int
	Stream       bool
	Summarize    bool

	// Prompt and role stance.
	System         string
	SystemSections []llm.PromptSection
	// Directive is the harness turn stating this role's stance; Supersedes is
	// the stance it answers. A stance cannot live in System because changing
	// it would invalidate the cached prefix. Empty Directive means no stance.
	Directive  string
	Supersedes string
	// SkillIndex builds optional discovery metadata from the newest user request.
	SkillIndex func(task string) string
	// ReadOnly names the only tools this role may run. The registry still
	// advertises the full set so a role switch does not change the prompt
	// prefix; calls outside the set are refused before they run. Nil means
	// unrestricted; a non-nil empty slice means nothing may run.
	ReadOnly []string
	// AllowReadOnlyExtensions lets Planner admit locally declared read-only tools.
	// Other restricted roles retain the exact allowlist above.
	AllowReadOnlyExtensions bool

	// Run limits.
	MaxSteps     int
	MaxToolCalls int
	// RunTimeout includes work and a short tool-free closing phase. Zero disables it.
	RunTimeout       time.Duration
	CompactKeepSteps int // Optional group cap. Negative disables threshold compaction.
	CompactAtPercent int

	// Tools and policy.
	Tools *Registry
	// Catalog manages dynamic tools in Tools. Nil leaves a static registry.
	Catalog ToolCatalog
	// MutatingTools names tools that change the workspace when no observer is
	// configured. Prefer Mutator on the tool; this list covers tools that cannot
	// implement it.
	MutatingTools  []string
	Policy         permission.Policy
	BeforeToolCall func(context.Context, string, string, json.RawMessage) (permission.Effect, error)
	Paths          PathResolver
	ToolHint       func(string) string

	// Services.
	RecalledMemory MemoryRecall
	// Changes owns a baseline per run and must not be shared by concurrent agents.
	Changes       ChangeObserver
	Inbox         *inbox.Inbox
	Browser       BrowserSelection
	Workspace     string
	LaunchProfile string
	StateFile     string
	// ToolContext adds adapter metadata after output binding, before run deadlines.
	ToolContext   func(context.Context) context.Context
	Outputs       OutputStore
	Notifications NotificationSource
	// CompletionResults collects outstanding work before accepting a final answer.
	CompletionResults func(context.Context) []string

	// Verification.
	// Verify performs configured verification once after the final answer.
	// Its output is recorded without another model call.
	Verify        func(context.Context) (output string, err error)
	VerifyCommand string

	// Observers.
	OnInput    func(llm.Message)
	OnPrompt   func(llm.ContextReport)
	OnStep     func(int, llm.Message)
	OnUsage    func(int, llm.Usage)
	OnProgress func(llm.Progress)
	OnResult   func(ToolResult)
	// OnToolFinished is a transient execution-complete signal. OnResult follows
	// after ordered attachment and history processing. Called serially.
	OnToolFinished func(callID string)
	// OnToolOutput receives transient preview chunks, never model history.
	OnToolOutput func(callID, text string)
	OnDelta      func(string)
	OnReasoning  func(string)
	OnNudge      func(kind, text string)
	OnContext    func(llm.Message)
	OnLocal      func(string)
}

// Agent owns the state of sequential runs and borrows the services in Config.
type Agent struct {
	writer        *conversation.Writer
	cfg           Config
	snapshot      conversation.Snapshot
	checkpointLen int
	requests      int
	inspection    *ContextInspection

	// allowed is the read-only allowlist, nil when unrestricted.
	allowed map[string]bool

	report         RunReport
	priorToolCalls int
}

const DefaultMaxSteps = 25

const DefaultCompactKeepSteps = 8

// LimitToolCalls sets a tool budget on a freshly constructed agent before it runs.
func (a *Agent) LimitToolCalls(limit int) { a.cfg.MaxToolCalls = limit }

// New applies execution defaults and retains cfg's service references.
// The caller owns those services; use one Agent for sequential runs.
func New(cfg Config) *Agent {
	if cfg.ToolHint == nil {
		cfg.ToolHint = hintResolver(cfg.Tools)
	}

	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = DefaultMaxSteps
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = 8192
	}

	if cfg.CompactAtPercent == 0 {
		cfg.CompactAtPercent = defaultCompactAtPercent
	}

	cfg.RecalledMemory.Revisions = maps.Clone(cfg.RecalledMemory.Revisions)
	cfg.RecalledMemory.Entries = slices.Clone(cfg.RecalledMemory.Entries)
	a := &Agent{cfg: cfg}
	if cfg.ReadOnly != nil {
		a.allowed = make(map[string]bool, len(cfg.ReadOnly))
		for _, name := range cfg.ReadOnly {
			a.allowed[name] = true
		}
	}

	return a
}

// ToolNames returns the names of the tools this agent can call, sorted.
// Asserted on in tests: a harness that builds its agent by hand can
// otherwise ship a different tool set than the one it means to.
func (a *Agent) ToolNames() []string {
	if a.cfg.Tools == nil {
		return nil
	}

	defs := a.previewTools()
	names := make([]string, 0, len(defs))

	for _, def := range defs {
		names = append(names, def.Name)
	}

	return names
}

// Run executes the agent loop on a single task and returns the model's
// final answer once it stops requesting tools. images attaches pictures
// (absolute paths) to the opening user message for vision-capable
// backends; imageless runs are unchanged.
func (a *Agent) Run(ctx context.Context, task string, images ...string) (string, error) {
	err := a.openWriter()
	if err != nil {
		return "", err
	}
	defer a.closeWriter()

	history := []llm.Message{
		{Role: llm.RoleSystem, Content: a.cfg.System},
		{
			Role:    llm.RoleUser,
			Content: task,
			Images:  images,
		},
	}
	// A new conversation can already have tool and browser selections.
	_, err = a.restoreHistory(nil)
	if err != nil {
		return "", err
	}
	a.snapshot.History = history
	a.checkpointLen = len(history)
	return a.run(ctx, history)
}

// Resume continues from a previously saved history (see LoadState) after
// a run was interrupted — crashed, killed, or hit MaxSteps. note is
// appended as a fresh user message; the full history is already there, so
// it need not summarise what happened.
func (a *Agent) Resume(ctx context.Context, history []llm.Message, note string, images ...string) (string, error) {
	return a.resume(ctx, history, llm.Message{Role: llm.RoleUser, Content: note, Images: images})
}

func (a *Agent) resume(ctx context.Context, history []llm.Message, note llm.Message) (string, error) {
	err := a.openWriter()
	if err != nil {
		return "", err
	}
	defer a.closeWriter()

	history, err = a.restoreHistory(history)
	if err != nil {
		return "", err
	}

	return a.resumePrepared(ctx, history, note)
}

func (a *Agent) resumePrepared(ctx context.Context, history []llm.Message, note llm.Message) (string, error) {
	history = a.closePendingCalls(a.resumeHistory(history), "", "")
	if strings.TrimSpace(note.Content) != "" || len(note.Images) > 0 {
		history = append(history, note)
	}

	return a.run(ctx, history)
}

// ResumeAnswer separates the pending tool reply from new user instructions.
type ResumeAnswer struct {
	CallID string
	Answer string
	Note   string
	Images []string
}

// ResumeWithAnswer closes the pending tool group before appending new user
// instructions or images. The answer remains a matching role:tool message.
func (a *Agent) ResumeWithAnswer(ctx context.Context, history []llm.Message, input ResumeAnswer) (string, error) {
	err := a.openWriter()
	if err != nil {
		return "", err
	}
	defer a.closeWriter()

	history, err = a.restoreHistory(history)
	if err != nil {
		return "", err
	}

	history = a.closePendingCalls(a.resumeHistory(history), input.CallID, input.Answer)
	if strings.TrimSpace(input.Note) != "" || len(input.Images) > 0 {
		history = append(history, llm.Message{Role: llm.RoleUser, Content: input.Note, Images: input.Images})
	}

	return a.run(ctx, history)
}

// Tools returns the run's registry, so a caller holding an Agent can ask
// what it was offered — which question tool, whether a checklist exists.
func (a *Agent) Tools() *Registry { return a.cfg.Tools }
