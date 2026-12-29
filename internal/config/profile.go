package config

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/providers"
)

// Clone returns an independently editable profile, including the optional
// identity block.
func (p Profile) Clone() Profile {
	if p.Identity != nil {
		identity := *p.Identity
		p.Identity = &identity
	}

	return p
}

// Provider identifies an external backend. APIKeyEnv names an environment variable, not a secret.
type Provider struct {
	Kind      string            `json:"kind"`
	URL       string            `json:"url"`
	Model     string            `json:"model"`
	APIKeyEnv string            `json:"api_key_env,omitempty"`
	KeyMode   providers.KeyMode `json:"key_mode,omitempty"`
}

// Generation stores request limits and sampling controls. Zero temperature uses the transport default.
type Generation struct {
	ReasoningEffort  string       `json:"reasoning_effort,omitempty"`
	ReasoningSummary bool         `json:"reasoning_summary,omitempty"`
	MaxTokens        int          `json:"max_tokens"`
	ContextLimit     int          `json:"context_limit"`
	Temperature      float64      `json:"temperature,omitempty"`
	Sampling         llm.Sampling `json:"sampling,omitzero"`
}

// SamplingOverrides resolves the llama fields shared by agents, workflows and eval.
// A positive launch temperature takes precedence over an explicit sampler value.
func (p Profile) SamplingOverrides() *llm.Sampling {
	if p.Provider.Kind != "llama" {
		return nil
	}
	sampling := p.Generation.Sampling
	if p.Generation.Temperature > 0 {
		temperature := p.Generation.Temperature
		sampling.Temperature = &temperature
	}
	return &sampling
}

// DefaultProfile is the first-run setup; no file needs to be installed.
func DefaultProfile() Profile {
	descriptor := providers.Default()

	return Profile{
		Version: 1,
		Provider: Provider{
			Kind:  descriptor.ID,
			URL:   descriptor.DefaultURL,
			Model: "local",
		},
		Generation: Generation{
			MaxTokens: 8192,
		},
		Identity: &Identity{
			UserName:     DefaultUserName,
			SystemPrompt: DefaultSystemPrompt,
			PromptPreset: "coding",
		},
	}
}

// DefaultSystemPrompt is the base instruction when none is configured.
const DefaultSystemPrompt = "You are a helpful assistant."

// DefaultTemperature is the fallback for transports with local sampler defaults.
const DefaultTemperature = 0.4

// ParseTemperature accepts a number, or the word "default" to hand the
// choice back to the backend.
func ParseTemperature(s string) (float64, error) {
	value := strings.TrimSpace(s)
	if value == "" || strings.EqualFold(value, "default") {
		return 0, nil
	}

	return strconv.ParseFloat(value, 64)
}

// DefaultUserName is the placeholder for an unset user name.
const DefaultUserName = "User"

// Identity is the persona a profile speaks with: who the assistant is, who
// it is talking to, and how it should answer.
type Identity struct {
	PromptPreset  string `json:"prompt_preset,omitempty"`
	Name          string `json:"name,omitempty"`
	UserPersona   string `json:"user_persona,omitempty"`
	UserName      string `json:"user_name,omitempty"`
	ShareUserName bool   `json:"share_user_name,omitempty"`
	SystemPrompt  string `json:"system_prompt,omitempty"`
	PostHistory   string `json:"post_history,omitempty"`
}

// Validate checks the profile without changing it or contacting the provider.
func (p Profile) Validate() error {
	if p.Name != "" {
		err := validateLaunchProfileName(strings.TrimSpace(p.Name))
		if err != nil {
			return err
		}
	}
	if p.Identity != nil {
		_, err := prompts.ResponsePreset(p.Identity.PromptPreset)
		if err != nil {
			return err
		}
	}

	temperature := p.Generation.Temperature
	invalidTemperature := math.IsNaN(temperature) || math.IsInf(temperature, 0) || temperature < 0 || temperature > 2
	if invalidTemperature {
		return fmt.Errorf("profile: temperature must be between 0 and 2; zero uses transport default")
	}
	sampling := p.Generation.Sampling
	if budget := sampling.ThinkingBudgetTokens; budget != nil && (*budget < 0 || p.Provider.Kind != "llama") {
		return fmt.Errorf("profile: thinking_budget_tokens requires llama and a nonnegative budget")
	}
	if sampling.Seed != nil {
		if p.Provider.Kind != "llama" {
			return fmt.Errorf("profile: sampling.seed requires llama")
		}
		if *sampling.Seed == math.MaxUint32 {
			return fmt.Errorf("profile: omit sampling.seed for a server-selected seed")
		}
	}
	for _, field := range []struct {
		name             string
		value            *float64
		minimum, maximum float64
	}{
		{"temperature", sampling.Temperature, 0, 2},
		{"top_p", sampling.TopP, 0, 1},
		{"min_p", sampling.MinP, 0, 1},
		{"presence_penalty", sampling.PresencePenalty, -2, 2},
		{"repeat_penalty", sampling.RepeatPenalty, math.SmallestNonzeroFloat64, math.MaxFloat64},
	} {
		if value := field.value; value != nil && (math.IsNaN(*value) || *value < field.minimum || *value > field.maximum) {
			return fmt.Errorf("profile: invalid %s", field.name)
		}
	}
	if sampling.TopK != nil && *sampling.TopK < 0 {
		return fmt.Errorf("profile: top_k must be nonnegative")
	}

	if p.Version != 1 {
		return fmt.Errorf("profile: unsupported version %d", p.Version)
	}

	descriptor, err := providers.Lookup(p.Provider.Kind)
	if err != nil {
		return fmt.Errorf("profile: %w", err)
	}

	reasoningEffort := providers.NormalizeReasoningEffort(p.Generation.ReasoningEffort)
	usesReasoning := reasoningEffort != "" || p.Generation.ReasoningSummary
	if usesReasoning && !descriptor.Reasoning {
		return fmt.Errorf("profile: %s does not support reasoning controls", descriptor.Label)
	}

	err = descriptor.ValidateEndpoint(p.Provider.URL)
	if err != nil {
		return fmt.Errorf("profile: %w", err)
	}

	if p.Provider.KeyMode != "" {
		if descriptor.Auth != providers.Bearer {
			return fmt.Errorf("profile: %s uses account sign-in", descriptor.Label)
		}
		switch p.Provider.KeyMode {
		case providers.KeyNone, providers.KeySaved:
		case providers.KeyEnv:
			if p.Provider.APIKeyEnv == "" {
				return fmt.Errorf("profile: API key environment variable is required")
			}
		default:
			return fmt.Errorf("profile: invalid authentication mode")
		}
	}

	if p.Identity != nil && len(p.Identity.Name) > 100 {
		return fmt.Errorf("profile: assistant name must be at most 100 characters")
	}

	if p.Provider.Model == "" {
		return fmt.Errorf("profile: model is required")
	}

	// MaxTokens is a ceiling; the agent reduces it to the room left in the
	// server's window on each request, including after a smaller model loads.
	if p.Generation.MaxTokens <= 0 || p.Generation.ContextLimit < 0 {
		return fmt.Errorf("profile: context_limit must be nonnegative and max_tokens must be positive")
	}

	return nil
}
