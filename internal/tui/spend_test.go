package tui

import (
	"testing"
	"time"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/spend"
)

const spendTestURL = "https://api.openai.com/v1"

func TestSpendSetupFromAgentPreservesSessionOnRestart(t *testing.T) {
	path := spendTestConfig(t)
	m := settingsModel(t)
	m.launch.Env.BackendKind = "openai"
	m.launch.BackendURL = spendTestURL
	m.agent.Action("/spend")
	m.Update(nil)

	focusSetting(m, "limit")
	replaceFormText(m, "20.00")
	for _, field := range formSnapshot(m).Fields {
		if field.Key == "cycle" || field.Key == "reset-day" {
			t.Fatalf("unexpected budget cycle field: %s", field.Key)
		}
	}
	m.applyForm()
	cfg, err := spend.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	id, account := cfg.Match(spendTestURL)
	if id != "openai-personal" || account.LimitUSD != "20.00" {
		t.Fatalf("saved %q: %+v", id, account)
	}
	next := m.modeChange
	if next == nil || next.Draft != "unfinished draft" || next.Directory != snapshotOf(m).Directory || len(next.History) != 3 {
		t.Fatalf("relaunch lost session state: %+v", next)
	}

	meter, err := app.OpenSpend("openai", spendTestURL)
	if err != nil || meter == nil {
		t.Fatalf("saved account did not bind on next launch: %v", err)
	}
	defer meter.Close()
	snapshot, err := meter.Snapshot(t.Context())
	if err != nil || snapshot.Synced || spend.Dollars(snapshot.Limit) != "$20.00" {
		t.Fatalf("next launch has wrong spend settings: %+v, %v", snapshot, err)
	}
}

func TestSpendSyncUsesExplicitPanelCutoff(t *testing.T) {
	path := spendTestConfig(t)
	account := spend.Account{Endpoint: spendTestURL, LimitUSD: "20"}
	err := spend.SaveAccount(path, "personal", account)
	if err != nil {
		t.Fatal(err)
	}
	meter, err := app.OpenSpend("openai", spendTestURL)
	if err != nil || meter == nil {
		t.Fatalf("opening meter: %v", err)
	}
	defer meter.Close()
	client, err := app.NewBackend(t.Context(), app.BackendOptions{Kind: "openai", URL: spendTestURL, Model: "gpt-6.2-sol", APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	client.AttachSpend(meter)

	m := settingsModel(t)
	m.launch.Env.BackendKind = "openai"
	m.launch.Env.Client = client
	m.launch.BackendURL = spendTestURL
	panelCutoff := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	m.command("/spend-sync")
	fields := formSnapshot(m).Fields
	if len(fields) != 2 || fields[0].Key != "amount" || fields[1].Key != "through" {
		t.Fatalf("expected panel total and cutoff fields: %+v", fields)
	}
	focusSetting(m, "amount")
	replaceFormText(m, "4.32")
	focusSetting(m, "through")
	replaceFormText(m, panelCutoff.Format(time.RFC3339))
	m.applyForm()
	after, err := meter.Snapshot(t.Context())
	if err != nil || !after.Synced || spend.Dollars(after.Baseline) != "$4.32" || !after.Through.Equal(panelCutoff) || m.modeChange != nil {
		t.Fatalf("sync should update the baseline without restart: %+v, %v", after, err)
	}
}

func TestSpendTrackingCanBeTurnedOffAndBackOn(t *testing.T) {
	path := spendTestConfig(t)
	account := spend.Account{Endpoint: spendTestURL, LimitUSD: "20"}
	err := spend.SaveAccount(path, "personal", account)
	if err != nil {
		t.Fatal(err)
	}
	meter, err := app.OpenSpend("openai", spendTestURL)
	if err != nil || meter == nil {
		t.Fatalf("opening meter: %v", err)
	}
	defer meter.Close()
	now := time.Now()
	err = meter.Sync(t.Context(), "4.32", now, now, false)
	if err != nil {
		t.Fatal(err)
	}

	m := settingsModel(t)
	m.launch.Env.BackendKind = "openai"
	m.launch.BackendURL = spendTestURL
	m.command("/spend")
	focusSetting(m, "tracking")
	replaceFormText(m, "off")
	m.applyForm()

	next, err := app.OpenSpend("openai", spendTestURL)
	if err != nil || next != nil || m.modeChange == nil {
		t.Fatalf("tracking should be off after restart: meter=%v, err=%v", next, err)
	}
	err = spend.SaveAccount(path, "personal", account)
	if err != nil {
		t.Fatal(err)
	}
	next, err = app.OpenSpend("openai", spendTestURL)
	if err != nil || next == nil {
		t.Fatalf("reopening meter: %v", err)
	}
	defer next.Close()
	s, err := next.Snapshot(t.Context())
	if err != nil || !s.NeedsResync || spend.Dollars(s.Baseline) != "$4.32" || spend.Dollars(s.Limit) != "$20.00" {
		t.Fatalf("re-enabling should retain history but require a new sync: %+v, %v", s, err)
	}
}

func spendTestConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	path, _, err := spend.Paths()
	if err != nil {
		t.Fatal(err)
	}
	return path
}
