package conversation

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/keshon/gektor/internal/filelock"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/userdirs"
)

// Writer holds the session's exclusive write lease until Close. Readers
// continue to see the last complete snapshot.
type Writer struct {
	path  string
	lease *os.File
}

func OpenWriter(path string) (*Writer, error) {
	if path == "" {
		return &Writer{}, nil
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dir, err := canonicalDirectory(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	path = filepath.Join(dir, filepath.Base(path))
	key := path
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	lockDir := userdirs.Sub("session-locks")
	if !filepath.IsAbs(lockDir) {
		return nil, fmt.Errorf("session write lock requires a home directory")
	}
	err = os.MkdirAll(lockDir, 0700)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(key))
	lease, err := filelock.Try(filepath.Join(lockDir, fmt.Sprintf("%x.lock", digest)))
	if errors.Is(err, filelock.ErrLocked) {
		return nil, fmt.Errorf("session is already being written: %w", err)
	}
	if err != nil {
		return nil, err
	}
	return &Writer{path: path, lease: lease}, nil
}

// A new session can be locked before its directory exists.
func canonicalDirectory(dir string) (string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	parent := filepath.Dir(dir)
	if !os.IsNotExist(err) || parent == dir {
		return resolved, err
	}
	resolved, err = canonicalDirectory(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(dir)), nil
}

func (w *Writer) Close() error {
	if w.lease == nil {
		return nil
	}
	err := w.lease.Close()
	w.lease = nil
	return err
}

func (w *Writer) Load() (Snapshot, error) { return Load(w.path) }

// Update reads the latest snapshot under the same lease used by checkpoints.
func Update(path string, edit func(*Snapshot) error) error {
	w, err := OpenWriter(path)
	if err != nil {
		return err
	}
	defer w.Close()

	s, err := w.Load()
	if err != nil {
		return err
	}
	err = edit(&s)
	if err != nil {
		return err
	}
	return w.Save(s)
}

// SnapshotFile is the snapshot filename inside a session directory.
const SnapshotFile = "state.json"

// Load reads a snapshot from a file or a session directory.
func Load(path string) (Snapshot, error) {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		path = filepath.Join(path, SnapshotFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, err
	}
	return Decode(data)
}

// Decode validates one versioned conversation snapshot.
func Decode(data []byte) (Snapshot, error) {
	var s Snapshot

	if err := json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	if s.Version != 1 || s.ContextStart < 0 || s.ContextStart > len(s.History) || (s.ContextStart > 0 && (s.ContextStart < 2 || s.Summary == "")) {
		return Snapshot{}, fmt.Errorf("invalid conversation snapshot")
	}
	for _, run := range s.Runs {
		if run.Start < 1 || run.End < run.Start || run.End > len(s.History) {
			return s, fmt.Errorf("invalid archived run range")
		}
	}
	if err := s.validateInspection(); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}

// Save replaces the snapshot only after the complete candidate is written.
func (s Snapshot) Save(path string) error {
	w, err := OpenWriter(path)
	if err != nil {
		return err
	}
	defer w.Close()
	return w.Save(s)
}

func (w *Writer) Save(s Snapshot) error {
	path := w.path
	if path == "" {
		return nil
	}
	if w.lease == nil {
		return fmt.Errorf("session writer is closed")
	}
	err := os.MkdirAll(filepath.Dir(path), 0755)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// WriteSnapshot starts or explicitly replaces a complete conversation.
func WriteSnapshot(path string, history []llm.Message) error { return New(history).Save(path) }

// ReadHistory returns the complete archive for display, search and export.
func ReadHistory(path string) ([]llm.Message, error) {
	s, err := Load(path)
	return s.History, err
}

// ReadContext returns the model projection for continuation and budgeting.
func ReadContext(path string) ([]llm.Message, error) {
	s, err := Load(path)
	if err != nil {
		return nil, err
	}
	return s.Context(), nil
}
