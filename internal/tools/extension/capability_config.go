package extension

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/httptransport"
	"github.com/keshon/gektor/internal/mcpmanager/credentials"
)

// CapabilityConfig is explicitly selected by -capabilities. Workspace files
// never install or authorize executable extensions merely by being present.
type CapabilityConfig struct {
	Version    int              `json:"version"`
	SkillRoots []string         `json:"skill_roots,omitempty"`
	Packs      []CapabilityPack `json:"packs"`
}

// MCPBinding is an immutable pin owned by the saved-server configuration.
// Check reads current metadata; Target identifies the permission grant.
type MCPBinding interface {
	Check() error
	Target() string
}

type CapabilityPack struct {
	Binding             MCPBinding            `json:"-"`
	CredentialDirectory string                `json:"-"`
	HeaderRefs          map[string]string     `json:"header_refs,omitempty"`
	MainOnly            bool                  `json:"main_only,omitempty"`
	ID                  string                `json:"id"`
	Version             string                `json:"version"`
	Description         string                `json:"description"`
	Instructions        string                `json:"instructions,omitempty"`
	Type                string                `json:"type"`
	Command             []string              `json:"command,omitempty"`
	URL                 string                `json:"url,omitempty"`
	ReadOnly            bool                  `json:"read_only,omitempty"`
	Concurrent          bool                  `json:"concurrent,omitempty"`
	ResourceField       string                `json:"resource_field,omitempty"`
	TimeoutSeconds      int                   `json:"timeout_seconds,omitempty"`
	Tools               []ExecutableToolDef   `json:"tools,omitempty"`
	EnvRefs             map[string]string     `json:"env_refs,omitempty"`
	ToolPolicies        map[string]ToolPolicy `json:"tool_policies,omitempty"`
}

// Keys in ToolPolicies are the full exposed names, as returned by activation.
type ToolPolicy struct {
	ReadOnly       *bool    `json:"read_only,omitempty"`
	Concurrent     *bool    `json:"concurrent,omitempty"`
	ResourceFields []string `json:"resource_fields,omitempty"`
}

type ExecutableToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

func LoadCapabilityConfig(path string) (CapabilityConfig, error) {
	var config CapabilityConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return config, err
	}
	if len(data) > 1<<20 {
		return config, fmt.Errorf("capability configuration exceeds 1 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&config); err != nil {
		return config, fmt.Errorf("capabilities: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return config, fmt.Errorf("capabilities: expected one JSON document")
	}
	return ValidateCapabilityConfig(config, filepath.Dir(path))
}

// ValidateCapabilityConfig applies the same contract to saved and file-based adapters.
func ValidateCapabilityConfig(config CapabilityConfig, base string) (CapabilityConfig, error) {
	if config.Version != 1 {
		return config, fmt.Errorf("unsupported capability config version %d", config.Version)
	}
	seen := map[string]bool{}
	for i := range config.Packs {
		pack := &config.Packs[i]
		if strings.HasPrefix(pack.ID, "native_") {
			return config, fmt.Errorf("capability %q uses the reserved native_ namespace", pack.ID)
		}
		if err := validateCapabilityID(pack.ID); err != nil {
			return config, err
		}
		if seen[pack.ID] {
			return config, fmt.Errorf("duplicate capability %q", pack.ID)
		}
		seen[pack.ID] = true
		if pack.Version == "" || pack.Description == "" {
			return config, fmt.Errorf("capability %s requires version and description", pack.ID)
		}
		if pack.TimeoutSeconds < 0 || pack.TimeoutSeconds > 600 {
			return config, fmt.Errorf("capability %s timeout_seconds must be 1–600 or omitted", pack.ID)
		}
		if pack.Concurrent && !pack.ReadOnly {
			return config, fmt.Errorf("capability %s concurrent requires read_only", pack.ID)
		}
		for key, ref := range pack.EnvRefs {
			if !envIdentifier.MatchString(key) || !envIdentifier.MatchString(ref) {
				return config, fmt.Errorf("capability %s env_refs requires environment variable names", pack.ID)
			}
		}
		for name, policy := range pack.ToolPolicies {
			if err := agent.ValidateToolName(name); err != nil {
				return config, err
			}
			readOnly, concurrent := pack.ReadOnly, pack.Concurrent
			if policy.ReadOnly != nil {
				readOnly = *policy.ReadOnly
			}
			if policy.Concurrent != nil {
				concurrent = *policy.Concurrent
			}
			if concurrent && !readOnly {
				return config, fmt.Errorf("tool %s concurrent requires read_only", name)
			}
			for _, field := range policy.ResourceFields {
				if field == "" {
					return config, fmt.Errorf("tool %s has empty resource field", name)
				}
			}
		}
		switch pack.Type {
		case "executable":
			if len(pack.Command) == 0 || pack.Command[0] == "" || pack.URL != "" || len(pack.Tools) == 0 {
				return config, fmt.Errorf("executable capability %s requires command and tools, without url", pack.ID)
			}
			toolNames := map[string]bool{}
			for _, tool := range pack.Tools {
				if err := validateCapabilityID(tool.Name); err != nil {
					return config, err
				}
				if toolNames[tool.Name] {
					return config, fmt.Errorf("duplicate tool %s/%s", pack.ID, tool.Name)
				}
				toolNames[tool.Name] = true
				if tool.Description == "" {
					return config, fmt.Errorf("tool %s/%s requires description", pack.ID, tool.Name)
				}
				if err := agent.ValidateToolSchema(tool.InputSchema); err != nil {
					return config, fmt.Errorf("tool %s/%s: %w", pack.ID, tool.Name, err)
				}
			}
		case "mcp":
			if len(pack.HeaderRefs) > 0 {
				if _, err := credentials.Origin(pack.URL); err != nil {
					return config, err
				}
			}
			for header, ref := range pack.HeaderRefs {
				if pack.URL == "" || !validMCPHeader(header) || ref == "" {
					return config, fmt.Errorf("invalid MCP header reference")
				}
			}
			if pack.URL != "" && len(pack.EnvRefs) > 0 {
				return config, fmt.Errorf("capability %s: env_refs requires a subprocess", pack.ID)
			}
			if len(pack.Command) > 0 && pack.Command[0] == "" {
				return config, fmt.Errorf("MCP capability %s command must not be empty", pack.ID)
			}
			if (len(pack.Command) == 0) == (pack.URL == "") || len(pack.Tools) != 0 {
				return config, fmt.Errorf("MCP capability %s requires exactly one of command or url, without tools", pack.ID)
			}
			if pack.URL != "" {
				if _, err := httptransport.Normalize(pack.URL, true); err != nil {
					return config, err
				}
			}
		default:
			return config, fmt.Errorf("capability %s: type must be executable or mcp", pack.ID)
		}
	}
	for i, root := range config.SkillRoots {
		if root == "" {
			return config, fmt.Errorf("skill root cannot be empty")
		}
		if !filepath.IsAbs(root) {
			config.SkillRoots[i] = filepath.Join(base, root)
		}
	}
	return config, nil
}
