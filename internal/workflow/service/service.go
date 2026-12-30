// Package service loads and freezes recipes, composes nested workflows and
// applies the caller's authorization before execution. CLI, API, agent tools
// and TUI use this layer. It connects the engine to the workspace and store;
// those packages do not construct application clients or operator gates.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/engine"
	"github.com/keshon/gektor/internal/workflow/recipe"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/internal/workspace"
)

// Service coordinates workflow execution using borrowed workspace and registry
// dependencies. Construct it by value and keep those dependencies alive during use.
type Service struct {
	ScheduleID        string
	ScheduledFor      *time.Time
	OnRun             func(string) error
	OnStep            func(runID, stepID, status string)
	WS                *workspace.Workspace
	StoreDir          string
	ValidateOnly      bool
	Registry          *workflow.Registry
	AuthorizeResource func(context.Context, string, string, json.RawMessage) error
	Authorize         func(context.Context, string, json.RawMessage) error
}

// Failed persistence stops queue dispatch and must retain the original cause.
type persistenceError struct{ error }

func (e *persistenceError) Unwrap() error { return e.error }

// Saved runs and jobs may retain absolute or native paths from earlier launches.
// Normalize only the permission target, without reopening the recipe.
func (s Service) authorizeStoredRun(ctx context.Context, path string) error {
	if s.WS == nil || s.AuthorizeResource == nil {
		return fmt.Errorf("workflow authorization unavailable")
	}
	rel, err := s.WS.Relative(path)
	if err != nil {
		return err
	}
	target := filepath.ToSlash(rel)
	args, err := json.Marshal(struct {
		Path string `json:"recipe_path"`
	}{Path: target})
	if err != nil {
		return err
	}
	return s.AuthorizeResource(ctx, "workflow_run", target, args)
}

// ValidateSavedDraft reads only the selected source. Child files and runtime
// bindings are checked by normal validation before execution.
func (s Service) ValidateSavedDraft(ctx context.Context, path string) (Result, error) {
	source, err := s.Snapshot(ctx, path)
	if err != nil {
		return Result{}, err
	}
	if _, err = s.ValidateDraft(source); err != nil {
		return Result{}, &workflow.RecipeError{Path: filepath.ToSlash(path), Err: err}
	}
	return Result{Valid: true, RecipePath: path, Scope: "draft", RecipeSHA256: fmt.Sprintf("%x", sha256.Sum256(source))}, nil
}

// Run loads an authorized recipe and runs or validates it with typed inputs.
func (t Service) Run(ctx context.Context, path string, inputs map[string]json.RawMessage) (Result, error) {
	return t.RunDraft(ctx, path, nil, inputs)
}

// RunDraft freezes editor bytes or reads the saved recipe when source is nil.
func (t Service) RunDraft(ctx context.Context, path string, source []byte, inputs map[string]json.RawMessage) (Result, error) {
	if path == "" {
		return Result{}, fmt.Errorf("recipe_path must not be empty")
	}

	if len(inputs) > 32 {
		return Result{}, fmt.Errorf("workflow inputs exceed 32 properties")
	}

	request, err := json.Marshal(struct {
		RecipePath string                     `json:"recipe_path"`
		Inputs     map[string]json.RawMessage `json:"inputs,omitempty"`
	}{path, inputs})
	if err != nil {
		return Result{}, err
	}

	if len(request) > 64<<10 {
		return Result{}, fmt.Errorf("workflow arguments exceed 64 KiB")
	}

	if t.WS == nil || t.Authorize == nil {
		return Result{}, fmt.Errorf("workflow authorization or workspace unavailable")
	}

	source, err = t.freezeSource(ctx, path, source)
	if err != nil {
		return Result{}, err
	}

	return t.RunSource(ctx, source, path, inputs)
}

// Snapshot reads an authorized, bounded workspace recipe for execution or queueing.
func (t Service) Snapshot(ctx context.Context, path string) ([]byte, error) {
	return t.readSource(ctx, path, "recipe", 64<<10)
}

func (t Service) readSource(ctx context.Context, path, kind string, limit int64) ([]byte, error) {
	if t.WS == nil || t.Authorize == nil {
		return nil, fmt.Errorf("workflow authorization or workspace unavailable")
	}

	readArgs, _ := json.Marshal(map[string]string{"path": path})
	if err := t.Authorize(ctx, "read_file", readArgs); err != nil {
		return nil, err
	}

	f, err := t.WS.Open(path)
	if err != nil {
		return nil, err
	}

	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", kind)
	}

	source, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}

	if int64(len(source)) > limit {
		return nil, fmt.Errorf("%s exceeds %d KiB", kind, limit>>10)
	}

	return source, nil
}

