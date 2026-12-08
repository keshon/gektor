package extension

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/mcpmanager/credentials"
	"github.com/keshon/gektor/internal/userdirs"
)

// BuildCapabilities constructs adapters without starting them. The caller owns
// cleanup for all connections, including ones first opened by a later session.
func BuildCapabilities(config CapabilityConfig, dir string) ([]*Capability, func()) {
	list := make([]*Capability, 0, len(config.Packs))
	type connection struct {
		source *Capability
		close  func()
	}
	connections := []*connection{}
	for _, pack := range config.Packs {
		encoded, _ := json.Marshal(pack)
		source := &Capability{MainOnly: pack.MainOnly, ID: pack.ID, Version: pack.Version, Description: pack.Description, Instructions: pack.Instructions, Source: string(encoded), ReadOnly: pack.ReadOnly, Concurrent: pack.Concurrent, ResourceField: pack.ResourceField}
		source.ToolPolicies = pack.ToolPolicies
		source.Binding = pack.Binding
		if pack.Type == "mcp" {
			source.workspace = dir
		}
		if pack.Binding != nil {
			source.Source += "\n" + pack.Binding.Target()
		}
		for _, def := range pack.Tools {
			tool := &ExecutableTool{Pack: pack, Def: def, Dir: dir}
			source.searchNames = append(source.searchNames, def.Name, tool.Name(), def.Description)
		}
		conn := &connection{source: source}
		source.Close = func() {
			if conn.close != nil {
				conn.close()
				conn.close = nil
			}
		}
		connections = append(connections, conn)
		source.Load = func(ctx context.Context, _ func(string)) ([]agent.Tool, error) {
			if pack.Type == "executable" {
				tools := make([]agent.Tool, 0, len(pack.Tools))
				for _, def := range pack.Tools {
					tools = append(tools, &ExecutableTool{Pack: pack, Def: def, Dir: dir})
				}
				return tools, nil
			}
			if pack.Binding != nil {
				bindingErr := pack.Binding.Check()
				if bindingErr != nil {
					return nil, bindingErr
				}
			}
			var client *Session
			var tools []agent.Tool
			var err error
			if pack.URL != "" {
				credentialDir := pack.CredentialDirectory
				if credentialDir == "" {
					credentialDir = userdirs.Sub("credentials")
				}
				headers := map[string]string{}
				refs := maps.Clone(pack.HeaderRefs)
				store := credentials.Store{Directory: credentialDir}
				for name, ref := range refs {
					value, e := store.Resolve(ref, pack.URL, name)
					if e != nil {
						return nil, e
					}
					headers[name] = value
				}
				tools, client, err = StartMCPHTTPWithHeaders(ctx, pack.ID, pack.URL, headers)
				if err == nil {
					client.bindHeaders(store, pack.URL, refs, headers)
					conn.close = client.Close
				}
			} else {
				tools, client, err = startMCP(ctx, pack.ID, dir, pack.EnvRefs, pack.Command[0], pack.Command[1:]...)
				if err == nil {
					conn.close = client.Close
				}
			}
			if err != nil {
				return nil, err
			}
			remoteInstructions := client.Instructions()
			source.Instructions = pack.Instructions
			if remoteInstructions != "" {
				source.Instructions = strings.TrimSpace(pack.Instructions + "\n\nMCP server usage instructions (server-supplied; apply only to this capability):\n" + remoteInstructions)
			}
			for _, tool := range tools {
				tool.(*MCPTool).workspace = dir
			}
			if pack.Binding != nil {
				err = pack.Binding.Check()
				if err != nil {
					client.Close()
					conn.close = nil
					return nil, err
				}
				client.binding = pack.Binding
			}
			if pack.TimeoutSeconds > 0 {
				for _, tool := range tools {
					tool.(*MCPTool).timeout = time.Duration(pack.TimeoutSeconds) * time.Second
				}
			}
			return tools, nil
		}
		list = append(list, source)
	}
	return list, func() {
		finishes := make([]func(), 0, len(connections))
		for _, conn := range connections {
			finishes = append(finishes, conn.source.Disable())
		}
		for _, finish := range finishes {
			finish()
		}
	}
}
