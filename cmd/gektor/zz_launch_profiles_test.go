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

func TestTemporaryConnectionFlagsDoNotAttachManagedProfile(t *testing.T) {
	preferences := filepath.Join(t.TempDir(), "application.json")
	path, err := config.CreateNamedLaunchProfile(preferences, "Default", config.DefaultProfile())
	if err != nil {
		t.Fatal(err)
	}

	options := resolvedLaunch{launchOptions: launchOptions{profilePath: path, explicitFlags: map[string]bool{"profile": true}}}
	if got := launchProfileAttachment(options, preferences); got != path {
		t.Fatalf("plain -profile attachment = %q, want %q", got, path)
	}
	options.explicitFlags["backend-kind"] = true
	if got := launchProfileAttachment(options, preferences); got != "" {
		t.Fatalf("temporary connection attached %q", got)
	}
}

func TestResumeFindsEditedAndRenamedProfileThenFollowsDefault(t *testing.T) {
	root := t.TempDir()
	preferences := filepath.Join(root, "application.json")
	profile := config.DefaultProfile()
	defaultPath, err := config.CreateNamedLaunchProfile(preferences, "Default", profile)
	if err != nil {
		t.Fatal(err)
	}
	profilePath, err := config.CreateNamedLaunchProfile(preferences, "Coding", profile)
	if err != nil {
		t.Fatal(err)
	}
	defaults := config.Preferences{Version: 1, Workspace: root, ProfilePath: defaultPath}
	err = config.SavePreferences(preferences, defaults)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "session")
	state := filepath.Join(directory, conversation.SnapshotFile)
	history := []llm.Message{{Role: llm.RoleUser, Content: "keep my history"}}
	snapshot := conversation.New(history)
	snapshot.Workspace, snapshot.LaunchProfile = root, profilePath
	err = snapshot.Save(state)
	if err != nil {
		t.Fatal(err)
	}
	profile.Generation.Temperature = .63
	err = config.UpdateNamedLaunchProfile(preferences, profilePath, profile)
	if err != nil {
		t.Fatal(err)
	}
	err = config.RenameNamedLaunchProfile(preferences, profilePath, "Work")
	if err != nil {
		t.Fatal(err)
	}

	opts, err := parseLaunchOptions([]string{"-resume", state, "-api-key", "local-test-key"})
	if err != nil {
		t.Fatal(err)
	}
	initial := initialTUILaunch(opts, defaults, preferences)
	o, err := resolveLaunch(initial)
	if err != nil || o.selectedProfile.Name != "Work" || o.temperature != .63 {
		t.Fatal("resume did not resolve the same profile's latest revision", o.selectedProfile.Name, o.temperature, err)
	}
	change := &tui.ModeChange{Preferences: defaults, UseDefaultProfile: true, DetachProfile: true, SkipPreferencesSave: true}
	change.Directory = directory
	next, err := prepareRelaunch(preferences, o, change)
	if err != nil || !next.detachProfile || next.options.apiKey != "" {
		t.Fatal("following the default should detach and drop prior direct credentials", err)
	}
	err = saveLaunchProfileAttachment(directory, "")
	if err != nil {
		t.Fatal(err)
	}
	o, err = resolveLaunch(initial)
	if err != nil || o.profilePath != defaultPath || o.sessionProfile {
		t.Fatal("detached session did not use the default", o.profilePath, err)
	}
	saved, err := conversation.Load(state)
	if err != nil || saved.LaunchProfile != "" || len(saved.History) != 1 || saved.History[0].Content != history[0].Content {
		t.Fatal("detaching a profile changed saved history", err)
	}
}

func TestRelaunchDoesNotInheritPreviousProfileIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.json")
	profile := config.DefaultProfile()
	profile.Identity = nil
	previous := resolvedLaunch{launchOptions: launchOptions{
		userName: "Previous user", systemPrompt: "Previous assistant", postHistory: "Previous instructions",
	}}
	change := &tui.ModeChange{
		Preferences:         config.Preferences{Version: 1, Profile: &profile},
		SkipPreferencesSave: true,
	}

	next, err := prepareRelaunch(path, previous, change)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveLaunch(next)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.userName != config.DefaultUserName || resolved.systemPrompt != config.DefaultSystemPrompt || resolved.postHistory != "" {
		t.Fatal("new profile inherited identity from the previous launch")
	}
}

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

func TestProfileSectionsUseSharedSampling(t *testing.T) {
	for _, kind := range []string{"llama", "openai", "kobold"} {
		p := config.DefaultProfile()
		p.Provider.Kind = kind
		for _, temp := range []string{"0.65", "0", ""} {
			err := config.ApplySections(&p, map[string]map[string]string{config.SectionGeneration: {"temperature": temp, "max": "512"}})
			if err != nil {
				t.Fatal(kind, err)
			}
			if (p.Generation.Sampling.Temperature != nil) != (kind == "llama" && temp == "0") || (p.Generation.Temperature == 0.65) != (temp == "0.65") {
				t.Fatalf("%s %q: %+v", kind, temp, p.Generation)
			}
		}
	}
}

func TestProfileSectionAccountAuth(t *testing.T) {
	p := config.DefaultProfile()
	err := config.ApplySections(&p, map[string]map[string]string{config.SectionModel: {
		"kind": "chatgpt", "endpoint": "https://api.openai.com/v1", "model": "fixture", "auth": "none",
	}})
	if err != nil || p.Provider.KeyMode != "" {
		t.Fatal(p.Provider, err)
	}
}
