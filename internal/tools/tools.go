// Package tools composes feature-owned Agent tools and shared capability adapters.
package tools

import (
	"fmt"
	"slices"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/capabilities/media"
	"github.com/keshon/gektor/internal/contentcheck"
	"github.com/keshon/gektor/internal/permission"
	toolbackground "github.com/keshon/gektor/internal/tools/background"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
	toolhistory "github.com/keshon/gektor/internal/tools/history"
	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workspace"
)

// Dependencies supplies caller-owned services and tool-construction inputs.
// Constructors fill optional defaults locally without changing the caller's value.
type Dependencies struct {
	StoreDir string
	Policy   permission.Policy
	Gate     permission.Gate
	WS       *workspace.Workspace
	Procs    *toolbackground.Processes
	Checks   *contentcheck.Reporter
	Vision   bool
	Extra    []agent.Tool
	Media    *media.Service
	Workflow service.Service
}

// Compose constructs one agent's native instances. Optional native packages
// are published during preparation, after saved activations have been restored.
// Overrides are internal experiment inputs; shipping callers leave them nil.
func Compose(d Dependencies, catalog *toolextension.Capabilities, overrides map[string]toolextension.Exposure) (*agent.Registry, error) {
	definitions := builtinPackages(d)

	err := validateOverrides(definitions, overrides)
	if err != nil {
		return nil, err
	}

	err = catalog.Validate()
	if err != nil {
		return nil, err
	}

	var baseline, all []agent.Tool

	for _, definition := range definitions {
		list := definition.tools()
		all = append(all, list...)

		exposure, overridden := overrides[definition.id]
		if !overridden {
			exposure = definition.exposure
		}
		if exposure == toolextension.Always {
			baseline = append(baseline, list...)
			continue
		}

		id := definition.id
		if definition.exposure == toolextension.Always {
			id = "native_" + id
		}
		catalog.Native = append(catalog.Native, &toolextension.NativePackage{
			ID:                   id,
			Description:          definition.description,
			Instructions:         definition.instructions,
			Version:              "1",
			Exposure:             exposure,
			Tools:                list,
			ReadOnly:             toolNames(definition.readOnlyTools()),
			PreviousFingerprints: definition.previousFingerprints,
		})
	}

	all = append(all, d.Extra...)

	for _, tool := range all {
		if slices.Contains(catalog.ForbiddenTools, tool.Name()) {
			return nil, fmt.Errorf("tool %q is unavailable to this role", tool.Name())
		}
	}

	err = agent.NewRegistry(all...).Err()
	if err != nil {
		return nil, err
	}

	return agent.NewRegistry(append(baseline, d.Extra...)...), nil
}

func validateOverrides(definitions []builtinPackage, overrides map[string]toolextension.Exposure) error {
	optional := make(map[string]bool, len(definitions))
	for _, definition := range definitions {
		optional[definition.id] = definition.exposure != toolextension.Always
	}

	for id, exposure := range overrides {
		// The coding eval can defer these packages without changing production defaults.
		if exposure == toolextension.Lazy && (id == "git" || id == "processes") {
			continue
		}
		if !optional[id] || (exposure != toolextension.Eager && exposure != toolextension.Lazy) {
			return fmt.Errorf("unsupported native exposure %q: %d", id, exposure)
		}
	}

	return nil
}

// Base returns the standard tool set shared by the main agent and
// subagents. Pass extra tools (ask_user, delegate_task, history_read) for the main
// agent only. File-mutating tools run post-write deterministic checks
// through the supplied reporter; a nil reporter builds unwrapped.
// vision enables reading pictures through read_file; it must come from a
// backend capability probe, not a guess.
func Base(ws *workspace.Workspace, procs *toolbackground.Processes, report *contentcheck.Reporter, vision bool, extra ...agent.Tool) *agent.Registry {
	return agent.NewRegistry(nativeTools(Dependencies{
		WS:     ws,
		Procs:  procs,
		Checks: report,
		Vision: vision,
		Extra:  extra,
	}, false)...)
}

// ReadOnly returns a tool set that can inspect the workspace and running
// processes but cannot change anything — no writes, no shell, no process
// control. For workers whose job is to look and report (codebase mapping,
// final review): removing the mutating tools entirely beats prompting a
// weak model not to use them.
func ReadOnly(ws *workspace.Workspace, procs *toolbackground.Processes, vision bool) *agent.Registry {
	return agent.NewRegistry(nativeTools(Dependencies{
		WS:     ws,
		Procs:  procs,
		Vision: vision,
	}, true)...)
}

func nativeTools(d Dependencies, readOnly bool) []agent.Tool {
	var list []agent.Tool

	for _, definition := range builtinPackages(d) {
		if definition.exposure == toolextension.Lazy {
			continue
		}

		if readOnly {
			list = append(list, definition.readOnlyTools()...)
			continue
		}

		list = append(list, definition.tools()...)
	}

	if readOnly {
		list = append(list, toolhistory.Tool{})
	} else {
		list = append(list, d.Extra...)
	}

	return list
}

// Packages describes native toolsets without activating or executing their tools.
func Packages(nodes *workflow.Registry) []toolextension.PackageInfo {
	definitions := builtinPackages(Dependencies{Workflow: service.Service{Registry: nodes}})
	packages := make([]toolextension.PackageInfo, 0, len(definitions))
	for _, definition := range definitions {
		packages = append(packages, definition.info())
	}

	return packages
}
