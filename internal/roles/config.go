package roles

import (
	"context"
	"path/filepath"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/tools"
	toolaskuser "github.com/keshon/gektor/internal/tools/askuser"
	commandrun "github.com/keshon/gektor/internal/tools/command"
	tooldelegate "github.com/keshon/gektor/internal/tools/delegate"
	toolhistory "github.com/keshon/gektor/internal/tools/history"
	toolimages "github.com/keshon/gektor/internal/tools/images"
	toolmemory "github.com/keshon/gektor/internal/tools/memory"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

// conversationConfig is everything Interactive and Planner share, which is
// everything except the stance. One builder keeps their prompt prefix
// identical by construction: the tests assert it, because a divergence there
// is invisible until the operator pays for a full re-read.
func (e Env) conversationConfig(label, stateFile string,
	ask func(ctx context.Context, question string) (string, error),
	verification *Verification) (agent.Config, error) {
	extra := []agent.Tool{&tooldelegate.Tool{
		DefaultSteps: e.DelegateSteps,
		MaxSteps:     e.DelegateMaxSteps,
		Spawn: func(ctx context.Context, role string, steps int) (*agent.Agent, error) {
			childEnv := e
			childEnv.DelegateSteps = steps
			return newSubagent(childEnv, role, agent.ToolCallID(ctx), e.statePath(stateFile))
		},
	}}
	extra = append(extra, e.WorkerTools.tools()...)
	extra = append(extra, e.MCPTools...)
	historyPath := e.statePath(stateFile)
	extra = append(extra, toolhistory.Tool{Path: historyPath, Root: e.HistoryRoot, Workspace: e.WS.Root()})
	edits := &toolmemory.PendingEdits{}
	extra = append(extra, toolmemory.Save{Directory: e.MemoryDir, SourceSession: historyPath, Edits: edits},
		toolmemory.Update{Directory: e.MemoryDir, Edits: edits})
	if e.HistoryRoot != "" {
		extra = append(extra, toolhistory.Search{Root: e.HistoryRoot, Workspace: e.WS.Root(), CurrentPath: historyPath})
	}
	if ask != nil {
		extra = append(extra, toolaskuser.Tool{AskFn: ask})
	}

	platform := prompts.PlatformLine(commandrun.ShellName())
	system := prompts.System + "\n\n" + platform
	cfg := e.executionConfig(system, stateFile)
	cfg.SkillIndex = e.WS.SkillIndex
	e.configureParent(&cfg, label)

	err := e.configureTools(&cfg, true, ask != nil, extra...)
	if err != nil {
		return agent.Config{}, err
	}

	cfg.MaxSteps = e.MaxSteps
	if e.Browser != nil {
		cfg.Browser = e.Browser
	}

	cfg.RunTimeout = e.RunTimeout
	if verification != nil {
		cfg.Verify = verification.Run
		cfg.VerifyCommand = verification.Command
	}

	return cfg, nil
}

// Execution settings shared by all roles, without parent input or event routing.
func (e Env) executionConfig(system, stateFile string) agent.Config {
	store := e.Outputs
	if store == nil {
		store = tooloutput.New(e.statePath(stateFile))
	}

	project, skills := e.WS.InstructionSections()
	core := system + "\n\n" + prompts.Environment(e.WS.Root(), e.Vision) + e.browserContext()
	memory := e.memoryContext()

	return agent.Config{
		System:         core + project + skills + "\n\n" + e.Identity,
		RecalledMemory: memory,
		SystemSections: []llm.PromptSection{
			{Name: "core_instructions", Text: core},
			{Name: "project_instructions", Text: project},
			{Name: "skill_metadata", Text: skills},
			{Name: "identity", Text: "\n\n" + e.Identity},
		},

		Client:       e.Client,
		MaxTokens:    e.MaxTokens,
		Temperature:  e.Temperature,
		ContextLimit: e.ContextLimit,
		StateFile:    e.statePath(stateFile),
		Workspace:    e.WS.Root(),

		Changes:        e.WS.NewChangeObserver(),
		ToolContext:    e.visionContext,
		Outputs:        store,
		Summarize:      true,
		Paths:          tools.WorkspacePaths{WS: e.WS},
		Policy:         e.policy(),
		BeforeToolCall: e.Gate,
	}
}

// Parent runs consume operator input and report directly to the frontend.
// Children attach only their separate event route in observeSubagent.
func (e Env) configureParent(cfg *agent.Config, label string) {
	cfg.LaunchProfile = e.LaunchProfile
	cfg.Inbox = e.Inbox
	cfg.OnInput = e.OnInput
	cfg.Notifications = e.Procs
	if e.WorkerTools != nil {
		cfg.CompletionResults = e.WorkerTools.Results
	}

	cfg.OnStep = nil
	if e.OnStep != nil {
		cfg.OnStep = func(step int, message llm.Message) {
			e.OnStep(label, step, message)
		}
	}
	cfg.OnResult = e.OnResult
	cfg.OnToolOutput = e.OnToolOutput
	cfg.OnToolFinished = e.OnToolFinished
	cfg.OnUsage = e.OnUsage
	cfg.OnProgress = e.OnProgress
	cfg.OnPrompt = e.OnPrompt
	cfg.OnNudge = e.OnNudge
	cfg.OnContext = e.OnContext
	cfg.OnLocal = e.OnLocal

	cfg.Stream = e.Stream
	cfg.OnDelta = e.OnDelta
	cfg.OnReasoning = e.OnReasoning
}

func (e Env) statePath(name string) string {
	switch {
	case name == "":
		return ""
	case e.StateDir == "":
		return name
	default:
		return filepath.Join(e.StateDir, name)
	}
}

// visionContext supplies the probed model capability to image-producing adapters.
func (e Env) visionContext(ctx context.Context) context.Context {
	return toolimages.VisionContext(ctx, e.Vision)
}
