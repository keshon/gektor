package roles

import (
	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/tools"
	toolbrowser "github.com/keshon/gektor/internal/tools/browser"
	tooldelegate "github.com/keshon/gektor/internal/tools/delegate"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
	toolmemory "github.com/keshon/gektor/internal/tools/memory"
)

func (e Env) browserContext() string {
	if (len(e.Capabilities) > 0 || e.CapabilitySources != nil) && len(toolbrowser.BrowserToolNames(e.MCPTools)) == 0 {
		return "\nBrowser automation: search discover_capabilities for a configured browser integration when needed. Use browser tools only after activation succeeds; if none are configured, report browser checks as unverified."
	}
	return toolbrowser.BrowserContext(e.MCPTools)
}

func (e Env) composeTools(mainAgent, allowQuestions bool, extra ...agent.Tool) (*toolextension.Capabilities, error) {
	configured := append([]*toolextension.Capability(nil), e.Capabilities...)
	if e.CapabilitySources != nil {
		configured = append(configured, e.CapabilitySources()...)
	}
	sources := tools.WithBuiltinCapabilities(configured)
	catalog := &toolextension.Capabilities{Sources: sources, Subagent: !mainAgent}
	if !mainAgent {
		catalog.ForbiddenTools = append(catalog.ForbiddenTools, "delegate_task", tooldelegate.StartWorkerName, tooldelegate.ControlWorkerName)
	}
	if !allowQuestions {
		catalog.ForbiddenTools = append(catalog.ForbiddenTools, "ask_user")
	}

	// Native optional packs exist even without external capability sources.
	extra = append(extra, toolextension.DiscoverCapabilities{Catalog: catalog}, toolextension.EnableCapability{Catalog: catalog},
		toolextension.CallCapability{Catalog: catalog}, &toolmemory.Tool{Directory: e.MemoryDir})
	workflow, err := app.NewWorkflow(e.WS, e.WorkflowDir, e.policy(), e.Gate)
	if err != nil {
		return nil, err
	}

	registry, err := tools.Compose(tools.Dependencies{
		WS:       e.WS,
		Procs:    e.Procs,
		Checks:   e.Checks,
		Vision:   e.Vision,
		Extra:    extra,
		StoreDir: e.WorkflowDir,
		Policy:   e.policy(),
		Gate:     e.Gate,
		Workflow: workflow,
	}, catalog, e.NativeExposure)
	if err != nil {
		return nil, err
	}

	catalog.Registry = registry
	return catalog, nil
}

func (e Env) configureTools(cfg *agent.Config, mainAgent, allowQuestions bool, extra ...agent.Tool) error {
	catalog, err := e.composeTools(mainAgent, allowQuestions, extra...)
	if err != nil {
		return err
	}

	cfg.Tools = catalog.Registry
	cfg.Catalog = catalog
	cfg.System += catalog.Map()
	return nil
}

// Toolsets describes available tools without activating lazy packages.
func (e Env) Toolsets() ([]app.Toolset, error) {
	sources := append([]*toolextension.Capability(nil), e.Capabilities...)
	if e.CapabilitySources != nil {
		sources = append(sources, e.CapabilitySources()...)
	}
	sources = tools.WithBuiltinCapabilities(sources)
	return app.Toolsets(tools.Packages, sources, e.NativeExposure, e.MCPTools)
}
