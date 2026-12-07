package main

import (
	"fmt"
	"path/filepath"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/tui"
)

func resolveSavedLaunchProfile(options *launchOptions, launch launchRequest) (*config.Profile, bool, error) {
	if options.resume == "" || options.checkProfile {
		return launch.profile, launch.sessionProfile, nil
	}
	snapshot, err := conversation.Load(options.resume)
	if err != nil {
		return nil, false, fmt.Errorf("resume: %w", err)
	}
	if options.explicitFlags["profile"] {
		return launch.profile, true, nil
	}
	if snapshot.LaunchProfile == "" {
		return launch.profile, false, nil
	}
	path := snapshot.LaunchProfile
	profile, err := config.LoadLaunchProfile(path, launch.preferencePath)
	if err != nil {
		return nil, false, fmt.Errorf("resume: %w; use -profile to override this launch", err)
	}
	options.profilePath = path
	return &profile, true, nil
}

func prepareRelaunch(path string, previous resolvedLaunch, change *tui.ModeChange) (launchRequest, error) {
	prefs := change.Preferences
	scoped := change.UseSessionProfile || previous.sessionProfile
	persisted := prefs
	if change.UseDefaultProfile || (scoped && !change.SkipPreferencesSave) {
		defaults, err := config.LoadPreferences(path)
		if err != nil {
			return launchRequest{}, err
		}
		persisted.ProfilePath, persisted.Profile = defaults.ProfilePath, defaults.Profile
		if change.UseDefaultProfile {
			prefs.ProfilePath, prefs.Profile = defaults.ProfilePath, defaults.Profile
			if prefs.ProfilePath == "" && prefs.Profile == nil {
				profile := config.DefaultProfile()
				prefs.Profile = &profile
			}
			scoped = false
		}
	}
	if !change.SkipPreferencesSave {
		if config.LaunchProfileReference(persisted.ProfilePath, path) {
			persisted.Profile = nil
		}
		err := config.SavePreferences(path, persisted)
		if err != nil {
			return launchRequest{}, err
		}
	}
	next := relaunchOptions(previous.launchOptions, prefs, change.KeepAct)
	if change.UseDefaultProfile || prefs.ProfilePath != previous.profilePath {
		next.apiKey = "" // Direct credentials belong to the previous launch, not the selected profile.
	}
	next.task = change.NewTask
	if change.UseDefaultProfile && config.LaunchProfileReference(prefs.ProfilePath, path) {
		prefs.Profile = nil // resolve the current preset, not the old preference snapshot
	}
	return launchRequest{
		options: &next, preferences: prefs, preferencePath: path, profile: prefs.Profile,
		history: change.History, matchMessage: change.MatchMessage, draft: change.Draft,
		images: change.Images, taskImages: change.NewTaskImages, drafts: change.Drafts,
		directory: change.Directory, reassignWorkspace: change.ReassignWorkspace, common: true,
		sessionProfile: scoped, attachProfile: change.AttachProfile, detachProfile: change.DetachProfile,
	}, nil
}

func launchProfileAttachment(o resolvedLaunch, preferencePath string) string {
	if o.profilePath == "" || (o.resume != "" && o.explicitFlags["profile"]) {
		return ""
	}
	for _, name := range profileOverrideFlags {
		if o.explicitFlags[name] {
			return ""
		}
	}
	path, err := filepath.Abs(o.profilePath)
	if err != nil || !config.ManagedLaunchProfile(path, preferencePath) {
		return ""
	}
	return path
}

func attachLaunchProfile(directory, profile string) error {
	if profile == "" {
		return fmt.Errorf("cannot attach a launch profile outside the profile directories")
	}
	return saveLaunchProfileAttachment(directory, profile)
}

func saveLaunchProfileAttachment(directory, profile string) error {
	path := filepath.Join(directory, conversation.SnapshotFile)
	snapshot, err := conversation.Load(path)
	if err != nil {
		return fmt.Errorf("reading session profile attachment: %w", err)
	}
	snapshot.LaunchProfile = profile
	err = snapshot.Save(path)
	if err != nil {
		return fmt.Errorf("saving session profile attachment: %w", err)
	}
	return nil
}
