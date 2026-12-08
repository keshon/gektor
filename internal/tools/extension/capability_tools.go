package extension

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/tools/ranking"
)

type DiscoverCapabilities struct{ Catalog *Capabilities }

func (DiscoverCapabilities) ReadOnly() bool { return true }

func (DiscoverCapabilities) Name() string         { return "discover_capabilities" }
func (DiscoverCapabilities) Mode() agent.ToolMode { return agent.Concurrent }
func (DiscoverCapabilities) Description() string {
	return "Find capability packs by ID, activity or known tool name. Query words match in any order; best matches first. Returns metadata and activation state, not proof of readiness. Empty query lists all; follow next_offset. Does not start adapters."
}
func (DiscoverCapabilities) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"offset":{"type":"integer","minimum":0,"description":"Use next_offset from the previous page."},"limit":{"type":"integer","minimum":1,"maximum":100,"default":50,"description":"Maximum entries per page."}},"additionalProperties":false}`)
}
func (t DiscoverCapabilities) Run(ctx context.Context, args json.RawMessage) (string, error) {
	err := ctx.Err()
	if err != nil {
		return "", err
	}
	err = agent.RejectUnknownFields(args, "query", "offset", "limit")
	if err != nil {
		return "", err
	}

	var in struct {
		Query  string `json:"query"`
		Offset int    `json:"offset"`
		Limit  *int   `json:"limit"`
	}
	err = json.Unmarshal(args, &in)
	if err != nil {
		return "", err
	}
	limit := 50
	if in.Limit != nil {
		limit = *in.Limit
	}
	if in.Offset < 0 || limit < 1 || limit > 100 {
		return "", fmt.Errorf("offset must be >= 0; limit must be 1–100")
	}

	entries := t.Catalog.entries()
	matches := []capabilityEntry{}
	scores := map[string]int{}
	for _, entry := range entries {
		fields := append([]string{entry.ID, entry.Description}, entry.names...)
		score := ranking.Score(in.Query, fields...)
		if score > 0 {
			matches = append(matches, entry)
			scores[entry.ID] = score
		}
	}

	sort.SliceStable(matches, func(i, j int) bool { return scores[matches[i].ID] > scores[matches[j].ID] })
	start := min(in.Offset, len(matches))
	end := start + min(limit, len(matches)-start)
	result := struct {
		Capabilities []capabilityEntry `json:"capabilities"`
		Total        int               `json:"total"`
		More         bool              `json:"more"`
		NextOffset   *int              `json:"next_offset,omitempty"`
		Hint         string            `json:"hint,omitempty"`
	}{Capabilities: matches[start:end], Total: len(matches), More: end < len(matches)}
	if end < len(matches) {
		result.NextOffset = &end
	}
	if len(matches) == 0 {
		result.Hint = "Try fewer words, or omit query to list configured packs."
	}
	data, err := json.Marshal(result)
	return string(data), err
}

type EnableCapability struct{ Catalog *Capabilities }

func (EnableCapability) Resources(args json.RawMessage) ([]string, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, err
	}
	return []string{in.ID}, nil
}

// ReadOnlyCall admits only native activation in Plan. Native instances are
// already constructed; this only publishes schemas. Tool execution still
// passes through the normal Plan allowlist and permission gate.
func (t EnableCapability) ReadOnlyCall(args json.RawMessage) bool {
	var in struct {
		ID string `json:"id"`
	}
	return json.Unmarshal(args, &in) == nil && t.Catalog.native(in.ID) != nil && t.Catalog.available(in.ID)
}

func (EnableCapability) Name() string         { return "enable_capability" }
func (EnableCapability) Mode() agent.ToolMode { return agent.Exclusive }
func (EnableCapability) Description() string {
	return "Enable an optional capability pack for this session by its discovered ID. Loads tools and brief instructions on demand. Does not run a tool action."
}
func (EnableCapability) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`)
}

// CatalogFingerprint identifies the activation result so the loop can tag it
// for restoration or unload after compaction.
func (t EnableCapability) CatalogFingerprint(result string) (string, bool) {
	if t.Catalog == nil {
		return "", false
	}
	for _, state := range t.Catalog.Save() {
		if result == agent.CapabilityCatalog(state) {
			return agent.CapabilityCatalogFingerprint(state), true
		}
	}
	return "", false
}

func (t EnableCapability) Run(ctx context.Context, args json.RawMessage) (string, error) {
	return t.RunStreaming(ctx, args, nil)
}
func (t EnableCapability) RunStreaming(ctx context.Context, args json.RawMessage, output func(string)) (string, error) {
	if err := agent.RejectUnknownFields(args, "id"); err != nil {
		return "", err
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	return t.Catalog.Enable(ctx, in.ID, output)
}
