package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/roles"
	toolbackground "github.com/keshon/gektor/internal/tools/background"
	"github.com/keshon/gektor/internal/workspace"
)

const defaultTimeout = 15 * time.Minute

func runOnce(ctx context.Context, p Probe, run int, runDir, backendKind, backend, model string,
	contextLimit, maxTokens int, drySampler bool, apiKey, apiKeyEnv string, deadlineAware bool, toolProfile string, keepWorkspaces bool, budgets ...config.Harness) (res Result) {

	res = Result{
		Probe:   p.Name,
		Run:     run,
		Errored: true,
	}
	started := time.Now()
	defer func() { res.Seconds = time.Since(started).Seconds() }()

	// OS-gated probes decline before touching anything: no temp dir, no
	// backend call, no trace file. A skip is recorded, not scored.
	if skip, reason := osSkipReason(p.Oses); skip {
		res.Skipped = true
		res.Errored = false
		res.RunError = reason

		return res
	}

	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// A fresh copy per run. Without it the second run starts from the
	// first run's output and measures nothing.
	workspaceParent := ""
	if keepWorkspaces {
		var err error
		workspaceParent, err = filepath.Abs(filepath.Join(runDir, "_workspaces"))
		if err != nil {
			res.RunError = "resolve workspace directory: " + err.Error()
			return res
		}
		err = os.MkdirAll(workspaceParent, 0700)
		if err != nil {
			res.RunError = "create workspace directory: " + err.Error()
			return res
		}
	}
	tempRoot, err := os.MkdirTemp(workspaceParent, "gektor-eval-")
	if err != nil {
		res.RunError = "mkdir temp: " + err.Error()
		return res
	}

	if !keepWorkspaces {
		defer os.RemoveAll(tempRoot)
	}

	work := filepath.Join(tempRoot, "workspace")
	if keepWorkspaces {
		res.Workspace = work
	}
	if err := os.Mkdir(work, 0700); err != nil {
		res.RunError = "mkdir workspace: " + err.Error()
		return res
	}

	if err := seedProbeWorkspace(p, work); err != nil {
		res.RunError = err.Error()
		return res
	}

	ws, err := workspace.New(work)
	if err != nil {
		res.RunError = "workspace: " + err.Error()
		return res
	}

	defer ws.Close()

	kobold, err := newBackend(runCtx, backendKind, backend, model, apiKey, apiKeyEnv)
	if err != nil {
		res.RunError = err.Error()
		return res
	}
	kobold.SetDRY(drySampler)
	client := kobold
	var images []string
	if len(p.Attachments) > 0 {
		vision, err := kobold.SupportsVision(runCtx)
		if err != nil || !vision {
			res.Skipped = true
			res.Errored = false
			res.RunError = "probe requires confirmed image support"

			return res
		}

		images, err = prepareProbeAttachments(p, work, tempRoot)
		if err != nil {
			res.RunError = err.Error()
			return res
		}
	}

	// Keep verbatim model calls so regressions can be traced to a request.
	tracePath := filepath.Join(runDir, fmt.Sprintf("%s-run%d.log", p.Name, run))
	tf, err := os.Create(tracePath)
	if err != nil {
		res.RunError = "create trace: " + err.Error()
		return res
	}
	defer tf.Close()
	kobold.SetDebug(tf)
	res.Trace = tracePath

	counter := &countingClient{inner: client}

	// Probe 18 machinery: one synthetic overflow on the first model call,
	// then the live backend. Wrapping outside the counter keeps
	// counter.reached() honest — the backend is still reached.
	var modelClient llm.Client = counter
	if p.InjectOverflowOnce {
		modelClient = &overflowInjector{inner: counter}
	}

	// Probe 19 machinery: the throwaway workspace becomes a git repo so
	if p.Git {
		if err := gitInit(runCtx, work); err != nil {
			res.RunError = "git init: " + err.Error()
			return res
		}
	}

	procs := toolbackground.New()
	// A probe that leaves a dev server running holds its temp workspace
	// open, so the next run inherits a directory that won't delete and a
	// port that's taken. Both look like model failures and are neither.
	defer procs.StopAll()

	var calls []call
	record := func(step int, msg llm.Message) {
		if step+1 > res.Steps {
			res.Steps = step + 1
		}

		for _, tc := range msg.ToolCalls {
			calls = append(calls, call{
				id:   tc.ID,
				tool: tc.Name,
				args: string(tc.Arguments),
			})
		}
	}

	var answer string
	env := evalEnv(modelClient, ws, procs, contextLimit, maxTokens, record, func(kind string) {
		res.Nudges = append(res.Nudges, kind)
	})
	env.NativeExposure, err = nativeToolExposure(toolProfile)
	if err != nil {
		res.RunError = err.Error()
		return res
	}
	env.WorkflowDir = workflowStoreDir(ws)
	if len(budgets) > 0 {
		env.DelegateSteps, env.DelegateMaxSteps = budgets[0].DelegateSteps, budgets[0].DelegateMaxSteps
	}

	env.Vision = len(images) > 0
	env = observeProbeResults(env, &res, &calls, started)
	if deadlineAware {
		env.RunTimeout = timeout
	}

	answer = executeProbeAgent(runCtx, p, env, images, &res)
	res.Requests = counter.timings
	recordProbeUsage(&res, counter, contextLimit, calls)
	res.Errored = !counter.reached() && !p.InjectOverflowOnce
	if keepWorkspaces {
		snapshot := filepath.Join(tempRoot, "model-workspace")
		err = os.CopyFS(snapshot, os.DirFS(work))
		if err != nil {
			if res.RunError != "" {
				res.RunError += "; "
			}
			res.RunError += "snapshot model workspace: " + err.Error()
			res.Errored = true
			return res
		}
		res.ModelWorkspace = snapshot
	}

	// The backend was never reached, so the workspace checks below would
	// only be measuring the seed. Report it as an error rather than
	// scoring it.
	//
	// Probes that inject their own first-call failure are exempt: with
	// recovery broken, probe 18 dies on step 0 having never reached the
	// backend, and ERR would misreport a harness regression as "check the
	// backend". Scored, it fails honestly on its trace and answer checks.
	if !counter.reached() && res.RunError != "" && !p.InjectOverflowOnce {
		res.Errored = true
		return res
	}

	// The agent ran but did not finish — it hit MaxSteps, or the backend
	// died mid-run. The workspace may still satisfy every check by luck,
	// which is how probe 06 scored green on a run whose own error said
	// "reached max steps (25) without finishing". A run the harness had
	// to cut off is not a pass.
	if res.RunError != "" {
		res.Failures = append(res.Failures, "run did not complete: "+res.RunError)
	}

	checkProbeOutcome(ctx, p, ws, images, calls, answer, &res)

	if p.MaxSteps > 0 && res.Steps > p.MaxSteps {
		res.EfficiencyFailures = append(res.EfficiencyFailures,
			fmt.Sprintf("took %d steps, probe allows %d", res.Steps, p.MaxSteps))
		res.Failures = append(res.Failures, res.EfficiencyFailures...)
	}

	res.Passed = len(res.Failures) == 0

	return res
}

