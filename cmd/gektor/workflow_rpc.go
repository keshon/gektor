package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/keshon/gektor/internal/workflow/agenttools"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workflow/store"
)

// Workflow commands use the same service as the operator CLI. In particular,
// review is an operator decision and is never registered as an agent tool.
func workflowRequest(ctx context.Context, s service.Service, method string, raw json.RawMessage) (any, error) {
	decode := func(v any) error {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		return dec.Decode(v)
	}
	switch method {
	case "workflow.runs":
		if len(raw) > 0 {
			if err := decode(&struct{}{}); err != nil {
				return nil, err
			}
		}
		if err := s.AuthorizeResource(ctx, "workflow_runs", "", raw); err != nil {
			return nil, err
		}
		db, err := store.OpenStore(s.StoreDir, s.WS.Root())
		if err != nil {
			return nil, err
		}
		defer db.Close()
		return db.Runs()
	case "workflow.inspect":
		var p struct {
			ID string `json:"run_id"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if err := s.AuthorizeResource(ctx, "workflow_inspect", p.ID, raw); err != nil {
			return nil, err
		}
		out, err := (agenttools.Inspect{WS: s.WS, StoreDir: s.StoreDir}).Run(ctx, raw)
		return json.RawMessage(out), err
	case "workflow.review":
		var p struct {
			ID       string `json:"run_id"`
			Step     string `json:"step_id"`
			Decision string `json:"decision"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		if p.ID == "" || p.Step == "" || (p.Decision != "approve" && p.Decision != "reject") {
			return nil, fmt.Errorf("review requires run_id, step_id and decision approve or reject")
		}
		if err := s.AuthorizeResource(ctx, "workflow_review", p.ID, raw); err != nil {
			return nil, err
		}
		return s.Review(ctx, p.ID, p.Step, p.Decision == "approve")
	}
	type Source struct {
		Path   string          `json:"recipe_path"`
		Recipe json.RawMessage `json:"recipe,omitempty"`
	}
	var source Source
	if err := json.Unmarshal(raw, &source); err != nil {
		return nil, err
	}
	if source.Path == "" {
		return nil, fmt.Errorf("recipe_path required")
	}
	path, err := s.WS.Relative(source.Path)
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	switch method {
	case "workflow.run":
		var p struct {
			Source
			Inputs map[string]json.RawMessage `json:"inputs"`
		}
		if err = decode(&p); err != nil {
			return nil, err
		}
		if err = s.AuthorizeResource(ctx, "workflow_run", path, raw); err != nil {
			return nil, err
		}
		return s.RunDraft(ctx, path, p.Recipe, p.Inputs)
	case "workflow.test":
		var p struct {
			Source
			Fixture string `json:"fixture_path"`
		}
		if err = decode(&p); err != nil {
			return nil, err
		}
		if p.Fixture == "" {
			return nil, fmt.Errorf("fixture_path required")
		}
		if err = s.AuthorizeFixtureTest(ctx, path, p.Fixture); err != nil {
			return nil, err
		}
		return s.TestFile(ctx, path, p.Fixture, p.Recipe)
	case "workflow.test_step":
		var p struct {
			Source
			service.StepTest
		}
		if err = decode(&p); err != nil {
			return nil, err
		}
		if err = s.AuthorizeResource(ctx, "workflow_test", path, raw); err != nil {
			return nil, err
		}
		return s.TestStep(ctx, path, p.Recipe, p.StepTest)
	default:
		return nil, fmt.Errorf("unknown workflow method %q", method)
	}
}
