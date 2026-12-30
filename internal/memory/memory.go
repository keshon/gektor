// Package memory owns local, explicitly saved user and project facts.
package memory

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/userdirs"
)

type Scope string

const (
	User          Scope = "user"
	Project       Scope = "project"
	MaxTextRunes        = 600
	DefaultBudget       = 6000
)

var ErrConflict = errors.New("memory changed; refresh before editing")
var ErrNotFound = errors.New("memory not found in this scope")

type Input struct {
	Scope         Scope
	Text          string
	SourceSession string
	SourceMessage string
}

type Entry struct {
	ID            string
	Scope         Scope
	Text          string
	ProjectID     string
	ProjectPath   string
	SourceSession string
	SourceMessage string
	Created       time.Time
	Updated       time.Time
	Revision      int64
}

func DefaultDir() (string, error) {
	dir := userdirs.Sub("memory")
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("memory storage requires an absolute user home")
	}
	return dir, nil
}

func canonicalWorkspace(workspace string) (string, error) {
	if workspace == "" {
		return "", nil
	}
	path, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve memory workspace: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("memory workspace must be a directory")
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path, nil
}

func validate(in Input, path string) (Input, error) {
	in.Text = strings.TrimSpace(in.Text)
	if in.Scope != User && in.Scope != Project {
		return in, fmt.Errorf("choose user or project memory")
	}
	if in.Scope == Project && path == "" {
		return in, fmt.Errorf("project memory requires a workspace; choose user explicitly")
	}
	if in.Text == "" || !utf8.ValidString(in.Text) || utf8.RuneCountInString(in.Text) > MaxTextRunes {
		return in, fmt.Errorf("memory text must contain 1–%d Unicode characters", MaxTextRunes)
	}
	if strings.ContainsRune(in.Text, 0) {
		return in, fmt.Errorf("memory text cannot contain NUL")
	}
	return in, nil
}

func (s *Store) Add(ctx context.Context, workspace string, in Input) (Entry, bool, error) {
	path, err := canonicalWorkspace(workspace)
	if err != nil {
		return Entry{}, false, err
	}
	in, err = validate(in, path)
	if err != nil {
		return Entry{}, false, err
	}

	var entry Entry
	var created bool
	err = s.withLock(ctx, func() error {
		state, err := s.read()
		if err != nil {
			return err
		}

		project := state.projectID(path, in.Scope)
		for _, record := range state.Entries {
			if record.Scope == in.Scope && record.ProjectID == project && record.Text == in.Text {
				entry = entryFrom(record, state.projectPaths())
				return nil
			}
		}

		now := time.Now().UTC().Round(0)
		record := entryRecord{
			ID:            rand.Text(),
			Scope:         in.Scope,
			ProjectID:     project,
			Text:          in.Text,
			SourceSession: in.SourceSession,
			SourceMessage: in.SourceMessage,
			Created:       now,
			Updated:       now,
			Revision:      1,
		}
		state.Entries = append(state.Entries, record)

		err = s.write(state)
		if err != nil {
			return err
		}

		entry = entryFrom(record, state.projectPaths())
		created = true
		return nil
	})

	return entry, created, err
}

func (s *Store) List(ctx context.Context, workspace, query string) ([]Entry, error) {
	path, err := canonicalWorkspace(workspace)
	if err != nil {
		return nil, err
	}

	err = ctx.Err()
	if err != nil {
		return nil, err
	}

	state, err := s.read()
	if err != nil {
		return nil, err
	}
	state.sort()

	projects := state.projectPaths()
	query = strings.ToLower(strings.TrimSpace(query))
	var entries []Entry
	for _, record := range state.Entries {
		if record.Scope == Project && (path == "" || projects[record.ProjectID] != path) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(record.Text), query) {
			continue
		}

		entries = append(entries, entryFrom(record, projects))
	}

	return entries, nil
}

