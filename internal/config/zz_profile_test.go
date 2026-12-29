package config

import "testing"

func TestResponseCeilingCanExceedDetectedWindow(t *testing.T) {
	p := validProfile()
	p.Generation.MaxTokens, p.Generation.ContextLimit = 8192, 4096
	err := p.Validate()
	if err != nil {
		t.Fatalf("response ceiling should be clamped by the agent: %v", err)
	}
}

func TestCloneCopiesIdentity(t *testing.T) {
	p := validProfile()
	p.Identity = &Identity{UserName: "User"}
	next := p.Clone()
	next.Identity.UserName = "Changed"
	if p.Identity.UserName != "User" {
		t.Fatal("Clone aliased the identity block")
	}
}

func TestLlamaSamplingBounds(t *testing.T) {
	p := validProfile()
	p.Provider.Kind = "llama"
	seed, budget := uint32(0), 0
	p.Generation.Sampling.Seed = &seed
	p.Generation.Sampling.ThinkingBudgetTokens = &budget
	err := p.Validate()
	if err != nil {
		t.Fatal(err)
	}
	seed = ^uint32(0)
	if p.Validate() == nil {
		t.Fatal("accepted random seed sentinel")
	}
	seed, budget = 42, -1
	if p.Validate() == nil {
		t.Fatal("accepted negative thinking budget")
	}
	err = ApplySection(&p, SectionModel, map[string]string{"kind": "openai"})
	if err != nil || p.Generation.Sampling.Seed != nil || p.Generation.Sampling.ThinkingBudgetTokens != nil {
		t.Fatal("failed to clear llama settings on provider change", err)
	}
}
