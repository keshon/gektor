package agent

import (
	"slices"
	"strings"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

// MutatedPaths returns the workspace paths mutated by the last run,
// for session-end sweeps. Empty when nothing mutated.
func (a *Agent) MutatedPaths() []string {
	return slices.Clone(a.report.MutatedPaths)
}

// RunReport records the outcome, observed effects, and real check output.
type RunReport struct {
	// RecentTools keeps bounded references to recorded results, never model claims.
	ToolsExecuted int
	RecentTools   []ToolEvidence
	Usage         llm.Usage
	Archive       string
	Prompt        llm.ContextReport
	// Summary describes incomplete work; it never represents successful completion.
	Summary             string
	Outcome             string
	Verification        string
	VerificationReceipt *conversation.VerificationReceipt
	Warnings            []string
	// Steps is how many model round-trips the run performed.
	Steps int

	// MutatedPaths includes changes made by file tools, shells, MCP, and delegates.
	// Without an observer, these are paths from successful mutating calls.
	MutatedPaths []string

	// Mutations counts changed paths, or successful mutating calls when no
	// workspace observer is configured.
	Mutations int

	// Final is the model's final answer text ("" if the run errored out).
	Final string

	// MaxSteps is the budget enforced this run — fixed operator limit —
	// so observers read the enforced line, not the configured one.
	MaxSteps int

	// OpenTodos is the checklist still unchecked when the run ended.
	OpenTodos []string

	// LastPromptTokens is the backend-reported prompt size of the last
	// completed call — how full the context actually got.
	LastPromptTokens int
}

type ToolEvidence struct {
	CallID string
	Name   string
	Status string
}

// Report returns a snapshot of measured facts about the most recent Run/Resume,
// including a partially filled report for a run that errored mid-way.
func (a *Agent) Report() RunReport {
	return a.report.Clone()
}

// merge folds a prior run's report into r after an operator-approved
// extension. Counters add up; lists keep both runs' entries in order.
// Verification is deliberately not carried over: the new work must be
// verified again, not inherit the old verdict.
func (r *RunReport) merge(previous RunReport) {
	r.Steps += previous.Steps
	r.MaxSteps += previous.MaxSteps
	r.ToolsExecuted += previous.ToolsExecuted
	r.Mutations += previous.Mutations
	r.RecentTools = append(previous.RecentTools, r.RecentTools...)
	if len(r.RecentTools) > recentToolsCap {
		r.RecentTools = r.RecentTools[len(r.RecentTools)-recentToolsCap:]
	}
	r.Usage.PromptTokens += previous.Usage.PromptTokens
	r.Usage.CompletionTokens += previous.Usage.CompletionTokens
	r.Usage.CachedTokens += previous.Usage.CachedTokens
	r.Usage.Estimated = r.Usage.Estimated || previous.Usage.Estimated
	paths := slices.Clone(previous.MutatedPaths)
	for _, path := range r.MutatedPaths {
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	r.MutatedPaths = paths
	for _, warning := range previous.Warnings {
		if !slices.Contains(r.Warnings, warning) {
			r.Warnings = append(r.Warnings, warning)
		}
	}
}

// Clone returns an independent snapshot for callers and event observers.
func (r RunReport) Clone() RunReport {
	r.RecentTools = slices.Clone(r.RecentTools)
	r.Warnings = slices.Clone(r.Warnings)
	r.MutatedPaths = slices.Clone(r.MutatedPaths)
	r.OpenTodos = slices.Clone(r.OpenTodos)
	r.Prompt.Sections = slices.Clone(r.Prompt.Sections)
	r.Prompt.Tools = slices.Clone(r.Prompt.Tools)
	r.Prompt.Notes = slices.Clone(r.Prompt.Notes)
	if r.VerificationReceipt != nil {
		receipt := *r.VerificationReceipt
		if receipt.ExitCode != nil {
			code := *receipt.ExitCode
			receipt.ExitCode = &code
		}
		r.VerificationReceipt = &receipt
	}
	return r
}

// Only flag explicit success language. A normal conversational answer
// needs no tools, and a previous turn may already have done the work.
func (r *RunReport) mentionsCompletedChecks() bool {
	answer := strings.ToLower(r.Final)
	for _, phrase := range []string{"tests passed", "tests pass.", "checks passed", "all tests pass", "тесты прошли", "проверки прошли", "все тесты пройдены"} {
		if strings.Contains(answer, phrase) {
			return true
		}
	}
	return false
}

// Keep command success separate from what was actually checked.
func (r *RunReport) checkEvidence() {
	if len(r.OpenTodos) > 0 {
		r.Warnings = append(r.Warnings, "The checklist still has open items.")
	}
	receipt := r.VerificationReceipt
	if receipt == nil || receipt.Disposition != conversation.VerificationPassed {
		if r.ToolsExecuted == 0 && r.mentionsCompletedChecks() {
			r.Warnings = append(r.Warnings, "The answer mentions passing checks. No tools or successful verification were recorded in this turn.")
		}
		return
	}

	if strings.HasPrefix(strings.TrimSpace(receipt.Command), "go test") && strings.Contains(receipt.Output, "[no test files]") {
		for line := range strings.SplitSeq(receipt.Output, "\n") {
			if strings.HasPrefix(line, "ok ") || strings.HasPrefix(line, "ok\t") {
				return
			}
		}
		r.Warnings = append(r.Warnings, "Go reported packages without test files and no passing test package in the captured output.")
	}
}
