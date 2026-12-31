package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/providers"
)

// Editor section identifiers are independent of persisted JSON field names.
const (
	SectionYou        = "you"
	SectionGeneration = "generation"
	SectionPrompts    = "prompts"
	SectionModel      = "model"
)

// Sections lists the pages the profile editor offers, in menu order.
func Sections() []string {
	return []string{SectionModel, SectionGeneration, SectionPrompts, SectionYou}
}

// ApplySections resolves provider-dependent settings against the new model.
// Callers edit a private copy and only publish it after validation succeeds.
func ApplySections(p *Profile, sections map[string]map[string]string) error {
	applied := 0
	for _, key := range Sections() {
		if values, ok := sections[key]; ok {
			if err := ApplySection(p, key, values); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			applied++
		}
	}
	if applied != len(sections) {
		return fmt.Errorf("unknown profile section")
	}
	return p.Validate()
}

// ApplySection applies editor values to a staged profile. Callers should clone the
// active profile first; validation failures can leave the staged copy partly edited.
// An unknown section leaves the profile unchanged.
func ApplySection(profile *Profile, section string, values map[string]string) error {
	switch section {
	case SectionYou:
		identity := editableIdentity(profile)
		if value, ok := values["share-user-name"]; ok {
			enabled, err := strconv.ParseBool(value)
			if err != nil {
				return fmt.Errorf("share name must be true or false")
			}
			identity.ShareUserName = enabled
		}
		identity.UserName = strings.TrimSpace(values["user"])
		identity.UserPersona = values["persona"]
	case SectionGeneration:
		return applyGeneration(&profile.Generation, values, profile.Provider.Kind == "llama")
	case SectionPrompts:
		identity := editableIdentity(profile)
		if value, ok := values["prompt-preset"]; ok {
			_, err := prompts.ResponsePreset(value)
			if err != nil {
				return err
			}
			identity.PromptPreset = value
		}
		identity.SystemPrompt = values["system"]
		identity.PostHistory = values["post"]
	case SectionModel:
		profile.Provider.Kind = strings.TrimSpace(values["kind"])
		if profile.Provider.Kind != "llama" {
			profile.Generation.Sampling.Seed = nil
			profile.Generation.Sampling.ThinkingBudgetTokens = nil
		}
		profile.Provider.URL = strings.TrimSpace(values["endpoint"])
		profile.Provider.Model = strings.TrimSpace(values["model"])
		profile.Provider.APIKeyEnv = strings.TrimSpace(values["key-env"])
		profile.Provider.KeyMode = providers.KeyMode(values["auth"])
		if profile.Provider.KeyMode != "" && profile.Provider.KeyMode != providers.KeyEnv {
			profile.Provider.APIKeyEnv = ""
		}
		descriptor, err := providers.Lookup(profile.Provider.Kind)
		if err == nil && descriptor.Auth != providers.Bearer {
			profile.Provider.KeyMode = ""
			profile.Provider.APIKeyEnv = ""
		}
		// Unknown providers remain staged for Profile.Validate to reject.
		if err == nil && !descriptor.Reasoning {
			profile.Generation.ReasoningEffort = ""
			profile.Generation.ReasoningSummary = false
		}
	default:
		return fmt.Errorf("unknown settings section %q", section)
	}

	return nil
}

// editableIdentity creates a block only for sections that actually edit identity.
func editableIdentity(profile *Profile) *Identity {
	if profile.Identity == nil {
		profile.Identity = &Identity{UserName: DefaultUserName}
	}

	return profile.Identity
}

func applyGeneration(generation *Generation, values map[string]string, llama bool) error {
	if value, ok := values["reasoning-effort"]; ok {
		generation.ReasoningEffort = providers.NormalizeReasoningEffort(value)
	}

	if value, ok := values["reasoning-summary"]; ok {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("reasoning summary must be true or false")
		}
		generation.ReasoningSummary = enabled
	}

	var err error
	generation.Temperature, err = ParseTemperature(values["temperature"])
	if err != nil {
		return fmt.Errorf("temperature must be a number, or \"default\"")
	}
	generation.Sampling.Temperature = nil
	temperature := strings.TrimSpace(values["temperature"])
	if llama && generation.Temperature == 0 && temperature != "" && !strings.EqualFold(temperature, "default") {
		generation.Sampling.Temperature = new(float64)
	}
	if llama {
		for _, field := range []struct {
			key    string
			target **float64
		}{{"top-p", &generation.Sampling.TopP}, {"min-p", &generation.Sampling.MinP},
			{"presence-penalty", &generation.Sampling.PresencePenalty}, {"repeat-penalty", &generation.Sampling.RepeatPenalty}} {
			if text, ok := values[field.key]; ok {
				*field.target = nil
				if text = strings.TrimSpace(text); text != "" {
					value, err := strconv.ParseFloat(text, 64)
					if err != nil {
						return fmt.Errorf("%s must be a number or blank", field.key)
					}
					*field.target = &value
				}
			}
		}
		if text, ok := values["top-k"]; ok {
			generation.Sampling.TopK = nil
			if text = strings.TrimSpace(text); text != "" {
				value, err := strconv.Atoi(text)
				if err != nil {
					return fmt.Errorf("top-k must be an integer or blank")
				}
				generation.Sampling.TopK = &value
			}
		}
	}

	generation.MaxTokens, err = strconv.Atoi(values["max"])
	if err != nil {
		return fmt.Errorf("response budget must be an integer")
	}

	if value, ok := values["context"]; ok {
		if strings.EqualFold(strings.TrimSpace(value), "auto") {
			generation.ContextLimit = 0
		} else {
			generation.ContextLimit, err = strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				return fmt.Errorf("context window must be Auto or a nonnegative integer")
			}
		}
	}

	return nil
}

// AuthenticationFields resolves editor defaults without exposing a key.
func (provider Provider) AuthenticationFields() (providers.KeyMode, string) {
	if provider.KeyMode != "" {
		return provider.KeyMode, provider.APIKeyEnv
	}

	d, err := providers.Lookup(provider.Kind)
	if err != nil || d.Auth != providers.Bearer {
		return providers.KeyNone, ""
	}
	mode := d.DefaultKeyMode(provider.URL, provider.APIKeyEnv)
	if mode != "" {
		return mode, provider.APIKeyEnv
	}
	if os.Getenv(d.DefaultKeyEnv) != "" {
		return providers.KeyEnv, d.DefaultKeyEnv
	}
	return providers.KeySaved, ""
}