// Publish root step transitions only after the store has accepted the checkpoint.
func (s Service) checkpoint(w *store.RunWriter) func(workflow.Run, ...int) error {
	last := map[string]string{}
	return func(r workflow.Run, path ...int) error {
		if err := w.Save(r, path...); err != nil {
			return &persistenceError{err}
		}
		if s.OnStep == nil {
			return nil
		}
		for _, step := range r.Steps {
			if step.ID == "@outputs" || last[step.ID] == step.Status {
				continue
			}
			last[step.ID] = step.Status
			s.OnStep(w.ID(), step.ID, step.Status)
		}
		return nil
	}
}

// RunSource executes the exact saved bytes, including queued snapshots.
func (t Service) RunSource(ctx context.Context, source []byte, path string, inputs map[string]json.RawMessage) (Result, error) {
	if t.WS == nil || t.Registry == nil {
		return Result{}, fmt.Errorf("workflow service unavailable")
	}

	if len(source) > 64<<10 {
		return Result{}, fmt.Errorf("recipe exceeds 64 KiB")
	}

	d, source, err := t.Compile(ctx, source, path)
	if err != nil {
		return Result{}, fmt.Errorf("recipe %s: %w; allowed root fields: version, name, steps, inputs, outputs; edit the saved file", path, err)
	}

	digest := fmt.Sprintf("%x", sha256.Sum256(source))
	h := &handler{
		registry:   t.Registry,
		authorize:  t.authorizeNode,
		authorized: map[authorization]bool{},
		templates:  true,
	}
	prepared, _, err := recipe.Prepare(d, inputs, h)
	if err != nil {
		return Result{}, &workflow.RecipeError{Path: filepath.ToSlash(filepath.Clean(path)), Err: err}
	}

	if t.ValidateOnly {
		return Result{
			Valid:        true,
			Warnings:     outputWarnings(prepared, filepath.ToSlash(filepath.Clean(path))),
			RecipePath:   path,
			RecipeSHA256: digest,
			Scope:        "structure, inputs, argument templates and literal JavaScript syntax; output-dependent values, permissions, record schemas and image compatibility checked during execution",
		}, nil
	}

	// Authorize known arguments before effects. Output-dependent arguments are
	// authorized in handler.Run after resolution, never with placeholder paths.
	for _, s := range prepared.Steps {
		if s.Review || s.OnFailure != "" || s.Finally || s.Repeat != nil || len(s.ForEach) > 0 || recipe.HasOutputReferences(s.Args) || len(s.When) > 0 || len(s.DependsOn) > 0 {
			continue
		}

		if err := t.authorizeNode(ctx, s.Tool, s.Args); err != nil {
			return Result{}, err
		}

		h.authorized[authorizationFor(s)] = true
	}

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	store, err := store.OpenStore(t.StoreDir, t.WS.Root())
	if err != nil {
		return Result{}, &persistenceError{err}
	}

	defer store.Close()
	err = store.ReconcileArtifacts(ctx)
	if err != nil {
		return Result{}, &persistenceError{err}
	}

	w, err := store.NewRun()
	if err != nil {
		return Result{}, &persistenceError{err}
	}

	defer w.Close()

	if t.OnRun != nil {
		if err := t.OnRun(w.ID()); err != nil {
			return Result{}, err
		}
	}

	checkpoint := t.checkpoint(w)
	save := func(r workflow.Run, indexes ...int) error {
		r.ScheduleID, r.ScheduledFor = t.ScheduleID, t.ScheduledFor
		r.RecipePath = path
		r.RecipeSHA256 = digest
		r.RecipeSource = string(source)

		return checkpoint(r, indexes...)
	}
	h.artifacts = w.Artifacts
	r, err := engine.RunWithInputs(ctx, d, inputs, h, save)
	// The full definition and outputs stay in the record, rather than being
	// repeated in model context after every run.
	steps := make([]StepSummary, 0, len(r.Steps))

	for _, s := range r.Steps {
		var evidence struct {
			Sources      json.RawMessage `json:"sources"`
			Items        json.RawMessage `json:"items"`
			FailureStage string          `json:"failure_stage"`
			Recovery     string          `json:"recovery"`
		}
		_ = json.Unmarshal([]byte(s.Output), &evidence)
		steps = append(steps, StepSummary{
			ID:           s.ID,
			Status:       s.Status,
			SkipReason:   s.SkipReason,
			Error:        s.Error,
			Sources:      evidence.Sources,
			Items:        evidence.Items,
			FailureStage: evidence.FailureStage,
			Recovery:     evidence.Recovery,
		})
	}

	return Result{
		Outputs:      DeclaredOutputs(r),
		RunID:        w.ID(),
		DatabasePath: filepath.ToSlash(w.DatabasePath()),
		Status:       r.Status,
		RecipeSHA256: digest,
		Steps:        steps,
		ResumeAt:     r.WakeAt,
		Callback:     workflow.PendingCallback(r),
	}, err
}
