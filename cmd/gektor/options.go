package main

import (
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/providers"
	toolbrowser "github.com/keshon/gektor/internal/tools/browser"
)

// launchOptions holds command-line values and records explicit overrides.
// Parsing does not open files, create clients, or start services.
type launchOptions struct {
	workflowRecipe   string // Set by workflow draft, never an unrestricted agent flag.
	backendURL       string
	model            string
	workspace        string
	references       []string
	debug            bool
	contextReport    bool
	grammar          bool
	maxTokens        int
	maxSteps         int
	delegateSteps    int
	delegateMaxSteps int
	runTimeout       time.Duration
	resume           string
	answer           string
	verifyCmd        string
	logMax           int
	yes              bool
	auditPath        string
	backendKind      string
	apiKey           string
	apiKeyEnv        string
	keyMode          providers.KeyMode
	contextLimit     int
	allow            string
	ask              string
	deny             string
	stream           bool
	mcp              string
	capabilities     string
	browser          string
	browserProfile   string
	browserHeadless  bool
	browserCursor    bool
	fork             string
	plan             bool
	outputMode       string
	serve            bool
	tui              bool
	tuiScreen        string
	images           string
	profilePath      string
	checkProfile     bool
	systemPrompt     string
	userName         string
	postHistory      string
	temperature      float64
	reasoningEffort  string
	reasoningSummary bool
	explicitFlags    map[string]bool
	task             string
}

