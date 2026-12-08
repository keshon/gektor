package extension

import (
	"encoding/json"
	"testing"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
)

func TestCallCapabilityResolvesMCPNameWithinActivePack(t *testing.T) {
	catalog := &Capabilities{
		Sources: []*Capability{{ID: "browser"}, {ID: "other"}},
		active: map[string]conversation.Capability{
			"browser": {ID: "browser", Routed: true, Tools: []llm.ToolDef{{Name: "mcp__browser__browser_navigate"}, {Name: "browser_observe"}}},
			"other":   {ID: "other", Routed: true, Tools: []llm.ToolDef{{Name: "mcp__other__other_tool"}}},
		},
	}
	tool := CallCapability{Catalog: catalog}
	for _, name := range []string{"browser_navigate", "mcp__browser__browser_navigate", "browser_observe", "mcp__other__other_tool"} {
		args, err := json.Marshal(map[string]any{"id": "browser", "tool": name, "arguments": map[string]any{}})
		if err != nil {
			t.Fatal(err)
		}
		got, input, err := tool.ResolveCall(args)
		switch name {
		case "mcp__other__other_tool":
			if err == nil {
				t.Fatal("resolved a tool from another capability")
			}
		case "browser_observe":
			if err != nil || got != name || string(input) != "{}" {
				t.Fatalf("local target = %q, args = %s, error = %v", got, input, err)
			}
		default:
			if err != nil || got != "mcp__browser__browser_navigate" || string(input) != "{}" {
				t.Fatalf("target for %s = %q, args = %s, error = %v", name, got, input, err)
			}
		}
	}
}
