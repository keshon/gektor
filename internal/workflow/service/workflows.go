package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/recipe"
)

// Save writes a recipe atomically to an operator-selected workspace path.
// The adapter authorizes the destination; replacement does not follow a final symlink.
func (s Service) Save(ctx context.Context, path string, source json.RawMessage) (string, error) {
	return s.save(ctx, path, source, true)
}

// SaveNew publishes the recipe only if the destination is still unused.
func (s Service) SaveNew(ctx context.Context, path string, source json.RawMessage) (string, error) {
	return s.save(ctx, path, source, false)
}

func (s Service) save(ctx context.Context, path string, source json.RawMessage, replace bool) (out string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.WS == nil || s.Registry == nil {
		return "", fmt.Errorf("workflow service unavailable")
	}
	if err := workflow.ValidateJSON(source, s.DefinitionSchema()); err != nil {
		return "", err
	}
	// Preserve JSON numbers rather than converting integer inputs through float64.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(source, &raw); err != nil {
		return "", err
	}
	formatted, err := recipe.Format(raw)
	if err != nil {
		return "", err
	}
	if len(formatted) > 64<<10 {
		return "", fmt.Errorf("recipe exceeds 64 KiB")
	}
	return s.publish(ctx, path, formatted, "recipe_path", replace)
}

func (s Service) publish(ctx context.Context, path, formatted, key string, replace bool) (out string, err error) {
	path, err = s.WS.Relative(path)
	if err != nil {
		return "", err
	}
	parent := filepath.Dir(path)
	if err := s.WS.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	tmp := filepath.Join(parent, ".gektor-recipe-"+rand.Text()+".tmp")
	f, err := s.WS.CreateExclusive(tmp, 0600)
	if err != nil {
		return "", err
	}
	defer func() {
		if e := s.WS.Remove(tmp); e != nil && !os.IsNotExist(e) {
			err = errors.Join(err, e)
		}
	}()
	_, writeErr := f.WriteString(formatted)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if replace {
		err = s.WS.Rename(tmp, path)
	} else {
		err = s.WS.Link(tmp, path)
	}
	if err != nil {
		return "", err
	}
	result, err := json.Marshal(map[string]any{key: filepath.ToSlash(path), "saved": true})
	return string(result), err
}