func parseLaunchOptions(args []string) (launchOptions, error) {
	var o launchOptions
	provider := config.DefaultProfile().Provider
	flags := flag.NewFlagSet("gektor", flag.ContinueOnError)
	flags.StringVar(&o.backendURL, "backend", provider.URL, "backend base URL: bare origin for a local server ("+
		"http://127.0.0.1:9931) or API root for a hosted OpenAI-compatible provider "+
		"(https://api.openai.com/v1, https://openrouter.ai/api/v1)")
	flags.StringVar(&o.model, "model", "local", "model name: ignored by most local servers (they serve "+
		"whatever weights they started with), required for remote providers")
	flags.StringVar(&o.workspace, "workspace", ".", "workspace root the agent may read/write")
	flags.Func("read-reference", "absolute directory to grant read-only reference access for this launch; repeat to add another", func(path string) error {
		o.references = append(o.references, path)
		return nil
	})
	flags.BoolVar(&o.debug, "debug", false, "log raw request/response JSON to agent-debug.log")
	flags.BoolVar(&o.contextReport, "context-report", false, "print a fresh-run context estimate as JSON and exit without contacting the backend or starting adapters")
	flags.BoolVar(&o.grammar, "grammar", true, "apply the backend's own content grammar. On koboldcpp "+
		"that blocks a model writing its native tool-call tags as plain text; on llama-server there "+
		"is none, because those tags are the protocol there and constraining them fights the "+
		"grammar the server builds from the tool schemas")
	flags.IntVar(&o.maxTokens, "max-tokens", 8192, "generation budget per response — too low truncates "+
		"large outputs (e.g. a full HTML+CSS+JS file) mid-JSON")
	flags.IntVar(&o.maxSteps, "max-steps", 0, "step budget per run — explicit 0 means no limit; omitted uses the saved limit or default (25). "+
		"Applies to direct runs; delegates use separate finite limits")
	flags.IntVar(&o.delegateSteps, "delegate-steps", 0, "default model steps per delegate; omitted uses saved settings or 12")
	flags.IntVar(&o.delegateMaxSteps, "delegate-max-steps", 0, "cumulative delegate step ceiling; defaults to at least 24")
	flags.StringVar(&o.resume, "resume", "", "path to a .gektor/sessions/.../state.json snapshot to resume "+
		"an interrupted run from, instead of starting a new task")
	flags.DurationVar(&o.runTimeout, "run-timeout", 0, "total run duration, including a short tool-free closing phase (e.g. 5m); 0 disables")
	flags.StringVar(&o.answer, "answer", "", "answer to supply when resuming a run paused on ask_user "+
		"(use with -resume when the agent stopped to ask a clarifying question)")
	flags.StringVar(&o.verifyCmd, "verify-cmd", "", "final verification command (e.g. \"go test ./...\"); "+
		"record output and fail on a command error without another model call")
	flags.IntVar(&o.logMax, "log-max", 300, "max characters per line in step console output; "+
		"long text is truncated in the middle (head ... tail). 0 = no limit")
	flags.BoolVar(&o.yes, "yes", false, "deny permission prompts in unattended runs")
	flags.StringVar(&o.auditPath, "audit", "", "append operator gate decisions as JSONL to this file (off when empty)")
	flags.StringVar(&o.backendKind, "backend-kind", provider.Kind, "which server: "+
		strings.Join(providers.Kinds(), ", ")+". kobold/llama are local; openai is any hosted "+
		"OpenAI-compatible API (OpenAI, OpenRouter, DeepSeek, Groq, Together, Mistral, xAI); chatgpt uses browser sign-in (gektor auth login). "+
		"A wrong value is caught at startup rather "+
		"than run: the dialects disagree about grammar, sampler fields and structured "+
		"output, so a mismatched run completes and measures nothing")
	flags.StringVar(&o.apiKey, "api-key", "", "bearer token; prefer "+
		"-api-key-env so the secret stays out of shell history")
	flags.StringVar(&o.apiKeyEnv, "api-key-env", "", "name of the env var holding the bearer token, "+
		"e.g. OPENROUTER_API_KEY")
	flags.IntVar(&o.contextLimit, "context-limit", 0, "working context cap in tokens; 0 uses the reported model window or an estimate")
	flags.StringVar(&o.allow, "allow", "", "comma-separated tool=pattern rules to allow, e.g. \"run_shell=go *,read_file=*.go\" (wins over defaults)")
	flags.StringVar(&o.ask, "ask", "", "comma-separated tool=pattern rules requiring confirmation (wins over -allow)")
	flags.StringVar(&o.deny, "deny", "", "comma-separated tool=pattern rules to deny, e.g. \"run_shell=rm *,read_file=.env\" (wins over -ask)")
	flags.BoolVar(&o.stream, "stream", false, "stream response tokens live (openai, llama and koboldcpp)")
	flags.StringVar(&o.mcp, "mcp", "", "MCP servers: \"name=cmd args...;name2=https://host/mcp\" (stdio JSON-RPC or Streamable HTTP, tools appear as mcp__name__tool)")
	flags.StringVar(&o.capabilities, "capabilities", "", "path to a versioned JSON capability configuration (lazy MCP packs, JSON executables and extra skill roots; see docs/guide/extensions.md)")
	flags.StringVar(&o.browser, "browser", "chrome", "select chrome or msedge for the bundled on-demand browser integration (see docs/guide/browser.md)")
	flags.StringVar(&o.browserProfile, "browser-profile", "default", "named persistent GEKTOR browser profile; explicit selection overrides the session's saved profile")
	flags.BoolVar(&o.browserHeadless, "browser-headless", false, "hide the browser window for unattended checks")
	flags.BoolVar(&o.browserCursor, "browser-cursor", true, "show mouse movement and click pulses in the visible browser")
	flags.StringVar(&o.fork, "fork", "", "history file to branch from: loads its transcript but writes to a fresh task id")
	flags.BoolVar(&o.plan, "plan", false, "plan mode: read-only tools, propose a plan and change nothing")
	flags.StringVar(&o.outputMode, "mode", "print", "output mode: print (human-readable) or json (one JSON object per line)")
	flags.BoolVar(&o.serve, "serve", false, "serve JSON-RPC over stdio instead of running one task: agent sessions, input and workflow inspection, events on stdout. See docs/reference/rpc.md")
	flags.BoolVar(&o.tui, "tui", false, "fullscreen terminal UI instead of print mode: live transcript, status, and gate prompts")
	flags.StringVar(&o.tuiScreen, "tui-screen", "agent", "initial TUI screen: agent or workflows; requires -tui")
	flags.StringVar(&o.images, "image", "", "attach pictures to the task (comma-separated paths): the model sees them alongside the text. Needs a vision-capable backend (llama-server with --mmproj); koboldcpp refuses loudly")
	flags.StringVar(&o.profilePath, "profile", "", "path to a versioned JSON provider and generation profile; explicit flags override it")
	flags.BoolVar(&o.checkProfile, "check-profile", false, "validate and print a profile without contacting or starting its backend")
	flags.StringVar(&o.systemPrompt, "system-prompt", "You are a helpful assistant.", "identity instruction placed ahead of the agent's own operating instructions")
	flags.StringVar(&o.userName, "user-name", "User", "name the assistant addresses you by")
	flags.StringVar(&o.postHistory, "post-history", "", "instruction placed after the latest turn, on top of the agent's own")
	flags.StringVar(&o.reasoningEffort, "reasoning-effort", "", "reasoning effort from the selected ChatGPT model catalog; default leaves it to the server")
	flags.BoolVar(&o.reasoningSummary, "reasoning-summary", false, "request a visible reasoning summary from ChatGPT (not raw reasoning)")
	flags.Float64Var(&o.temperature, "temperature", 0, "sampling temperature override, 0 uses the default")
	if err := flags.Parse(args); err != nil {
		return launchOptions{}, err
	}
	if o.browser != "chrome" && o.browser != "msedge" {
		return launchOptions{}, fmt.Errorf("-browser must be chrome or msedge")
	}
	if err := toolbrowser.ValidateBrowserProfile(o.browserProfile); err != nil {
		return launchOptions{}, err
	}
	if o.runTimeout < 0 {
		return launchOptions{}, fmt.Errorf("-run-timeout must not be negative")
	}
	o.explicitFlags = map[string]bool{}
	flags.Visit(func(f *flag.Flag) {
		o.explicitFlags[f.Name] = true
	})
	o.task = strings.Join(flags.Args(), " ")
	if o.resume != "" && o.task != "" && !o.tui {
		return o, fmt.Errorf("-resume continues interrupted work without a new task. Use -fork <state.json> for a follow-up or -answer for a pending question")
	}
	if o.serve {
		if o.tui || o.task != "" {
			return o, fmt.Errorf("-serve receives tasks over RPC and cannot be combined with -tui or an inline task")
		}
		for _, name := range []string{"resume", "fork", "answer", "image"} {
			if o.explicitFlags[name] {
				return o, fmt.Errorf("-serve does not support -%s; run requests create fresh sessions", name)
			}
		}
	}
	if o.tuiScreen != "agent" && o.tuiScreen != "workflows" {
		return o, fmt.Errorf("-tui-screen must be agent or workflows")
	}
	if o.explicitFlags["tui-screen"] && !o.tui {
		return o, fmt.Errorf("-tui-screen requires -tui")
	}
	if o.tuiScreen == "workflows" && (o.task != "" || o.resume != "" || o.fork != "" || o.serve) {
		return o, fmt.Errorf("-tui-screen workflows cannot start an Agent task, resume, fork or RPC service")
	}
	return o, nil
}

