package process

import "os/exec"

// BeforeStart prepares cmd to belong to the group and hides its console window.
func (g *Group) BeforeStart(cmd *exec.Cmd) {
	g.configure(cmd)
	hideWindow(cmd)
}

// Start prepares, starts and adopts a command created with exec.CommandContext.
// Context cancellation stops the process tree. If adoption fails, Start stops
// and reaps the child before returning the error. Callers that treat adoption
// failure as non-fatal, or use exec.Command without a context, use BeforeStart
// and AfterStart directly.
func (g *Group) Start(cmd *exec.Cmd) error {
	g.BeforeStart(cmd)
	cmd.Cancel = func() error { return g.Kill(cmd) }

	err := cmd.Start()
	if err != nil {
		return err
	}

	err = g.AfterStart(cmd)
	if err != nil {
		_ = g.Kill(cmd)
		_ = cmd.Wait()
		return err
	}

	return nil
}
