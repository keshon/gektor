// Package spend estimates API charges locally. It does not query provider billing.
package spend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/keshon/gektor/internal/llm"
)

// Meter owns no open file between calls; the ledger is read and replaced under
// a process lock. Safe for concurrent use by multiple stores and processes.
type Meter struct {
	path    string
	id      string
	account Account
	limit   int64

	snapshotMu   sync.Mutex // guards the cached snapshot and file identity
	snapshotFile os.FileInfo
	lastSnapshot Snapshot
}

// Open binds a meter to one account's ledger file.
func Open(path, id string, account Account) (*Meter, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("spend ledger needs an absolute path")
	}
	if id == "" {
		return nil, errors.New("spend account id is required")
	}

	var limit int64
	if account.LimitUSD != "" {
		var err error
		limit, err = usd(account.LimitUSD)
		if err != nil {
			return nil, err
		}
	}
	err := openLedger(path)
	if err != nil {
		return nil, err
	}
	return &Meter{path: path, id: id, account: account, limit: limit}, nil
}

func (m *Meter) AccountID() string { return m.id }

// The zero-time key preserves reconciliations written by earlier releases.
const legacyBudgetKey int64 = -62135596800000000 // time.Time{}.UnixMicro()

func microTime(t time.Time) time.Time {
	return time.UnixMicro(t.UnixMicro()).UTC()
}

func (m *Meter) budgetKey() int64 {
	if m.account.BudgetRevision != 0 {
		return m.account.BudgetRevision
	}
	return legacyBudgetKey
}

func (m *Meter) stageBaseline(ctx context.Context, amount string, now time.Time) (int64, error) {
	n, err := usd(amount)
	if err != nil {
		return 0, err
	}

	cutoff := microTime(now)
	revision := -cutoff.UnixMicro()
	var staged int64
	err = m.mutate(ctx, func(state *ledgerFile) error {
		account := state.account(m.id)
		bounds, totals := account.totals(m.budgetKey())
		if cutoff.Before(bounds.Cutoff) || totals.Pending != 0 {
			return errors.New("starting amount not saved: check for pending requests or a newer reconciliation")
		}
		if account.sync(revision) != nil {
			return errors.New("starting amount not saved: check for pending requests or a newer reconciliation")
		}
		account.Syncs = append(account.Syncs, syncRecord{BudgetKey: revision, Through: cutoff, Amount: n})
		staged = revision
		return nil
	})
	return staged, err
}

// Sync replaces the account's baseline. Recover permits clearing an
// abandoned pending entry; the operator must first stop all relevant runs.
func (m *Meter) Sync(ctx context.Context, amount string, through, now time.Time, recoverPending bool) error {
	n, err := usd(amount)
	if err != nil {
		return err
	}
	if through.After(now) {
		return fmt.Errorf("panel cutoff is in the future (current time %s)", now.UTC().Format(time.RFC3339))
	}

	cutoff := microTime(through)
	return m.mutate(ctx, func(state *ledgerFile) error {
		account := state.account(m.id)
		key := m.budgetKey()
		existing := account.sync(key)
		previous := time.UnixMicro(key - 1).UTC()
		if existing != nil {
			previous = existing.Through
		}

		if !recoverPending {
			for _, call := range account.Calls {
				if call.State == "pending" && call.Started.After(previous) && !call.Started.After(cutoff) {
					return errors.New("sync not applied: cutoff predates the last sync or covers a pending request; check spend status")
				}
			}
		}
		if existing != nil {
			if cutoff.Before(existing.Through) {
				return errors.New("sync not applied: cutoff predates the last sync or covers a pending request; check spend status")
			}
			existing.Through, existing.Amount = cutoff, n
		} else {
			account.Syncs = append(account.Syncs, syncRecord{BudgetKey: key, Through: cutoff, Amount: n})
		}
		account.compactReconciledCalls()
		return nil
	})
}

type Snapshot struct {
	Account                               string
	Baseline, Delta, Limit                int64
	Synced, NeedsResync                   bool
	BalanceMode                           bool
	Uncertain429                          int
	Through                               time.Time
	Pending, Unpriced, Bounded, Estimated int
}

func (s Snapshot) Total() int64     { return s.Baseline + s.Delta }
func (s Snapshot) Remaining() int64 { return max(0, s.Limit-s.Total()) }
func (s Snapshot) hasTarget() bool  { return s.Limit > 0 || s.BalanceMode }
func (s Snapshot) targetReached() bool {
	return s.hasTarget() && s.Synced && !s.NeedsResync && s.Total() >= s.Limit
}
func Dollars(amount int64) string { return fmt.Sprintf("$%.2f", float64(amount)/micro) }

