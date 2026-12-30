package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/keshon/gektor/internal/permission"
)

func (d Config) operator(ctx context.Context, req request) (any, error) {
	env := d.Run.Env
	var p struct {
		ID                    string
		Started               time.Time
		Confirm               bool
		Tool, Resource, Query string
	}
	if len(req.Params) > 0 {
		err := json.Unmarshal(req.Params, &p)
		if err != nil {
			return nil, err
		}
	}
	switch req.Method {
	case "process.list":
		return env.Procs.List(), nil
	case "process.inspect", "process.stop":
		proc, output, err := env.Procs.Inspect(p.ID)
		if err != nil {
			return nil, err
		}
		if req.Method == "process.inspect" {
			return map[string]any{"process": proc, "output": output}, nil
		}
		// IDs restart at bg1 when a launch is replaced.
		if !p.Confirm || !p.Started.Equal(proc.Started) || proc.Exited || proc.PID == 0 {
			return nil, fmt.Errorf("confirm the current running process first")
		}
		return struct{}{}, env.Procs.Stop(p.ID)
	case "tools.list":
		return env.Toolsets()
	case "agent.status":
		return map[string]any{
			"vision_known":   env.VisionKnown,
			"vision":         env.Vision,
			"workspace":      env.WS.Root(),
			"model":          env.Model,
			"backend":        env.BackendKind,
			"profile":        env.LaunchProfile,
			"stream":         env.Stream,
			"plan":           d.Run.Plan,
			"max_steps":      env.MaxSteps,
			"max_tokens":     env.MaxTokens,
			"context_limit":  env.ContextLimit,
			"context_window": env.ContextWindow,
		}, nil
	case "memory.list":
		return env.MemoryEntries(ctx, p.Query)
	}
	policy := env.Policy
	if len(policy.Rules) == 0 {
		policy = permission.Default()
	}
	if req.Method == "permission.check" {
		if p.Tool == "" {
			return nil, fmt.Errorf("tool required")
		}
		return map[string]string{"decision": policy.Evaluate(p.Tool, p.Resource).String()}, nil
	}
	rules := make([]map[string]string, 0, len(policy.Rules))
	for _, r := range policy.Rules {
		rules = append(rules, map[string]string{"tool": r.Tool, "pattern": r.Pattern, "decision": r.Effect.String()})
	}
	return rules, nil
}
