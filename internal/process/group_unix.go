//go:build !windows

package process

import (
	"os/exec"
	"syscall"
)

// Group puts a command in its own process group so the
// whole subtree (sh -> npm -> node) can be signalled at once. Killing only
// the direct child leaves the real server running as an orphan, and that
// orphan holding the output pipe is what makes cmd.Wait block.
type Group struct{}

// NewGroup creates a process-tree owner. Call Start, or BeforeStart when
// adoption failure is non-fatal, before starting cmd.
func NewGroup() *Group { return &Group{} }

// configure makes cmd lead a new process group.
func (g *Group) configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// AfterStart completes setup; Unix groups require no work after cmd.Start.
func (g *Group) AfterStart(cmd *exec.Cmd) error { return nil }

// Kill sends SIGKILL to the child's process group. It is a no-op before Start.
func (g *Group) Kill(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// Finish stops remaining group members immediately after Wait.
func (g *Group) Finish(cmd *exec.Cmd) { _ = g.Kill(cmd) }

// Stop signals the group while the managed command is active.
func (g *Group) Stop(cmd *exec.Cmd) error { return g.Kill(cmd) }

// Release is a no-op; Unix process groups hold no parent-owned handle.
func (g *Group) Release() {}
