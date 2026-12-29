// Package background owns managed processes that outlive one tool call.
package background

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/keshon/gektor/internal/process"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

// stopGrace is how long stop waits for a killed process to actually be
// reaped before reporting failure. Killing is asynchronous: taskkill and
// SIGKILL both return before the OS has finished tearing the process
// down, and until it has, the child still holds its open files - which
// is what leaves a workspace directory undeletable after a run.
const stopGrace = 3 * time.Second

type bgProc struct {
	info        Process
	stopMu      sync.Mutex
	cmd         *exec.Cmd
	group       *process.Group
	output      *tooloutput.Buffer
	exited      bool
	exitErr     error
	done        chan struct{}
	waited      chan struct{}
	scope       string
	notified    bool
	stopping    bool
	unconfirmed bool
}

// Processes tracks commands started without blocking on them - a dev server
// or watcher that's meant to keep running, not a command with a finite exit.
// Construct one and share it with start_background, start_program,
// check_background, wait_background and stop_background.
type Processes struct {
	mu    sync.Mutex
	procs map[string]*bgProc
	next  int
}

func New() *Processes {
	return &Processes{procs: make(map[string]*bgProc)}
}

// start launches cmd and returns immediately with an id - it does not
// wait for the process to exit. cmd must use a context independent of any
// single tool call's lifetime, or the process would die the instant the
// call that started it returns.
func (p *Processes) start(ctx context.Context, cmd *exec.Cmd) (id string, output *tooloutput.Buffer) {
	buf := tooloutput.Capture(ctx)
	scope, owner := "", ""
	store := tooloutput.FromContext(ctx)
	if store != nil {
		scope, owner = store.Scope(), store.SessionID()
	}
	finishOutput := buf.Finish
	cmd.Stdout = buf
	cmd.Stderr = buf

	// Wait waits for the I/O copying goroutines as well as the process,
	// so a surviving grandchild that still holds the output pipe blocks
	// it indefinitely - the process is gone and the harness never learns
	// it. WaitDelay bounds that: once the process itself has exited, the
	// pipes are closed and Wait returns rather than hanging on whatever
	// the tree kill failed to reach.
	cmd.WaitDelay = stopGrace

	group := process.NewGroup()
	group.BeforeStart(cmd)

	p.mu.Lock()
	p.next++
	id = fmt.Sprintf("bg%d", p.next)
	proc := &bgProc{cmd: cmd, group: group, output: buf, done: make(chan struct{}), waited: make(chan struct{}), scope: scope}
	proc.stopMu.Lock()
	proc.info = Process{ID: id, Args: append([]string(nil), cmd.Args...), Command: strings.Join(cmd.Args, " "), Directory: cmd.Dir, Session: owner, Started: time.Now()}
	p.procs[id] = proc
	p.mu.Unlock()

	err := cmd.Start()
	if err == nil {
		err = group.AfterStart(cmd)
		if err != nil {
			// A managed launch without ownership cannot promise a tree stop.
			stopErr := group.Kill(cmd)
			waitErr := cmd.Wait()
			err = errors.Join(err, stopErr, waitErr)
		}
	}
	if err != nil {
		finishOutput()
		group.Release()
		p.mu.Lock()
		proc.exited = true
		proc.exitErr = err
		close(proc.waited)
		close(proc.done)
		p.mu.Unlock()
		proc.stopMu.Unlock()
		return id, buf
	}
	p.mu.Lock()
	proc.info.PID = cmd.Process.Pid
	p.mu.Unlock()
	proc.stopMu.Unlock()

	go func() {
		err := cmd.Wait()
		close(proc.waited)
		proc.stopMu.Lock()
		proc.group.Finish(cmd)
		finishOutput()
		p.mu.Lock()
		proc.info.Stopped = proc.stopping && !proc.unconfirmed
		proc.stopping = false
		proc.exited = true
		proc.exitErr = err
		close(proc.done)
		p.mu.Unlock()
		proc.stopMu.Unlock()
	}()
	return id, buf
}

