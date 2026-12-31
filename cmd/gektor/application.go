package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"

	"github.com/keshon/gektor/internal/agent/rpc"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/httptransport"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/tui"
	"github.com/keshon/gektor/internal/userdirs"
)

// applyNetwork sets the proxy before composing launch services.
func applyNetwork(prefs config.Preferences) {
	httptransport.SetProxyConfig(httptransport.ProxyConfig{
		Type: httptransport.ProxyType(prefs.Network.Type),
		Host: prefs.Network.Host,
		Port: prefs.Network.Port,
	})
}

type launchRequest struct {
	args              []string
	preferences       config.Preferences
	preferencePath    string
	profile           *config.Profile
	options           *launchOptions
	history           []llm.Message
	matchMessage      *int
	draft             string
	images            []string
	taskImages        []string
	drafts            tui.Drafts
	directory         string
	common            bool
	reassignWorkspace bool
	sessionProfile    bool
	attachProfile     bool
	detachProfile     bool
}

func runApplication(args []string) error {
	if len(args) == 2 && args[0] == "sessions" && args[1] == "migrate" {
		return conversation.MigrateTasks(userdirs.Sub("tasks"), userdirs.Sessions())
	}
	if len(args) == 4 && args[0] == "sessions" && args[1] == "manage" {
		var params json.RawMessage
		if err := json.NewDecoder(os.Stdin).Decode(&params); err != nil {
			return err
		}
		result, err := rpc.ManageSession(userdirs.Sessions(), args[3], args[2], params)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if len(args) == 3 && args[0] == "sessions" && args[1] == "search" {
		hits, err := rpc.SearchSessions(context.Background(), userdirs.Sessions(), args[2])
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(hits)
	}
	if (len(args) == 2 || len(args) == 3) && args[0] == "profiles" && args[1] == "manage" {
		var startup string
		if len(args) == 3 {
			startup = args[2]
		}
		return manageProfiles(userdirs.Sub("application.json"), startup, os.Stdin, os.Stdout)
	}
	if len(args) == 2 && args[0] == "sessions" && args[1] == "list" {
		index, err := rpc.SessionIndex(context.Background(), userdirs.Sessions())
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(append(index, '\n'))
		return err
	}
	if len(args) > 1 && args[0] == "workflow" {
		switch args[1] {
		case "internal-document-worker", "internal-script-worker":
			return runWorkflow(args[1:])
		}
	}
	if len(args) > 0 && args[0] == "ssh" {
		return runSSH(args[1:], os.Stdout)
	}
	path := userdirs.Sub("application.json")
	if len(args) > 0 {
		var command func([]string) error
		switch args[0] {
		case "mcp":
			command = runMCP
		case "workflow":
			command = runWorkflow
		case "auth":
			command = runAuth
		case "spend":
			return runSpend(args[1:])
		}
		if command != nil {
			prefs, err := config.LoadPreferences(path)
			if err != nil {
				return err
			}
			applyNetwork(prefs)
			return command(args[1:])
		}
	}
	options, err := parseLaunchOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	prefs, err := config.LoadPreferences(path)
	if err != nil {
		return err
	}
	applyNetwork(prefs)
	if !options.tui {
		return runConfigured(launchRequest{options: &options, preferences: config.Preferences{HideBrowserCursor: prefs.HideBrowserCursor}, preferencePath: path})
	}
	request := initialTUILaunch(options, prefs, path)
	for {
		request, err = recoverTUIWorkspace(request)
		if err != nil {
			return err
		}
		o, err := resolveLaunch(request)
		if err != nil {
			return err
		}
		request.preferences.Harness.MaxSteps = o.maxSteps
		request.preferences.Harness.DelegateSteps = o.delegateSteps
		request.preferences.Harness.DelegateMaxSteps = o.delegateMaxSteps
		err = runResolved(request, o)
		var change *tui.ModeChange
		if !errors.As(err, &change) {
			return err
		}
		request, err = prepareRelaunch(path, o, change)
		if err != nil {
			return err
		}
		applyNetwork(request.preferences)
	}
}

// A remembered folder can disappear between launches. Start fresh rather than
// carrying a conversation and its tools into a different workspace.
func recoverTUIWorkspace(request launchRequest) (launchRequest, error) {
	options := *request.options
	explicitSession := options.resume != "" || options.fork != "" || (request.sessionProfile || request.detachProfile) && request.directory != ""
	if options.explicitFlags["workspace"] || explicitSession || request.preferences.Workspace == "" {
		return request, nil
	}

	info, err := os.Stat(request.preferences.Workspace)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return request, err
	}
	if err == nil && info.IsDir() {
		return request, nil
	}

	preferences := request.preferences
	preferences.Workspace = ""
	err = config.SavePreferences(request.preferencePath, preferences)
	if err != nil {
		return request, err
	}

	options.workspace = "."
	return initialTUILaunch(options, preferences, request.preferencePath), nil
}

