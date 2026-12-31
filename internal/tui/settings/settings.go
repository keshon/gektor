// Package settings owns GEKTOR's staged preferences and their form presentation.
package settings

import (
	"maps"
	"slices"
	"strconv"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/providers"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/popup"
)

const (
	ApplyPrivateProfile = "Apply to this session only"
	SaveNewProfile      = "Save as new profile"
)

type EditSession struct {
	Draft           *Draft
	Section         string
	PersistCurrent  bool
	AccountLabel    string
	SavedKey        bool
	ProfilePath     string
	ProfileName     string
	ManageProfile   bool
	CreatingProfile bool
	Destination     string
	CopyName        string
}

// Model owns staged preference policy and copied page values. Controls own the
// editor, focus, picker and scrolling; no widget pointer crosses this boundary.
type Model struct {
	fieldform.Presentation
	Fields       []form.Field
	EditSession  *EditSession
	previousKind string
}

// Prepare supplies application choices and visibility without retaining effects
// in the shared controls. The application calls it after input and before drawing.
func (f *Model) Prepare(snapshot fieldform.Snapshot) fieldform.Presentation {
	f.Fields = slices.Clone(snapshot.Fields)
	f.Error, f.FieldErrors = snapshot.Error, maps.Clone(snapshot.FieldErrors)
	f.Values = map[string]string{}
	f.FieldLabels = map[string]string{"kind": "Provider", "endpoint": "Server address"}
	if f.Choices == nil {
		f.Choices = map[string][]string{}
	}
	if f.Labels == nil {
		f.Labels = map[string]map[string]string{}
	}
	if f.FileFields == nil {
		f.FileFields = map[string]fieldform.FilePicker{}
	}
	f.Hidden = map[string]bool{}
	f.DiscoveryFields = map[string]string{"model": "model", "reasoning-effort": "reasoning"}
	f.NoSearchFields = map[string]bool{"theme": true}
	f.InlineChoices = map[string]int{"theme": 6, "share-user-name": 2}
	for _, field := range f.Fields {
		if len(f.Choices[field.Key]) == 0 {
			f.Choices[field.Key] = Choices(field.Key)
		}
		labels := map[string]string{}
		for _, value := range f.Choices[field.Key] {
			labels[value] = ChoiceLabel(field.Key, value)
		}
		f.Labels[field.Key] = labels
		if field.Key == "kind" {
			if f.previousKind != "" && f.previousKind != field.Value {
				next, nextErr := providers.Lookup(field.Value)
				previous, previousErr := providers.Lookup(f.previousKind)
				switchingPreset := nextErr == nil && previousErr == nil && (next.Preset || previous.Preset)
				for j := range f.Fields {
					switch f.Fields[j].Key {
					case "endpoint":
						if switchingPreset {
							f.Fields[j].Value = next.DefaultURL
						} else {
							f.Fields[j].Value = SuggestedBackendURL(f.Fields[j].Value, f.previousKind, field.Value)
						}
					case "model":
						if switchingPreset {
							f.Fields[j].Value = ""
						}
					}
				}
				var endpoint string
				for _, current := range f.Fields {
					if current.Key == "endpoint" {
						endpoint = current.Value
					}
				}
				mode, env := (config.Provider{Kind: field.Value, URL: endpoint}).AuthenticationFields()
				for j := range f.Fields {
					switch f.Fields[j].Key {
					case "auth":
						f.Fields[j].Value = string(mode)
					case "key-env":
						f.Fields[j].Value = env
					}
				}
			}
			f.previousKind = field.Value
		}
		if field.Key == "app-workspace" {
			f.FileFields[field.Key] = fieldform.FilePicker{Root: field.Value, Directory: true}
		}
	}
	if f.EditSession != nil {
		f.Hint = Hint(f.EditSession.Section)
		destination := f.fieldValue("profile-destination")
		if ProfileSection(f.EditSession.Section) {
			f.Hint += " F7: profile pages."
			if destination != "" {
				f.Hint += " Destination: " + destination + "."
			}
		}
		f.Note = f.note()
		newDestination := destination == SaveNewProfile || destination == ApplyPrivateProfile && f.EditSession.ProfilePath != ""
		edit := f.EditSession
		f.DisablePrimary = !f.Dirty() && !newDestination && !edit.CreatingProfile && !edit.PersistCurrent && !edit.SavedKey
		f.Shortcuts = []popup.Shortcut{{Key: "Esc", Action: "cancel"}, {Key: "Ctrl+S", Action: "apply"}, {Key: "Tab", Action: "controls"}}
		if _, _, ok := f.SavedKeyProvider(); ok {
			f.Shortcuts = append([]popup.Shortcut{{Key: "F6", Action: "API key"}}, f.Shortcuts...)
			f.Note = "F6 opens the API key dialog."
			if f.EditSession.SavedKey {
				f.Note = "API key saved. Pick a model or apply the connection."
			}
		}
	}
	for i, field := range f.Fields {
		f.Hidden[field.Key] = !f.FieldVisible(i)
		if field.Value != snapshot.Fields[i].Value {
			f.Values[field.Key] = field.Value
		}
	}
	return f.Presentation
}

