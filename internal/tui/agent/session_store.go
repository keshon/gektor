package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/keshon/gektor/internal/conversation"
)

// removeSavedSession is called only with a validated session directory.
func removeSavedSession(directory string) error {
	writer, err := conversation.OpenWriter(filepath.Join(directory, conversation.SnapshotFile))
	if err != nil {
		return err
	}
	defer writer.Close()
	return os.RemoveAll(directory)
}

// renameSavedSession persists a title and returns its display value. An empty
// title removes the override and falls back to history, then the directory ID.
func renameSavedSession(directory, id, title string) (string, error) {
	name := conversation.TitleLine(title)
	display := name
	if display == "" {
		history, err := conversation.ReadHistory(filepath.Join(directory, conversation.SnapshotFile))
		if err == nil {
			display = conversation.TitleFor(history)
		}

		// An unreadable history still permits clearing its stored title.
		if display == "" {
			display = id
		}
	}

	err := conversation.WriteSessionTitle(directory, name)
	if err != nil {
		return "", err
	}

	return display, nil
}

// reassignSessionWorkspace checks the workspace captured at confirmation before
// updating the snapshot. False with no error means that assignment became stale.
func reassignSessionWorkspace(assignment sessionAssignment) (bool, error) {
	path := filepath.Join(assignment.directory, conversation.SnapshotFile)
	writer, err := conversation.OpenWriter(path)
	if err != nil {
		return false, err
	}
	defer writer.Close()

	snapshot, err := writer.Load()
	if err != nil {
		return false, err
	}

	if snapshot.Workspace != assignment.previous {
		return false, nil
	}

	snapshot.Workspace = assignment.workspace
	_, err = snapshot.ResolveWorkspace()
	if err != nil {
		return false, err
	}

	err = writer.Save(snapshot)

	return err == nil, err
}

// sessionDeleteTarget resolves both paths before checking direct membership in
// the library. The caller may remove only the returned absolute directory.
func sessionDeleteTarget(root, directory string) (string, bool) {
	target, err := filepath.Abs(directory)
	if err != nil {
		return "", false
	}

	library, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}

	parent := filepath.Dir(target)
	if parent != library && (runtime.GOOS != "windows" || !strings.EqualFold(parent, library)) {
		return "", false
	}

	return target, true
}
