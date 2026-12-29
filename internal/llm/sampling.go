package llm

// Sampling holds request overrides. Nil fields inherit server defaults.
type Sampling struct {
	ThinkingBudgetTokens *int     `json:"thinking_budget_tokens,omitempty"`
	Seed                 *uint32  `json:"seed,omitempty"`
	Temperature          *float64 `json:"temperature,omitempty"`
	TopP                 *float64 `json:"top_p,omitempty"`
	TopK                 *int     `json:"top_k,omitempty"`
	MinP                 *float64 `json:"min_p,omitempty"`
	PresencePenalty      *float64 `json:"presence_penalty,omitempty"`
	RepeatPenalty        *float64 `json:"repeat_penalty,omitempty"`
}