func (m *Meter) Snapshot(ctx context.Context) (Snapshot, error) {
	err := ctx.Err()
	if err != nil {
		return Snapshot{}, err
	}

	m.snapshotMu.Lock()
	defer m.snapshotMu.Unlock()

	info, err := os.Stat(m.path)
	if err != nil && !os.IsNotExist(err) {
		return Snapshot{}, err
	}
	if info != nil && m.snapshotFile != nil && os.SameFile(info, m.snapshotFile) &&
		info.Size() == m.snapshotFile.Size() && info.ModTime().Equal(m.snapshotFile.ModTime()) {
		return m.lastSnapshot, ctx.Err()
	}
	state, err := readLedger(m.path)
	if err != nil {
		return Snapshot{}, err
	}
	err = ctx.Err()
	if err != nil {
		return Snapshot{}, err
	}

	m.lastSnapshot = m.snapshot(&state)
	m.snapshotFile = info
	return m.lastSnapshot, nil
}

func (m *Meter) snapshot(state *ledgerFile) Snapshot {
	s := Snapshot{Account: m.id, Limit: m.limit, BalanceMode: m.account.BalanceMode}
	bounds, totals := state.Accounts[m.id].totals(m.budgetKey())
	s.Delta = totals.Delta
	s.Pending = totals.Pending
	s.Unpriced = totals.Unpriced
	s.Bounded = totals.Bounded
	s.Estimated = totals.Estimated
	s.Uncertain429 = totals.Uncertain429
	if bounds.Baseline != nil {
		s.Synced, s.Baseline = true, *bounds.Baseline
		s.Through = bounds.Cutoff
	}
	s.NeedsResync = s.Synced && bounds.Cutoff.UnixMicro() < m.account.SyncAfter
	return s
}

func (m *Meter) begin(ctx context.Context, now time.Time) (int64, error) {
	var id int64
	err := m.mutate(ctx, func(state *ledgerFile) error {
		started := microTime(now)
		account := state.account(m.id)
		// A newly recorded call cannot already be covered by the dashboard baseline.
		cutoff := account.bounds(m.budgetKey()).Cutoff
		if !started.After(cutoff) {
			started = cutoff.Add(time.Microsecond)
		}
		if account.NextCallID == 0 {
			account.NextCallID = 1
		}
		id = account.NextCallID
		account.NextCallID++
		account.Calls = append(account.Calls, callRecord{ID: id, Started: started, State: "pending"})
		return nil
	})
	return id, err
}

func (m *Meter) Call(ctx context.Context, model string, call func(context.Context) (llm.ChatResponse, error)) (llm.ChatResponse, error) {
	const ledgerTimeout = time.Second
	start, cancelStart := context.WithTimeout(ctx, ledgerTimeout)
	id, err := m.begin(start, time.Now())
	cancelStart()
	if err != nil {
		slog.Warn("Could not record API spend; the request is not blocked. Check the spend ledger permissions and refresh the estimate from your provider dashboard in /spend.", "account", m.id, "error", err)
		return call(ctx)
	}
	rate, priced := m.account.rate(model)
	callCtx, attempts := llm.TrackRequestAttempts(ctx)
	response, callErr := call(callCtx)
	// Cancellation of inference must not cancel completion of the ledger entry.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), ledgerTimeout)
	defer cancel()
	amount, partial, unpriced := rate.quote(response.Usage)
	state := "priced"
	api, isAPI := llm.AsAPIError(callErr)
	noUsage := response.Usage.PromptTokens == 0 && response.Usage.CompletionTokens == 0
	msg := response.Message
	hasOutput := msg.Content != "" || msg.Reasoning != "" || len(msg.ToolCalls) != 0
	rejected := noUsage && !hasOutput && isAPI && api.Status >= 400 && api.Status < 500 && api.Status != 408
	switch {
	case errors.Is(callErr, llm.ErrStreamUnsupported), rejected:
		state = "rejected"
		amount = 0
	case isAPI && api.Status == http.StatusTooManyRequests && (!priced || unpriced || response.Usage.Estimated):
		// A provider cooldown is retryable even when the final charge is unknown.
		if !priced || unpriced {
			amount = 0
		}
		state = "uncertain_429"
	case !priced || unpriced:
		state = "unpriced"
		amount = 0
	case response.Usage.Estimated:
		state = "estimated"
	case partial:
		state = "bounded"
	}
	err = m.finish(finish, id, amount, state, attempts)
	if err != nil {
		slog.Warn("Could not save API spend for this request. Check the spend ledger permissions and refresh the estimate from your provider dashboard in /spend.", "account", m.id, "error", err)
	}
	return response, callErr
}

func (m *Meter) finish(ctx context.Context, id, amount int64, state string, attempts *llm.RequestAttempts) error {
	replaced, finalStart := attempts.Replaced()
	return m.mutate(ctx, func(ledger *ledgerFile) error {
		account := ledger.Accounts[m.id]
		if account == nil && len(replaced) == 0 {
			return nil
		}
		if account == nil {
			account = ledger.account(m.id)
		}

		for _, started := range replaced {
			if account.NextCallID == 0 {
				account.NextCallID = 1
			}
			account.Calls = append(account.Calls, callRecord{ID: account.NextCallID, Started: microTime(started), State: "unpriced"})
			account.NextCallID++
		}
		for i := range account.Calls {
			if account.Calls[i].ID != id {
				continue
			}
			if len(replaced) != 0 {
				account.Calls[i].Started = microTime(finalStart)
			}
			account.Calls[i].Amount = amount
			account.Calls[i].State = state
			break
		}
		return nil
	})
}
