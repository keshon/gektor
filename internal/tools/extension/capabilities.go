package extension

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

// Capabilities is one session's catalog. Saved schemas reconnect only on use.
type Capabilities struct {
	Subagent       bool
	Registry       *agent.Registry
	Sources        []*Capability
	Native         []*NativePackage
	ForbiddenTools []string
	mu             sync.Mutex
	active         map[string]conversation.Capability
}

func (c *Capabilities) source(id string) *Capability {
	for _, source := range c.Sources {
		if source.ID == id {
			return source
		}
	}
	return &Capability{ID: id}
}

func (c *Capabilities) Enable(ctx context.Context, id string, note func(string)) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.Validate(); err != nil {
		return "", err
	}
	if err := validateCapabilityID(id); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !c.available(id) {
		return "", fmt.Errorf("capability %s is unavailable to this role", id)
	}
	if state, ok := c.active[id]; ok && !state.Unloaded {
		return activationText(state), nil
	}
	if p := c.native(id); p != nil {
		state := p.state()
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := c.publish(ctx, state, p.Tools); err != nil {
			return "", err
		}
		return activationText(c.active[id]), nil
	}
	source := c.source(id)
	list, err := source.load(ctx, note)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	state := capabilityState(source, list)
	if err := c.install(ctx, source, state); err != nil {
		return "", err
	}
	return activationText(c.active[id]), nil
}

// Unload withdraws one conversation's tools; the launch-owned adapter stays connected.
func (c *Capabilities) Unload(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.available(id) {
		return fmt.Errorf("toolset %s is unavailable to this role", id)
	}
	if c.native(id) == nil && c.source(id).Load == nil {
		return fmt.Errorf("toolset %s is always loaded or unavailable", id)
	}
	state, exists := c.active[id]
	if !exists {
		state = conversation.Capability{ID: id, Fingerprint: "unloaded:" + id}
	}
	names := make([]string, 0, len(state.Tools))
	for _, tool := range state.Tools {
		names = append(names, tool.Name)
	}
	c.Registry.Remove(names)
	state.Unloaded = true
	if c.active == nil {
		c.active = map[string]conversation.Capability{}
	}
	c.active[id] = state
	return nil
}

func (c *Capabilities) unloaded(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active[id].Unloaded
}

func activationText(state conversation.Capability) string {
	return agent.CapabilityCatalog(state)
}

func (c *Capabilities) install(ctx context.Context, source *Capability, state conversation.Capability) error {
	list := make([]agent.Tool, 0, len(state.Tools))
	for _, def := range state.Tools {
		list = append(list, &capabilityTool{source: source, state: state, def: def})
	}
	return c.publish(ctx, state, list)
}

