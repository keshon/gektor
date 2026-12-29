package main

import (
	"encoding/json"
	"fmt"
	"os"
	pathmatch "path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/workflow"
)

// Probe is one frozen scenario. It pairs with a human-readable write-up in
// eval/prompts/; Prompt points at that file so the two can't drift apart
// silently.
type Probe struct {
	Name string `json:"-"`

	// Prompt is the eval/prompts/*.md file this probe mechanizes.
	Prompt string `json:"prompt"`

	// Task is the instruction, exactly as a user would type it.
	Task string `json:"task"`

	// Tier selects how often a probe is worth running, assigned from
	// measured behaviour rather than taste:
	//
	//   smoke   never failed and its step count never varied. Cheap, and
	//           a failure here means something is badly broken.
	//   signal  varies across runs. This is where the information is, and
	//           where most of the wall clock goes.
	Tier string `json:"tier"`

	// Exclusive means this probe must not run alongside anything else —
	// it binds a fixed port or otherwise owns a machine-wide resource, so
	// a second copy would fail for reasons that say nothing about the
	// agent.
	Exclusive bool `json:"exclusive,omitempty"`

	// Seed is a directory copied in as the starting workspace, relative to
	// the repo root. Empty means start from an empty directory.
	Seed      string `json:"seed"`
	Generated string `json:"generated,omitempty"`
	// Attachments are generated fixture keys delivered outside the workspace,
	// like clipboard input. Their bytes still enter the input fingerprint.
	Attachments []string `json:"attachments,omitempty"`
	Git         bool     `json:"git,omitempty"`
	Replies     []string `json:"replies,omitempty"`
	// Continuation replays recorded assistant/tool turns after Task, then
	// resumes without inventing a new user message.
	Continuation []llm.Message `json:"continuation,omitempty"`

	FollowUps []followUp `json:"follow_ups,omitempty"`

	// Verify is the workspace verdict. Every check must pass.
	Verify []Check `json:"verify"`

	// Trace is the tool-usage verdict. Every check must pass.
	Trace []TraceCheck `json:"trace"`

	// Answer asserts on the run's final text. Several probes are about
	// what got reported rather than what changed on disk — "reports
	// ~150000 bytes", "correct commit list in the final answer" — and a
	// read-only probe has no workspace change to assert on at all.
	Answer []AnswerCheck `json:"answer"`
	// AnswerSchema optionally validates the complete final answer as JSON.
	// It reuses the operation schema validator; no JSON is extracted from prose.
	AnswerSchema json.RawMessage `json:"answer_schema,omitempty"`

	// MaxSteps fails a run that took more round-trips than the probe
	// considers reasonable. Zero disables the limit. Finishing correctly
	// after twenty steps of thrashing is worth knowing about.
	MaxSteps int `json:"max_steps"`

	// TimeoutSec bounds one probe run. Zero takes the default.
	TimeoutSec int `json:"timeout_sec"`

	// Oses constrains the probe to host operating systems ("windows",
	// "linux", "darwin" as runtime.GOOS spells them). Empty means anywhere.
	// A probe whose checks only run on one OS (a findstr pipeline, a
	// cmd.exe builtin) reports SKIP elsewhere: scoring it would measure
	// the host, not the gektor - the same reason a run that never reached
	// the model reports ERR instead of a rate.
	Oses []string `json:"oses,omitempty"`

	// InjectOverflowOnce fails the run's first model call with a synthetic
	// context-overflow error, then passes through to the live backend. It
	// scores the recovery path in agent.run — compact and continue — which
	// no live backend produces on demand. Without recovery the run would
	// die on step 0 with a backend failure.
	InjectOverflowOnce bool `json:"inject_overflow_once,omitempty"`
}

// TraceCheck asserts that a tool was, or was not, used.
type TraceCheck struct {
	// Tool is an exact name or glob: start_* accepts either managed launcher.
	Tool        string `json:"tool"`
	Success     *bool  `json:"success,omitempty"`
	OutputRegex string `json:"output_regex,omitempty"`

	// Mode is "required", "forbidden", or empty when only MaxCalls
	// applies.
	Mode string `json:"mode"`

	// MaxCalls caps how many times the tool may be called; zero means no
	// cap. Several probes' fail conditions are about repetition rather
	// than presence — "blind patch_file that errors 3+ times without
	// strategy change", "more than 2 ask_user calls" — and a total step
	// budget can't express those without also punishing runs that took a
	// legitimately longer route.
	MaxCalls int `json:"max_calls,omitempty"`

	// ArgsRegex narrows the check to calls whose JSON arguments match —
	// run_shell is legitimate in general and forbidden for `ls`, so the
	// tool name alone can't express the rule.
	ArgsRegex string `json:"args_regex,omitempty"`

	// Why is quoted in the failure so a red result explains itself
	// without opening eval/prompts.
	Why string `json:"why,omitempty"`
}

