package spend

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

func openTest(t *testing.T, path, account string, config Account) *Meter {
	t.Helper()
	m, err := Open(path, account, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func snapshot(t *testing.T, m *Meter) Snapshot {
	t.Helper()
	s, err := m.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSaveBudgetReplacesTotalAndKeepsCounting(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.sqlite")
	input := BudgetUpdate{AccountID: "personal", Endpoint: openAI, LimitUSD: "20"}
	err := SaveBudget(ctx, config, ledger, input)
	if err == nil {
		t.Fatal("new cap accepted without a starting total")
	}
	input.StartingAmount = "19"
	err = SaveBudget(ctx, config, ledger, input)
	if err != nil {
		t.Fatal(err)
	}
	meter := openSavedBudget(t, config, ledger)
	addCharge := func(start time.Time, amount int64) {
		t.Helper()
		id, err := meter.begin(ctx, start)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := meter.db.ExecContext(ctx, `UPDATE spend_calls SET amount=?,state='priced' WHERE id=?`, amount, id); err != nil {
			t.Fatal(err)
		}
	}
	// Use the real present for the first charge, so the next Save covers it.
	addCharge(snapshot(t, meter).Through.Add(time.Microsecond), micro)
	input.StartingAmount = ""
	err = SaveBudget(ctx, config, ledger, input)
	if err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, meter); s.Total() != 20*micro || s.Delta != micro {
		t.Fatalf("blank total reset existing charges: %+v", s)
	}
	input.StartingAmount = "0"
	err = SaveBudget(ctx, config, ledger, input)
	if err != nil {
		t.Fatal(err)
	}
	meter = openSavedBudget(t, config, ledger)
	if s := snapshot(t, meter); s.Total() != 0 || !s.Synced {
		t.Fatalf("old charges carried into the manually reset budget: %+v", s)
	}
	addCharge(snapshot(t, meter).Through.Add(time.Second), 20*micro)
	if _, err := meter.begin(ctx, snapshot(t, meter).Through.Add(2*time.Second)); err == nil {
		t.Fatal("request admitted after new budget reached its limit")
	}
}

func openSavedBudget(t *testing.T, config, ledger string) *Meter {
	t.Helper()
	cfg, err := Load(config)
	if err != nil {
		t.Fatal(err)
	}
	return openTest(t, ledger, "personal", cfg.Accounts["personal"])
}

func TestUnpublishedBudgetDoesNotChangeActiveTotal(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.sqlite")
	input := BudgetUpdate{AccountID: "personal", Endpoint: openAI, StartingAmount: "19", LimitUSD: "20"}
	err := SaveBudget(ctx, config, ledger, input)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(config)
	if err != nil {
		t.Fatal(err)
	}
	meter := openSavedBudget(t, config, ledger)
	revision, err := meter.stageBaseline(ctx, "0", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	account := cfg.Accounts["personal"]
	account.BudgetRevision, account.LimitUSD = revision, "94"
	cfg.Accounts["personal"] = account

	// A failed replacement must leave the old config pointing at the old total.
	err = cfg.save(dir)
	if err == nil {
		t.Fatal("publishing over a directory succeeded")
	}
	reopened := openSavedBudget(t, config, ledger)
	s := snapshot(t, reopened)
	if s.Total() != 19*micro || s.Limit != 20*micro {
		t.Fatalf("unpublished budget changed active accounting: %+v", s)
	}
}

func TestBalanceCountsDownAndStopsAtZero(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.sqlite")
	input := BudgetUpdate{AccountID: "personal", Endpoint: openAI, BalanceMode: true, StartingAmount: "2"}
	err := SaveBudget(ctx, config, ledger, input)
	if err != nil {
		t.Fatal(err)
	}
	meter := openSavedBudget(t, config, ledger)
	account := meter.account
	start := snapshot(t, meter).Through
	for i, want := range []string{"~$1.00", "~$0.00 STOP"} {
		id, err := meter.begin(ctx, start.Add(time.Duration(i+1)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := meter.db.ExecContext(ctx, `UPDATE spend_calls SET amount=?,state='priced' WHERE id=?`, micro, id); err != nil {
			t.Fatal(err)
		}
		if got := snapshot(t, meter).Badge(); got != want {
			t.Fatalf("balance badge %q, want %q", got, want)
		}
	}
	if _, err := meter.begin(ctx, start.Add(3*time.Second)); err == nil {
		t.Fatal("empty balance allowed a request")
	}
	account.LimitUSD = "0"
	empty := openTest(t, ledger, "personal", account)
	if !empty.capped() {
		t.Fatal("entering zero must not disable the cap")
	}
}

func TestNoResetKeepsBaselineAndLocalChargesAcrossMonths(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	account := Account{Endpoint: openAI, LimitUSD: "20"}
	meter := openTest(t, path, "personal", account)
	dec := time.Date(2026, time.December, 28, 12, 0, 0, 0, time.UTC)
	jan := dec.AddDate(0, 1, 0)
	// The previous release stored open-ended reconciliations under the zero-time key.
	legacyKey := time.Time{}.UnixMicro()
	_, err := meter.db.ExecContext(ctx, `INSERT INTO spend_sync VALUES ('personal',?,?,19990000)`, legacyKey, dec.UnixMicro())
	if err != nil {
		t.Fatal(err)
	}
	id, err := meter.begin(ctx, dec.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	_, err = meter.db.ExecContext(ctx, `UPDATE spend_calls SET amount=20000,state='priced' WHERE id=?`, id)
	if err != nil {
		t.Fatal(err)
	}

	reopened := openTest(t, path, "personal", account)
	s := snapshot(t, reopened)
	if !s.Synced || s.Total() != 20_010_000 {
		t.Fatalf("budget changed across the calendar boundary: %+v", s)
	}
	_, err = reopened.begin(ctx, jan)
	if err == nil {
		t.Fatal("request admitted after reaching the open-ended limit")
	}
}

func TestLegacyMonthlyBaselineRequiresFreshSync(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	meter := openTest(t, path, "personal", Account{LimitUSD: "20"})
	now := time.Date(2026, time.December, 28, 12, 0, 0, 0, time.UTC)
	month := now.AddDate(0, 0, -1).UnixMicro()
	_, err := meter.db.ExecContext(ctx, `INSERT INTO spend_sync VALUES ('personal',?,?,1000000)`, month, now.UnixMicro())
	if err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, meter); s.Synced {
		t.Fatalf("monthly baseline was reused: %+v", s)
	}
	_, err = meter.begin(ctx, now.Add(time.Second))
	if err == nil {
		t.Fatal("capped request admitted using the monthly baseline")
	}
	err = meter.Sync(ctx, "4.32", now, now, false)
	if err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, meter); !s.Synced || s.Total() != 4_320_000 {
		t.Fatalf("fresh baseline not applied: %+v", s)
	}
}

func TestLimitAcrossConnections(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ledger #1.sqlite")
	a := Account{Endpoint: openAI, LimitUSD: "5.00"}
	one, two := openTest(t, path, "same", a), openTest(t, path, "same", a)
	notSent := func(context.Context) (llm.ChatResponse, error) {
		t.Error("blocked request was dispatched")
		return llm.ChatResponse{}, nil
	}
	if _, err := one.Call(ctx, "gpt-6.2-sol", notSent); err == nil {
		t.Fatal("missing sync did not block")
	}
	now := time.Now()
	if err := one.Sync(ctx, "4.99", now.Add(-time.Second), now, false); err != nil {
		t.Fatal(err)
	}
	if _, err := one.Call(ctx, "unknown", notSent); err == nil {
		t.Fatal("unknown model did not block")
	}
	_, err := one.Call(ctx, "gpt-6.2-sol", func(context.Context) (llm.ChatResponse, error) {
		if _, err := two.Call(ctx, "gpt-6.2-sol", notSent); err == nil {
			t.Error("concurrent request admitted")
		}
		return llm.ChatResponse{Usage: llm.Usage{CompletionTokens: 2000, CacheReadKnown: true}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, two); s.Total() != 5_010_000 || s.Pending != 0 {
		t.Fatalf("snapshot: %+v", s)
	}
	if _, err := two.Call(ctx, "gpt-6.2-sol", notSent); err == nil {
		t.Fatal("threshold did not block")
	}
}

func TestSyncCutoffReplacesBaselineAndKeepsLaterCalls(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	a := Account{}
	m := openTest(t, path, "one", a)
	start := time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC)
	early, late, now := start.Add(time.Hour), start.Add(2*time.Hour), start.Add(3*time.Hour)
	for _, at := range []time.Time{early, late} {
		id, err := m.begin(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.db.Exec(`UPDATE spend_calls SET state='priced',amount=20000 WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Sync(ctx, "4.32", early, now, false); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, m); s.Total() != 4_340_000 || s.Delta != 20_000 {
		t.Fatalf("snapshot: %+v", s)
	}
	if err := m.Sync(ctx, "4.40", late, now, false); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{early, now.Add(time.Second)} {
		if err := m.Sync(ctx, "1.00", at, now, false); err == nil {
			t.Fatalf("accepted invalid cutoff %s", at)
		}
	}
	again := openTest(t, path, "one", a)
	if s := snapshot(t, again); s.Total() != 4_400_000 || s.Delta != 0 {
		t.Fatalf("reopened snapshot: %+v", s)
	}
	if s := snapshot(t, openTest(t, path, "two", a)); s.Synced || s.Delta != 0 {
		t.Fatalf("other account: %+v", s)
	}
}

func TestPendingAndUnpricedRequireReconciliation(t *testing.T) {
	ctx := t.Context()
	m := openTest(t, filepath.Join(t.TempDir(), "ledger.sqlite"), "a", Account{Endpoint: openAI, LimitUSD: "20"})
	now := time.Now()
	if err := m.Sync(ctx, "0", now.Add(-time.Second), now, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.begin(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err := m.Sync(ctx, "1", now, now, false); err == nil {
		t.Fatal("normal sync covered a pending request")
	}
	if err := m.Sync(ctx, "1", now, now, true); err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, m); s.Total() != micro || s.Pending != 0 {
		t.Fatalf("recovery: %+v", s)
	}
	canceled, cancel := context.WithCancel(ctx)
	_, err := m.Call(canceled, "gpt-6.2-sol", func(context.Context) (llm.ChatResponse, error) { cancel(); return llm.ChatResponse{}, context.Canceled })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s := snapshot(t, m); s.Unpriced != 1 || s.Pending != 0 {
		t.Fatalf("interruption: %+v", s)
	}
	if _, err := m.begin(ctx, time.Now()); err == nil {
		t.Fatal("unpriced attempt should pause a capped account")
	}
}

func TestPartial429SpendPolicy(t *testing.T) {
	for _, soft := range []bool{false, true} {
		name := "strict"
		if soft {
			name = "soft"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			m := openTest(t, filepath.Join(t.TempDir(), "ledger.sqlite"), "a", Account{Endpoint: openAI, LimitUSD: "20", Soft429: soft})
			sync := func(amount string) {
				t.Helper()
				now := time.Now()
				if err := m.Sync(ctx, amount, now, now, false); err != nil {
					t.Fatal(err)
				}
			}
			sync("1")
			call := func(response llm.ChatResponse, callErr error) error {
				t.Helper()
				_, err := m.Call(ctx, "gpt-6.2-sol", func(context.Context) (llm.ChatResponse, error) { return response, callErr })
				return err
			}
			limitErr := &llm.APIError{Status: 429}
			if err := call(llm.ChatResponse{}, limitErr); !errors.Is(err, limitErr) || snapshot(t, m).Uncertain429 != 0 {
				t.Fatal("429 before output should not be recorded as uncertain", err)
			}
			partial := llm.ChatResponse{Message: llm.Message{Content: "partial"}}
			if err := call(partial, limitErr); !errors.Is(err, limitErr) {
				t.Fatal(err)
			}
			s := snapshot(t, m)
			wantBadge := "~$1.00+? · $19.00 left"
			if !soft {
				wantBadge += " STOP"
			}
			if s.Uncertain429 != 1 || s.Pending != 0 || s.Badge() != wantBadge {
				t.Fatalf("unexpected snapshot: %+v (%s)", s, s.Badge())
			}
			priced := llm.ChatResponse{Usage: llm.Usage{PromptTokens: 1000, CompletionTokens: 10}}
			if err := call(priced, nil); (err == nil) != soft {
				t.Fatalf("wrong admission after partial 429: %v", err)
			}
			sync("1")
			if snapshot(t, m).Uncertain429 != 0 {
				t.Fatal("reconciliation did not cover the 429")
			}
			otherErr := errors.New("stream disconnected")
			if err := call(partial, otherErr); !errors.Is(err, otherErr) {
				t.Fatal(err)
			}
			if err := call(priced, nil); err == nil || snapshot(t, m).Unpriced != 1 {
				t.Fatal("unknown non-429 usage must still block")
			}
			sync("20")
			if err := call(priced, nil); err == nil {
				t.Fatal("must still block at the threshold")
			}
		})
	}
}

func TestCappedAccountPausesOnEstimatedCountsButAcceptsBoundedPrices(t *testing.T) {
	ctx := t.Context()
	m := openTest(t, filepath.Join(t.TempDir(), "ledger.sqlite"), "a", Account{Endpoint: openAI, LimitUSD: "20"})
	now := time.Now()
	err := m.Sync(ctx, "0", now.Add(-time.Second), now, false)
	if err != nil {
		t.Fatal(err)
	}
	usage := llm.Usage{PromptTokens: 1000, CompletionTokens: 10}
	call := func(context.Context) (llm.ChatResponse, error) {
		return llm.ChatResponse{Usage: usage}, nil
	}
	_, err = m.Call(ctx, "gpt-6.2-sol", call)
	if err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, m); s.Bounded != 1 || s.Estimated != 0 {
		t.Fatal(s)
	}

	usage.Estimated = true
	_, err = m.Call(ctx, "gpt-6.2-sol", call)
	if err != nil {
		t.Fatal(err)
	}
	notSent := func(context.Context) (llm.ChatResponse, error) {
		t.Fatal("capped account dispatched after estimated token usage")
		return llm.ChatResponse{}, nil
	}
	_, err = m.Call(ctx, "gpt-6.2-sol", notSent)
	if err == nil {
		t.Fatal("expected a reconciliation requirement")
	}
	if s := snapshot(t, m); s.Unpriced != 0 || s.Estimated != 1 {
		t.Fatal(s)
	}

	now = time.Now()
	err = m.Sync(ctx, "1", now, now, false)
	if err != nil {
		t.Fatal(err)
	}
	usage.Estimated = false
	_, err = m.Call(ctx, "gpt-6.2-sol", call)
	if err != nil {
		t.Fatal(err)
	}
}
