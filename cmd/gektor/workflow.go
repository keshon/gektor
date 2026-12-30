package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/capabilities/documents"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/tools"
	"github.com/keshon/gektor/internal/userdirs"
	workflowcore "github.com/keshon/gektor/internal/workflow"
	workflow "github.com/keshon/gektor/internal/workflow/agenttools"
	"github.com/keshon/gektor/internal/workflow/script"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/internal/workspace"
)

const workflowUsage = "usage: gektor workflow schema [-fixture] | register-credential|update-credential|inspect-credential|revoke-credential [flags] <name> | artifacts|export-artifact|prune-artifacts|prune-runs [flags] [arguments] | submit|serve|status|jobs|job|cancel|schedule|schedules|pause|resume|unschedule|review|recover [flags] [arguments] | draft <recipe.json> [agent flags] <task> | validate|run [flags] <recipe.json> | test -fixture <fixture.json> [flags] <recipe.json> | capture [-workspace dir] <run-id> | runs [-workspace dir] | inspect [-workspace dir] <run-id> | record [-workspace dir] <kind> <id> | register-schema [-workspace dir] <kind> <schema.json>"

func runWorkflow(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", workflowUsage)
	}
	if args[0] == "internal-document-worker" {
		return documents.Serve(os.Stdin, os.Stdout)
	}
	if args[0] == "internal-script-worker" {
		return script.Serve(os.Stdin, os.Stdout)
	}
	switch args[0] {
	case "-h", "--help":
		fmt.Fprintln(os.Stdout, workflowUsage)
		return nil
	case "register-credential", "update-credential", "inspect-credential", "revoke-credential":
		return workflowCredentials(args, os.Stdin, os.Stdout, userdirs.Sub("credentials"))
	}

	if args[0] == "draft" {
		o, err := workflowDraftOptions(args[1:])
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		if err != nil {
			return err
		}
		return runConfigured(launchRequest{options: &o, preferencePath: userdirs.Sub("application.json")})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	switch args[0] {
	case "capture":
		return workflowCapture(ctx, args[1:], os.Stdout, userdirs.Sub("workflows"))
	case "test":
		gate := permissionGateContext(false, stdioSuspender(os.Stderr, nil), nil)
		return workflowFixtureTest(ctx, args[1:], os.Stdout, userdirs.Sub("workflows"), gate)
	case "artifacts", "export-artifact", "prune-artifacts", "prune-runs":
		return workflowArtifacts(ctx, args, os.Stdout, userdirs.Sub("workflows"))
	case "review", "recover", "serve", "status", "submit", "jobs", "job", "cancel", "schedules", "schedule", "pause", "resume", "unschedule":
		return workflowQueue(ctx, args, os.Stdout, userdirs.Sub("workflows"))
	}
	if args[0] == "register-schema" {
		return workflowRegisterSchema(ctx, args[1:], os.Stdout, userdirs.Sub("workflows"))
	}
	if args[0] == "runs" || args[0] == "inspect" || args[0] == "record" {
		return workflowHistory(ctx, args, os.Stdout, userdirs.Sub("workflows"))
	}
	if args[0] == "schema" {
		if len(args) == 2 && args[1] == "-fixture" {
			_, err := fmt.Fprintln(os.Stdout, service.FixtureContract)
			return err
		}
		if len(args) != 1 {
			return fmt.Errorf("%s", workflowUsage)
		}
		out, err := workflowSchema(ctx, json.RawMessage(`{"all_operations":true}`))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(os.Stdout, string(out))
		return err
	}
	o, err := parseWorkflowOptions(args, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	gate := permissionGateContext(o.yes, stdioSuspender(os.Stderr, nil), nil)
	return executeWorkflow(ctx, o, os.Stdout, gate)
}

func workflowSchema(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	schema := workflow.Schema{Registry: func() (*workflowcore.Registry, error) { return app.WorkflowRegistry(nil, "", nil, nil) }}
	out, err := schema.Run(ctx, args)
	return json.RawMessage(out), err
}

// validateWorkflowDraft checks editor bytes without opening or saving a recipe.
func validateWorkflowDraft(source json.RawMessage) (any, error) {
	registry, err := app.WorkflowRegistry(nil, "", nil, nil)
	if err != nil {
		return nil, err
	}
	svc := service.Service{Registry: registry}
	definition, err := svc.ValidateDraft(source)
	if err != nil {
		return map[string]any{"valid": false, "diagnostics": workflowcore.Diagnose(err, definition)}, nil
	}
	return map[string]any{"valid": true}, nil
}

func workflowRegisterSchema(ctx context.Context, args []string, out io.Writer, storeDir string) error {
	flags := flag.NewFlagSet("workflow register-schema", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("workspace", ".", "workspace owning this record kind")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 2 {
		return fmt.Errorf("usage: gektor workflow register-schema [-workspace dir] <kind> <schema.json>")
	}
	ws, err := workspace.New(*dir)
	if err != nil {
		return err
	}
	defer ws.Close()
	f, err := ws.Open(flags.Arg(1))
	if err != nil {
		return err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err := errors.Join(readErr, f.Close()); err != nil {
		return err
	}
	s, err := store.OpenStore(storeDir, ws.Root())
	if err != nil {
		return err
	}
	defer s.Close()
	digest, err := s.RegisterSchema(ctx, flags.Arg(0), data)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]string{"kind": flags.Arg(0), "schema_sha256": digest})
}

func workflowHistory(ctx context.Context, args []string, out io.Writer, storeDir string) error {
	flags := flag.NewFlagSet("workflow "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dir := flags.String("workspace", ".", "workspace whose runs to inspect")
	selection := service.Inspection{View: "full"}
	var pointer string
	if args[0] == "inspect" {
		flags.StringVar(&selection.View, "view", "full", "full, summary, steps, step, invocations or attempts")
		flags.StringVar(&selection.StepID, "step-id", "", "scoped invocation ID for step or attempts view")
		flags.StringVar(&pointer, "pointer", "", "JSON Pointer within summary or step output")
		flags.IntVar(&selection.Offset, "offset", 0, "invocations page offset")
		flags.IntVar(&selection.Limit, "limit", 0, "invocations page size (default 50, maximum 100)")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "pointer" {
			selection.Pointer = &pointer
		}
	})
	if args[0] == "runs" && flags.NArg() != 0 || args[0] == "inspect" && flags.NArg() != 1 || args[0] == "record" && flags.NArg() != 2 {
		return fmt.Errorf("%s", workflowUsage)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := store.OpenStore(storeDir, *dir)
	if err != nil {
		return err
	}
	defer s.Close()
	var value any
	if args[0] == "runs" {
		value, err = s.Runs()
	} else if args[0] == "record" {
		value, err = s.Entry(flags.Arg(0), flags.Arg(1))
		if os.IsNotExist(err) {
			return fmt.Errorf("record %q/%q or its schema not found in this workspace; pending review writes do not exist until approved", flags.Arg(0), flags.Arg(1))
		}
	} else {
		var state store.RunState
		state, err = s.Run(flags.Arg(0))
		if err == nil {
			value, err = service.InspectRecord(state, selection)
		}
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(value)
}

func workflowDraftOptions(args []string) (launchOptions, error) {
	if len(args) < 2 || args[0] == "" {
		return launchOptions{}, fmt.Errorf("%s", workflowUsage)
	}
	o, err := parseLaunchOptions(args[1:])
	if err != nil {
		return o, err
	}
	for _, name := range []string{"tui", "tui-screen", "serve", "resume", "fork", "answer", "plan", "verify-cmd", "images", "mcp", "browser", "browser-profile", "browser-headless", "browser-cursor", "capabilities", "check-profile", "context-report"} {
		if o.explicitFlags[name] {
			return o, fmt.Errorf("workflow draft does not support -%s", name)
		}
	}
	if o.task == "" {
		return o, fmt.Errorf("workflow draft requires a task")
	}
	o.workflowRecipe = args[0]
	return o, nil
}

type workflowOptions struct {
	workspace, recipe, inputs, allow, ask, deny string
	validateOnly, draft, yes                    bool
	timeout                                     time.Duration
	storeDir                                    string
}

func parseWorkflowOptions(args []string, note io.Writer) (workflowOptions, error) {
	var o workflowOptions
	if len(args) == 0 || (args[0] != "validate" && args[0] != "run") {
		return o, fmt.Errorf("%s", workflowUsage)
	}
	o.validateOnly = args[0] == "validate"
	flags := flag.NewFlagSet("gektor workflow "+args[0], flag.ContinueOnError)
	flags.SetOutput(note)
	flags.StringVar(&o.workspace, "workspace", ".", "workspace containing recipe and input files")
	if o.validateOnly {
		flags.BoolVar(&o.draft, "draft", false, "check root recipe without inputs, child files or connections")
	}
	flags.StringVar(&o.inputs, "inputs", "", "workspace-relative JSON object file containing typed inputs")
	flags.StringVar(&o.allow, "allow", "", "additional tool=pattern permission rules")
	flags.StringVar(&o.ask, "ask", "", "comma-separated tool=pattern rules requiring confirmation (wins over -allow)")
	flags.StringVar(&o.deny, "deny", "", "denied tool=pattern permission rules")
	flags.BoolVar(&o.yes, "yes", false, "deny permission prompts in unattended runs")
	flags.DurationVar(&o.timeout, "run-timeout", 5*time.Minute, "execution deadline; 0 disables, cancellation is cooperative")
	if err := flags.Parse(args[1:]); err != nil {
		return o, err
	}
	if o.draft && o.inputs != "" {
		return o, fmt.Errorf("-draft cannot be combined with -inputs")
	}
	if flags.NArg() != 1 || flags.Arg(0) == "" {
		return o, fmt.Errorf("%s", workflowUsage)
	}
	if o.timeout < 0 {
		return o, fmt.Errorf("-run-timeout must not be negative")
	}
	o.recipe = flags.Arg(0)
	return o, buildPolicy(o.allow, o.ask, o.deny).Validate()
}

// executeWorkflow composes the headless service. A model client is constructed
// only when a model node executes. All operation permissions still apply.
func executeWorkflow(ctx context.Context, o workflowOptions, out io.Writer, gate permission.Gate) error {
	if o.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ws, err := workspace.New(o.workspace)
	if err != nil {
		return err
	}
	defer ws.Close()
	policy := buildPolicy(o.allow, o.ask, o.deny)
	if err := policy.Validate(); err != nil {
		return err
	}
	authorize := func(name string, args json.RawMessage) error {
		paths, err := (tools.WorkspacePaths{WS: ws}).Resources(name, args)
		if err != nil {
			return err
		}
		for _, path := range paths {
			if err := permission.Authorize(ctx, policy, gate, name, path, args); err != nil {
				return err
			}
		}
		return nil
	}
	var values map[string]json.RawMessage
	if o.inputs != "" {
		args, _ := json.Marshal(map[string]string{"path": o.inputs})
		if err := authorize("read_file", args); err != nil {
			return err
		}
		f, err := ws.Open(o.inputs)
		if err != nil {
			return err
		}
		info, statErr := f.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
			f.Close()
			return fmt.Errorf("workflow inputs must be a regular JSON file of at most 64 KiB")
		}
		data, readErr := io.ReadAll(io.LimitReader(f, (64<<10)+1))
		closeErr := f.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return err
		}
		if len(data) > 64<<10 {
			return fmt.Errorf("workflow inputs exceed 64 KiB")
		}
		if err := json.Unmarshal(data, &values); err != nil {
			return fmt.Errorf("workflow inputs: %w", err)
		}
		if values == nil {
			return fmt.Errorf("workflow inputs must be a JSON object")
		}
	}
	args, err := json.Marshal(struct {
		Path   string                     `json:"recipe_path"`
		Inputs map[string]json.RawMessage `json:"inputs,omitempty"`
		Draft  bool                       `json:"draft,omitempty"`
	}{o.recipe, values, o.draft})
	if err != nil {
		return err
	}
	t, err := app.NewWorkflow(ws, o.storeDir, policy, gate)
	if err != nil {
		return err
	}
	t.ValidateOnly = o.validateOnly
	operation := "workflow_run"
	if o.validateOnly {
		operation = "workflow_validate"
	}
	if err := authorize(operation, args); err != nil {
		return err
	}
	var result service.Result
	var runErr error
	if o.draft {
		result, runErr = t.ValidateSavedDraft(ctx, o.recipe)
	} else {
		result, runErr = t.Run(ctx, o.recipe, values)
	}
	if o.validateOnly && runErr != nil {
		report := struct {
			Valid       bool                      `json:"valid"`
			RecipePath  string                    `json:"recipe_path"`
			Diagnostics []workflowcore.Diagnostic `json:"diagnostics"`
		}{RecipePath: o.recipe, Diagnostics: workflowcore.Diagnose(runErr, workflowcore.Definition{})}
		writeErr := json.NewEncoder(out).Encode(report)
		return errors.Join(runErr, writeErr)
	}
	if result.RunID != "" || result.Valid {
		writeErr := json.NewEncoder(out).Encode(result)
		if writeErr != nil {
			return errors.Join(runErr, writeErr)
		}
		directory := o.storeDir
		if directory == "" {
			directory = userdirs.Sub("workflows")
		}
		workflowGuidance(os.Stderr, result, directory, o.workspace, o.allow, o.ask, o.deny)
	}
	return runErr
}
