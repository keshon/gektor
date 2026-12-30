package main

import (
	"context"
	"os"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/rpc"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/userdirs"
)

func serveAgentLaunch(ctx context.Context, o resolvedLaunch, cfg runner.Config) error {
	return rpc.Serve(ctx, rpcConfiguration(o, cfg), os.Stdin, os.Stdout)
}

func rpcConfiguration(o resolvedLaunch, cfg runner.Config) rpc.Config {
	return rpc.Config{
		Run:            cfg,
		WorkflowSchema: workflowSchema,
		ValidateDraft:  validateWorkflowDraft,
		Directory:      userdirs.Sub("tasks"),
		Sessions:       userdirs.Sub("sessions"),
		Permission: func(answer agent.Suspender) permission.Gate {
			return permission.LogGate(o.auditPath, "serve", permissionGateContext(o.yes, answer, cfg.Env.WS))
		},
	}
}