func (s *Store) Update(ctx context.Context, workspace, id string, revision int64, in Input) (Entry, error) {
	path, err := canonicalWorkspace(workspace)
	if err != nil {
		return Entry{}, err
	}
	in, err = validate(in, path)
	if err != nil {
		return Entry{}, err
	}

	var entry Entry
	err = s.withLock(ctx, func() error {
		state, err := s.read()
		if err != nil {
			return err
		}

		index, err := state.visibleEntry(path, id)
		if err != nil {
			return err
		}
		if state.Entries[index].Revision != revision {
			entry = entryFrom(state.Entries[index], state.projectPaths())
			return ErrConflict
		}

		project := state.projectID(path, in.Scope)
		for i, record := range state.Entries {
			if i == index {
				continue
			}
			if record.Scope == in.Scope && record.ProjectID == project && record.Text == in.Text {
				return fmt.Errorf("identical memory already exists: %s", record.ID)
			}
		}

		record := &state.Entries[index]
		if record.Scope == in.Scope && record.ProjectID == project && record.Text == in.Text {
			entry = entryFrom(*record, state.projectPaths())
			return nil
		}
		record.Scope = in.Scope
		record.ProjectID = project
		record.Text = in.Text
		record.Updated = time.Now().UTC().Round(0)
		record.Revision = revision + 1
		updated := *record

		err = s.write(state)
		if err != nil {
			return err
		}

		entry = entryFrom(updated, state.projectPaths())
		return nil
	})

	return entry, err
}

func (s *Store) Delete(ctx context.Context, workspace, id string, revision int64) error {
	path, err := canonicalWorkspace(workspace)
	if err != nil {
		return err
	}

	return s.withLock(ctx, func() error {
		state, err := s.read()
		if err != nil {
			return err
		}

		index, err := state.visibleEntry(path, id)
		if err != nil {
			return err
		}
		if state.Entries[index].Revision != revision {
			return ErrConflict
		}

		state.Entries = append(state.Entries[:index], state.Entries[index+1:]...)
		return s.write(state)
	})
}

// Reconnect moves a missing project's registry path without changing its ID.
// Existing workspaces and already registered destinations cannot be merged.
func (s *Store) Reconnect(ctx context.Context, oldPath, newPath string) error {
	if oldPath == "" || newPath == "" {
		return fmt.Errorf("both old and new workspace paths are required")
	}
	previous, err := filepath.Abs(oldPath)
	if err != nil {
		return err
	}
	_, err = os.Stat(previous)
	if err == nil {
		return fmt.Errorf("old workspace still exists; project memories are not shared between workspaces")
	}
	if !os.IsNotExist(err) {
		return err
	}
	// Match the registry's resolved path even when the missing workspace
	// was under a junction or a temporary directory with a short name.
	for parent := filepath.Dir(previous); ; parent = filepath.Dir(parent) {
		resolved, resolveErr := filepath.EvalSymlinks(parent)
		if resolveErr == nil {
			relative, relativeErr := filepath.Rel(parent, previous)
			if relativeErr != nil {
				return relativeErr
			}
			previous = filepath.Join(resolved, relative)
			break
		}
		if !os.IsNotExist(resolveErr) || parent == filepath.Dir(parent) {
			return resolveErr
		}
	}
	if runtime.GOOS == "windows" {
		previous = strings.ToLower(previous)
	}
	next, err := canonicalWorkspace(newPath)
	if err != nil {
		return err
	}

	return s.withLock(ctx, func() error {
		state, err := s.read()
		if err != nil {
			return err
		}

		index := -1
		for i, project := range state.Projects {
			if project.Path == previous {
				index = i
				break
			}
		}
		if index < 0 {
			return ErrNotFound
		}

		for _, project := range state.Projects {
			if project.Path == next {
				return fmt.Errorf("destination already has project memory; reconnect cannot merge projects")
			}
		}

		state.Projects[index].Path = next
		return s.write(state)
	})
}
