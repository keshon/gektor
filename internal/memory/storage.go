package memory

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/keshon/gektor/internal/filelock"
)

const (
	storeFile    = "memory.json"
	storeVersion = 1
)

// Store owns one memory file and keeps no open handle. Methods are safe for concurrent use.
type Store struct {
	directory string
	path      string
}

// The file is a readable snapshot rather than a database. Projects are kept
// separately so entries can follow a project when its workspace moves.
type storeState struct {
	Version  int             `json:"version"`
	Projects []projectRecord `json:"projects,omitempty"`
	Entries  []entryRecord   `json:"entries,omitempty"`
}

type projectRecord struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type entryRecord struct {
	ID            string    `json:"id"`
	Scope         Scope     `json:"scope"`
	ProjectID     string    `json:"project_id,omitempty"`
	Text          string    `json:"text"`
	SourceSession string    `json:"source_session,omitempty"`
	SourceMessage string    `json:"source_message,omitempty"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
	Revision      int64     `json:"revision"`
}

func Open(directory string) (*Store, error) {
	if !filepath.IsAbs(directory) {
		return nil, fmt.Errorf("memory directory must be absolute")
	}

	err := os.MkdirAll(directory, 0700)
	if err != nil {
		return nil, err
	}

	store := &Store{directory: directory, path: filepath.Join(directory, storeFile)}
	err = store.withLock(context.Background(), func() error {
		_, err := os.Stat(store.path)
		if err == nil {
			_, err = store.read()
			return err
		}
		if !os.IsNotExist(err) {
			return err
		}

		return store.write(storeState{Version: storeVersion})
	})
	if err != nil {
		return nil, err
	}

	return store, nil
}

// OpenExisting returns nil when no memory file exists and never creates a directory.
func OpenExisting(directory string) (*Store, error) {
	if !filepath.IsAbs(directory) {
		return nil, fmt.Errorf("memory directory must be absolute")
	}

	store := &Store{directory: directory, path: filepath.Join(directory, storeFile)}
	_, err := os.Stat(store.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	_, err = store.read()
	if err != nil {
		return nil, err
	}

	return store, nil
}

func (s *Store) withLock(ctx context.Context, fn func() error) error {
	return filelock.With(ctx, s.directory, fn)
}

func (s *Store) read() (storeState, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return storeState{}, err
	}

	var state storeState
	err = json.Unmarshal(data, &state)
	if err != nil {
		return storeState{}, fmt.Errorf("read memory store: %w", err)
	}

	err = state.validate()
	if err != nil {
		return storeState{}, fmt.Errorf("read memory store: %w", err)
	}

	return state, nil
}

func (s *Store) write(state storeState) error {
	state.Version = storeVersion
	err := state.validate()
	if err != nil {
		return err
	}
	state.sort()

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	file, err := os.CreateTemp(s.directory, ".memory-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	// Rename consumes the temporary path on success; failed-save cleanup is best effort.
	defer os.Remove(temporary)

	_, err = file.Write(data)
	if err != nil {
		_ = file.Close()
		return err
	}

	err = file.Sync()
	if err != nil {
		_ = file.Close()
		return err
	}

	err = file.Close()
	if err != nil {
		return err
	}

	return os.Rename(temporary, s.path)
}

func (s storeState) validate() error {
	if s.Version != storeVersion {
		return fmt.Errorf("unsupported memory store version %d", s.Version)
	}

	projects := make(map[string]string, len(s.Projects))
	paths := make(map[string]bool, len(s.Projects))
	for _, project := range s.Projects {
		if project.ID == "" || project.Path == "" {
			return fmt.Errorf("project record requires an id and path")
		}
		if _, exists := projects[project.ID]; exists {
			return fmt.Errorf("duplicate project id")
		}
		if paths[project.Path] {
			return fmt.Errorf("duplicate project path")
		}

		projects[project.ID] = project.Path
		paths[project.Path] = true
	}

	// Existing stores can contain longer entries from the previous write limit.
	const maxStoredTextRunes = 2000
	ids := make(map[string]bool, len(s.Entries))
	active := make(map[string]bool, len(s.Entries))
	for _, entry := range s.Entries {
		if entry.ID == "" || ids[entry.ID] {
			return fmt.Errorf("duplicate or empty memory id")
		}
		ids[entry.ID] = true

		if entry.Scope != User && entry.Scope != Project {
			return fmt.Errorf("invalid memory scope %q", entry.Scope)
		}
		if entry.Text == "" || !utf8.ValidString(entry.Text) || utf8.RuneCountInString(entry.Text) > maxStoredTextRunes || strings.ContainsRune(entry.Text, 0) {
			return fmt.Errorf("invalid memory text")
		}
		if entry.Created.IsZero() || entry.Updated.IsZero() || entry.Revision < 1 {
			return fmt.Errorf("invalid memory timestamps or revision")
		}

		if entry.Scope == User {
			if entry.ProjectID != "" {
				return fmt.Errorf("user memory has a project")
			}
		} else {
			if entry.ProjectID == "" {
				return fmt.Errorf("project memory has no project")
			}
			if _, exists := projects[entry.ProjectID]; !exists {
				return fmt.Errorf("memory references an unknown project")
			}
		}

		key := string(entry.Scope) + "\x00" + entry.ProjectID + "\x00" + entry.Text
		if active[key] {
			return fmt.Errorf("duplicate active memory")
		}
		active[key] = true
	}

	return nil
}

func (s *storeState) sort() {
	sort.Slice(s.Projects, func(i, j int) bool {
		return s.Projects[i].Path < s.Projects[j].Path
	})
	sort.Slice(s.Entries, func(i, j int) bool {
		left, right := s.Entries[i], s.Entries[j]
		if left.Scope != right.Scope {
			return left.Scope == User
		}
		if !left.Created.Equal(right.Created) {
			return left.Created.Before(right.Created)
		}

		return left.ID < right.ID
	})
}

func (s *storeState) projectID(path string, scope Scope) string {
	if scope == User {
		return ""
	}

	for _, project := range s.Projects {
		if project.Path == path {
			return project.ID
		}
	}

	id := rand.Text()
	s.Projects = append(s.Projects, projectRecord{ID: id, Path: path})

	return id
}

func (s storeState) projectPaths() map[string]string {
	paths := make(map[string]string, len(s.Projects))
	for _, project := range s.Projects {
		paths[project.ID] = project.Path
	}

	return paths
}

func (s storeState) visibleEntry(path, id string) (int, error) {
	projects := s.projectPaths()
	for i, entry := range s.Entries {
		if entry.ID != id {
			continue
		}
		if entry.Scope == User {
			return i, nil
		}
		if path != "" && projects[entry.ProjectID] == path {
			return i, nil
		}

		return -1, ErrNotFound
	}

	return -1, ErrNotFound
}

func entryFrom(record entryRecord, projects map[string]string) Entry {
	entry := Entry{
		ID:            record.ID,
		Scope:         record.Scope,
		Text:          record.Text,
		ProjectID:     record.ProjectID,
		SourceSession: record.SourceSession,
		SourceMessage: record.SourceMessage,
		Created:       record.Created,
		Updated:       record.Updated,
		Revision:      record.Revision,
	}
	if record.ProjectID != "" {
		entry.ProjectPath = projects[record.ProjectID]
	}

	return entry
}