func (c *Capabilities) Save() []conversation.Capability {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]conversation.Capability, 0, len(c.active))
	for _, state := range c.active {
		out = append(out, state)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (c *Capabilities) Restore(ctx context.Context, states []conversation.Capability) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.Validate(); err != nil {
		return err
	}
	for _, state := range states {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !c.available(state.ID) {
			return fmt.Errorf("capability %s is unavailable to this role", state.ID)
		}
		if active, ok := c.active[state.ID]; ok {
			if !sameCapability(active, state) {
				return fmt.Errorf("capability %s conflicts with saved activation", state.ID)
			}
			continue
		}
		if err := validateCapabilityID(state.ID); err != nil {
			return err
		}
		if state.Unloaded {
			if c.active == nil {
				c.active = map[string]conversation.Capability{}
			}
			c.active[state.ID] = state
			continue
		}
		if len(state.Tools) == 0 || len(state.Tools) > 4096 {
			return fmt.Errorf("invalid saved capability %s catalog", state.ID)
		}
		if p := c.native(state.ID); p != nil {
			current, compatible := p.restoreState(state)
			if !compatible {
				return fmt.Errorf("native capability %s changed; use compatible code or start a new session", state.ID)
			}
			if err := c.publish(ctx, current, p.Tools); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(state.ID, "native_") {
			return fmt.Errorf("native capability %s is unavailable to this role or build", state.ID)
		}
		if err := c.install(ctx, c.source(state.ID), state); err != nil {
			return err
		}
	}
	return nil
}

func capabilityState(c *Capability, list []agent.Tool) conversation.Capability {
	defs := agent.NewRegistry(list...).Defs()
	return conversation.Capability{ID: c.ID, Version: c.Version, Fingerprint: catalogFingerprint(c, defs), Tools: defs, Instructions: c.Instructions}
}

func catalogFingerprint(c *Capability, defs []llm.ToolDef) string {
	data, _ := json.Marshal(struct {
		Source, Version, Instructions, Resource string
		ReadOnly, Concurrent                    bool
		Tools                                   []llm.ToolDef
		Policies                                map[string]ToolPolicy `json:"policies,omitempty"`
	}{c.Source, c.Version, c.Instructions, c.ResourceField, c.ReadOnly, c.Concurrent, defs, c.ToolPolicies})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

type capabilityTool struct {
	source *Capability
	state  conversation.Capability
	def    llm.ToolDef
}

func (t *capabilityTool) Name() string            { return t.def.Name }
func (t *capabilityTool) Description() string     { return t.def.Description }
func (t *capabilityTool) Schema() json.RawMessage { return t.def.Parameters }
func (t *capabilityTool) Mode() agent.ToolMode {
	policy := t.source.ToolPolicies[t.Name()]
	concurrent := t.source.Concurrent
	if policy.Concurrent != nil {
		concurrent = *policy.Concurrent
	}
	if t.ReadOnly() && concurrent {
		return agent.Concurrent
	}
	return agent.Exclusive
}
func (t *capabilityTool) ReadOnly() bool {
	if value := t.source.ToolPolicies[t.Name()].ReadOnly; value != nil {
		return *value
	}
	return t.source.ReadOnly
}
func (t *capabilityTool) Resources(args json.RawMessage) ([]string, error) {
	var resources []string
	if t.source.workspace != "" {
		remote := MCPTool{workspace: t.source.workspace}
		remote.def.InputSchema = t.def.Parameters
		var err error
		resources, err = remote.Resources(args)
		if err != nil {
			return nil, err
		}
	}
	fields := t.source.ToolPolicies[t.Name()].ResourceFields
	if fields == nil && t.source.ResourceField != "" {
		fields = []string{t.source.ResourceField}
	}
	if len(fields) == 0 {
		return resources, nil
	}
	var in map[string]json.RawMessage
	err := json.Unmarshal(args, &in)
	if err != nil {
		return nil, err
	}
	for _, field := range fields {
		var value string
		err = json.Unmarshal(in[field], &value)
		if err != nil || value == "" {
			return nil, fmt.Errorf("capability resource %q must be a nonempty string", field)
		}
		resources = append(resources, value)
	}
	return resources, nil
}

// BindingResource supplements argument resources; it never replaces their policy checks.
func (t *capabilityTool) BindingResource() (string, error) {
	if t.source.Binding == nil {
		return "", nil
	}
	err := t.source.Binding.Check()
	if err != nil {
		return "", err
	}
	return t.source.Binding.Target(), nil
}

func (t *capabilityTool) Run(ctx context.Context, args json.RawMessage) (string, error) {
	return t.RunStreaming(ctx, args, nil)
}
func (t *capabilityTool) RunStreaming(ctx context.Context, args json.RawMessage, output func(string)) (string, error) {
	list, err := t.source.load(ctx, output)
	if err != nil {
		return "", err
	}
	if catalogFingerprint(t.source, agent.NewRegistry(list...).Defs()) != t.state.Fingerprint {
		return "", fmt.Errorf("capability %s configuration or catalog changed; start a new session to use its current definitions", t.source.ID)
	}
	for _, tool := range list {
		if tool.Name() != t.Name() {
			continue
		}
		if stream, ok := tool.(interface {
			RunStreaming(context.Context, json.RawMessage, func(string)) (string, error)
		}); ok && output != nil {
			return stream.RunStreaming(ctx, args, output)
		}
		return tool.Run(ctx, args)
	}
	return "", fmt.Errorf("capability %s no longer provides %s", t.source.ID, t.Name())
}
func (t *capabilityTool) Attach(args json.RawMessage) ([]string, error) {
	t.source.mu.Lock()
	defer t.source.mu.Unlock()
	for _, tool := range t.source.tools {
		if tool.Name() == t.Name() {
			if attacher, ok := tool.(agent.Attacher); ok {
				return attacher.Attach(args)
			}
		}
	}
	return nil, nil
}
