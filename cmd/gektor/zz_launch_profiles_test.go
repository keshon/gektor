package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/tui"
)

func TestSessionProfileRelaunchDoesNotRewritePreferences(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "application.json")
	const original = `{"version":1}` + "\n\n"
	err := os.WriteFile(path, []byte(original), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	profile := config.DefaultProfile()
	change := &tui.ModeChange{
		Preferences:         config.Preferences{Version: 1, Workspace: root, Profile: &profile},
		UseSessionProfile:   true,
		SkipPreferencesSave: true,
	}

	next, err := prepareRelaunch(path, resolvedLaunch{}, change)
	if err != nil || !next.sessionProfile || next.profile != &profile {
		t.Fatal("session launch was not prepared", err)
	}
	saved, err := os.ReadFile(path)
	if err != nil || string(saved) != original {
		t.Fatalf("preferences were rewritten: %q (%v)", saved, err)
	}
}

func TestSessionLaunchProfileDoesNotReplaceDefault(t *testing.T) {
	root := t.TempDir()
	preferences := filepath.Join(root, "application.json")
	profiles := filepath.Join(root, "profiles", "custom")
	coding, local := filepath.Join(profiles, "Coding.json"), filepath.Join(profiles, "Local.json")
	p := config.DefaultProfile()
	p.Provider.Model = "coding-model"
	err := config.SaveCopy(p, coding)
	if err != nil {
		t.Fatal(err)
	}
	p.Provider.Model = "local-model"
	err = config.SaveCopy(p, local)
	if err != nil {
		t.Fatal(err)
	}
	defaults := config.Preferences{Version: 1, Workspace: root, ProfilePath: coding}
	err = config.SavePreferences(preferences, defaults)
	if err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(root, "session")
	state := filepath.Join(session, conversation.SnapshotFile)
	snapshot := conversation.New([]llm.Message{{Role: llm.RoleUser, Content: "task"}})
	snapshot.Workspace, snapshot.LaunchProfile = root, coding
	err = snapshot.Save(state)
	if err != nil {
		t.Fatal(err)
	}

	opts, err := parseLaunchOptions([]string{"-resume", state})
	if err != nil {
		t.Fatal(err)
	}
	initial := initialTUILaunch(opts, defaults, preferences)
	previous, err := resolveLaunch(initial)
	if err != nil || previous.model != "coding-model" {
		t.Fatal(previous.model, err)
	}
	change := &tui.ModeChange{Preferences: defaults, UseSessionProfile: true, AttachProfile: true}
	change.Directory = session
	change.Preferences.ProfilePath, change.Preferences.Profile = local, &p
	next, err := prepareRelaunch(preferences, previous, change)
	if err != nil || !next.attachProfile || !next.sessionProfile {
		t.Fatal("switch did not prepare a scoped attachment", err)
	}
	err = attachLaunchProfile(next.directory, next.preferences.ProfilePath)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := resolveLaunch(initial)
	if err != nil || reopened.model != "local-model" || !reopened.sessionProfile {
		t.Fatal(reopened.model, err)
	}
	persisted, err := config.LoadPreferences(preferences)
	if err != nil || persisted.ProfilePath != coding {
		t.Fatal("session switch changed the new-session default", persisted.ProfilePath, err)
	}
	fresh, err := prepareRelaunch(preferences, reopened, &tui.ModeChange{Preferences: next.preferences, UseDefaultProfile: true})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveLaunch(fresh)
	if err != nil || resolved.model != "coding-model" || resolved.sessionProfile || fresh.directory != "" {
		t.Fatal("new session did not return to the default", resolved.model, err)
	}

	override, err := parseLaunchOptions([]string{"-resume", state, "-profile", coding})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = resolveLaunch(initialTUILaunch(override, persisted, preferences))
	if err != nil || resolved.model != "coding-model" {
		t.Fatal("explicit override was not honored", resolved.model, err)
	}
	saved, err := conversation.Load(state)
	if err != nil || saved.LaunchProfile != local || len(saved.History) != 1 || saved.History[0].Content != "task" {
		t.Fatal("override changed the session attachment or transcript", saved, err)
	}
	err = os.Remove(local)
	if err != nil {
		t.Fatal(err)
	}
	_, err = resolveLaunch(initial)
	if err == nil {
		t.Fatal("a missing attachment silently fell back to the default")
	}
	_, err = resolveLaunch(initialTUILaunch(override, persisted, preferences))
	if err != nil {
		t.Fatal("explicit override could not recover the session", err)
	}

	saved.LaunchProfile = ""
	err = saved.Save(state)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err = resolveLaunch(initialTUILaunch(override, persisted, preferences))
	if err != nil || !resolved.sessionProfile || launchProfileAttachment(resolved, preferences) != "" {
		t.Fatal("temporary override would attach itself to an unprofiled session", err)
	}
}
