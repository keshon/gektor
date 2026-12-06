package background

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/process"
	commandrun "github.com/keshon/gektor/internal/tools/command"
	"github.com/keshon/gektor/internal/workspace"
)

// StartShell launches a long-running command (dev server, watcher) without
// blocking on it. This exists specifically because run_shell waits for the
// command to exit — correct for "go build", wrong for "npm run dev", which
// never exits by design and gets killed the moment a blocking call's timeout
// fires.
type StartShell struct {
	WS *workspace.Workspace
	// Procs is shared with Check, Wait and Stop.
	Procs *Processes
	// SettleTime is how long to wait before returning, so a command that
	// fails immediately (port already in use, command not found) shows
	// that in the result instead of falsely reporting "running". Zero
	// defaults to 1.5s.
	SettleTime time.Duration
}

func (StartShell) Name() string { return "start_background" }

// Starting an arbitrary command is a mutation barrier.
func (StartShell) Mode() agent.ToolMode { return agent.Exclusive }
func (StartShell) Description() string {
	return "Start a server, watcher or background command using " + commandrun.ShellName() + " without blocking. command is complete shell source. Returns id and next_cursor for check_background. Use start_program for a native executable with literal arguments. Use wait_background for finite commands, including downloads, instead of polling. Stop only your processes via stop_background with its returned id."
}
func (StartShell) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
		"command":{"type":"string","minLength":1,"description":"Complete PowerShell source on Windows or POSIX sh source elsewhere."},
		"workdir":{"type":"string","description":"Workspace-relative working directory; defaults to root."}},"required":["command"],"additionalProperties":false}`)
}

func (t StartShell) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in shellInput
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	if err := agent.RejectUnknownFields(args, "command", "workdir"); err != nil {
		return "", err
	}
	if err := in.validate(); err != nil {
		return "", err
	}
	dir, err := t.WS.Resolve(in.Workdir)
	if err != nil {
		return "", err
	}

	// Deliberately context.Background(), not the tool call's ctx — this
	// process must outlive the call that started it.
	return startBackgroundProcess(ctx, t.Procs, commandrun.Shell(context.Background(), in.Command), dir, t.SettleTime, in.Command)
}

// StartProgram is the direct-exec counterpart of StartShell. It exists as a
// separate tool so neither schema has to switch modes on optional fields.
type StartProgram struct {
	WS         *workspace.Workspace
	Procs      *Processes
	SettleTime time.Duration
}

func (StartProgram) Name() string { return "start_program" }

// Starting an arbitrary process is a mutation barrier.
func (StartProgram) Mode() agent.ToolMode { return agent.Exclusive }
func (StartProgram) Description() string {
	return "Start a native server or watcher without a shell. For a local static page use program=python, args=[-m,http.server,PORT,--bind,127.0.0.1]. Arguments are literal. Returns an owned id for check_background and stop_background; save it. Use start_background for shell syntax or .cmd/.bat scripts. Do not detach servers through run_shell/Start-Process."
}
func (StartProgram) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
		"program":{"type":"string","minLength":1,"description":"Native executable name or path, without shell quoting."},
		"args":{"type":"array","items":{"type":"string"},"description":"Literal arguments passed verbatim; no shell expansion."},
		"workdir":{"type":"string","description":"Workspace-relative working directory; defaults to root."}},"required":["program"],"additionalProperties":false}`)
}

func (t StartProgram) Run(ctx context.Context, args json.RawMessage) (string, error) {
	var in programInput
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("bad arguments: %w", err)
	}
	if err := agent.RejectUnknownFields(args, "program", "args", "workdir"); err != nil {
		return "", err
	}
	if err := in.validate(); err != nil {
		return "", err
	}
	dir, err := t.WS.Resolve(in.Workdir)
	if err != nil {
		return "", err
	}

	// Deliberately context.Background(), not the tool call's ctx — this
	// process must outlive the call that started it.
	cmd, err := commandrun.Native(context.Background(), in.Program, in.Args)
	if err != nil {
		return "", err
	}
	return startBackgroundProcess(ctx, t.Procs, cmd, dir, t.SettleTime, "")
}

func startBackgroundProcess(ctx context.Context, procs *Processes, cmd *exec.Cmd, dir string, settle time.Duration, command string) (string, error) {
	if procs == nil {
		return "", fmt.Errorf("no background process manager")
	}
	cmd.Dir = dir
	cmd.Env = process.ScrubEnv(os.Environ())
	id, _ := procs.start(ctx, cmd)
	if command != "" {
		procs.mu.Lock()
		procs.procs[id].info.Command = command
		procs.mu.Unlock()
	}

	if settle == 0 {
		settle = 1500 * time.Millisecond
	}
	timer := time.NewTimer(settle)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		_ = procs.stop(id)
		return "", ctx.Err()
	}

	proc, err := procs.view(ctx, id, 0)
	if err != nil {
		return "", err
	}
	status := "running in background"
	if proc.exited {
		status = fmt.Sprintf("already exited: %v", proc.exitErr)
	}
	result := fmt.Sprintf("id: %s\nstatus: %s\nnext_cursor: %d\nstop: stop_background {\"id\":%q}\noutput:\n%s", id, status, proc.next, id, proc.output)
	if proc.exited && proc.exitErr != nil {
		return result, fmt.Errorf("background process %s failed: %w", id, proc.exitErr)
	}
	return result, nil
}

type shellInput struct {
	Command string `json:"command"`
	Workdir string `json:"workdir"`
}

func (in shellInput) validate() error {
	if strings.TrimSpace(in.Command) == "" {
		return fmt.Errorf("command is required")
	}
	return nil
}

type programInput struct {
	Program string   `json:"program"`
	Args    []string `json:"args"`
	Workdir string   `json:"workdir"`
}

func (in programInput) validate() error {
	if strings.TrimSpace(in.Program) == "" {
		return fmt.Errorf("program is required")
	}
	return nil
}
