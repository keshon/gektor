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
