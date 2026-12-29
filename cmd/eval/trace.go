package main

import (
	"encoding/json"
	"fmt"
	pathmatch "path"
	"regexp"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/workflow"
)

// call is one tool invocation as it actually happened.
type call struct {
	id      string
	tool    string
	args    string
	success *bool
	output  string
}

func traceCall(tc llm.ToolCall) call {
	record := call{id: tc.ID, tool: tc.Name, args: string(tc.Arguments)}
	if tc.Name != "call_capability" || tc.InputError != "" {
		return record
	}
	var routed struct {
		ID, Tool  string
		Arguments json.RawMessage
	}
	if json.Unmarshal(tc.Arguments, &routed) == nil && routed.ID != "" && routed.Tool != "" &&
		len(routed.Arguments) > 0 && routed.Arguments[0] == '{' {
		record.tool, record.args = routed.Tool, string(routed.Arguments)
	}
	return record
}

// Providers can reuse tool IDs across turns. Match the newest pending
// occurrence so later success never rewrites an earlier failure.
func recordToolResult(calls []call, result agent.ToolResult) {
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].id == result.CallID && calls[i].success == nil {
			ok := !result.Failed
			calls[i].success = &ok
			calls[i].output = result.Output

			return
		}
	}
}

func checkTrace(p Probe, calls []call) []string {
	var out []string

	for _, tc := range p.Trace {
		var resultRE *regexp.Regexp
		if tc.OutputRegex != "" {
			var err error
			resultRE, err = regexp.Compile(tc.OutputRegex)
			if err != nil {
				out = append(out, fmt.Sprintf("bad output_regex: %v", err))
				continue
			}
		}

		var re *regexp.Regexp
		if tc.ArgsRegex != "" {
			var err error
			if re, err = regexp.Compile(tc.ArgsRegex); err != nil {
				out = append(out, fmt.Sprintf("bad args_regex %q: %v", tc.ArgsRegex, err))
				continue
			}
		}

		matched := 0

		for _, c := range calls {
			if ok, _ := pathmatch.Match(tc.Tool, c.tool); !ok {
				continue
			}

			if tc.Success != nil && (c.success == nil || *c.success != *tc.Success) {
				continue
			}

			if resultRE != nil && !resultRE.MatchString(c.output) {
				continue
			}

			if re != nil && !re.MatchString(c.args) {
				continue
			}

			matched++
		}

		if tc.MaxCalls > 0 && matched > tc.MaxCalls {
			out = append(out, describe(tc,
				fmt.Sprintf("called %dx, probe allows %d", matched, tc.MaxCalls)))
		}

		switch tc.Mode {
		case "required":
			if matched == 0 {
				out = append(out, describe(tc, "no call matched the required arguments, result and success criteria"))
			}
		case "forbidden":
			if matched > 0 {
				out = append(out, describe(tc, fmt.Sprintf("called %dx", matched)))
			}
		case "":
			// MaxCalls-only check; presence is not asserted either way.
		default:
			out = append(out, fmt.Sprintf("probe %s: unknown trace mode %q", p.Name, tc.Mode))
		}
	}

	return out
}

// Diagnostic only. A matching example inside Markdown never earns a pass.
func matchingFencedAnswer(answer string, schema json.RawMessage) bool {
	body, ok := strings.CutPrefix(strings.TrimSpace(answer), "```json")
	if !ok {
		return false
	}
	body, _, ok = strings.Cut(body, "```")
	if !ok {
		return false
	}
	err := validateAnswerJSON(body)
	if err != nil {
		return false
	}
	return workflow.ValidateJSON(json.RawMessage(body), schema) == nil
}

func checkAnswer(p Probe, answer string) []string {
	var out []string
	if len(p.AnswerSchema) > 0 {
		if err := validateAnswerJSON(answer); err != nil {
			failure := "answer JSON: " + err.Error()
			if matchingFencedAnswer(answer, p.AnswerSchema) {
				failure += " (fenced JSON matches schema, response format invalid)"
			}
			out = append(out, failure)
		} else if err := workflow.ValidateJSON(json.RawMessage(answer), p.AnswerSchema); err != nil {
			out = append(out, "answer schema: "+err.Error())
		}
	}

	for _, ac := range p.Answer {
		// Case-insensitive by default: these assert on prose a model
		// wrote, and "150000 Bytes" is the same answer as "150000 bytes".
		re, err := regexp.Compile("(?i)" + ac.Regex)
		if err != nil {
			out = append(out, fmt.Sprintf("bad answer regex %q: %v", ac.Regex, err))
			continue
		}

		hit := re.MatchString(answer)

		switch {
		case ac.Mode == "required" && !hit:
			out = append(out, explain("answer does not match "+ac.Regex, ac.Why))
		case ac.Mode == "forbidden" && hit:
			out = append(out, explain("answer matches "+ac.Regex, ac.Why))
		case ac.Mode != "required" && ac.Mode != "forbidden":
			out = append(out, fmt.Sprintf("probe %s: unknown answer mode %q", p.Name, ac.Mode))
		}
	}

	return out
}

func explain(what, why string) string {
	if why != "" {
		return what + " — " + why
	}

	return what
}

func describe(tc TraceCheck, what string) string {
	label := tc.Tool
	if tc.ArgsRegex != "" {
		label += " matching " + tc.ArgsRegex
	}

	if tc.Why != "" {
		return fmt.Sprintf("%s %s — %s", label, what, tc.Why)
	}

	return fmt.Sprintf("%s %s", label, what)
}
