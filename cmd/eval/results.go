package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/keshon/gektor/internal/llm"
)

type Result struct {
	FinalAnswerSHA256  string            `json:"final_answer_sha256,omitempty"`
	ToolSequence       []string          `json:"tool_sequence,omitempty"`
	Probe              string            `json:"probe"`
	Run                int               `json:"run"`
	Passed             bool              `json:"passed"`
	Steps              int               `json:"steps"`
	Seconds            float64           `json:"seconds"`
	ModelCalls         int64             `json:"model_calls"`
	PromptTokens       int64             `json:"prompt_tokens"`
	CachedTokens       int64             `json:"cached_tokens"`
	CompletionTokens   int64             `json:"completion_tokens"`
	FirstToolSeconds   float64           `json:"first_tool_seconds,omitempty"`
	RunSeconds         float64           `json:"run_seconds"`
	CheckSeconds       float64           `json:"check_seconds"`
	ArtifactPassed     *bool             `json:"artifact_passed,omitempty"`
	ArtifactFailures   []string          `json:"artifact_failures,omitempty"`
	Checks             []CheckResult     `json:"checks,omitempty"`
	TraceFailures      []string          `json:"trace_failures,omitempty"`
	AnswerFailures     []string          `json:"answer_failures,omitempty"`
	EfficiencyFailures []string          `json:"efficiency_failures,omitempty"`
	Requests           []requestTiming   `json:"requests,omitempty"`
	Warnings           []string          `json:"warnings,omitempty"`
	Summary            string            `json:"incomplete_summary,omitempty"`
	StartupContext     llm.ContextReport `json:"startup_context"`
	ToolSeconds        float64           `json:"tool_seconds"`
	ToolFailures       map[string]int    `json:"tool_failures,omitempty"`

	// Errored excludes infrastructure failures from scoring: a run that
	// never reached the model, or required evidence that could not be saved.
	Errored bool `json:"errored,omitempty"`

	// Skipped means the probe does not run on this host OS (see Probe.Oses)
	// and was never attempted. Like Errored it is excluded from the rate:
	// a skip is the instrument declining to measure, not a verdict.
	Skipped bool `json:"skipped,omitempty"`

	// PeakPromptTokens is the largest prompt sent during the run, and
	// PeakContextPct that as a share of the window. A probe that failed at
	// 90% is a context story; the same failure at 5% is not.
	PeakPromptTokens int `json:"peak_prompt_tokens,omitempty"`
	PeakContextPct   int `json:"peak_context_pct,omitempty"`

	// FloorPromptTokens is the smallest prompt of the run, which is
	// essentially what the harness costs before any work: system prompt
	// plus tool schemas. Peak minus floor is the conversation.
	FloorPromptTokens int `json:"floor_prompt_tokens,omitempty"`

	// Tools counts calls by name — the shape of a run in one line,
	// without opening the trace.
	Tools map[string]int `json:"tools,omitempty"`

	// Nudges records every harness notice the run produced, in order.
	// A nudge rides a turn the loop was taking anyway, so it costs
	// tokens and not latency -- except the ones that bounce a finish or
	// force a retry, which cost a whole turn. Counting by kind is how we
	// find out which of those earn their keep on a given model instead
	// of arguing about it.
	Nudges []string `json:"nudges,omitempty"`

	RunError       string            `json:"run_error,omitempty"`
	Delegates      []delegateMetrics `json:"delegates,omitempty"`
	Failures       []string          `json:"failures,omitempty"`
	Trace          string            `json:"trace_log,omitempty"`
	Workspace      string            `json:"workspace,omitempty"`
	ModelWorkspace string            `json:"model_workspace,omitempty"`
}

