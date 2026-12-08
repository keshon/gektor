// Package conversation owns the saved session snapshot: original message
// history, the compacted model view, run records, request evidence, and the
// display metadata that travels with a session. A single snapshot stores each
// original message once; context is a retained tail plus a summary.
//
// This is caller-owned data, not a background session service.
package conversation

import "github.com/keshon/gektor/internal/llm"

// CompactHarness marks the synthesized summary message in Context. The agent
// uses the same kind for its compact nudge event.
const CompactHarness = "compact"

// Snapshot keeps the archive independent of the model's working context.
// ContextStart is an index into History; zero means the entire conversation.
type Snapshot struct {
	Version        int              `json:"version"`
	Workspace      string           `json:"workspace,omitempty"`
	LaunchProfile  string           `json:"launch_profile,omitempty"`
	History        []llm.Message    `json:"history"`
	ContextStart   int              `json:"context_start,omitempty"`
	Summary        string           `json:"summary,omitempty"`
	SummaryRequest int              `json:"summary_request,omitempty"`
	Runs           []Run            `json:"runs,omitempty"`
	Capabilities   []Capability     `json:"capabilities,omitempty"`
	Browser        *BrowserProfile  `json:"browser,omitempty"`
	Prompts        []PromptRevision `json:"prompt_revisions,omitempty"`
	LastRequest    *RequestManifest `json:"last_request,omitempty"`
	PromptSample   *PromptSample    `json:"prompt_sample,omitempty"`
}

// PromptSample records the last request's prefix and token calibration.
type PromptSample struct {
	Request  int      `json:"request"`
	System   string   `json:"system"`
	Tools    string   `json:"tools"`
	Messages []string `json:"messages"`
	Estimate int      `json:"estimate"`
	Measured int      `json:"measured,omitempty"`
}

// BrowserProfile references browser-managed data outside the conversation.
// It never contains cookies, passwords, or an arbitrary filesystem path.
type BrowserProfile struct {
	Channel string `json:"channel"`
	Profile string `json:"profile"`
}

// Capability preserves the catalog or an explicit unloaded selection on resume.
// Definitions are compared to the current adapter before any tool executes.
type Capability struct {
	Unloaded     bool          `json:"unloaded,omitempty"`
	Routed       bool          `json:"routed,omitempty"`
	ID           string        `json:"id"`
	Version      string        `json:"version"`
	Fingerprint  string        `json:"fingerprint"`
	Tools        []llm.ToolDef `json:"tools"`
	Instructions string        `json:"instructions,omitempty"`
}

// Run identifies one execution in the full archive, independent of compaction.
// Retries can overlap the preceding run so the original task stays in scope.
type Run struct {
	Start               int                  `json:"start"`
	End                 int                  `json:"end"`
	Outcome             string               `json:"outcome"`
	Steps               int                  `json:"steps"`
	ChangedPaths        []string             `json:"changed_paths,omitempty"`
	Verification        string               `json:"verification,omitempty"`
	VerificationReceipt *VerificationReceipt `json:"verification_receipt,omitempty"`
	Error               string               `json:"error,omitempty"`
}

// New creates an uncompacted snapshot. It copies the history slice, not the
// messages' nested slices or pointers.
func New(history []llm.Message) Snapshot {
	return Snapshot{Version: 1, History: append([]llm.Message(nil), history...)}
}

// Context projects the model view: the original system and task, a synthesized
// summary when compacted, and the retained archive tail.
func (s Snapshot) Context() []llm.Message {
	if s.ContextStart == 0 {
		return append([]llm.Message(nil), s.History...)
	}

	out := append([]llm.Message(nil), s.History[:2]...)
	out = append(out, llm.Message{
		Role:    llm.RoleUser,
		Content: s.Summary,
		Harness: CompactHarness,
		Runtime: llm.RuntimeCompactedContext,
		Request: s.SummaryRequest,
	})

	return append(out, s.History[s.ContextStart:]...)
}

// Compact records the projection produced by the agent's compactor. Its tail
// is a suffix of the current context and therefore of the archive.
func (s *Snapshot) Compact(context []llm.Message) {
	s.ContextStart = len(s.History) - len(context[3:])
	s.Summary = context[2].Content
	s.SummaryRequest = context[2].Request
}

// ContextArchiveIndex maps a zero-based position in Context to the zero-based
// archive index it projects. ContextStart zero means the views align; after
// compaction, position 2 is the synthesized summary, which has no archive
// message, so ok is false there.
func (s Snapshot) ContextArchiveIndex(contextIndex int) (int, bool) {
	if s.ContextStart > 0 {
		if contextIndex == 2 {
			return 0, false
		}
		if contextIndex >= 3 {
			return s.ContextStart + contextIndex - 3, true
		}
	}

	return contextIndex, true
}
