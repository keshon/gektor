package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/roles"
	toolbackground "github.com/keshon/gektor/internal/tools/background"
	toolbrowser "github.com/keshon/gektor/internal/tools/browser"
	toolextension "github.com/keshon/gektor/internal/tools/extension"
	"github.com/keshon/gektor/internal/workspace"
)

func inspectStartup(o resolvedLaunch, out io.Writer) error {
	if o.resume != "" || o.fork != "" {
		return fmt.Errorf("-context-report previews a fresh run; resumed requests report their breakdown at runtime")
	}
	var config toolextension.CapabilityConfig
	if o.capabilities != "" {
		path, err := filepath.Abs(o.capabilities)
		if err != nil {
			return err
		}
		config, err = toolextension.LoadCapabilityConfig(path)
		if err != nil {
			return err
		}
	}
	ws, err := workspace.NewWithSkillRoots(o.workspace, append(workspace.DefaultSkillRoots(), config.SkillRoots...))
	if err != nil {
		return err
	}
	defer ws.Close()
	for _, directory := range o.references {
		err = ws.AddReference(directory)
		if err != nil {
			return err
		}
	}
	sources, close := toolextension.BuildCapabilities(config, ws.Root())
	defer close()
	identity, warnings, err := app.CompileIdentity(app.IdentityOptions{Preset: selectedProfilePreset(o.selectedProfile), Name: selectedProfileName(o.selectedProfile), Persona: selectedProfilePersona(o.selectedProfile), User: o.userName, ShareUserName: profileSharesUserName(o.selectedProfile), System: o.systemPrompt, Post: o.postHistory, MaxTokens: o.maxTokens, ContextLimit: o.contextLimit, Temperature: o.temperature})
	if err != nil {
		return err
	}
	env := roles.Env{WS: ws, Procs: toolbackground.New(), Identity: app.IdentityPrompt(identity), Capabilities: sources}
	env.Browser = &toolbrowser.Browser{
		Channel: o.browser, Dir: ws.Root(), Profile: o.browserProfile,
		ProfileExplicit: o.explicitFlags["browser-profile"],
		Headless:        o.browserHeadless, ShowCursor: o.browserCursor,
	}
	env.Capabilities = append(env.Capabilities, env.Browser.Capability())

	var a *agent.Agent
	if o.plan {
		a, err = roles.Planner(env, "", "", func(context.Context, string) (string, error) { return "", nil })
	} else {
		a, err = roles.Interactive(env, "", "", func(context.Context, string) (string, error) { return "", nil }, nil)
	}
	if err != nil {
		return err
	}
	report := a.StartupContext(o.task)
	report.Notes = append(report.Notes, warnings...)
	report.Notes = append(report.Notes, "Offline preview uses text-only file schemas; runtime vision detection may change them. No service or model was contacted.")
	if o.mcp != "" {
		report.Notes = append(report.Notes, "Eager -mcp schemas excluded: their catalogs require connecting. Runtime reports include them.")
	}
	if o.images != "" {
		report.Notes = append(report.Notes, "Image attachments excluded from offline preview.")
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}
