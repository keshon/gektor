package extension

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

func sameCapability(a, b conversation.Capability) bool {
	a.Routed, b.Routed = false, false
	// JSON round trips can alter whitespace in RawMessage schemas.
	x, ex := json.Marshal(a)
	y, ey := json.Marshal(b)
	return ex == nil && ey == nil && string(x) == string(y)
}

func (c *Capabilities) publish(ctx context.Context, state conversation.Capability, list []agent.Tool) error {
	for _, t := range list {
		if slices.Contains(c.ForbiddenTools, t.Name()) {
			return fmt.Errorf("tool %q is unavailable to this role", t.Name())
		}
		if err := agent.ValidateToolSchema(t.Schema()); err != nil {
			return fmt.Errorf("tool %s: %w", t.Name(), err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	state.Routed = c.Registry.Has(callCapabilityName) && (state.Routed || c.lazy(state.ID))
	add := c.Registry.Add
	if state.Routed {
		add = c.Registry.AddHidden
	}
	err := add(list...)
	if err != nil {
		return err
	}
	if c.active == nil {
		c.active = map[string]conversation.Capability{}
	}
	c.active[state.ID] = state
	return nil
}

func (c *Capabilities) lazy(id string) bool {
	if p := c.native(id); p != nil {
		return p.Exposure == Lazy
	}
	return !c.source(id).Eager()
}

// Prepare publishes eager native packages after archive restoration. Native
// construction opens no network connections. Failed external sources stay retryable.
func (c *Capabilities) Prepare(ctx context.Context) error {
	if err := c.Validate(); err != nil {
		return err
	}

	for _, source := range c.Sources {
		if source.Eager() && !c.unloaded(source.ID) && (!c.Subagent || !source.MainOnly) {
			_, err := c.Enable(ctx, source.ID, nil)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				state, _, _ := source.ConnectionStatus()
				if state != "failed" {
					return err
				}
			}
		}
	}
	for _, p := range c.Native {
		if p.Exposure == Eager && !c.unloaded(p.ID) {
			if _, err := c.Enable(ctx, p.ID, nil); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

// Validate checks catalog source identities before composition.
func (c *Capabilities) Validate() error {
	seen := map[string]bool{}
	for _, source := range c.Sources {
		if source == nil {
			return fmt.Errorf("nil capability source")
		}
		if strings.HasPrefix(source.ID, "native_") {
			return fmt.Errorf("reserved native capability ID %q", source.ID)
		}
		if err := validateCapabilityID(source.ID); err != nil {
			return err
		}
		if seen[source.ID] {
			return fmt.Errorf("duplicate capability ID %q", source.ID)
		}
		seen[source.ID] = true
	}
	for _, p := range c.Native {
		if p == nil {
			return fmt.Errorf("nil native package")
		}
		if !strings.HasPrefix(p.ID, "native_") {
			return fmt.Errorf("native package ID %q must start with native_", p.ID)
		}
		if err := validateCapabilityID(p.ID); err != nil {
			return err
		}
		if seen[p.ID] {
			return fmt.Errorf("duplicate capability ID %q", p.ID)
		}
		seen[p.ID] = true
		if p.Exposure != Eager && p.Exposure != Lazy {
			return fmt.Errorf("invalid optional exposure for %s", p.ID)
		}
		if len(p.Tools) == 0 {
			return fmt.Errorf("empty native package %s", p.ID)
		}
		if err := agent.NewRegistry(p.Tools...).Err(); err != nil {
			return err
		}
	}
	return nil
}

// PreviewDefs includes pending eager native tools without publishing or loading
// anything. It keeps startup context reporting accurate before preparation.
func (c *Capabilities) PreviewDefs() []llm.ToolDef {
	c.mu.Lock()
	defer c.mu.Unlock()
	defs := c.Registry.Defs()
	for _, p := range c.Native {
		if _, active := c.active[p.ID]; !active && !c.active[p.ID].Unloaded && p.Exposure == Eager {
			defs = append(defs, p.state().Tools...)
		}
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	return defs
}

type capabilityEntry struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	State       string `json:"state"`
	names       []string
	eager       bool
}

func (c *Capabilities) entries() []capabilityEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	out := []capabilityEntry{}
	seen := map[string]bool{}
	for _, source := range c.Sources {
		if !c.available(source.ID) {
			continue
		}
		names := slices.Clone(source.searchNames)
		names = append(names, source.ToolNames()...)
		entry := capabilityEntry{ID: source.ID, Description: source.Description, State: "configured", names: names}
		status, _, _ := source.ConnectionStatus()
		if status == "failed" {
			entry.State = "failed"
		}
		if state, active := c.active[source.ID]; active && !state.Unloaded {
			entry.State = "active"
			for _, def := range state.Tools {
				entry.names = append(entry.names, def.Name)
			}
		}
		out = append(out, entry)
		seen[source.ID] = true
	}
	for _, p := range c.Native {
		entry := capabilityEntry{ID: p.ID, Description: p.Description, State: "configured", eager: p.Exposure == Eager}
		if state, active := c.active[p.ID]; active && !state.Unloaded {
			entry.State = "active"
		}
		for _, tool := range p.Tools {
			entry.names = append(entry.names, tool.Name())
		}
		out = append(out, entry)
		seen[p.ID] = true
	}
	for id, state := range c.active {
		if seen[id] {
			continue
		}
		entry := capabilityEntry{ID: id, Description: "Saved catalog; source is no longer configured", State: "unavailable"}
		for _, def := range state.Tools {
			entry.names = append(entry.names, def.Name)
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Map is stable across activation and bounded independently of provider tokens.
func (c *Capabilities) Map() string {
	entries := c.entries()
	if len(entries) == 0 {
		return ""
	}
	text := "\nOptional capabilities:"
	for _, entry := range entries {
		if entry.eager {
			continue
		}
		description := []rune(strings.Join(strings.Fields(entry.Description), " "))
		if len(description) > 48 {
			description = append(description[:45], []rune("...")...)
		}
		line := "\n" + entry.ID + ": " + string(description)
		if len([]rune(text+line)) > 700 {
			text += "\nUse discover_capabilities to find more available packs."
			break
		}
		text += line
	}
	return text
}

// Role availability is independent of whether a source has connected.
func (c *Capabilities) available(id string) bool {
	for _, source := range c.Sources {
		if source.ID == id {
			return !c.Subagent || !source.MainOnly
		}
	}
	return true
}
