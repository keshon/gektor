package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/keshon/gektor/internal/workspace"
)

// Verify the previous turn before simulating a user's edit and next request.
type followUp struct {
	Task     string  `json:"task"`
	Before   []Check `json:"before"`
	EditPath string  `json:"edit_path,omitempty"`
	EditText string  `json:"edit_text,omitempty"`
}

func (f followUp) validate() error {
	if strings.TrimSpace(f.Task) == "" || len(f.Before) == 0 {
		return fmt.Errorf("task and previous turn checks required")
	}

	checked := false
	for _, check := range f.Before {
		if check.Type != "content_equals" || !filepath.IsLocal(check.Path) {
			return fmt.Errorf("expected content_equals on a local path")
		}
		if check.Path == f.EditPath {
			checked = true
		}
	}

	if f.EditPath == "" && f.EditText == "" {
		return nil
	}
	if !checked {
		return fmt.Errorf("edit_path must have a matching prior check")
	}
	return nil
}

func (f followUp) prepare(ctx context.Context, ws *workspace.Workspace, turn int, res *Result) error {
	for _, check := range f.Before {
		output, ok := RunCheck(ctx, check, ws)
		if !ok {
			err := fmt.Errorf("turn %d: %s", turn, output)
			res.ArtifactFailures = append(res.ArtifactFailures, err.Error())
			return err
		}
	}
	if f.EditPath == "" {
		return nil
	}

	err := ws.WriteFile(f.EditPath, []byte(f.EditText), 0600)
	if err != nil {
		return fmt.Errorf("apply external edit after turn %d: %w", turn, err)
	}
	return nil
}
