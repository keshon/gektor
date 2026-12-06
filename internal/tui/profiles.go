package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/keshon/gektor/internal/config"
)

func (m *Model) stagedSettings() (config.Profile, error) {
	m.preparePreferences()
	m.preferences.StorePage()
	return m.preferences.EditSession.Draft.Resolve()
}

func (m *Model) saveSettingsCopy() {
	p, err := m.stagedSettings()
	if err != nil {
		m.chrome.FormFeedback(m.preferencesDialog, err.Error())
		return
	}
	name := ""
	for _, field := range m.preferences.Fields {
		if field.Key == "profile-name" {
			name = strings.TrimSpace(field.Value)
		}
	}
	name, err = m.saveNamedProfile(name, p)
	if err != nil {
		m.chrome.FormFeedback(m.preferencesDialog, err.Error())
		return
	}
	m.chrome.FormFeedback(m.preferencesDialog, "Saved profile: "+name)
}

func (m *Model) saveNamedProfile(name string, profile config.Profile) (string, error) {
	name = strings.TrimSpace(name)
	if strings.HasSuffix(strings.ToLower(name), ".json") {
		name = name[:len(name)-len(".json")]
	}
	file := name + ".json"
	if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || !filepath.IsLocal(file) || strings.ContainsAny(name, `/\:<>"|?*`) || config.IsAutomaticLaunchProfile(file) {
		return "", fmt.Errorf("enter a profile name without path or filename characters")
	}
	if m.application == nil || m.application.PreferencePath == "" {
		return "", fmt.Errorf("launch profile storage is unavailable")
	}
	root := config.CustomLaunchProfileDirectory(m.application.PreferencePath)
	path := filepath.Join(root, file)
	profile.EditedFrom = ""
	err := config.SaveCopy(profile, path)
	if err != nil {
		return "", err
	}
	return name, nil
}

func (m *Model) saveCustomSettings(profile config.Profile) (string, error) {
	dir, source, ok := m.customProfileTarget()
	if !ok {
		return "", nil
	}
	path, err := config.SaveCustom(profile, dir, source)
	if err != nil {
		return "", fmt.Errorf("save custom profile: %w", err)
	}
	return path, nil
}

// customProfileTarget reports where a changed form should be saved: the
// custom directory, and the currently loaded profile to reuse its name.
func (m *Model) customProfileTarget() (dir, source string, ok bool) {
	if m.application == nil || m.application.PreferencePath == "" || m.chrome.DialogID() != m.preferencesDialog || (m.preferences == nil || m.preferences.EditSession == nil) {
		return "", "", false
	}
	ws := m.preferences.EditSession
	changed := ws.PersistCurrent
	for _, section := range ws.Draft.ChangedSections() {
		if section != "workspace" && section != "network" {
			changed = true
			break
		}
	}
	if !changed {
		return "", "", false
	}
	source = m.application.Preferences.ProfilePath
	if !m.workflowActive() && (m.application.SessionProfile || m.launch.Env.LaunchProfile != "" && m.agent.HasSession()) {
		source = "" // session edits must not overwrite the shared profile
	}
	return config.CustomLaunchProfileDirectory(m.application.PreferencePath), source, true
}
