package agent

import (
	"fmt"
	"strings"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

const capabilityCatalogPrefix = "capability_catalog:"

// Restore capability instructions and routed tool names outside the summary.
func (a *Agent) withCapabilityInstructions(history []llm.Message) []llm.Message {
	if a.cfg.Catalog == nil {
		return history
	}
	for _, state := range a.cfg.Catalog.Save() {
		marker := capabilityCatalogPrefix + CapabilityCatalogFingerprint(state)
		if state.Routed {
			history = appendRoutedCapabilityNotice(history, marker, state)
			continue
		}
		if state.Unloaded {
			projected := append([]llm.Message(nil), history...)
			for i, message := range projected {
				if message.Harness == marker {
					projected[i].Content = "Toolset " + state.ID + " is not loaded in this conversation."
				}
			}
			history = projected
			continue
		}
		if strings.TrimSpace(state.Instructions) == "" || strings.Contains(a.cfg.System, state.Instructions) {
			continue
		}
		present := false
		for _, message := range history {
			if message.Harness == marker {
				present = true
				break
			}
		}
		if !present {
			history = append(history, llm.Message{Role: llm.RoleUser, Harness: marker, Runtime: llm.RuntimeLoadedContext, Content: harnessPrefix + CapabilityCatalog(state)})
		}
	}
	return history
}

func appendRoutedCapabilityNotice(history []llm.Message, activeMarker string, state conversation.Capability) []llm.Message {
	unloadedMarker := activeMarker + ":unloaded"
	marker := activeMarker
	if state.Unloaded {
		marker = unloadedMarker
	}
	for i := len(history) - 1; i >= 0; i-- {
		old := history[i].Harness
		if old == marker {
			return history
		}
		if old == activeMarker || old == unloadedMarker {
			break
		}
	}

	text := "Toolset " + state.ID + " is not loaded in this conversation."
	if !state.Unloaded {
		text = CapabilityCatalog(state)
	}
	return append(history, llm.Message{Role: llm.RoleUser, Harness: marker, Runtime: llm.RuntimeLoadedContext, Content: harnessPrefix + text})
}

// CapabilityCatalog describes an activated pack and its tools.
func CapabilityCatalog(state conversation.Capability) string {
	names := make([]string, 0, len(state.Tools))
	for _, tool := range state.Tools {
		names = append(names, tool.Name)
	}
	prefix, suffix := catalogHeader(state.ID, state.Routed)
	return prefix + strings.Join(names, ", ") + suffix + "\n" + state.Instructions
}

func catalogHeader(id string, routed bool) (string, string) {
	if routed {
		return fmt.Sprintf("Capability %s enabled for this session. Use call_capability with id %q and one of these tool names: ", id, id), ". Omit arguments to inspect a tool's schema. Supply an arguments object to execute it."
	}
	return fmt.Sprintf("Capability %s enabled for this session. Call these tools directly using their tool schemas: ", id), "."
}

// CatalogToolNames recognizes only the header format matching the archived delivery mode.
func CatalogToolNames(message llm.Message, id string) (string, bool) {
	if !strings.HasPrefix(message.Harness, capabilityCatalogPrefix) {
		return "", false
	}
	header, _, ok := strings.Cut(message.Content, "\n")
	if !ok {
		return "", false
	}
	prefix, suffix := catalogHeader(id, strings.HasSuffix(message.Harness, ":routed"))
	names, ok := strings.CutPrefix(header, prefix)
	if !ok {
		return "", false
	}
	return strings.CutSuffix(names, suffix)
}

func CapabilityCatalogFingerprint(state conversation.Capability) string {
	if state.Routed {
		return state.Fingerprint + ":routed"
	}
	return state.Fingerprint
}
