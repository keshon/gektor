package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/roles"
	toolbackground "github.com/keshon/gektor/internal/tools/background"
	"github.com/keshon/gektor/internal/workspace"
)

const defaultTimeout = 15 * time.Minute

type trialSettings struct {
	budget   config.Harness
	sampling *llm.Sampling
	parent   string
}

func (s trialSettings) makeRoot() (string, error) {
	if s.parent == "" {
		return os.MkdirTemp("", "gektor-eval-")
	}
	// Never reuse content after a failed cleanup or archive.
	root := filepath.Join(s.parent, "trial")
	err := os.Mkdir(root, 0700)
	return root, err
}

func runOnce(ctx context.Context, p Probe, run int, runDir, backendKind, backend, model string,
	contextLimit, maxTokens int, drySampler bool, apiKey, apiKeyEnv string, deadlineAware bool, toolProfile string, keepWorkspaces bool, trials ...trialSettings) (res Result) {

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

	// Always execute outside the output tree. A surrounding repository
	// can otherwise hide the entire fixture from git ls-files and grep.
	var settings trialSettings
	if len(trials) > 0 {
		settings = trials[0]
	}
	tempRoot, err := settings.makeRoot()
	if err != nil {
		res.RunError = "mkdir temp: " + err.Error()
		res.Errored = true
		return res
	}
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.RemoveAll(tempRoot) // Temporary files may still be locked by external tools.
		}
	}()

	work := filepath.Join(tempRoot, "workspace")
	var archive string
	if keepWorkspaces {
		parent, pathErr := filepath.Abs(filepath.Join(runDir, "_workspaces"))
		if pathErr != nil {
			res.RunError = pathErr.Error()
			return res
		}
		err = os.MkdirAll(parent, 0700)
		if err == nil {
			archive, err = os.MkdirTemp(parent, "gektor-eval-")
		}
		if err != nil {
			res.RunError = "prepare workspace archive: " + err.Error()
			res.Errored = true
			return res
		}
		defer func() {
			copyErr := os.CopyFS(archive, os.DirFS(tempRoot))
			if copyErr != nil {
				removeTemp = false
				res.Workspace = work
				res.RunError = strings.TrimPrefix(res.RunError+"; archive workspace: "+copyErr.Error(), "; ")
				res.Errored = true
				res.Passed = false
				return
			}
			res.Workspace = filepath.Join(archive, "workspace")
		}()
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

	kobold, err := connectBackend(runCtx, backendKind, backend, model, apiKey, apiKeyEnv, settings.sampling)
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
	stepOffset := 0
	record := func(step int, msg llm.Message) {
		if step == 0 {
			stepOffset = res.Steps
		}
		step += stepOffset
		if step+1 > res.Steps {
			res.Steps = step + 1
		}

		for _, tc := range msg.ToolCalls {
			calls = append(calls, traceCall(tc))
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
	env.DelegateSteps, env.DelegateMaxSteps = settings.budget.DelegateSteps, settings.budget.DelegateMaxSteps

	env.Vision = len(images) > 0
	env = observeProbeResults(env, &res, &calls, started)
	if deadlineAware {
		env.RunTimeout = timeout
	}

	res.Errored = false
	answer = executeProbeAgent(runCtx, p, env, images, &res)
	if answer != "" {
		res.FinalAnswerSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(answer)))
	}
	res.Requests = counter.timings
	recordProbeUsage(&res, counter, contextLimit, calls)
	res.Errored = res.Errored || !counter.reached() && !p.InjectOverflowOnce
	if keepWorkspaces {
		snapshot := filepath.Join(archive, "model-workspace")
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
		if report.Request == 1 && res.StartupContext.Request == 0 {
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

// Use the shipping session path so live workers and questions are measured
// through the same lifecycle as an interactive run.
func executeProbeAgent(ctx context.Context, p Probe, env roles.Env, images []string, res *Result) string {
	replyIndex := 0
	stateFile := ""
	if res.Trace != "" {
		stateFile = res.Trace + ".state.json"
	}
	answer := func(ctx context.Context, req agent.SuspendRequest) (agent.SuspendReply, error) {
		if req.Kind != agent.SuspendAsk {
			return agent.ClosedSuspender("automated evaluation")(ctx, req)
		}
		if replyIndex < len(p.Replies) {
			reply := p.Replies[replyIndex]
			replyIndex++
			return agent.SuspendReply{Answer: reply}, nil
		}
		return agent.SuspendReply{Answer: "This is an automated evaluation run; no human is available. " +
			"State your assumption and proceed with the smallest reasonable action."}, nil
	}
	session, err := runner.New(runner.Config{Env: env, Task: p.Task, Images: images, StateFile: stateFile, Answer: answer})
	if err != nil {
		res.RunError = firstLine(err.Error())
		return ""
	}
	runStarted := time.Now()
	var final string
	if len(p.Continuation) == 0 {
		final, err = session.Run(ctx)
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
		final, err = session.Continue(ctx, history, "")
	}
	report := session.Report()
	res.Warnings = append(res.Warnings, report.Warnings...)
	for index, turn := range p.FollowUps {
		if err != nil {
			break
		}

		err = turn.prepare(ctx, env.WS, index+1, res)
		if err != nil {
			break
		}
		history, loadErr := conversation.ReadHistory(stateFile)
		if loadErr != nil {
			res.Errored = true
			err = fmt.Errorf("reload turn %d: %w", index+1, loadErr)
			break
		}

		final, err = session.Continue(ctx, history, turn.Task)
		report = session.Report()
		res.Warnings = append(res.Warnings, report.Warnings...)
	}
	res.RunSeconds = time.Since(runStarted).Seconds()
	res.Summary = report.Summary
	if err != nil {
		res.RunError = firstLine(err.Error())
	}

	return final
}
