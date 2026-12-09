package extension

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sort"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

// Exposure controls schemas, never execution permissions or transport lifetime.
type Exposure uint8

const (
	Always Exposure = iota
	Eager
	Lazy
)

// NativePackage binds definitions to one agent's concrete tool instances.
// Unlike adapter sources, these bindings must never be shared between agents.
type NativePackage struct {
	ID, Version, Description, Instructions string
	Exposure                               Exposure
	Tools                                  []agent.Tool
	ReadOnly                               []string
	PreviousFingerprints                   []string
}

// restoreState binds known compatible catalogs to the current trusted definitions.
func (p *NativePackage) restoreState(saved conversation.Capability) (conversation.Capability, bool) {
	current := p.state()
	if !sameCapability(current, saved) && !slices.Contains(p.PreviousFingerprints, saved.Fingerprint) {
		return conversation.Capability{}, false
	}
	current.Routed = saved.Routed
	return current, true
}

func (p *NativePackage) state() conversation.Capability {
	registry := agent.NewRegistry(p.Tools...)
	defs := registry.Defs()
	modes := make([]agent.ToolMode, 0, len(defs))
	for _, def := range defs {
		modes = append(modes, registry.ModeOf(def.Name))
	}
	readOnly := slices.Clone(p.ReadOnly)
	sort.Strings(readOnly)
	data, _ := json.Marshal(struct {
		ID, Version, Instructions string
		Tools                     []llm.ToolDef
		ReadOnly                  []string
		Modes                     []agent.ToolMode
	}{p.ID, p.Version, p.Instructions, defs, readOnly, modes})
	return conversation.Capability{ID: p.ID, Version: p.Version, Instructions: p.Instructions, Tools: defs, Fingerprint: fmt.Sprintf("%x", sha256.Sum256(data))}
}

func (c *Capabilities) native(id string) *NativePackage {
	for _, p := range c.Native {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// PackageInfo is a read-only projection of a native composition declaration.
type PackageInfo struct {
	ID, Description string
	Exposure        Exposure
	Tools           []string
}
