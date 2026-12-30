package tools

import (
	workflowdefs "github.com/keshon/gektor/internal/workflow"
	workflow "github.com/keshon/gektor/internal/workflow/agenttools"
	"github.com/keshon/gektor/internal/workflow/service"
)

func workflowEntries(d Dependencies) []toolEntry {
	authorize := authorizeToolResources(d.WS, d.Policy, d.Gate)
	checkSource := authorizeToolResources(d.WS, d.Policy, nil)

	run := NewWorkflow(d.Workflow)
	validate := *run
	validate.ValidateOnly = true
	registry := run.Registry

	schedule := workflow.Schedule{
		Registry:    registry,
		WS:          d.WS,
		StoreDir:    d.StoreDir,
		Authorize:   authorize,
		CheckSource: checkSource,
	}
	listSchedules := schedule
	listSchedules.List = true

	entries := []toolEntry{
		{&workflow.Schema{Registry: registry, WS: d.WS, StoreDir: d.StoreDir}, true},
		{&validate, true},
		{workflow.FixtureTest{Service: d.Workflow}, true},
		{workflow.Capture{Service: d.Workflow}, false},
		{run, false},
		{&workflow.Inspect{WS: d.WS, StoreDir: d.StoreDir}, true},
		{&listSchedules, true},
		{&schedule, false},
		{&workflow.Status{WS: d.WS, StoreDir: d.StoreDir, CheckSource: checkSource}, true},
		{&workflow.Data{WS: d.WS, StoreDir: d.StoreDir}, true},
		{&workflow.Data{WS: d.WS, StoreDir: d.StoreDir, Write: true}, false},
	}
	if node, err := d.Workflow.Registry.Node("script_transform"); err == nil {
		entries = append(entries, toolEntry{&workflow.ScriptTest{Service: d.Workflow, InputSchema: node.InputSchema}, true})
	}
	return entries
}

// NewWorkflow adapts a caller-composed service without constructing dependencies.
func NewWorkflow(s service.Service) *workflow.Tool {
	tool := &workflow.Tool{
		WS:                s.WS,
		StoreDir:          s.StoreDir,
		ValidateOnly:      s.ValidateOnly,
		Authorize:         s.Authorize,
		AuthorizeResource: s.AuthorizeResource,
	}
	if s.Registry != nil {
		tool.Registry = func() (*workflowdefs.Registry, error) { return s.Registry, nil }
	}

	return tool
}
