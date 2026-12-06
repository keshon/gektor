package config

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// LaunchProfilePaths lists the installed and user-managed launch profile files.
func LaunchProfilePaths(preferencePath string) []string {
	var paths []string
	for _, root := range launchProfileRoots(preferencePath) {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() && !strings.HasPrefix(entry.Name(), ".") && strings.EqualFold(filepath.Ext(path), ".json") {
				paths = append(paths, path)
			}
			return nil // a missing or inaccessible directory contributes no choices
		})
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// LaunchProfileLabel hides automatically saved settings filenames.
func LaunchProfileLabel(path string) string {
	if path == "" {
		return "Session setup"
	}
	name := filepath.Base(path)
	name = strings.TrimSuffix(name, filepath.Ext(name))
	if IsAutomaticLaunchProfile(path) {
		return "Session setup"
	}
	return name
}

func IsAutomaticLaunchProfile(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	id, prefixed := strings.CutPrefix(strings.TrimSuffix(name, ".json"), "custom-")
	return prefixed && len(id) == 26 && strings.IndexFunc(id, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '2' || r > '7')
	}) == -1
}

func NamedLaunchProfile(path, preferencePath string) bool {
	if preferencePath == "" || !strings.EqualFold(filepath.Ext(path), ".json") {
		return false
	}
	root := CustomLaunchProfileDirectory(preferencePath)
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && filepath.IsLocal(rel) && !IsAutomaticLaunchProfile(path)
}

// LaunchProfileReference identifies a managed path even if its file is missing.
func LaunchProfileReference(path, preferencePath string) bool {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".json") {
		return false
	}
	for _, root := range launchProfileRoots(preferencePath) {
		rel, err := filepath.Rel(root, path)
		if err == nil && rel != "." && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// ManagedLaunchProfile checks a reference from a session before using it to open a backend.
// Sessions cannot load profile files outside the local profile directories.
func ManagedLaunchProfile(path, preferencePath string) bool {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".json") {
		return false
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, root := range launchProfileRoots(preferencePath) {
		original, err := filepath.Rel(root, path)
		if err != nil || !filepath.IsLocal(original) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(root)
		if err == nil {
			rel, err := filepath.Rel(resolved, target)
			if err == nil && rel != "." && filepath.IsLocal(rel) {
				return true
			}
		}
	}
	return false
}

func LoadLaunchProfile(path, preferencePath string) (Profile, error) {
	if !ManagedLaunchProfile(path, preferencePath) {
		return Profile{}, fmt.Errorf("launch profile %q is missing or outside the profile directories", filepath.Base(path))
	}
	return Load(path)
}

func launchProfileRoots(preferencePath string) []string {
	var roots []string
	exe, err := os.Executable()
	if err == nil {
		roots = append(roots, filepath.Join(filepath.Dir(exe), "profiles"))
	}
	if preferencePath != "" {
		roots = append(roots, CustomLaunchProfileDirectory(preferencePath))
	}
	return roots
}

// CustomLaunchProfileDirectory is the writable profile directory for this installation.
func CustomLaunchProfileDirectory(preferencePath string) string {
	root := filepath.Dir(preferencePath)
	if filepath.Base(root) == "var" {
		root = filepath.Dir(root)
	}
	return filepath.Join(root, "profiles", "custom")
}
