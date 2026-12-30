package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/providers"
)

// manageProfiles keeps profile validation and managed paths in the CLI.
func manageProfiles(path string) error {
	var q struct {
		Action, Path string
		Profile      config.Profile
		Network      config.Network
	}
	if err := json.NewDecoder(os.Stdin).Decode(&q); err != nil {
		return err
	}
	prefs, err := config.LoadPreferences(path)
	if err != nil {
		return err
	}
	paths := config.LaunchProfilePaths(path)
	if q.Path != "" && !slices.Contains(paths, q.Path) {
		return fmt.Errorf("unknown launch profile")
	}
	switch q.Action {
	case "list", "":
	case "save":
		if err := q.Network.Validate(); err != nil {
			return err
		}
		if err := q.Profile.Validate(); err != nil {
			return err
		}
		if q.Path == "" {
			q.Path, err = config.CreateNamedLaunchProfile(path, q.Profile.Name, q.Profile)
		} else {
			old, loadErr := config.LoadLaunchProfile(q.Path, path)
			if loadErr != nil {
				return loadErr
			}
			if old.Name != q.Profile.Name {
				err = config.RenameNamedLaunchProfile(path, q.Path, q.Profile.Name)
			}
			if err == nil {
				err = config.UpdateNamedLaunchProfile(path, q.Path, q.Profile)
			}
		}
		if err != nil {
			return err
		}
		if prefs.Network != q.Network {
			prefs.Network = q.Network
			if err := config.SavePreferences(path, prefs); err != nil {
				return err
			}
		}
	case "activate":
	case "delete":
		if prefs.ProfilePath == q.Path {
			return fmt.Errorf("activate another profile first")
		}
		if err := config.DeleteNamedLaunchProfile(path, q.Path); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown profile operation")
	}

	type choice struct {
		Path     string
		Profile  config.Profile
		Editable bool
	}
	base := config.DefaultProfile()
	base.Name = "Follow default"
	rows := []choice{{Profile: base}}
	active := 0
	for _, file := range config.LaunchProfilePaths(path) {
		profile, err := config.LoadLaunchProfile(file, path)
		if err != nil {
			continue
		}
		if file == q.Path {
			active = len(rows)
		}
		if profile.Name == "" {
			profile.Name = config.LaunchProfileLabel(file)
		}
		rows = append(rows, choice{file, profile, config.NamedLaunchProfile(file, path) && config.ManagedLaunchProfile(file, path)})
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"providers": providers.Kinds(), "rows": rows, "active": active, "network": prefs.Network, "path": rows[active].Path})
}
