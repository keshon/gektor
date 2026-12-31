package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/rpc"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/mcpmanager"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/userdirs"
)

func serveAgentLaunch(ctx context.Context, o resolvedLaunch, cfg runner.Config, m *mcpmanager.Manager) error {
	server := rpcConfiguration(o, cfg)
	server.Steering = func(next *bool) (bool, error) {
		path := userdirs.Sub("application.json")
		prefs, err := config.LoadPreferences(path)
		if err != nil {
			return false, err
		}
		if next != nil && prefs.Harness.Steering != *next {
			prefs.Harness.Steering = *next
			err = config.SavePreferences(path, prefs)
		}
		return prefs.Harness.Steering, err
	}
	server.Manage = func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		if method == "tools.preferences" {
			return executablePreferences(raw)
		}
		if method == "mcp.manage" {
			return manageServers(ctx, m, raw)
		}
		return manageSpend(ctx, o, raw)
	}
	return rpc.Serve(ctx, server, os.Stdin, os.Stdout)
}

func rpcConfiguration(o resolvedLaunch, cfg runner.Config) rpc.Config {
	return rpc.Config{
		Run:            cfg,
		WorkflowSchema: workflowSchema,
		Workflow: func(ctx context.Context, method string, raw json.RawMessage, gate permission.Gate, emit func(string, map[string]any)) (any, error) {
			s, err := app.NewWorkflow(cfg.Env.WS, cfg.Env.WorkflowDir, cfg.Env.Policy, gate)
			if err != nil {
				return nil, err
			}
			s.OnRun = func(id string) error {
				emit("workflow_run", map[string]any{"workflow_run_id": id})
				return ctx.Err()
			}
			s.OnStep = func(id, step, status string) {
				emit("workflow_step", map[string]any{"workflow_run_id": id, "step_id": step, "status": status})
			}
			return workflowRequest(ctx, s, method, raw)
		},
		ValidateDraft: validateWorkflowDraft,
		Directory:     userdirs.Sub("tasks"),
		Sessions:      userdirs.Sub("sessions"),
		Permission: func(answer agent.Suspender) permission.Gate {
			return permission.LogGate(o.auditPath, "serve", permissionGateContext(o.yes, answer, cfg.Env.WS))
		},
	}
}
