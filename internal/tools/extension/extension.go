// Package extension owns capability discovery, activation and the adapters
// that turn MCP servers and executable packs into Agent tools.
package extension

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/keshon/gektor/internal/agent"
)

// Capability owns a launch's adapter. Activation belongs to each session.
// Load may discover tools, but must never execute a requested tool action.
type Capability struct {
	Binding MCPBinding
	// MainOnly excludes this source from child discovery, activation and restore.
	MainOnly                                       bool
	Close                                          func()
	ID, Version, Description, Instructions, Source string
	ReadOnly, Concurrent                           bool
	ResourceField                                  string
	ToolPolicies                                   map[string]ToolPolicy
	Load                                           func(context.Context, func(string)) ([]agent.Tool, error)

	eager       atomic.Bool
	mu          sync.Mutex // guards tools and lastError; serializes adapter load and close
	searchNames []string
	tools       []agent.Tool
	workspace   string
	lastError   string
	unavailable bool
}

// Eager reports launch exposure without waiting for adapter discovery.
func (c *Capability) Eager() bool { return c.eager.Load() }

func (c *Capability) SetEager(eager bool) { c.eager.Store(eager) }

func (c *Capability) load(ctx context.Context, note func(string)) (result []agent.Tool, loadErr error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer func() {
		c.lastError = ""
		if loadErr != nil {
			c.lastError = loadErr.Error()
		}
	}()

	err := ctx.Err()
	if err != nil {
		return nil, err
	}
	if c.unavailable {
		return nil, fmt.Errorf("capability %s is disabled or replaced; enable it or start a new session", c.ID)
	}
	if c.Binding != nil {
		err = c.Binding.Check()
		if err != nil {
			return nil, err
		}
	}
	if c.tools != nil {
		return c.tools, nil
	}
	if c.Load == nil {
		return nil, fmt.Errorf("capability %q is not configured; configure it and retry activation", c.ID)
	}

	list, err := c.Load(ctx, note)
	if err != nil {
		return nil, fmt.Errorf("capability %s: %w", c.ID, err)
	}

	// Only successful discovery needs cleanup when the returned catalog is rejected.
	defer func() {
		if loadErr != nil && c.Close != nil {
			c.Close()
		}
	}()

	if len(list) == 0 {
		return nil, fmt.Errorf("capability %s returned no tools", c.ID)
	}

	check := agent.NewRegistry(list...)
	err = check.Err()
	if err != nil {
		return nil, err
	}

	for name := range c.ToolPolicies {
		if !check.Has(name) {
			return nil, fmt.Errorf("capability %s policy names unknown tool %s", c.ID, name)
		}
	}

	for _, tool := range list {
		err = agent.ValidateToolSchema(tool.Schema())
		if err != nil {
			return nil, fmt.Errorf("capability %s tool %s schema: %w", c.ID, tool.Name(), err)
		}
	}

	c.tools = list
	return list, nil
}

// Connect discovers and caches the catalog without executing remote tools.
func (c *Capability) Connect(ctx context.Context) (int, error) {
	list, e := c.load(ctx, nil)
	return len(list), e
}

func (c *Capability) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Close != nil {
		c.Close()
	}
	c.tools = nil
	c.lastError = ""
}

// SetAvailable also invalidates cached adapters when a managed source is disabled.
func (c *Capability) SetAvailable(available bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unavailable = !available
	if !available {
		if c.Close != nil {
			c.Close()
		}
		c.tools = nil
		c.lastError = ""
	}
}

func (c *Capability) Connected() (bool, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tools != nil, len(c.tools)
}

// ConnectionStatus never waits for a discovery operation to finish.
func (c *Capability) ConnectionStatus() (string, int, string) {
	if !c.mu.TryLock() {
		return "connecting", 0, ""
	}
	defer c.mu.Unlock()
	if c.tools != nil {
		return "connected", len(c.tools), ""
	}
	if c.lastError != "" {
		return "failed", 0, c.lastError
	}
	return "disconnected", 0, ""
}

func (c *Capability) ToolNames() []string {
	if !c.mu.TryLock() {
		return nil
	}
	defer c.mu.Unlock()
	names := make([]string, 0, len(c.tools))
	for _, tool := range c.tools {
		names = append(names, tool.Name())
	}
	sort.Strings(names)
	return names
}
