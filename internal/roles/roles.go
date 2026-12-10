// Package roles builds the agents this project runs.
//
// Role constructors share one environment, tool policy, and context-aware gate.
// Frontends provide observers and transport; capabilities and budgets are
// chosen here. Construction only: this package never runs an agent.
//
// It lives outside internal/agent on purpose: agent defines the Tool interface
// that tools implements, so agent cannot import tools without a cycle. roles is
// the package that knows both and resolves that direction in one place.
package roles

import (
	"context"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/tools"
)

// Planner is the read-only conversation. It deliberately shares
// Interactive's system prompt and tool set: a narrower registry would change
// the prompt prefix, and a backend that caches prompts would re-read the
// whole conversation every time the operator switches modes. Capability is
// removed where it is used - the loop refuses every call outside
// tools.ReadOnly - rather than by asking the model to hold back, so nothing
// can write in this role whatever the model decides to try.

func Planner(e Env, label, stateFile string, ask func(ctx context.Context, question string) (string, error)) (*agent.Agent, error) {
	cfg, err := e.conversationConfig(label, stateFile, ask, nil)
	if err != nil {
		return nil, err
	}

	cfg.ReadOnly = tools.ReadOnly(e.WS, e.Procs, e.Vision).Names()
	cfg.ReadOnly = append(cfg.ReadOnly, "memory_search", "memory_save", "memory_update")
	for _, tool := range e.WorkerTools.tools() {
		cfg.ReadOnly = append(cfg.ReadOnly, tool.Name())
	}
	if e.HistoryRoot != "" {
		cfg.ReadOnly = append(cfg.ReadOnly, "history_search")
	}
	cfg.AllowReadOnlyExtensions = true
	cfg.Directive = prompts.PlanMode
	cfg.Supersedes = prompts.ActMode

	return agent.New(cfg), nil
}

// Interactive is the top-level agent a person talks to: the full tool set
// plus ask_user and delegate_task.
//
// ask performs the blocking question. Passing nil removes ask_user from
// the tool set entirely, which changes what the agent can do — an
// unattended caller should usually pass a responder that says plainly no
// human is available rather than dropping the tool, so that the agent
// under test has the same tools as the one that ships and reaching for
// ask_user stays visible in the trace.
//
// verification, if set, runs the final check without another model turn.
func Interactive(e Env, label, stateFile string,
	ask func(ctx context.Context, question string) (string, error),
	verification *Verification) (*agent.Agent, error) {
	cfg, err := e.conversationConfig(label, stateFile, ask, verification)
	if err != nil {
		return nil, err
	}

	cfg.Directive = prompts.ActMode
	cfg.Supersedes = prompts.PlanMode

	return agent.New(cfg), nil
}

// Verification keeps a check's configured command with its execution callback.
// Command is empty for non-shell validators.
type Verification struct {
	Run     func(context.Context) (string, error)
	Command string
}