// Keep execution policy in memory. Settings owns the profile and harness;
// task-only arguments must not replay when opening another session.
func relaunchOptions(previous launchOptions, p config.Preferences, keepAct bool) launchOptions {
	previous.explicitFlags = map[string]bool{
		"browser-profile": previous.explicitFlags["browser-profile"],
		"browser-cursor":  previous.explicitFlags["browser-cursor"],
	}
	if p.Profile != nil {
		next := p.Profile.Provider
		if next.Kind != previous.backendKind || next.URL != previous.backendURL || next.KeyMode != previous.keyMode || next.APIKeyEnv != previous.apiKeyEnv {
			previous.apiKey = ""
		}
	}
	previous.profilePath, previous.workspace = p.ProfilePath, p.Workspace
	previous.task, previous.resume, previous.fork, previous.images, previous.answer = "", "", "", "", ""
	previous.plan = !keepAct
	previous.maxSteps = 0
	previous.delegateSteps, previous.delegateMaxSteps = 0, 0
	previous.userName, previous.systemPrompt = config.DefaultUserName, config.DefaultSystemPrompt
	previous.postHistory = ""
	return previous
}

var profileOverrideFlags = [...]string{"backend-kind", "backend", "model", "api-key", "api-key-env", "max-tokens", "context-limit", "temperature", "reasoning-effort", "reasoning-summary", "user-name", "system-prompt", "post-history"}

func initialTUILaunch(options launchOptions, p config.Preferences, path string) launchRequest {
	request := launchRequest{preferences: p, preferencePath: path, common: true}
	// Runtime flags do not make settings temporary. Only explicit workspace or
	// profile values must be kept out of automatic preference writes.
	request.common = !options.explicitFlags["workspace"] && !options.explicitFlags["profile"]
	for _, name := range profileOverrideFlags {
		if options.explicitFlags[name] {
			request.common = false
			break
		}
	}
	if !options.explicitFlags["profile"] {
		options.profilePath, request.profile = p.ProfilePath, p.Profile
		if config.LaunchProfileReference(p.ProfilePath, path) {
			request.profile = nil // named defaults follow the current profile file
		}
		if request.profile == nil && options.profilePath == "" {
			profile := config.DefaultProfile()
			request.profile = &profile
		}
	}
	if !options.explicitFlags["workspace"] && p.Workspace != "" {
		options.workspace = p.Workspace
	}
	if !options.explicitFlags["plan"] {
		options.plan = p.Mode != "act"
	}
	request.options = &options
	return request
}

// Materialize the resolved settings so the editor and the runner agree.
func launchProfile(o resolvedLaunch) config.Profile {
	generation := config.Generation{
		ReasoningEffort: o.reasoningEffort, ReasoningSummary: o.reasoningSummary,
		MaxTokens:    o.maxTokens,
		ContextLimit: o.contextLimit,
		Temperature:  o.temperature,
	}
	return config.Profile{
		Version: 1,
		Provider: config.Provider{
			Kind:      o.backendKind,
			URL:       o.backendURL,
			Model:     o.model,
			APIKeyEnv: o.apiKeyEnv,
			KeyMode:   o.keyMode,
		},
		Generation: generation,
		// Written rather than left nil for PrepareProfile to substitute:
		// the substitution never reached the profile, so the You page
		// opened empty against defaults nobody had chosen.
		Identity: &config.Identity{
			UserName:     o.userName,
			SystemPrompt: o.systemPrompt,
			PostHistory:  o.postHistory,
		},
	}
}

func applicationControl(launch launchRequest, p config.Profile, path string, workspace string) *tui.Application {
	if p.Version == 0 {
		return nil
	}
	prefs := launch.preferences
	prefs.Profile = &p
	if path != "" {
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
	}
	prefs.ProfilePath = path
	if absolute, err := filepath.Abs(workspace); err == nil {
		prefs.Workspace = absolute
	}
	return &tui.Application{Preferences: prefs, PreferencePath: launch.preferencePath, Temporary: !launch.common}
}

func profileSharesUserName(p config.Profile) bool {
	return p.Identity != nil && p.Identity.ShareUserName
}

func selectedProfileName(p config.Profile) string {
	if p.Identity != nil {
		return p.Identity.Name
	}
	return ""
}
func selectedProfilePersona(p config.Profile) string {
	if p.Identity != nil {
		return p.Identity.UserPersona
	}
	return ""
}

func selectedProfilePreset(p config.Profile) string {
	if p.Identity != nil {
		return p.Identity.PromptPreset
	}
	return ""
}
