package spend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/filelock"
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

// The tests write durable fields directly rather than going through a model
// call, so they can exercise accounting boundaries without network fixtures.
func mutateTestLedger(t *testing.T, m *Meter, fn func(*ledgerFile) error) {
	t.Helper()
	err := m.mutate(t.Context(), fn)
	if err != nil {
		t.Fatal(err)
	}
}

func setCall(t *testing.T, m *Meter, id, amount int64, callState string) {
	t.Helper()
	mutateTestLedger(t, m, func(state *ledgerFile) error {
		account := state.Accounts[m.id]
		if account == nil {
			return errors.New("missing spend account")
		}
		for i := range account.Calls {
			if account.Calls[i].ID == id {
				account.Calls[i].Amount = amount
				account.Calls[i].State = callState
				return nil
			}
		}
		return fmt.Errorf("missing call %d", id)
	})
}

func addSync(t *testing.T, m *Meter, key, through, amount int64) {
	t.Helper()
	mutateTestLedger(t, m, func(state *ledgerFile) error {
		account := state.account(m.id)
		account.Syncs = append(account.Syncs, syncRecord{
			BudgetKey: key,
			Through:   time.UnixMicro(through).UTC(),
			Amount:    amount,
		})
		return nil
	})
}

func TestSaveBudgetReplacesTotalAndKeepsCounting(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.json")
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
		setCall(t, meter, id, amount, "priced")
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
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.json")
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
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.json")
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
		setCall(t, meter, id, micro, "priced")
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
	path := filepath.Join(t.TempDir(), "ledger.json")
	account := Account{Endpoint: openAI, LimitUSD: "20"}
	meter := openTest(t, path, "personal", account)
	dec := time.Date(2026, time.December, 28, 12, 0, 0, 0, time.UTC)
	jan := dec.AddDate(0, 1, 0)
	// The previous release stored open-ended reconciliations under the zero-time key.
	legacyKey := time.Time{}.UnixMicro()
	addSync(t, meter, legacyKey, dec.UnixMicro(), 19990000)
	id, err := meter.begin(ctx, dec.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	setCall(t, meter, id, 20000, "priced")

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
	path := filepath.Join(t.TempDir(), "ledger.json")
	meter := openTest(t, path, "personal", Account{LimitUSD: "20"})
	now := time.Date(2026, time.December, 28, 12, 0, 0, 0, time.UTC)
	month := now.AddDate(0, 0, -1).UnixMicro()
	addSync(t, meter, month, now.UnixMicro(), 1000000)
	if s := snapshot(t, meter); s.Synced {
		t.Fatalf("monthly baseline was reused: %+v", s)
	}
	_, err := meter.begin(ctx, now.Add(time.Second))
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
	path := filepath.Join(t.TempDir(), "ledger #1.json")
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
	path := filepath.Join(t.TempDir(), "ledger.json")
	a := Account{}
	m := openTest(t, path, "one", a)
	start := time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC)
	early, late, now := start.Add(time.Hour), start.Add(2*time.Hour), start.Add(3*time.Hour)
	for _, at := range []time.Time{early, late} {
		id, err := m.begin(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		setCall(t, m, id, 20000, "priced")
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
	m := openTest(t, filepath.Join(t.TempDir(), "ledger.json"), "a", Account{Endpoint: openAI, LimitUSD: "20"})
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
			m := openTest(t, filepath.Join(t.TempDir(), "ledger.json"), "a", Account{Endpoint: openAI, LimitUSD: "20", Soft429: soft})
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

func TestLedgerIsOneReadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	m := openTest(t, path, "personal", Account{Endpoint: openAI, LimitUSD: "20"})
	now := time.Now()
	err := m.Sync(t.Context(), "1", now.Add(-time.Second), now, false)
	if err != nil {
		t.Fatal(err)
	}
	id, err := m.begin(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	setCall(t, m, id, 250000, "priced")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state ledgerFile
	err = json.Unmarshal(data, &state)
	if err != nil {
		t.Fatal(err)
	}
	if state.Version != storeVersion || state.Accounts["personal"] == nil || len(state.Accounts["personal"].Calls) != 1 {
		t.Fatalf("unreadable ledger contents: %+v", state)
	}
	if strings.Contains(string(data), "sqlite") {
		t.Fatal("ledger mentions SQLite")
	}
	if !strings.Contains(string(data), `"started": "`) {
		t.Fatal("timestamps are not readable dates")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("ledger mode is %o", info.Mode().Perm())
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(path), "ledger.sqlite"))
	if !os.IsNotExist(err) {
		t.Fatal("SQLite ledger side file exists")
	}

	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name() != filepath.Base(path) && file.Name() != filelock.Name {
			t.Fatalf("unexpected ledger storage entry: %s", file.Name())
		}
	}
}

func TestSpendRejectionExplainsMissingBaselineAndPendingCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	m := openTest(t, path, "personal", Account{Endpoint: openAI, LimitUSD: "20"})
	now := time.Now()
	_, err := m.begin(t.Context(), now)
	if err == nil || !strings.Contains(err.Error(), "enter a starting amount in /spend") {
		t.Fatalf("expected starting amount guidance: %v", err)
	}

	err = m.Sync(t.Context(), "3", now.Add(-time.Second), now, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.begin(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.begin(t.Context(), now)
	if err == nil || !strings.Contains(err.Error(), "in flight or was interrupted") {
		t.Fatalf("expected pending-request guidance in rejection: %v", err)
	}
}

func TestCorruptLedgerIsRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	err := os.WriteFile(path, []byte(`{"version":1,"accounts":{}} trailing`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(path, "personal", Account{Endpoint: openAI})
	if err == nil {
		t.Fatal("corrupt ledger was accepted")
	}
}

func TestOpenRequiresAbsolutePathAndAccountID(t *testing.T) {
	if _, err := Open("ledger.json", "personal", Account{Endpoint: openAI}); err == nil {
		t.Fatal("relative ledger path was accepted")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "ledger.json"), "", Account{Endpoint: openAI}); err == nil {
		t.Fatal("empty account id was accepted")
	}
}

func TestCappedAccountPausesOnEstimatedCountsButAcceptsBoundedPrices(t *testing.T) {
	ctx := t.Context()
	m := openTest(t, filepath.Join(t.TempDir(), "ledger.json"), "a", Account{Endpoint: openAI, LimitUSD: "20"})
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
