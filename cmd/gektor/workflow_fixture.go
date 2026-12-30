package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/permission"

	"github.com/keshon/gektor/internal/workflow/service"

	"github.com/keshon/gektor/internal/workspace"
)

func workflowCapture(ctx context.Context, args []string, out io.Writer, storeDir string) error {
	flags := flag.NewFlagSet("workflow capture", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.Usage = func() {
		fmt.Fprintln(out, "Usage: gektor workflow capture [-workspace dir] <run-id>")
		fmt.Fprintln(out, "Exports fixture JSON to stdout. Recorded data may be sensitive.")
		flags.PrintDefaults()
	}
	directory := flags.String("workspace", ".", "workspace whose completed run to capture")

	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("usage: gektor workflow capture [-workspace dir] <run-id>")
	}

	ws, err := workspace.New(*directory)
	if err != nil {
		return err
	}
	defer ws.Close()
	svc := service.Service{WS: ws, StoreDir: storeDir}
	raw, err := svc.Capture(ctx, flags.Arg(0))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(raw))
	return err
}

func workflowFixtureTest(ctx context.Context, args []string, out io.Writer, storeDir string, gate permission.Gate) error {
	flags := flag.NewFlagSet("workflow test", flag.ContinueOnError)
	flags.SetOutput(out)
	flags.Usage = func() {
		fmt.Fprintln(out, "Usage: gektor workflow test -fixture <fixture.json> [flags] <recipe.json>")
		fmt.Fprintln(out, "See gektor workflow schema -fixture for the format and examples.")
		flags.PrintDefaults()
	}
	directory := flags.String("workspace", ".", "workspace containing recipe and fixture files")
	path := flags.String("fixture", "", "workspace-relative fixture JSON file")
	allow := flags.String("allow", "", "additional tool=pattern permission rules")
	ask := flags.String("ask", "", "tool=pattern rules requiring confirmation")
	deny := flags.String("deny", "", "denied tool=pattern permission rules")
	yes := flags.Bool("yes", false, "deny permission prompts in unattended tests")
	timeout := flags.Duration("run-timeout", 5*time.Minute, "fixture test deadline; 0 disables")

	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if flags.NArg() != 1 || *path == "" || *timeout < 0 {
		return fmt.Errorf("usage: gektor workflow test -fixture <fixture.json> [flags] <recipe.json>")
	}

	if *timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *timeout)
		defer cancel()
	}

	err = ctx.Err()
	if err != nil {
		return err
	}

	policy := buildPolicy(*allow, *ask, *deny)
	err = policy.Validate()
	if err != nil {
		return err
	}

	ws, err := workspace.New(*directory)
	if err != nil {
		return err
	}
	defer ws.Close()
	if *yes {
		gate = nil
	}
	svc, err := app.NewWorkflow(ws, storeDir, policy, gate)
	if err != nil {
		return err
	}

	if err = svc.AuthorizeFixtureTest(ctx, flags.Arg(0), *path); err != nil {
		return err
	}
	report, testErr := svc.TestFile(ctx, flags.Arg(0), *path, nil)
	writeErr := json.NewEncoder(out).Encode(report)
	return errors.Join(testErr, writeErr)
}