// resolvedLaunch combines CLI overrides with the selected profile. Service
// ownership stays with runConfigured; resolving a launch starts no services.
type resolvedLaunch struct {
	launchOptions
	selectedProfile config.Profile
	sessionProfile  bool
}

func resolveLaunch(launch launchRequest) (resolvedLaunch, error) {
	var options launchOptions
	if launch.options != nil {
		options = *launch.options
	} else {
		var err error
		options, err = parseLaunchOptions(launch.args)
		if err != nil {
			return resolvedLaunch{}, err
		}
	}
	profile, scoped, err := resolveSavedLaunchProfile(&options, launch)
	if err != nil {
		return resolvedLaunch{}, err
	}
	launch.profile = profile
	o := resolvedLaunch{launchOptions: options, sessionProfile: scoped}
	if !o.explicitFlags["browser-cursor"] {
		o.browserCursor = !launch.preferences.HideBrowserCursor
	}
	if o.checkProfile && o.profilePath == "" {
		return resolvedLaunch{}, fmt.Errorf("-check-profile requires -profile")
	}
	// Explicit flags override the saved per-run step limit.
	h := launch.preferences.Harness
	if !o.explicitFlags["delegate-steps"] {
		o.delegateSteps = h.DelegateSteps
	}
	if !o.explicitFlags["delegate-max-steps"] {
		o.delegateMaxSteps = h.DelegateMaxSteps
	}
	if (o.explicitFlags["delegate-steps"] && o.delegateSteps <= 0) || (o.explicitFlags["delegate-max-steps"] && o.delegateMaxSteps <= 0) {
		return resolvedLaunch{}, fmt.Errorf("delegate limits must be positive")
	}
	var budgetErr error
	o.delegateSteps, o.delegateMaxSteps, budgetErr = (config.Harness{DelegateSteps: o.delegateSteps, DelegateMaxSteps: o.delegateMaxSteps}).DelegateBudget()
	if budgetErr != nil {
		return resolvedLaunch{}, budgetErr
	}
	if !o.explicitFlags["max-steps"] && h.MaxSteps > 0 {
		o.maxSteps = h.MaxSteps
	}
	if o.explicitFlags["max-steps"] && o.maxSteps == 0 {
		o.maxSteps = config.UnlimitedSteps
	}
	// A relaunch carries the profile it last ran with in memory, because a
	// generated setup never had a file to point at. Reading it only when
	// -profile was non-empty dropped it: the rebuilt argv carried
	// "-profile", and the next launch came up on the flag defaults instead
	// of the backend it was created against. Any profile supplied in
	// memory wins, exactly as it did before; the file is the fallback.
	if o.profilePath != "" || launch.profile != nil {
		var p config.Profile
		var err error
		if launch.profile != nil {
			p = launch.profile.Clone()
			err = p.Validate()
		} else {
			p, err = config.Load(o.profilePath)
		}
		if err != nil {
			return resolvedLaunch{}, err
		}
		o.selectedProfile = p
		explicit := o.explicitFlags
		if !explicit["backend-kind"] {
			o.backendKind = p.Provider.Kind
		}
		if !explicit["backend"] {
			o.backendURL = p.Provider.URL
		}
		if !explicit["model"] {
			o.model = p.Provider.Model
		}
		if !explicit["api-key-env"] {
			o.apiKeyEnv = p.Provider.APIKeyEnv
			o.keyMode = p.Provider.KeyMode
		}
		if !explicit["max-tokens"] {
			o.maxTokens = p.Generation.MaxTokens
		}
		if !explicit["context-limit"] {
			o.contextLimit = p.Generation.ContextLimit
		}
		if !explicit["reasoning-effort"] {
			o.reasoningEffort = p.Generation.ReasoningEffort
		}
		if !explicit["reasoning-summary"] {
			o.reasoningSummary = p.Generation.ReasoningSummary
		}
		if !explicit["temperature"] {
			o.temperature = p.Generation.Temperature
		} else {
			p.Generation.Sampling.Temperature = nil
		}
		if p.Identity != nil {
			c := p.Identity
			if !explicit["user-name"] && c.UserName != "" {
				o.userName = c.UserName
			}
			if !explicit["system-prompt"] && c.SystemPrompt != "" {
				o.systemPrompt = c.SystemPrompt
			}
			if !explicit["post-history"] {
				o.postHistory = c.PostHistory
			}
		}
		p.Generation.ReasoningEffort = providers.NormalizeReasoningEffort(o.reasoningEffort)
		p.Generation.ReasoningSummary = o.reasoningSummary
		p.Generation.Temperature = o.temperature
		if p.Identity != nil || o.postHistory != "" {
			p.Identity = &config.Identity{PromptPreset: selectedProfilePreset(o.selectedProfile), Name: selectedProfileName(o.selectedProfile), UserPersona: selectedProfilePersona(o.selectedProfile), UserName: o.userName, ShareUserName: profileSharesUserName(p), SystemPrompt: o.systemPrompt, PostHistory: o.postHistory}
		}
		providerLaunchDefaults(&o)
		p.Provider.KeyMode = o.keyMode
		p.Provider.Kind, p.Provider.URL, p.Provider.Model, p.Provider.APIKeyEnv = o.backendKind, o.backendURL, o.model, o.apiKeyEnv
		p.Generation.MaxTokens, p.Generation.ContextLimit = o.maxTokens, o.contextLimit
		if err := p.Validate(); err != nil {
			return resolvedLaunch{}, err
		}
		o.selectedProfile = p
	}

	providerLaunchDefaults(&o)
	o.reasoningEffort = providers.NormalizeReasoningEffort(o.reasoningEffort)
	if d, err := providers.Lookup(o.backendKind); err == nil && !d.Reasoning && (o.reasoningEffort != "" || o.reasoningSummary) {
		return resolvedLaunch{}, fmt.Errorf("%s does not support reasoning controls", d.Label)
	}
	return o, nil
}

func providerLaunchDefaults(o *resolvedLaunch) {
	d, err := providers.Lookup(o.backendKind)
	if err != nil {
		return
	}

	switchingKind := o.explicitFlags["backend-kind"] && o.selectedProfile.Provider.Kind != d.ID
	if switchingKind && d.Preset && !o.explicitFlags["backend"] {
		o.backendURL = d.DefaultURL
	}
	if switchingKind || o.explicitFlags["api-key-env"] {
		o.keyMode = ""
		if switchingKind && !o.explicitFlags["api-key-env"] {
			o.apiKeyEnv = ""
		}
	}
	if d.FixedURL != "" && !o.explicitFlags["backend"] {
		o.backendURL = d.FixedURL
	}
}
