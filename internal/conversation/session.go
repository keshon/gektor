package conversation

import (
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
