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
func manageProfiles(path, startup string) error {
	var q struct {
		Action, Path string
		Source, Name string
		Sections     map[string]map[string]string
		Network      *config.Network
	}
	if err := json.NewDecoder(os.Stdin).Decode(&q); err != nil {
		return err
	}
	prefs, err := config.LoadPreferences(path)
	if err != nil {
		return err
	}
	paths := config.LaunchProfilePaths(path)
	if startup != "" && !slices.Contains(paths, startup) {
		paths = append(paths, startup)
	}
	load := func(file string) (config.Profile, error) {
		if startup != "" && file == startup {
			return config.Load(file)
		}
		return config.LoadLaunchProfile(file, path)
	}
	if q.Path != "" && !slices.Contains(paths, q.Path) {
		return fmt.Errorf("unknown launch profile")
	}
	switch q.Action {
	case "validate":
		if q.Path == "" {
			return fmt.Errorf("profile path required")
		}
		if _, err := load(q.Path); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(true)
	case "list", "":
	case "save":
		if q.Sections == nil {
			return fmt.Errorf("profile sections required")
		}
		if q.Network != nil {
			if err := q.Network.Validate(); err != nil {
				return err
			}
		}
		source := q.Path
		if source == "" {
			source = q.Source
			if source != "" && !slices.Contains(paths, source) {
				return fmt.Errorf("unknown source profile")
			}
		}
		profile := config.DefaultProfile()
		if source != "" {
			profile, err = load(source)
			if err != nil {
				return err
			}
		}
		profile.Name = q.Name
		if err := config.ApplySections(&profile, q.Sections); err != nil {
			return err
		}
		if q.Path == "" {
			q.Path, err = config.CreateNamedLaunchProfile(path, q.Name, profile)
		} else {
			err = config.UpdateNamedLaunchProfile(path, q.Path, profile)
		}
		if err != nil {
			return err
		}
		if q.Network != nil && prefs.Network != *q.Network {
			prefs.Network = *q.Network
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
	if q.Action == "save" && !slices.Contains(paths, q.Path) {
		paths = append(paths, q.Path)
	}
	for _, file := range paths {
		profile, err := load(file)
		if err != nil {
			if file == q.Path && q.Action != "delete" {
				return err
			}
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
	for i := range rows {
		provider := &rows[i].Profile.Provider
		provider.KeyMode, provider.APIKeyEnv = provider.AuthenticationFields()
	}
	var catalog []map[string]any
	for _, kind := range providers.Kinds() {
		descriptor, err := providers.Lookup(kind)
		if err != nil {
			return err
		}
		catalog = append(catalog, map[string]any{"kind": kind, "account": descriptor.Auth == providers.ChatGPTAccount, "sampling": descriptor.Sampling, "reasoning": descriptor.Reasoning, "samplers": kind == "llama"})
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"providers": catalog, "rows": rows, "active": active, "network": prefs.Network, "path": rows[active].Path})
}
