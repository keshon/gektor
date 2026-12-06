package mcp

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/keshon/gektor/internal/process"
)

type processSource struct {
	config  StdioConfig
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex // guards closed and admission to workers
	closed  bool
	workers sync.WaitGroup
}

func (s *processSource) Launch(ctx context.Context) (io.WriteCloser, io.ReadCloser, error) {
	err := ctx.Err()
	if err != nil {
		return nil, nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return nil, nil, errTransport
	}

	cmd := exec.CommandContext(s.ctx, s.config.Command, s.config.Args...)
	cmd.Dir = s.config.Directory
	cmd.Env = slices.Clone(s.config.Env)
	cmd.Stderr = s.config.Stderr
	cmd.WaitDelay = 3 * time.Second

	group := process.NewGroup()
	input, err := cmd.StdinPipe()
	if err != nil {
		group.Release()
		return nil, nil, fmt.Errorf("mcp %s: stdin: %w", s.config.Server, err)
	}

	output, err := cmd.StdoutPipe()
	if err != nil {
		// Preserve the pipe setup error if closing the unused input also fails.
		_ = input.Close()
		group.Release()
		return nil, nil, fmt.Errorf("mcp %s: stdout: %w", s.config.Server, err)
	}

	err = group.Start(cmd)
	if err != nil {
		// Failed startup owns both pipe ends; they must not survive this return.
		_ = input.Close()
		_ = output.Close()
		group.Release()

		if cmd.Process == nil {
			return nil, nil, fmt.Errorf("mcp %s: start %s: %w", s.config.Server, s.config.Command, err)
		}

		return nil, nil, err
	}

	s.workers.Add(1)
	go s.wait(cmd, group)

	return input, output, nil
}

func (s *processSource) wait(cmd *exec.Cmd, group *process.Group) {
	defer s.workers.Done()

	// RPC readers report transport failures. Wait only reaps the process and
	// stops descendants, including launchers whose direct child has already exited.
	_ = cmd.Wait()
	_ = group.Kill(cmd)
	group.Release()
}

func (s *processSource) Close() {
	s.mu.Lock()
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.workers.Wait()
}
