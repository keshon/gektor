package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type pathTool struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func pathTools(ctx context.Context, root, filter string) ([]pathTool, []string, error) {
	entries := []pathTool{}
	warnings := []string{}
	seen := map[string]bool{}
	extensions := strings.Split(strings.ToLower(os.Getenv("PATHEXT")), ";")
	filter = strings.ToLower(filter)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		dir = strings.Trim(dir, `"`)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", dir, err))
			continue
		}
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			if !strings.Contains(strings.ToLower(f.Name()), filter) {
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			full := filepath.Join(dir, f.Name())
			if info.Mode()&os.ModeSymlink != 0 {
				info, err = os.Stat(full)
				if err != nil {
					continue
				}
			}
			if !info.Mode().IsRegular() {
				continue
			}
			executable := info.Mode().Perm()&0111 != 0
			key := full
			if runtime.GOOS == "windows" {
				key = strings.ToLower(full)
				executable = false
				for _, ext := range extensions {
					if ext != "" && strings.EqualFold(filepath.Ext(full), ext) {
						executable = true
						break
					}
				}
			}
			if executable && !seen[key] {
				entries = append(entries, pathTool{f.Name(), full})
				seen[key] = true
			}
		}
	}
	// Stable paging; retain different paths for shadowed executable names.
	sort.SliceStable(entries, func(i, j int) bool { return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name) })
	return entries, warnings, nil
}
