package conversation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RemoveSession is called only with a validated session directory.
func RemoveSession(directory string) error {
	writer, err := OpenWriter(filepath.Join(directory, SnapshotFile))
	if err != nil {
		return err
	}
	defer writer.Close()
	return os.RemoveAll(directory)
}

const sessionPinFile = "pinned"

func SessionPinned(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, sessionPinFile))
	return err == nil && info.Mode().IsRegular()
}

func SetSessionPinned(dir string, pinned bool) error {
	if SessionPinned(dir) == pinned {
		return nil
	}
	marker := filepath.Join(dir, sessionPinFile)
	if !pinned {
		return os.Remove(marker)
	}
	file, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	return file.Close()
}

// MigrateTasks moves complete legacy session directories without rewriting archives.
// The caller runs this explicitly after closing older clients.
func MigrateTasks(tasks, sessions string) error {
	entries, err := os.ReadDir(tasks)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(sessions, 0700); err != nil {
		return err
	}
	var failures []error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(tasks, entry.Name())
		path := filepath.Join(dir, SnapshotFile)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if err := moveSession(dir, filepath.Join(sessions, entry.Name())); err != nil {
			failures = append(failures, fmt.Errorf("migrate %s: %w", entry.Name(), err))
		}
	}
	return errors.Join(failures...)
}

func moveSession(from, to string) error {
	writer, err := OpenWriter(filepath.Join(from, SnapshotFile))
	if err != nil {
		return err
	}
	defer writer.Close()
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("destination exists: %s", to)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}
