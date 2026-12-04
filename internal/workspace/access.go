package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Relative accepts both workspace-relative paths and absolute paths inside it.
// Actual containment, including symlinks and junctions, is enforced by os.Root
// at the filesystem operation, never by a check followed by an ordinary open.
func (w *Workspace) Relative(name string) (string, error) {
	if filepath.IsAbs(name) {
		var err error
		name, err = filepath.Rel(w.root, name)
		if err != nil {
			return "", fmt.Errorf("path is outside workspace %q: %w", w.root, err)
		}
	}
	if name == "" {
		name = "."
	}
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("path %q escapes workspace root %q; use a path inside this workspace", name, w.root)
	}
	return filepath.Clean(name), nil
}

// Resolve supplies a display/subprocess path. It does not grant file access:
// callers reading or writing workspace content must use the rooted methods.
func (w *Workspace) Resolve(name string) (string, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return "", err
	}
	return filepath.Join(w.root, rel), nil
}

func (w *Workspace) Close() error {
	err := w.files.Close()
	w.referenceMu.Lock()
	defer w.referenceMu.Unlock()
	for _, reference := range w.references {
		err = errors.Join(err, reference.files.Close())
	}
	for _, reference := range w.sessionReferences {
		err = errors.Join(err, reference.files.Close())
	}
	return err
}

// AddReference grants read-tool access to a directory for this workspace lifetime.
// The caller supplies operator-approved paths before starting work.
func (w *Workspace) AddReference(directory string) error {
	return w.addReference(directory, false)
}

func (w *Workspace) AddSessionReference(directory string) error {
	return w.addReference(directory, true)
}

func (w *Workspace) addReference(directory string, session bool) error {
	if !filepath.IsAbs(directory) {
		return fmt.Errorf("reference directory must be absolute")
	}
	directory = filepath.Clean(directory)
	w.referenceMu.Lock()
	defer w.referenceMu.Unlock()
	for _, roots := range [][]*Workspace{w.references, w.sessionReferences} {
		for _, reference := range roots {
			if reference.root == directory {
				return nil
			}
		}
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return fmt.Errorf("open reference directory: %w", err)
	}
	reference := &Workspace{root: directory, files: root}
	if session {
		w.sessionReferences = append(w.sessionReferences, reference)
	} else {
		w.references = append(w.references, reference)
	}
	return nil
}

func (w *Workspace) ClearSessionReferences() {
	w.referenceMu.Lock()
	defer w.referenceMu.Unlock()
	for _, reference := range w.sessionReferences {
		_ = reference.files.Close()
	}
	w.sessionReferences = nil
}

func (w *Workspace) ReferenceDirectories() []string {
	w.referenceMu.RLock()
	defer w.referenceMu.RUnlock()
	var dirs []string
	for _, roots := range [][]*Workspace{w.references, w.sessionReferences} {
		for _, reference := range roots {
			dirs = append(dirs, reference.root)
		}
	}
	return dirs
}

// ReadScope selects an approved directory for an explicit absolute reference path.
// Only read-only file tools use this method.
func (w *Workspace) ReadScope(name string) *Workspace {
	if _, err := w.Relative(name); err == nil {
		return w
	}
	if filepath.IsAbs(name) {
		w.referenceMu.RLock()
		defer w.referenceMu.RUnlock()
		for _, roots := range [][]*Workspace{w.references, w.sessionReferences} {
			for _, reference := range roots {
				if _, err := reference.Relative(name); err == nil {
					return reference
				}
			}
		}
	}
	return w
}
func (w *Workspace) FS() fs.FS { return w.files.FS() }

func (w *Workspace) Open(name string) (*os.File, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return nil, err
	}
	return w.files.Open(rel)
}
func (w *Workspace) Stat(name string) (os.FileInfo, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return nil, err
	}
	return w.files.Stat(rel)
}

// OpenRoot keeps subsequent operations relative to an already-open directory.
func (w *Workspace) OpenRoot(name string) (*os.Root, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return nil, err
	}
	return w.files.OpenRoot(rel)
}

func (w *Workspace) Lstat(name string) (os.FileInfo, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return nil, err
	}
	return w.files.Lstat(rel)
}
func (w *Workspace) ReadFile(name string) ([]byte, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return nil, err
	}
	return w.files.ReadFile(rel)
}
func (w *Workspace) ReadDir(name string) ([]os.DirEntry, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return nil, err
	}
	return fs.ReadDir(w.files.FS(), filepath.ToSlash(rel))
}
func (w *Workspace) WriteFile(name string, data []byte, mode os.FileMode) error {
	rel, err := w.Relative(name)
	if err != nil {
		return err
	}
	return w.files.WriteFile(rel, data, mode)
}

// CreateExclusive refuses existing files, including symlinks and hard links.
func (w *Workspace) CreateExclusive(name string, mode os.FileMode) (*os.File, error) {
	rel, err := w.Relative(name)
	if err != nil {
		return nil, err
	}
	return w.files.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
}
func (w *Workspace) MkdirAll(name string, mode os.FileMode) error {
	rel, err := w.Relative(name)
	if err != nil {
		return err
	}
	return w.files.MkdirAll(rel, mode)
}

// Mkdir reserves a new directory; unlike MkdirAll it rejects an existing path.
func (w *Workspace) Mkdir(name string, mode os.FileMode) error {
	rel, err := w.Relative(name)
	if err != nil {
		return err
	}
	return w.files.Mkdir(rel, mode)
}
func (w *Workspace) Rename(from, to string) error {
	src, err := w.Relative(from)
	if err != nil {
		return err
	}
	dst, err := w.Relative(to)
	if err != nil {
		return err
	}
	return w.files.Rename(src, dst)
}

// Link creates a second name for a workspace file and refuses an existing destination.
func (w *Workspace) Link(from, to string) error {
	src, err := w.Relative(from)
	if err != nil {
		return err
	}
	dst, err := w.Relative(to)
	if err != nil {
		return err
	}
	return w.files.Link(src, dst)
}

func (w *Workspace) Remove(name string) error {
	rel, err := w.Relative(name)
	if err != nil {
		return err
	}
	return w.files.Remove(rel)
}
