package tui

import (
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/credentials"
	"github.com/keshon/gektor/internal/providers"
	"github.com/keshon/gektor/internal/tui/settings"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) editSettings(section string) {
	if !m.agent.Status().Idle || (m.workflows != nil && m.workflows.State().Busy) {
		return
	}
	currentSettings := m.profile
	if currentSettings == nil {
		return
	}
	var ws *settings.EditSession
	if m.preferences != nil && m.preferencesDialog == m.chrome.DialogID() && m.chrome.DialogInfo().Kind == screen.FormDialog {
		ws = m.preferences.EditSession
		if ws != nil {
			m.preparePreferences()
			m.preferences.StorePage()
		}
	}
	if ws == nil || settings.ProfileSection(ws.Section) != settings.ProfileSection(section) {
		ws = &settings.EditSession{Draft: settings.New(currentSettings.Profile)}
		ws.PersistCurrent = m.application != nil && m.application.Temporary && settings.ProfileSection(section)
		if m.application != nil && settings.ProfileSection(section) {
			path := m.application.Preferences.ProfilePath
			if config.NamedLaunchProfile(path, m.application.PreferencePath) && config.ManagedLaunchProfile(path, m.application.PreferencePath) && !m.application.Temporary {
				ws.ProfilePath, ws.ProfileName = path, currentSettings.Profile.LaunchLabel(path)
			}
		}
	}
	m.openSettingsPage(ws, section)
}

func (m *Model) openSettingsPage(ws *settings.EditSession, section string) {
	ws.Section = section
	ws.AccountLabel = m.launch.AccountLabel
	profile := ws.Draft.Base()
	if section != "model" {
		if modelFields, ok := ws.Draft.Fields("model"); ok {
			for _, field := range modelFields {
				if field.Key == "kind" {
					profile.Provider.Kind = field.Value
				}
			}
		}
	}
	preferences := config.Preferences{}
	if m.application != nil {
		preferences = m.application.Preferences
	}
	title, fields := settings.PageFields(profile, section, preferences)

	if m.chrome.DialogInfo().Kind != screen.NoDialog {
		m.chrome.Close()
	}
	saved := ws.Draft.Visit(section, fields)
	dialog := screen.Form{
		Title: "Settings / " + title, DialogTitle: "Settings", Hint: settings.Hint(section), ApplyLabel: "Apply", Fields: saved,
	}
	if settings.ProfileSection(section) && m.application != nil {
		m.profileEditorForm(ws, &dialog)
	}
	m.openForm(dialog, func(_ map[string]string) error {
		profile, err := m.stagedSettings()
		if err != nil {
			return err
		}

		if settings.ProfileSection(section) && m.application != nil {
			return m.commitProfileEdit(ws, profile)
		}

		provider := profile.Provider
		if provider.KeyMode != "" || provider.APIKeyEnv != "" {
			err = app.CheckProviderAuthentication(app.BackendOptions{
				Kind: provider.Kind, URL: provider.URL, KeyMode: provider.KeyMode, APIKeyEnv: provider.APIKeyEnv,
			})
			if err != nil {
				return err
			}
		}

		// Applying settings restarts the launch so the new profile is composed
		// into fresh services. Nothing is applied in place: the session that
		// reads the old one must not keep running against the new.
		return m.requestProfileChange(profile)
	})
	m.preferences = &settings.Model{EditSession: ws, Presentation: fieldform.Presentation{Choices: dialog.Choices}}
	m.preferencesDialog = m.chrome.DialogID()
	m.preparePreferences()
	m.chrome.FocusForm(0)
}

