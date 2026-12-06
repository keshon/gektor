package tools

import (
	"context"
	"encoding/json"
	"path/filepath"

	imagecontract "github.com/keshon/gektor/internal/capabilities/images/contract"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/workspace"
)

func authorizeToolResources(ws *workspace.Workspace, policy permission.Policy, gate permission.Gate) func(context.Context, string, json.RawMessage) error {
	resolver := WorkspacePaths{WS: ws}

	return func(ctx context.Context, name string, args json.RawMessage) error {
		paths, err := resolver.Resources(name, args)
		if err != nil {
			return err
		}

		for _, path := range paths {
			err = permission.Authorize(ctx, policy, gate, name, path, args)
			if err != nil {
				return err
			}
		}

		return nil
	}
}

func authorizeOutputPath(ws *workspace.Workspace, policy permission.Policy, gate permission.Gate) imagecontract.OutputAuthorizer {
	return func(ctx context.Context, name, path string, args json.RawMessage) error {
		relative, err := ws.Relative(path)
		if err != nil {
			return err
		}

		return permission.Authorize(ctx, policy, gate, name, filepath.ToSlash(relative), args)
	}
}