// AnswerCheck asserts that the final answer does, or does not, match a
// pattern. Case-insensitive unless the pattern says otherwise.
type AnswerCheck struct {
	Regex string `json:"regex"`

	// Mode is "required" or "forbidden".
	Mode string `json:"mode"`

	Why string `json:"why,omitempty"`
}

func keepTier(probes []Probe, tier string) []Probe {
	if tier == "" {
		return probes
	}

	kept := make([]Probe, 0, len(probes))

	for _, p := range probes {
		if p.Tier == tier {
			kept = append(kept, p)
		}
	}

	return kept
}

// osSkipReason reports whether a probe with Oses declines this host, and
// why. Pure so the gate is unit-testable without a backend.
func osSkipReason(oses []string) (bool, string) {
	if len(oses) > 0 && !slices.Contains(oses, runtime.GOOS) {
		return true, fmt.Sprintf("probe needs %s, host is %s", strings.Join(oses, "/"), runtime.GOOS)
	}

	return false, ""
}

func loadProbes(dir, only string) ([]Probe, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var out []Probe

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}

		name := strings.TrimSuffix(e.Name(), ".json")
		if only != "" && !strings.Contains(name, only) {
			continue
		}

		path := filepath.Join(dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}

		var p Probe
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}

		if strings.TrimSpace(p.Task) == "" {
			return nil, fmt.Errorf("%s: task is empty", path)
		}

		for _, message := range p.Continuation {
			if message.Role != llm.RoleAssistant && message.Role != llm.RoleTool {
				return nil, fmt.Errorf("%s: continuation accepts assistant and tool messages only", path)
			}
		}

		// A probe with nothing to assert passes unconditionally, which is
		// worse than not having the probe at all.
		if len(p.Verify) == 0 && len(p.Trace) == 0 && len(p.Answer) == 0 && len(p.AnswerSchema) == 0 && p.MaxSteps == 0 {
			return nil, fmt.Errorf("%s: nothing asserted — it would score itself", path)
		}

		switch p.Tier {
		case "smoke", "signal":
		default:
			return nil, fmt.Errorf("%s: tier is %q, want smoke or signal", path, p.Tier)
		}

		for _, goos := range p.Oses {
			switch goos {
			case "windows", "linux", "darwin":
			default:
				return nil, fmt.Errorf("%s: oses has %q, want windows, linux or darwin (runtime.GOOS)", path, goos)
			}
		}

		// Selftest before spend: unknown check types, missing check
		// fields, and uncompilable regexes fail here, dry, instead of
		// mid-run after model calls.
		if len(p.AnswerSchema) > 0 {
			if _, err := workflow.CompileSchema(p.AnswerSchema); err != nil {
				return nil, fmt.Errorf("%s: answer_schema: %w", path, err)
			}
		}

		if p.Generated != "" {
			if _, err := generatedFixture(p.Generated); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}

		if len(p.Attachments) > 0 {
			files, err := generatedFixture(p.Generated)
			if err != nil {
				return nil, err
			}

			seen := map[string]bool{}

			for _, name := range p.Attachments {
				if _, ok := files[name]; !ok || seen[name] {
					return nil, fmt.Errorf("%s: unknown or duplicate generated attachment %q", path, name)
				}

				seen[name] = true
			}
		}

		for i, turn := range p.FollowUps {
			err := turn.validate()
			if err != nil {
				return nil, fmt.Errorf("%s: follow_ups[%d]: %w", path, i, err)
			}
		}

		for i, c := range p.Verify {
			if err := ValidateCheck(c); err != nil {
				return nil, fmt.Errorf("%s: verify[%d]: %w", path, i, err)
			}
		}

		for _, tc := range p.Trace {
			if tc.OutputRegex != "" {
				if _, err := regexp.Compile(tc.OutputRegex); err != nil {
					return nil, fmt.Errorf("%s: bad output_regex: %w", path, err)
				}
			}

			if tc.Tool == "" {
				return nil, fmt.Errorf("%s: trace tool is empty", path)
			}

			if _, err := pathmatch.Match(tc.Tool, ""); err != nil {
				return nil, fmt.Errorf("%s: bad tool pattern: %w", path, err)
			}

			if tc.ArgsRegex != "" {
				if _, err := regexp.Compile(tc.ArgsRegex); err != nil {
					return nil, fmt.Errorf("%s: trace %q: bad args_regex %q: %v", path, tc.Tool, tc.ArgsRegex, err)
				}
			}
		}

		for _, ac := range p.Answer {
			if _, err := regexp.Compile("(?i)" + ac.Regex); err != nil {
				return nil, fmt.Errorf("%s: bad answer regex %q: %v", path, ac.Regex, err)
			}
		}

		p.Name = name
		out = append(out, p)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	return out, nil
}