// summarize reports per-probe rates as well as the total. The per-probe
// numbers matter more: a change that fixes one shape of task and breaks
// another shows up there and nowhere else.
func summarize(all []Result) string {
	type tally struct{ pass, total int }
	byProbe := map[string]*tally{}
	var names []string
	overall := tally{}

	errored := 0
	skipped := 0

	for _, r := range all {
		// A run that never reached the model is not evidence either way.
		// Counting it as a failure would mean a stopped backend silently
		// reports the agent as broken.
		if r.Errored {
			errored++
			continue
		}

		// A skipped OS-gated probe was never attempted: same exclusion.
		if r.Skipped {
			skipped++
			continue
		}

		t, seen := byProbe[r.Probe]
		if !seen {
			t = &tally{}
			byProbe[r.Probe] = t
			names = append(names, r.Probe)
		}

		t.total++
		overall.total++
		if r.Passed {
			t.pass++
			overall.pass++
		}
	}

	sort.Strings(names)

	if overall.total == 0 {
		return fmt.Sprintf("=== no scored runs ===\n  %d run(s) never reached the model — "+
			"check the backend is up, then re-run. No pass rate is reported because "+
			"there is nothing to report.", errored)
	}

	var b strings.Builder
	b.WriteString("=== pass rate ===\n")

	for _, n := range names {
		t := byProbe[n]
		fmt.Fprintf(&b, "  %-22s %d/%d  %3.0f%%\n", n, t.pass, t.total,
			100*float64(t.pass)/float64(t.total))
	}

	fmt.Fprintf(&b, "  %-22s %d/%d  %3.0f%%", "TOTAL", overall.pass, overall.total,
		100*float64(overall.pass)/float64(overall.total))
	if errored > 0 {
		fmt.Fprintf(&b, "\n\n  %d run(s) never reached the model and are excluded — "+
			"this rate covers %d of %d attempted.", errored, overall.total, overall.total+errored)
	}

	if skipped > 0 {
		fmt.Fprintf(&b, "\n\n  %d run(s) skipped (host OS outside the probe's oses) and are excluded.",
			skipped)
	}

	if line := summarizeNudges(all); line != "" {
		b.WriteString("\n\n")
		b.WriteString(line)
	}

	return b.String()
}

// summarizeNudges reports what the harness said to the model, per kind,
// split by whether the run that heard it passed.
//
// This exists to settle an argument with numbers. Nudges are not a
// uniform cost: most ride a turn the loop was taking anyway and cost
// only tokens, while a finish bounce, a wrap-up round or an overflow
// retry costs a whole turn. Seeing which kinds land on passing runs and
// which land on failing ones is the input to deciding what to keep, per
// model, instead of shipping one default tuned for weak local LLMs and
// paying for it on strong ones.
//
// Reads as "which nudges correlate with recovery". Correlation on a few
// dozen runs is a lead, not a verdict.
func summarizeNudges(all []Result) string {
	type stat struct{ total, onPass, onFail int }
	kinds := map[string]*stat{}
	scored := 0

	for _, r := range all {
		if r.Errored || r.Skipped {
			continue
		}

		scored++

		for _, k := range r.Nudges {
			s, ok := kinds[k]
			if !ok {
				s = &stat{}
				kinds[k] = s
			}

			s.total++
			if r.Passed {
				s.onPass++
			} else {
				s.onFail++
			}
		}
	}

	if len(kinds) == 0 {
		return ""
	}

	names := make([]string, 0, len(kinds))

	for k := range kinds {
		names = append(names, k)
	}

	sort.Slice(names, func(i, j int) bool { return kinds[names[i]].total > kinds[names[j]].total })

	var b strings.Builder
	fmt.Fprintf(&b, "=== harness nudges (%d scored run(s)) ===\n", scored)
	fmt.Fprintf(&b, "  %-18s %6s %8s %8s\n", "kind", "heard", "passed", "failed")

	for _, k := range names {
		s := kinds[k]
		fmt.Fprintf(&b, "  %-18s %6d %8d %8d\n", k, s.total, s.onPass, s.onFail)
	}

	return b.String()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}

	return strings.TrimSpace(s)
}

func recordProbeUsage(res *Result, counter *countingClient, contextLimit int, calls []call) {
	res.PeakPromptTokens = int(atomic.LoadInt64(&counter.peakPrompt))
	res.ModelCalls = atomic.LoadInt64(&counter.calls)
	res.PromptTokens = atomic.LoadInt64(&counter.promptTokens)
	res.CachedTokens = atomic.LoadInt64(&counter.cachedTokens)
	res.CompletionTokens = atomic.LoadInt64(&counter.completionTokens)
	res.FloorPromptTokens = int(atomic.LoadInt64(&counter.floorPrompt))
	if contextLimit > 0 {
		res.PeakContextPct = res.PeakPromptTokens * 100 / contextLimit
	}

	if len(calls) > 0 {
		res.Tools = map[string]int{}

		for _, c := range calls {
			res.Tools[c.tool]++
			res.ToolSequence = append(res.ToolSequence, c.tool)
		}
	}
}

func writeProbeResult(results io.Writer, r Result) error {
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(results, string(line))
	if err != nil {
		return err
	}

	status := "PASS"

	switch {
	case r.Skipped:
		status = "SKIP"
	case r.Errored:
		status = "ERR "
	case !r.Passed:
		status = "FAIL"
	}

	fmt.Printf("  %s  %-22s run %d  %6.1fs  %2d steps  ctx %2d%%",
		status, r.Probe, r.Run, r.Seconds, r.Steps, r.PeakContextPct)
	if len(r.Failures) > 0 {
		fmt.Printf("  %s", r.Failures[0])
	} else if r.RunError != "" {
		fmt.Printf("  (%s)", r.RunError)
	}

	fmt.Println()
	return nil
}