// evalEnv adapts the harness's step recorder, which ignores labels
// because a probe scores one agent at a time, to the labelled callback
// roles.Env hands out.
//
// nudge receives the kind of every harness notice the run produced. It
// is measurement, not control: the count is what tells us whether a
// nudge earns the step it costs, per model, instead of us guessing which
// ones to keep.
func evalEnv(client llm.Client, ws *workspace.Workspace, procs *toolbackground.Processes,
	contextLimit, maxTokens int, record func(int, llm.Message), nudge func(kind string)) roles.Env {

	return roles.Env{
		Client:       client,
		WS:           ws,
		Procs:        procs,
		MemoryDir:    filepath.Join(filepath.Dir(ws.Root()), "eval-memory-"+filepath.Base(ws.Root())),
		MaxTokens:    maxTokens,
		ContextLimit: contextLimit,
		OnStep:       func(_ string, step int, msg llm.Message) { record(step, msg) },
		OnNudge:      func(kind, _ string) { nudge(kind) },
	}
}

func prepareProbeAttachments(p Probe, work, tempRoot string) ([]string, error) {
	var images []string
	for i, name := range p.Attachments {
		target := filepath.Join(tempRoot, fmt.Sprintf("attachment-%d%s", i+1, filepath.Ext(name)))
		if err := os.Rename(filepath.Join(work, filepath.FromSlash(name)), target); err != nil {
			return nil, fmt.Errorf("prepare attachment: %w", err)
		}
		images = append(images, target)
	}
	return images, nil
}

