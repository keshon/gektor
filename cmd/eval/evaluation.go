package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/userdirs"
)

// runEvaluation returns after result files and the run lock have been closed.
func runEvaluation(ctx context.Context) int {
	provider := config.DefaultProfile().Provider
	backend := flag.String("backend", provider.URL, "backend base URL: bare origin for a local "+
		"server or API root for a hosted OpenAI-compatible provider")
	model := flag.String("model", "local", "model name: ignored by most local servers, required for remote providers")
	dir := flag.String("probes", "eval/probes", "directory of probe .json files")
	only := flag.String("only", "", "run only probes whose name contains this substring")
	suite := flag.String("suite", "", "named subset: core, repeat, workflows, pipelines, visual, documents, delegation, memory, media or media-decisions")
	jobsN := flag.Int("jobs", 1, "how many probes to run at once. Both backends batch concurrent "+
		"requests (koboldcpp --parallelrequests, llama-server --parallel) and neither helps unless "+
		"the client sends them; raising this past what the server was started with just queues")
	tier := flag.String("tier", "", "run only probes in this tier: smoke (fast canary), signal "+
		"(where the information is). Empty runs every tier")
	runs := flag.Int("runs", 1, "runs per probe — a weak model is stochastic, so one pass "+
		"proves very little")
	maxFailures := flag.Int("max-failures", -1, "maximum scored failures before exit 1; -1 disables the gate; enabled gates exit 2 for errors or no scored runs")
	outDir := flag.String("out", "eval/results", "directory for results.jsonl and per-run traces")
	keepWorkspaces := flag.Bool("keep-workspaces", false, "retain per-run workspaces and a snapshot before acceptance checks under the output directory")
	maxTokens := flag.Int("max-tokens", 8192, "generation budget per response")
	toolProfile := flag.String("tool-profile", "baseline", "native tool exposure for comparison: baseline, lazy-web or coding")
	deadlineAware := flag.Bool("deadline-aware", false, "reserve part of each probe timeout for a tool-free incomplete-work report")
	delegateSteps := flag.Int("delegate-steps", 0, "default model steps per delegate (default 12)")
	delegateMaxSteps := flag.Int("delegate-max-steps", 0, "maximum requested delegate steps (defaults to at least 24)")
	dry := flag.Bool("dry", false, "load and validate every probe, then exit — checking a probe "+
		"should not cost a model round-trip")
	dry_ := flag.Bool("dry-sampler", false, "enable the DRY sampler — off by default because it "+
		"penalizes verbatim repetition, which patch_file requires. Here so the choice can be measured "+
		"rather than argued")
	force := flag.Bool("force", false, "allow overlapping evals on this backend (timings may reflect contention)")
	requireModel := flag.String("require-model", "", "refuse to run unless the model the backend "+
		"reports contains this substring — a local server loads whatever it was last started "+
		"with, and comparing a score against one from different weights is worse than having no score")
	backendKind := flag.String("backend-kind", provider.Kind, "which server: llama, openai or kobold "+
		"(any hosted OpenAI-compatible API)")
	apiKey := flag.String("api-key", "", "bearer token for a remote provider")
	apiKeyEnv := flag.String("api-key-env", "", "env var holding the bearer token")
	contextLimitFlag := flag.Int("context-limit", 0, "context window override; remote backends default to a per-model estimate")
	samplingProfile := flag.String("sampling-profile", "", "read llama generation.sampling and temperature from a GEKTOR profile")
	stable := flag.Bool("stable-workspace", false, "reuse the temporary path with fresh files for serial repeats")
	flag.Parse()
	if *stable && *jobsN != 1 {
		return evaluationError(fmt.Errorf("-stable-workspace requires -jobs 1"))
	}
	sampling, sampleErr := loadSampling(*samplingProfile, *backendKind)
	if sampleErr != nil {
		return evaluationError(sampleErr)
	}
	if _, err := nativeToolExposure(*toolProfile); err != nil {
		return evaluationError(err)
	}
	if *maxFailures < -1 {
		return evaluationError(fmt.Errorf("-max-failures must be -1 or nonnegative"))
	}
	delegateBudget := config.Harness{DelegateSteps: *delegateSteps, DelegateMaxSteps: *delegateMaxSteps}
	steps, maximum, budgetErr := delegateBudget.DelegateBudget()
	if budgetErr != nil {
		return evaluationError(budgetErr)
	}

	delegateBudget.DelegateSteps, delegateBudget.DelegateMaxSteps = steps, maximum
	if *runs < 1 || *jobsN < 1 {
		return evaluationError(fmt.Errorf("-runs and -jobs must be positive"))
	}

	if *dry {
		// Deliberately ignores -only: the point is to validate the whole
		// set before an overnight run, not the subset you were editing.
		probes, err := loadProbes(*dir, "")
		if err != nil {
			return evaluationError(fmt.Errorf("load probes: %v", err))
		}

		validated := len(probes)
		probes, err = selectSuite(probes, *suite)
		if err != nil {
			return evaluationError(err)
		}

		selected := keepTier(probes, *tier)

		for _, p := range selected {
			mode := "agent"
			fmt.Printf("  %-22s %-7s %-7s %d verify, %d trace, %d answer, JSON schema=%t\n",
				p.Name, p.Tier, mode, len(p.Verify), len(p.Trace), len(p.Answer), len(p.AnswerSchema) > 0)
		}

		fmt.Printf("%d probes OK; %d selected\n", validated, len(selected))

		return 0
	}

	probes, err := loadProbes(*dir, "")
	if err != nil {
		return evaluationError(fmt.Errorf("load probes: %v", err))
	}

	probes, err = selectSuite(probes, *suite)
	if err != nil {
		return evaluationError(err)
	}

	if *only != "" {
		selected := []Probe{}

		for _, p := range probes {
			if strings.Contains(p.Name, *only) {
				selected = append(selected, p)
			}
		}

		probes = selected
	}

	probes = keepTier(probes, *tier)
	if len(probes) == 0 {
		return evaluationError(fmt.Errorf("no probes matched in %s", *dir))
	}

	probe, err := newBackend(ctx, *backendKind, *backend, *model, *apiKey, *apiKeyEnv)
	if err != nil {
		return evaluationError(err)
	}
	release, err := lockBackend(userdirs.Sub("eval-locks"), *backend, *force)
	if err != nil {
		return evaluationError(err)
	}

	defer release()

	err = os.MkdirAll(*outDir, 0755)
	if err != nil {
		return evaluationError(fmt.Errorf("create results directory: %w", err))
	}
	runDir, err := os.MkdirTemp(*outDir, time.Now().Format("20060102-150405-"))
	if err != nil {
		return evaluationError(fmt.Errorf("create run directory: %w", err))
	}
	resultsPath := filepath.Join(runDir, "results.jsonl")
	facts, err := probe.Inspect(ctx, *backend, *contextLimitFlag, true)
	if err != nil {
		return evaluationError(err)
	}

	contextLimit, backendModel := facts.ContextLimit, facts.Model
	if !facts.ModelKnown {
		backendModel = "(unknown)"
	}

	// The server may load different weights without changing its address.
	if *requireModel != "" && !strings.Contains(backendModel, *requireModel) {
		return evaluationError(fmt.Errorf("backend is serving %q, which does not contain %q — "+
			"load the intended model or drop -require-model", backendModel, *requireModel))
	}

	fmt.Printf("backend %s (%s)\nmodel   %s\ncontext %d\n%d probes x %d runs\n\n",
		*backend, probe.Backend(), backendModel, contextLimit, len(probes), *runs)
	if err := writeMeta(runDir, evalMetadata{
		ToolProfile:      *toolProfile,
		Sampling:         sampling,
		StableWorkspace:  *stable,
		BackendKind:      probe.Backend(),
		Backend:          *backend,
		Model:            backendModel,
		ContextLimit:     contextLimit,
		Jobs:             *jobsN,
		MaxTokens:        *maxTokens,
		Runs:             *runs,
		DrySampler:       *dry_,
		DeadlineAware:    *deadlineAware,
		Suite:            *suite,
		DelegateSteps:    steps,
		DelegateMaxSteps: maximum,
		MaxFailures:      *maxFailures,
		KeepWorkspaces:   *keepWorkspaces,
	}, probes); err != nil {
		return evaluationError(fmt.Errorf("record experiment metadata: %v", err))
	}

	settings := trialSettings{budget: delegateBudget, sampling: sampling}
	if *stable {
		settings.parent, err = os.MkdirTemp("", "gektor-repeat-")
		if err != nil {
			return evaluationError(err)
		}
		// Remove only an empty parent. A failed archive must remain recoverable.
		defer func() { _ = os.Remove(settings.parent) }()
	}

	results, err := os.Create(resultsPath)
	if err != nil {
		return evaluationError(fmt.Errorf("create results file: %w", err))
	}

	// Every (probe, run) pair is one job. Both backends batch concurrent
	// requests — koboldcpp with --parallelrequests, llama-server with
	// --parallel — and neither helps while the client sends one request
	// at a time, which is what this loop used to do.

	var (
		mu        sync.Mutex
		all       []Result
		recordErr error
	)
	record := func(r Result) {
		mu.Lock()
		defer mu.Unlock()

		all = append(all, r)

		writeErr := writeProbeResult(results, r)
		if writeErr != nil && recordErr == nil {
			recordErr = writeErr
		}
	}

	// minutes, and printing only on completion means a working run looks
	// identical to a hung one — results.jsonl stays empty either way.
	run1 := func(j evalJob) {
		if ctx.Err() != nil {
			return
		}
		mu.Lock()
		fmt.Printf("  ....  %-22s run %d  started\n", j.probe.Name, j.run)
		mu.Unlock()
		record(runOnce(ctx, j.probe, j.run, runDir, *backendKind, *backend, *model,
			contextLimit, *maxTokens, *dry_, *apiKey, *apiKeyEnv, *deadlineAware, *toolProfile, *keepWorkspaces, settings))
	}

	runProbeJobs(probes, *runs, *jobsN, run1)
	closeErr := results.Close()
	if recordErr != nil {
		fmt.Fprintf(os.Stderr, "write results: %v\n", recordErr)
		return 2
	}
	if closeErr != nil {
		fmt.Fprintf(os.Stderr, "close results: %v\n", closeErr)
		return 2
	}

	if ctx.Err() != nil {
		return 130
	}

	// Concurrent completion order is not run order.
	sort.Slice(all, func(i, k int) bool {
		if all[i].Probe != all[k].Probe {
			return all[i].Probe < all[k].Probe
		}

		return all[i].Run < all[k].Run
	})

	fmt.Printf("\n%s\n\nresults: %s\n", summarize(all), resultsPath)
	if err := writeSummary(runDir, all); err != nil {
		fmt.Fprintf(os.Stderr, "write summary: %v\n", err)
		return 2
	}

	stats := aggregateRuns(all)
	fmt.Printf("median %.1fs / %.1f steps; tool failures %d; tokens prompt=%d cached=%d completion=%d\nsummary: %s\n", stats.MedianSeconds, stats.MedianSteps, stats.ToolFailures, stats.PromptTokens, stats.CachedTokens, stats.CompletionTokens, filepath.Join(runDir, "summary.json"))
	return evaluationExitCode(all, *maxFailures)
}

func evaluationError(err error) int {
	log.Print(err)
	return 1
}

type evalJob struct {
	probe Probe
	run   int
}

func runProbeJobs(probes []Probe, runs, workers int, run func(evalJob)) {
	// Exclusive probes are only special when something else could run
	// beside them. At one job everything is sequential already, and
	// hoisting them to the front just scrambles the reading order.
	concurrent := max(workers, 1) > 1
	var jobs, exclusive []evalJob

	for _, p := range probes {
		for run := 1; run <= runs; run++ {
			if p.Exclusive && concurrent {
				exclusive = append(exclusive, evalJob{p, run})
			} else {
				jobs = append(jobs, evalJob{p, run})
			}
		}
	}

	// Exclusive probes first and alone: one that binds a fixed port
	// cannot share the machine with another copy of itself.
	for _, j := range exclusive {
		run(j)
	}

	sem := make(chan struct{}, max(workers, 1))
	var wg sync.WaitGroup

	for _, j := range jobs {
		if !concurrent {
			run(j)
			continue
		}

		wg.Add(1)
		go func(j evalJob) {
			defer wg.Done()

			sem <- struct{}{}
			defer func() { <-sem }()

			run(j)
		}(j)
	}

	wg.Wait()

}
