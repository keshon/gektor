package config

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

func (p Profile) LaunchLabel(path string) string {
	if p.Name != "" && path != "" && !IsAutomaticLaunchProfile(path) {
		return p.Name
	}
	return LaunchProfileLabel(path)
}

func CreateNamedLaunchProfile(preferences, name string, p Profile) (string, error) {
	name, err := availableProfileName(preferences, name, "")
	if err != nil {
		return "", err
	}
	p.Name, p.EditedFrom = name, ""
	path := filepath.Join(CustomLaunchProfileDirectory(preferences), "profile-"+strings.ToLower(rand.Text())+".json")
	err = SaveCopy(p, path)
	if err != nil {
		return "", err
	}
	return path, nil
}

// UpdateNamedLaunchProfile replaces settings and an optional new name atomically.
// An empty name keeps the existing name.
func UpdateNamedLaunchProfile(preferences, path string, p Profile) error {
	current, err := editableLaunchProfile(preferences, path)
	if err != nil {
		return err
	}
	p.EditedFrom = ""
	if p.Name == "" || p.Name == current.Name {
		p.Name = current.Name
		return replaceLaunchProfile(path, p)
	}
	return saveNamed(preferences, path, p.Name, p)
}

func RenameNamedLaunchProfile(preferences, path, name string) error {
	p, err := editableLaunchProfile(preferences, path)
	if err != nil {
		return err
	}
	return saveNamed(preferences, path, name, p)
}

func saveNamed(preferences, path, name string, p Profile) error {
	var err error
	p.Name, err = availableProfileName(preferences, name, path)
	if err != nil {
		return err
	}
	return replaceLaunchProfile(path, p)
}

func DeleteNamedLaunchProfile(preferences, path string) error {
	_, err := editableLaunchProfile(preferences, path)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

func editableLaunchProfile(preferences, path string) (Profile, error) {
	if !NamedLaunchProfile(path, preferences) || !ManagedLaunchProfile(path, preferences) {
		return Profile{}, fmt.Errorf("select a saved, editable launch profile")
	}
	entry, err := os.Lstat(path)
	if err != nil {
		return Profile{}, err
	}
	if !entry.Mode().IsRegular() {
		return Profile{}, fmt.Errorf("launch profile is not a regular file")
	}
	return Load(path)
}

func availableProfileName(preferences, name, except string) (string, error) {
	if preferences == "" {
		return "", fmt.Errorf("launch profile storage is unavailable")
	}
	name = strings.TrimSpace(name)
	err := validateLaunchProfileName(name)
	if err != nil {
		return "", err
	}
	for _, path := range LaunchProfilePaths(preferences) {
		if path == except || !NamedLaunchProfile(path, preferences) {
			continue
		}
		p, err := LoadLaunchProfile(path, preferences)
		if err == nil && strings.EqualFold(p.LaunchLabel(path), name) {
			return "", fmt.Errorf("a profile named %q already exists", name)
		}
	}
	return name, nil
}

func validateLaunchProfileName(name string) error {
	if name == "" || len([]rune(name)) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.ContainsAny(name, `/\:<>"|?*`) {
		return fmt.Errorf("enter a profile name of up to 80 characters without filename separators or controls")
	}
	return nil
}

func replaceLaunchProfile(path string, p Profile) error {
	temporary := filepath.Join(filepath.Dir(path), ".profile-"+strings.ToLower(rand.Text())+".json")
	err := SaveCopy(p, temporary)
	if err != nil {
		return err
	}
	defer os.Remove(temporary) // best-effort cleanup if replacement fails
	return os.Rename(temporary, path)
}