func (m *Model) profileEditorForm(ws *settings.EditSession, dialog *screen.Form) {
	dialog.RequestCancel = true
	if ws.CreatingProfile {
		dialog.Title += screen.Separator() + "New launch profile"
		dialog.ApplyLabel = "Save profile"
	} else if ws.ProfileName != "" {
		dialog.Title += screen.Separator() + ws.ProfileName
	} else {
		dialog.Title += screen.Separator() + "Session setup"
	}
	if ws.ManageProfile && !ws.CreatingProfile {
		dialog.ApplyLabel = "Save profile"
		if ws.ProfilePath == m.application.Preferences.ProfilePath {
			dialog.ApplyLabel = "Save & apply"
		}
		return
	}
	if !ws.CreatingProfile {
		choices := []string{settings.ApplyPrivateProfile, settings.SaveNewProfile}
		if ws.ProfilePath != "" {
			choices = append([]string{"Save to " + ws.ProfileName}, choices...)
		}
		if ws.Destination == "" {
			ws.Destination = choices[0]
		}
		dialog.Fields = append(dialog.Fields, form.Field{Key: "profile-destination", Label: "Save destination", Value: ws.Destination})
		dialog.Choices = map[string][]string{"profile-destination": choices}
	}
	dialog.Fields = append(dialog.Fields, form.Field{Key: "profile-name", Label: "New profile name", Value: ws.CopyName})
}

func profilePageRows() []table.Row {
	var rows []table.Row
	for _, page := range settings.ProfileSections {
		rows = append(rows, table.Row{ID: page, Cells: []string{settings.SectionTitle(page)}})
	}
	return rows
}

func (m *Model) openProfileEditorMenu(leaving bool) {
	m.preferences.StorePage()
	title := "Profile pages"
	rows := profilePageRows()
	selected := m.preferences.EditSession.Section
	if leaving {
		title, selected = "Unsaved profile changes", "keep"
		rows = []table.Row{
			{ID: "keep", Cells: []string{"Keep editing"}},
			{ID: "save", Cells: []string{"Save / apply using the editor's destination"}},
			{ID: "discard", Cells: []string{"Discard edits"}},
		}
	}
	m.chrome.Suspend()
	m.chrome.PresentDialog(screen.Dialog{Title: title, Table: &screen.Table{
		Rows: rows, Selected: selected, Columns: []table.Column{{}},
		Actions: []table.Action{{ID: "select", Label: "Select", Key: "enter", Enabled: true}},
	}})
	m.profileEditorDialog = m.chrome.DialogID()
}

func (m *Model) profileEditorChoice(row string) {
	m.profileEditorDialog = screen.DialogID{}
	m.chrome.Close()
	m.chrome.ResumeID(m.preferencesDialog)
	if m.preferences == nil {
		return
	}
	switch row {
	case "discard":
		m.chrome.Close()
	case "save":
		m.chrome.ApplyForm()
	default:
		if settings.ProfileSection(row) {
			m.openSettingsPage(m.preferences.EditSession, row)
		}
	}
}

func (m *Model) stagedSettings() (config.Profile, error) {
	m.preparePreferences()
	m.preferences.StorePage()
	return m.preferences.EditSession.Draft.Resolve()
}

// preparePreferences supplies copied domain presentation to the controls-owned draft.
func (m *Model) preparePreferences() {
	if m.preferences == nil {
		return
	}
	snapshot, ok := m.chrome.FormSnapshot(m.preferencesDialog)
	if !ok {
		return
	}
	m.chrome.ConfigureForm(m.preferencesDialog, m.preferences.Prepare(snapshot))
}

func (m *Model) openProviderKey() bool {
	kind, endpoint, ok := m.preferences.SavedKeyProvider()
	if !ok {
		return false
	}

	d, err := providers.Lookup(kind)
	if err != nil {
		return false
	}
	m.chrome.Suspend()
	hint := "Paste the key and press Ctrl+S. " + credentials.Protection() + "."
	m.chrome.PresentSecret(d.Label+" API key", hint)
	m.providerKeyDialog = m.chrome.DialogID()
	m.providerKeyKind = kind
	m.providerKeyURL = endpoint
	return true
}

func (m *Model) applyProviderKey(dialog screen.DialogID) {
	value, ok := m.chrome.TakeSecret(dialog)
	if !ok {
		return
	}
	kind := m.providerKeyKind
	err := app.SaveProviderKey(kind, m.providerKeyURL, value)
	if err != nil {
		m.chrome.SetSecretError(dialog, err)
		return
	}

	m.preferences.EditSession.SavedKey = true
	m.chrome.Close()
}