func observeProbeResults(env roles.Env, res *Result, calls *[]call, started time.Time) roles.Env {
	env.OnResult = func(result agent.ToolResult) {
		for i := len(*calls) - 1; i >= 0; i-- {
			if (*calls)[i].id == result.CallID {
				if (*calls)[i].tool == "delegate_task" {
					if metric, ok := parseDelegateMetrics(result.Output); ok {
						res.Delegates = append(res.Delegates, metric)
					}
				}
				break
			}
		}
		res.ToolSeconds += result.Duration.Seconds()
		recordToolResult(*calls, result)
		if res.FirstToolSeconds == 0 {
			res.FirstToolSeconds = time.Since(started).Seconds()
		}
		if result.Failed {
			if res.ToolFailures == nil {
				res.ToolFailures = map[string]int{}
			}
			res.ToolFailures[result.Status]++
		}
	}
	env.OnPrompt = func(report llm.ContextReport) {
		if report.Request == 1 {
			res.StartupContext = report
		}
	}
	return env
}

func checkProbeOutcome(ctx context.Context, p Probe, ws *workspace.Workspace, images []string, calls []call, answer string, res *Result) {
	checkStarted := time.Now()
	res.Checks = checkArtifacts(ctx, p, ws)
	for _, check := range res.Checks {
		if !check.Passed {
			res.ArtifactFailures = append(res.ArtifactFailures, firstLine(check.Output))
		}
	}
	if len(images) > 0 {
		files, _ := generatedFixture(p.Generated)
		for i, path := range images {
			data, err := os.ReadFile(path)
			if err != nil || string(data) != string(files[p.Attachments[i]]) {
				res.ArtifactFailures = append(res.ArtifactFailures, "original attachment changed")
			}
		}
	}
	artifactPassed := len(res.ArtifactFailures) == 0
	res.ArtifactPassed = &artifactPassed
	res.CheckSeconds = time.Since(checkStarted).Seconds()
	res.Failures = append(res.Failures, res.ArtifactFailures...)
	res.TraceFailures = checkTrace(p, calls)
	if p.Generated != "" {
		if err := checkWorkflowTrace(calls, ws); err != nil {
			res.TraceFailures = append(res.TraceFailures, err.Error())
		}
	}
	res.AnswerFailures = checkAnswer(p, answer)
	res.Failures = append(res.Failures, res.TraceFailures...)
	res.Failures = append(res.Failures, res.AnswerFailures...)
}

// roles.Interactive is what cmd/gektor builds too, so the probe
// scores the agent that ships. This used to be a hand-copied
// config here and it had already drifted: no ask_user, no
// delegate_task, while two probes are specifically about whether
// those get reached for when they shouldn't be.
//
// The responder says plainly that nobody is there rather than
// faking an answer — dropping the tool would change the tool set,
// and inventing an answer would make the probe score the answer.
// Whether ask_user was called at all stays visible in the trace,
// which is what probe 12 measures.
func executeProbeAgent(ctx context.Context, p Probe, env roles.Env, images []string, res *Result) string {
	replyIndex := 0
	stateFile := ""
	if res.Trace != "" {
		stateFile = res.Trace + ".state.json"
	}
	a, err := roles.Interactive(env, "", stateFile, func(context.Context, string) (string, error) {
		if replyIndex < len(p.Replies) {
			reply := p.Replies[replyIndex]
			replyIndex++
			return reply, nil
		}
		return "This is an automated evaluation run; no human is available. " +
			"State your assumption and proceed with the smallest reasonable action.", nil
	}, nil)
	if err != nil {
		res.RunError = firstLine(err.Error())
		return ""
	}
	runStarted := time.Now()
	var final string
	if len(p.Continuation) == 0 {
		final, err = a.Run(ctx, p.Task, images...)
	} else {
		// Recorded turns follow an already-started Act run. Retain its mode
		// notice here so resumption does not append a fresh directive after
		// the fixture and inadvertently frame completed work as a new task.
		history := []llm.Message{
			{Role: llm.RoleSystem},
			{Role: llm.RoleUser, Content: p.Task, Images: images},
			{Role: llm.RoleUser, Harness: agent.HarnessDirective, Runtime: llm.RuntimeRunMode, Content: llm.HarnessPrefix + prompts.ActMode},
		}
		history = append(history, p.Continuation...)
		final, err = a.Resume(ctx, history, "")
	}
	res.RunSeconds = time.Since(runStarted).Seconds()
	res.Warnings, res.Summary = a.Report().Warnings, a.Report().Summary
	if err != nil {
		res.RunError = firstLine(err.Error())
	}

	return final
}