func (f *Model) FieldVisible(index int) bool {
	if index >= 0 && index < len(f.Fields) && f.EditSession != nil {
		switch f.Fields[index].Key {
		case "profile-name":
			return f.EditSession.CreatingProfile || f.fieldValue("profile-destination") == SaveNewProfile
		case "network-host", "network-port":
			return f.Fields[0].Value != ""
		}
		descriptor, lookupErr := providers.Lookup(f.providerKind())
		if lookupErr == nil {
			switch f.Fields[index].Key {
			case "reasoning-effort", "reasoning-summary":
				return descriptor.Reasoning
			case "temperature":
				if !descriptor.Sampling {
					return false
				}
			case "max":
				if !descriptor.OutputLimit {
					return false
				}
			case "auth":
				return descriptor.Auth == providers.Bearer
			case "key-env":
				return descriptor.Auth == providers.Bearer && f.fieldValue("auth") == string(providers.KeyEnv)
			case "endpoint":
				if descriptor.FixedURL != "" {
					return false
				}
			}
		}
	}

	return true
}

func (f *Model) SavedKeyProvider() (string, string, bool) {
	if f.EditSession == nil || f.EditSession.Section != "model" || f.fieldValue("auth") != string(providers.KeySaved) {
		return "", "", false
	}

	d, err := providers.Lookup(f.providerKind())
	endpoint := f.fieldValue("endpoint")
	return d.ID, endpoint, err == nil && d.Auth == providers.Bearer
}

func (f *Model) fieldValue(key string) string {
	for _, field := range f.Fields {
		if field.Key == key {
			return field.Value
		}
	}
	return ""
}

func (f *Model) providerKind() string {
	if f.EditSession == nil {
		return ""
	}

	if f.EditSession.Section == "model" {
		for _, field := range f.Fields {
			if field.Key == "kind" {
				return field.Value
			}
		}
	}

	if fields, ok := f.EditSession.Draft.Fields("model"); ok {
		for _, field := range fields {
			if field.Key == "kind" {
				return field.Value
			}
		}
	}

	return f.EditSession.Draft.Base().Provider.Kind
}

func (f *Model) StorePage() {
	f.EditSession.Draft.Store(f.EditSession.Section, f.settingsFields())
	if ProfileSection(f.EditSession.Section) {
		f.EditSession.Destination = f.fieldValue("profile-destination")
		f.EditSession.CopyName = f.fieldValue("profile-name")
	}
}

func (f *Model) Dirty() bool {
	if f.EditSession == nil {
		return true
	}

	return f.fieldValue("profile-name") != "" || f.EditSession.Draft.Dirty(f.EditSession.Section, f.settingsFields())
}

func (f *Model) settingsFields() []form.Field {
	if !ProfileSection(f.EditSession.Section) {
		return f.Fields
	}
	fields := slices.Clone(f.Fields)
	return slices.DeleteFunc(fields, func(field form.Field) bool {
		return field.Key == "profile-name" || field.Key == "profile-destination"
	})
}

func (f *Model) note() string {
	descriptor, lookupErr := providers.Lookup(f.providerKind())
	if lookupErr == nil && descriptor.Auth == providers.ChatGPTAccount {
		if f.EditSession.Section == "generation" {
			return "Effort choices come from this model; thinking shows a summary when available"
		}
		if f.EditSession.Section == "model" {
			if f.EditSession.AccountLabel != "" {
				return "Account: " + f.EditSession.AccountLabel + " | gektor auth login/logout"
			}
			return "Connect: gektor auth login | Account: gektor auth status"
		}
	}
	switch {
	case f.Error != "":
		return ""
	case f.EditSession.Section == "generation":
		if f.providerKind() == "llama" {
			return "Blank sampling fields use the server settings"
		}
		return "Temperature: default uses " + strconv.FormatFloat(DefaultTemperature, 'g', -1, 64)
	case f.EditSession.PersistCurrent:
		return "Apply saves the current launch settings"
	case f.Dirty():
		return "Apply saves a custom profile"
	default:
		return ""
	}
}
