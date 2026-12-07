package spend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConcurrentAccountAndBudgetSavesKeepBothAccounts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "accounts.json")
	ledger := filepath.Join(dir, "ledger.json")
	results := make(chan error, 2)
	go func() {
		results <- SaveAccount(path, "first", Account{Endpoint: "https://first.example/v1"})
	}()
	go func() {
		results <- SaveBudget(t.Context(), path, ledger, BudgetUpdate{
			AccountID: "second", Endpoint: "https://second.example/v1",
			StartingAmount: "2", LimitUSD: "10",
		})
	}()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	got, err := Load(path)
	if err != nil || len(got.Accounts) != 2 || got.Accounts["second"].BudgetRevision == 0 {
		t.Fatalf("lost an account or its baseline: %+v, %v", got, err)
	}
}

func TestSaveAccountKeepsOtherAccountsAndCustomTariffs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "accounts.json")
	original := `{"accounts":{
		"personal":{"endpoint":"https://api.example/v1","limit_usd":"10","billing_day":29,"no_reset":true,"soft_429":true,"rates":{"model":{"input":2,"output":5}}},
		"other":{"endpoint":"https://other.example/v1","limit_usd":"14"}
	}}`
	err := os.WriteFile(path, []byte(original), 0600)
	if err != nil {
		t.Fatal(err)
	}

	settings := Account{Endpoint: "https://api.example/v1/"}
	err = SaveAccount(path, "renamed", settings)
	if err == nil {
		t.Fatal("renaming an account would disconnect it from its ledger")
	}
	err = SaveAccount(path, "personal", settings)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	id, account := cfg.Match(settings.Endpoint)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "billing_day") || strings.Contains(string(data), "no_reset") || strings.Contains(string(data), "soft_429") {
		t.Fatal("save kept obsolete budget fields")
	}
	if id != "personal" || account.LimitUSD != "" || cfg.Accounts["other"].LimitUSD != "14" {
		t.Fatalf("unexpected accounts: %+v", cfg)
	}
	rate, ok := account.rate("model")
	if !ok || *rate.Input != 2 || *rate.Output != 5 {
		t.Fatalf("lost custom tariff: %+v", rate)
	}
}
