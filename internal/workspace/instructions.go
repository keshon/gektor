package workspace

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (w *Workspace) loadInstructions() error {
	var dirs []string
	for dir := w.root; ; dir = filepath.Dir(dir) {
		dirs = append(dirs, dir)
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		path := filepath.Join(dirs[i], "AGENTS.md")
		var f *os.File
		var err error
		if dirs[i] == w.root {
			f, err = w.Open("AGENTS.md")
		} else {
			f, err = os.Open(path)
		}
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
		f.Close()
		if err != nil {
			return err
		}
		if len(data) > 64*1024 {
			return fmt.Errorf("instructions exceed 64 KiB: %s", path)
		}
		w.instructions += "\n\nProject instructions (" + path + "):\n" + string(data)
	}
	return nil
}

// ScopedInstructions loads only descendant AGENTS.md files on the target's
// directory chain. Every block names its scope; root rules are already loaded.
func (w *Workspace) ScopedInstructions(rel string) (string, error) {
	full, err := w.Resolve(rel)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(full)
	if info, err := w.Stat(full); err == nil && info.IsDir() {
		dir = full
	}
	var dirs []string
	for dir != w.root && strings.HasPrefix(dir, w.root+string(filepath.Separator)) {
		dirs = append(dirs, dir)
		dir = filepath.Dir(dir)
	}
	var b strings.Builder
	for i := len(dirs) - 1; i >= 0; i-- {
		path := filepath.Join(dirs[i], "AGENTS.md")
		f, err := w.Open(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		data, err := io.ReadAll(io.LimitReader(f, 64*1024+1))
		f.Close()
		if err != nil {
			return "", err
		}
		if len(data) > 64*1024 || b.Len()+len(data) > 64*1024 {
			return "", fmt.Errorf("scoped instructions exceed 64 KiB: %s", path)
		}
		scope, _ := filepath.Rel(w.root, dirs[i])
		fmt.Fprintf(&b, "Instructions for %s/ and its descendants only (%s):\n%s\n", filepath.ToSlash(scope), filepath.ToSlash(filepath.Join(scope, "AGENTS.md")), data)
	}
	return b.String(), nil
}

// Instructions returns ancestor and root AGENTS.md files, outermost first.
func (w *Workspace) Instructions() string {
	if w == nil {
		return ""
	}
	return w.instructions
}

func (w *Workspace) InstructionSections() (project, skills string) {
	if w == nil {
		return "", ""
	}
	// Rebuild only routing metadata when constructing a task. Approved or retired
	// skills must be visible without reopening the workspace; guides stay lazy.
	project = strings.TrimSuffix(w.instructions, w.skillMetadata)
	if dirs := w.ReferenceDirectories(); len(dirs) > 0 {
		project += "\nRead-only references for list_files and read_file (use absolute paths):"
		for _, directory := range dirs {
			project += fmt.Sprintf("\n- %q", directory)
		}
	}
	return project, w.skillCatalog()
}
