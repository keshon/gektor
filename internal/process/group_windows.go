//go:build windows

package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Group ties a command's descendant tree to a
// Windows job object, the analogue of setpgid on Unix.
//
// taskkill /T alone is not enough. It walks the tree from a PID, so once
// the direct child exits - a launcher shell that spawns the real server
// and returns - there is no PID left to walk from and every descendant
// survives, holding its port and its files. A job object owns processes
// regardless of who their parent is or whether that parent is still
// alive, and terminating the job takes all of them.
type Group struct {
	job     windows.Handle
	adopted bool
}

// NewGroup allocates a process-tree owner. Call Release after the command ends.
// If job creation fails, Kill still attempts a taskkill tree sweep.
func NewGroup() *Group {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		// Retain taskkill fallback when job ownership is unavailable.
		return &Group{}
	}
	// KILL_ON_JOB_CLOSE means the tree also dies if this process exits
	// without a clean shutdown, so a crashed agent does not leave a
	// server running.
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job) // Setup already failed and the job has no members.
		return &Group{}
	}
	return &Group{job: job}
}

// configure is empty: Windows ownership begins after the process exists.
func (g *Group) configure(cmd *exec.Cmd) {}

// AfterStart adopts the freshly started process into the job. There is a
// short window between Start and this call in which the child could
// spawn a grandchild that escapes the job. Stop sweeps the live tree first.
func (g *Group) AfterStart(cmd *exec.Cmd) error {
	if g.job == 0 || cmd.Process == nil {
		return nil
	}
	h, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("open process for job assignment: %w", err)
	}
	defer func() { _ = windows.CloseHandle(h) }() // Temporary assignment handle only.
	err = windows.AssignProcessToJobObject(g.job, h)
	g.adopted = err == nil
	return err
}

// App execution aliases can launch descendants outside the job. Walk the
// tree before terminating the launcher. WithHandle pins its PID for the
// sweep and skips it entirely if Wait has already reaped the launcher.
func (g *Group) Stop(cmd *exec.Cmd) error {
	sweepTree(cmd.Process)
	if g.adopted {
		return windows.TerminateJobObject(g.job, 1)
	}
	return killLauncher(cmd.Process)
}

func killLauncher(child *os.Process) error {
	if child == nil {
		return nil
	}
	err := child.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

// Kill also runs after Wait, when only the job is safe to address.
func (g *Group) Kill(cmd *exec.Cmd) error {
	if cmd.Process != nil {
		sweepTree(cmd.Process)
	}
	if g.job != 0 {
		err := windows.TerminateJobObject(g.job, 1)
		return errors.Join(err, killLauncher(cmd.Process))
	}
	return killLauncher(cmd.Process)
}

func sweepTree(child *os.Process) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return // Job termination still applies.
	}
	// A missing handle or an already exited process needs no PID lookup.
	_ = child.WithHandle(func(handle uintptr) {
		status, err := windows.WaitForSingleObject(windows.Handle(handle), 0)
		if err != nil || status != uint32(windows.WAIT_TIMEOUT) {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		tool := filepath.Join(dir, "taskkill.exe")
		kill := exec.CommandContext(ctx, tool, "/T", "/F", "/PID", fmt.Sprint(child.Pid))
		hideWindow(kill)
		// The job remains authoritative if taskkill races a normal exit.
		_ = kill.Run()
	})
}

// Finish releases descendants after Wait without looking up a reaped PID.
func (g *Group) Finish(_ *exec.Cmd) { g.Release() }

// Release closes the job handle, terminating remaining owned descendants.
// Repeated calls have no effect.
func (g *Group) Release() {
	if g.job != 0 {
		_ = windows.CloseHandle(g.job) // Final release has no retry or caller to report to.
		g.job = 0
		g.adopted = false
	}
}
