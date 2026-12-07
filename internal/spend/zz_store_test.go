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

func TestCompactionPreservesOlderBaselinesAndPendingCalls(t *testing.T) {
	first := time.Unix(100, 0)
	second := first.Add(time.Minute)
	account := ledgerAccount{
		Syncs: []syncRecord{{BudgetKey: 1, Through: first}, {BudgetKey: 2, Through: second}},
		Calls: []callRecord{
			{ID: 1, Started: first, State: "priced"},
			{ID: 2, Started: first, State: "pending"},
			{ID: 3, Started: second, State: "priced", Amount: 20},
		},
	}

	account.compactReconciledCalls()
	_, old := account.totals(1)
	_, current := account.totals(2)
	if len(account.Calls) != 2 || account.Calls[0].ID != 2 || old.Delta != 20 || current.Delta != 0 {
		t.Fatalf("compaction changed accounting: %+v, %+v, %+v", account.Calls, old, current)
	}
}

func openTest(t *testing.T, path, account string, config Account) *Meter {
	t.Helper()
	m, err := Open(path, account, config)
	if err != nil {
		t.Fatal(err)
	}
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
	s := snapshot(t, meter)
	if !s.targetReached() {
		t.Fatal("new threshold was not reported as reached")
	}
	_, err = meter.begin(ctx, s.Through.Add(2*time.Second))
	if err != nil {
		t.Fatal("the new threshold blocked a request", err)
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

func TestBalanceCountsDownAndWarnsAtZero(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.json")
	input := BudgetUpdate{AccountID: "personal", Endpoint: openAI, BalanceMode: true, StartingAmount: "2"}
	err := SaveBudget(ctx, config, ledger, input)
	if err != nil {
		t.Fatal(err)
	}
	meter := openSavedBudget(t, config, ledger)
	start := snapshot(t, meter).Through
	for i, want := range []string{"~$1.00", "~$0.00 · check spend"} {
		id, err := meter.begin(ctx, start.Add(time.Duration(i+1)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		setCall(t, meter, id, micro, "priced")
		if got := snapshot(t, meter).Badge(" · "); got != want {
			t.Fatalf("balance badge %q, want %q", got, want)
		}
	}
	if _, err := meter.begin(ctx, start.Add(3*time.Second)); err != nil {
		t.Fatal("estimated zero balance blocked a request", err)
	}
}

func TestPositiveBalanceContinuesAfterUnpricedCall(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	config, ledger := filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.json")
	input := BudgetUpdate{AccountID: "personal", Endpoint: openAI, BalanceMode: true, StartingAmount: "57.51"}
	err := SaveBudget(ctx, config, ledger, input)
	if err != nil {
		t.Fatal(err)
	}
	meter := openSavedBudget(t, config, ledger)
	const model = "gpt-6.2-sol"
	withoutUsage := llm.ChatResponse{Message: llm.Message{Content: "response without usage"}}
	_, err = meter.Call(ctx, model, func(context.Context) (llm.ChatResponse, error) {
		return withoutUsage, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	s := snapshot(t, meter)
	lines := strings.Join(s.Lines(" · "), "\n")
	if s.Unpriced != 1 || s.Badge(" · ") != "~$57.51+?" || !strings.Contains(lines, "Spend tracking is advisory. It never pauses requests.") || !strings.Contains(lines, "enter the current balance from the provider dashboard") {
		t.Fatalf("expected an uncertain balance with refresh instructions, got:\n%s", lines)
	}
	priced := llm.ChatResponse{Usage: llm.Usage{PromptTokens: 1000, CompletionTokens: 10}}
	_, err = meter.Call(ctx, model, func(context.Context) (llm.ChatResponse, error) {
		return priced, nil
	})
	if err != nil {
		t.Fatalf("positive balance blocked the next request: %v", err)
	}
	if after := snapshot(t, meter); after.Unpriced != 1 || after.Delta <= 0 {
		t.Fatalf("expected the warning to remain and the next call to be charged: %+v", after)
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
	if s := snapshot(t, reopened); !s.targetReached() {
		t.Fatal("crossing the month lost the reached-threshold warning")
	}
	_, err = reopened.begin(ctx, jan)
	if err != nil {
		t.Fatal("warning threshold blocked a request", err)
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
	err := meter.Sync(ctx, "4.32", now, now, false)
	if err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, meter); !s.Synced || s.Total() != 4_320_000 {
		t.Fatalf("fresh baseline not applied: %+v", s)
	}
}

func TestThresholdDoesNotBlockAcrossConnections(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "ledger #1.json")
	a := Account{Endpoint: openAI, LimitUSD: "5.00"}
	one, two := openTest(t, path, "same", a), openTest(t, path, "same", a)
	call := func(context.Context) (llm.ChatResponse, error) {
		return llm.ChatResponse{Usage: llm.Usage{CompletionTokens: 2000, CacheReadKnown: true}}, nil
	}
	if _, err := one.Call(ctx, "gpt-6.2-sol", call); err != nil {
		t.Fatal("missing sync blocked the call", err)
	}
	now := time.Now()
	if err := one.Sync(ctx, "4.99", now, now, false); err != nil {
		t.Fatal(err)
	}
	if _, err := one.Call(ctx, "unknown", call); err != nil {
		t.Fatal("unknown model blocked the call", err)
	}
	_, err := one.Call(ctx, "gpt-6.2-sol", func(context.Context) (llm.ChatResponse, error) {
		if _, err := two.Call(ctx, "gpt-6.2-sol", call); err != nil {
			t.Error("pending request blocked a second call", err)
		}
		return llm.ChatResponse{Usage: llm.Usage{CompletionTokens: 2000, CacheReadKnown: true}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s := snapshot(t, two); s.Total() != 5_030_000 || s.Pending != 0 || s.Unpriced != 1 || !s.targetReached() {
		t.Fatalf("snapshot: %+v", s)
	}
	if _, err := two.Call(ctx, "gpt-6.2-sol", call); err != nil {
		t.Fatal("threshold blocked the call", err)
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
	if _, err := m.begin(ctx, time.Now()); err != nil {
		t.Fatal("unpriced attempt blocked a request", err)
	}
}

func TestPartial429SpendPolicy(t *testing.T) {
	ctx := t.Context()
	account := Account{Endpoint: openAI, LimitUSD: "20"}
	m := openTest(t, filepath.Join(t.TempDir(), "ledger.json"), "a", account)
	sync := func(amount string) {
		t.Helper()
		now := time.Now()
		err := m.Sync(ctx, amount, now, now, false)
		if err != nil {
			t.Fatal(err)
		}
	}
	sync("1")
	call := func(response llm.ChatResponse, callErr error) error {
		_, err := m.Call(ctx, "gpt-6.2-sol", func(context.Context) (llm.ChatResponse, error) { return response, callErr })
		return err
	}

	limitErr := &llm.APIError{Status: 429}
	err := call(llm.ChatResponse{}, limitErr)
	if !errors.Is(err, limitErr) || snapshot(t, m).Uncertain429 != 0 {
		t.Fatal("429 before output should not be recorded as uncertain", err)
	}
	partial := llm.ChatResponse{Message: llm.Message{Content: "partial"}}
	err = call(partial, limitErr)
	if !errors.Is(err, limitErr) {
		t.Fatal(err)
	}
	s := snapshot(t, m)
	wantBadge := "~$1.00+? · $19.00 to threshold"
	if s.Uncertain429 != 1 || s.Pending != 0 || s.Badge(" · ") != wantBadge {
		t.Fatalf("unexpected snapshot: %+v (%s)", s, s.Badge(" · "))
	}

	priced := llm.ChatResponse{Usage: llm.Usage{PromptTokens: 1000, CompletionTokens: 10}}
	m = openTest(t, m.path, "a", account)
	err = call(priced, nil)
	if err != nil {
		t.Fatalf("persisted partial 429 blocked retry: %v", err)
	}
	sync("1")
	if snapshot(t, m).Uncertain429 != 0 {
		t.Fatal("reconciliation did not cover the 429")
	}

	otherErr := errors.New("stream disconnected")
	err = call(partial, otherErr)
	if !errors.Is(err, otherErr) {
		t.Fatal(err)
	}
	err = call(priced, nil)
	if err != nil || snapshot(t, m).Unpriced != 1 {
		t.Fatal("unknown non-429 usage should warn without blocking", err)
	}
	sync("20")
	err = call(priced, nil)
	if err != nil {
		t.Fatal("threshold blocked a request", err)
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

func TestSpendWarningsExplainMissingBaselineAndPendingCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	m := openTest(t, path, "personal", Account{Endpoint: openAI, LimitUSD: "20"})
	now := time.Now()
	_, err := m.begin(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Join(snapshot(t, m).Lines(" · "), "\n")
	for _, guidance := range []string{"Enter a fresh amount from the provider dashboard in /spend", "Wait for active requests to finish"} {
		if !strings.Contains(lines, guidance) {
			t.Fatalf("missing guidance %q:\n%s", guidance, lines)
		}
	}
}

func TestLedgerErrorsDoNotChangeProviderOutcome(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	meter := openTest(t, path, "personal", Account{Endpoint: openAI})
	ctx := t.Context()
	providerErr := errors.New("provider disconnected")
	response := llm.ChatResponse{Message: llm.Message{Content: "partial output"}}
	corrupt := func() {
		t.Helper()
		err := os.WriteFile(path, []byte("invalid ledger"), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Break the ledger after admission, then call again with it already broken.
	for i := range 2 {
		out, err := meter.Call(ctx, "gpt-6.2-sol", func(context.Context) (llm.ChatResponse, error) {
			if i == 0 {
				corrupt()
			}
			return response, providerErr
		})
		if err != providerErr || out.Message.Content != response.Message.Content {
			t.Fatalf("attempt %d: accounting changed the provider result: %+v, %v", i, out, err)
		}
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

func TestEstimatedCountsWarnWithoutBlocking(t *testing.T) {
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
	usage.Estimated = false
	_, err = m.Call(ctx, "gpt-6.2-sol", call)
	if err != nil {
		t.Fatal("estimated token counts blocked the call", err)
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