func (p *Processes) Notifications(ctx context.Context) []string {
	if p == nil {
		return nil
	}
	store := tooloutput.FromContext(ctx)
	if store == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var notes []string
	for id, proc := range p.procs {
		if !proc.exited || proc.notified || proc.stopping || proc.scope != store.Scope() {
			continue
		}
		proc.notified = true
		status := "completed"
		if proc.unconfirmed {
			status = "stop timed out, descendant termination unconfirmed"
		} else if proc.info.Stopped {
			status = "stopped"
		} else if proc.exitErr != nil {
			status = "failed"
		}
		note := fmt.Sprintf("Background process %s %s. Read logs if needed: check_background {\"id\":%q,\"cursor\":0}.", id, status, id)
		notes = append(notes, note)
	}
	return notes
}

func (p *Processes) lookup(ctx context.Context, id string) (*bgProc, error) {
	if p == nil {
		return nil, fmt.Errorf("no background process manager")
	}
	p.mu.Lock()
	proc := p.procs[id]
	p.mu.Unlock()
	if proc == nil {
		return nil, fmt.Errorf("unknown background process id %q", id)
	}
	if store := tooloutput.FromContext(ctx); store != nil && proc.scope != store.Scope() {
		return nil, fmt.Errorf("background process belongs to another session")
	}
	return proc, nil
}

// processView is one consistent snapshot for an Agent call. Callers never
// need to combine the manager lock, output buffer and session scope themselves.
type processView struct {
	info        Process
	output      string
	next        int
	exited      bool
	exitErr     error
	stopped     bool
	unconfirmed bool
}

func (p *Processes) view(ctx context.Context, id string, cursor int) (processView, error) {
	proc, err := p.lookup(ctx, id)
	if err != nil {
		return processView{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	output, next, err := proc.output.Since(cursor, proc.exited)
	if err != nil {
		return processView{}, err
	}
	return processView{
		info:        processSnapshot(proc),
		output:      output,
		next:        next,
		exited:      proc.exited,
		exitErr:     proc.exitErr,
		stopped:     proc.info.Stopped,
		unconfirmed: proc.unconfirmed,
	}, nil
}

func (v processView) status() string {
	switch {
	case v.unconfirmed:
		return "stop timed out, descendant termination unconfirmed"
	case v.stopped:
		return "stopped"
	case !v.exited:
		return "still running"
	case v.exitErr != nil:
		return fmt.Sprintf("exited with error: %v", v.exitErr)
	default:
		return "exited cleanly"
	}
}

// stop requests termination once and leaves cleanup to the waiter.
func (p *Processes) stop(id string) error {
	p.mu.Lock()
	proc, ok := p.procs[id]
	p.mu.Unlock()
	if !ok {
		return fmt.Errorf("unknown background process id %q", id)
	}
	proc.stopMu.Lock()
	if proc.info.PID == 0 {
		proc.stopMu.Unlock()
		return fmt.Errorf("process %q never started", id)
	}
	var killErr error
	select {
	case <-proc.waited:
	default:
		if !proc.stopping {
			killErr = proc.group.Stop(proc.cmd)
			p.mu.Lock()
			proc.stopping = killErr == nil
			p.mu.Unlock()
		}
	}
	proc.stopMu.Unlock()

	timer := time.NewTimer(stopGrace)
	defer timer.Stop()
	select {
	case <-proc.done:
		p.mu.Lock()
		unconfirmed := proc.unconfirmed
		p.mu.Unlock()
		if unconfirmed {
			return fmt.Errorf("process %q: descendant termination unconfirmed after stop timeout", id)
		}
		return nil
	case <-timer.C:
		p.mu.Lock()
		proc.unconfirmed = true
		proc.info.Stopped = false
		p.mu.Unlock()
		if killErr != nil {
			return fmt.Errorf("stopping %s: %w", id, killErr)
		}
		return fmt.Errorf("process %q did not exit within %s of being killed", id, stopGrace)
	}
}

// StopAll kills every process this set ever started, for a caller that
// owns the whole set and is tearing it down - the eval harness between
// runs, mainly. A run that leaves a dev server alive holds its temporary
// workspace open, so the next run either starts from a directory that
// won't delete or inherits a server on the same port; both look like
// model failures and are neither.
//
// Errors are ignored - a process that already exited is the expected
// case - but the wait is not: a caller about to delete the workspace
// needs the children to have released their handles first.
func (p *Processes) StopAll() {
	p.mu.Lock()
	ids := make([]string, 0, len(p.procs))
	for id := range p.procs {
		ids = append(ids, id)
	}
	p.mu.Unlock()

	for _, id := range ids {
		_ = p.stop(id)
	}
}
