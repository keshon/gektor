package spend

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keshon/gektor/internal/llm"
)

func TestSolPricing(t *testing.T) {
	r, ok := (Account{Endpoint: openAI}).rate("gpt-6.2-sol")
	if !ok {
		t.Fatal("missing built-in tariff")
	}
	short, long, total, zero := 30_000, 10_000, 40_000, 0
	base := llm.Usage{PromptTokens: 100_000, CachedTokens: 50_000, CacheReadKnown: true, CacheWriteTokens: &total, CacheWrite30mTokens: &short, CacheWrite12hTokens: &long, CompletionTokens: 2_000}
	for _, test := range []struct {
		name             string
		adjust           func(*llm.Usage)
		amount           int64
		partial, unknown bool
	}{
		{"disjoint cache pricing", func(*llm.Usage) {}, 170_000, false, false},
		{"missing TTL split", func(u *llm.Usage) { u.CacheWrite30mTokens = nil; u.CacheWrite12hTokens = nil }, 245_000, true, false},
		{"missing writes", func(u *llm.Usage) { u.CacheWriteTokens = nil; u.CacheWrite30mTokens = nil; u.CacheWrite12hTokens = nil }, 275_000, true, false},
		{"invalid TTL split", func(u *llm.Usage) { u.CacheWriteTokens = &zero }, 0, false, true},
		{"unsupported tier", func(u *llm.Usage) { u.ServiceTier = "priority" }, 0, false, true},
		{"threshold inclusive at standard rate", func(u *llm.Usage) { u.PromptTokens = 272_000 }, 514_000, false, false},
		{"long-context rate on full request", func(u *llm.Usage) { u.PromptTokens = 272_001 }, 1_018_004, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			u := base
			test.adjust(&u)
			got, partial, unknown := r.quote(u)
			if got != test.amount || partial != test.partial || unknown != test.unknown {
				t.Fatalf("quote = %d, %t, %t; want %d, %t, %t", got, partial, unknown, test.amount, test.partial, test.unknown)
			}
		})
	}
	if _, ok := (Account{Endpoint: "https://proxy.example/v1"}).rate("gpt-6.2-sol"); ok {
		t.Fatal("OpenAI prices applied to proxy")
	}
}

func TestConfigValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.json")
	for _, input := range []string{
		`{"accounts":{"a":{"endpoint":"http://localhost/v1"}}}`,
		`{"accounts":{"a":{"endpoint":"https://api.example/v1"},"b":{"endpoint":"https://api.example/v1/"}}}`,
		`{"accounts":{"a":{"endpoint":"https://api.example/v1","limit_usd":"0"}}}`,
		`{"accounts":{"a":{"endpoint":"https://api.example/v1","rates":{"model":{"input":1}}}}}`,
		`{"accounts":{"a":{"endpoint":"https://api.example/v1","limt_usd":"20"}}}`,
	} {
		if err := os.WriteFile(path, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	for _, input := range []string{"4,32", "-1", "NaN", "1e5", ".42", "4.321", "4."} {
		if _, err := usd(input); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}
