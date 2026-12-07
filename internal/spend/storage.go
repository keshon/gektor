package spend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/keshon/gektor/internal/filelock"
)

const storeVersion = 1

// The ledger is one readable file. Accounts stay together so calls can be
// compared and reconciled without opening a database.
type ledgerFile struct {
	Version  int                       `json:"version"`
	Accounts map[string]*ledgerAccount `json:"accounts,omitempty"`
}

type ledgerAccount struct {
	NextCallID int64        `json:"next_call_id"`
	Syncs      []syncRecord `json:"syncs,omitempty"`
	Calls      []callRecord `json:"calls,omitempty"`
}

type syncRecord struct {
	BudgetKey int64     `json:"budget_key"`
	Through   time.Time `json:"through"`
	Amount    int64     `json:"amount_micro_usd"`
}

type callRecord struct {
	ID      int64     `json:"id"`
	Started time.Time `json:"started"`
	Amount  int64     `json:"amount_micro_usd"`
	State   string    `json:"state"`
}

func openLedger(path string) error {
	dir := filepath.Dir(path)
	err := os.MkdirAll(dir, 0700)
	if err != nil {
		return err
	}

	return filelock.With(context.Background(), dir, func() error {
		_, err := os.Stat(path)
		if err == nil {
			_, err = readLedger(path)
			return err
		}
		if !os.IsNotExist(err) {
			return err
		}

		return writeLedger(path, ledgerFile{Version: storeVersion})
	})
}

func (m *Meter) mutate(ctx context.Context, fn func(*ledgerFile) error) error {
	return filelock.With(ctx, filepath.Dir(m.path), func() error {
		state, err := readLedger(m.path)
		if err != nil {
			return err
		}

		err = fn(&state)
		if err != nil {
			return err
		}

		err = ctx.Err()
		if err != nil {
			return err
		}

		return writeLedger(m.path, state)
	})
}

func readLedger(path string) (ledgerFile, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return ledgerFile{Version: storeVersion}, nil
	}
	if err != nil {
		return ledgerFile{}, err
	}

	var state ledgerFile
	err = json.Unmarshal(data, &state)
	if err != nil {
		return ledgerFile{}, fmt.Errorf("read spend ledger: %w", err)
	}

	err = state.validate()
	if err != nil {
		return ledgerFile{}, fmt.Errorf("read spend ledger: %w", err)
	}

	return state, nil
}

func writeLedger(path string, state ledgerFile) error {
	state.Version = storeVersion
	err := state.validate()
	if err != nil {
		return err
	}
	state.sort()

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	file, err := os.CreateTemp(filepath.Dir(path), ".ledger-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary) // A successful rename consumes the temporary path.

	_, err = file.Write(data)
	if err != nil {
		_ = file.Close()
		return err
	}

	err = file.Sync()
	if err != nil {
		_ = file.Close()
		return err
	}

	err = file.Close()
	if err != nil {
		return err
	}

	return os.Rename(temporary, path)
}

func (f *ledgerFile) account(id string) *ledgerAccount {
	if f.Accounts == nil {
		f.Accounts = make(map[string]*ledgerAccount)
	}
	account := f.Accounts[id]
	if account == nil {
		account = &ledgerAccount{}
		f.Accounts[id] = account
	}
	return account
}

func (a *ledgerAccount) sync(budgetKey int64) *syncRecord {
	if a == nil {
		return nil
	}
	for i := range a.Syncs {
		if a.Syncs[i].BudgetKey == budgetKey {
			return &a.Syncs[i]
		}
	}
	return nil
}

type ledgerBounds struct {
	Baseline *int64
	Cutoff   time.Time
}

// An open window may still read an older baseline. Keep everything any
// recorded baseline needs, and keep pending calls until completion.
func (a *ledgerAccount) compactReconciledCalls() {
	cutoff := a.Syncs[0].Through
	for _, baseline := range a.Syncs[1:] {
		if baseline.Through.Before(cutoff) {
			cutoff = baseline.Through
		}
	}
	kept := a.Calls[:0]
	for _, call := range a.Calls {
		if call.State == "pending" || call.Started.After(cutoff) {
			kept = append(kept, call)
		}
	}
	a.Calls = kept
}

func (a *ledgerAccount) bounds(budgetKey int64) ledgerBounds {
	record := a.sync(budgetKey)
	if record == nil {
		return ledgerBounds{Cutoff: time.UnixMicro(budgetKey - 1).UTC()}
	}
	baseline := record.Amount
	return ledgerBounds{Baseline: &baseline, Cutoff: record.Through}
}

type callTotals struct {
	Delta        int64
	Pending      int
	Unpriced     int
	Bounded      int
	Estimated    int
	Uncertain429 int
}

func (a *ledgerAccount) totals(budgetKey int64) (ledgerBounds, callTotals) {
	bounds := a.bounds(budgetKey)
	var totals callTotals
	if a == nil {
		return bounds, totals
	}

	for _, call := range a.Calls {
		if !call.Started.After(bounds.Cutoff) {
			continue
		}
		totals.Delta += call.Amount
		switch call.State {
		case "pending":
			totals.Pending++
		case "unpriced":
			totals.Unpriced++
		case "bounded":
			totals.Bounded++
		case "uncertain_429":
			totals.Uncertain429++
		case "estimated", "partial":
			totals.Estimated++
		}
	}
	return bounds, totals
}

func (f *ledgerFile) sort() {
	for _, account := range f.Accounts {
		sort.Slice(account.Syncs, func(i, j int) bool {
			return account.Syncs[i].BudgetKey < account.Syncs[j].BudgetKey
		})
		sort.Slice(account.Calls, func(i, j int) bool {
			if !account.Calls[i].Started.Equal(account.Calls[j].Started) {
				return account.Calls[i].Started.Before(account.Calls[j].Started)
			}
			return account.Calls[i].ID < account.Calls[j].ID
		})
	}
}

func (f ledgerFile) validate() error {
	if f.Version != storeVersion {
		return fmt.Errorf("unsupported spend ledger version %d", f.Version)
	}

	for id, account := range f.Accounts {
		if id == "" {
			return fmt.Errorf("spend account has an empty id")
		}
		if account == nil {
			return fmt.Errorf("spend account %q is empty", id)
		}
		if account.NextCallID < 0 {
			return fmt.Errorf("spend account %q has a negative call sequence", id)
		}

		keys := make(map[int64]bool, len(account.Syncs))
		for _, sync := range account.Syncs {
			if keys[sync.BudgetKey] {
				return fmt.Errorf("spend account %q has duplicate sync budgets", id)
			}
			if sync.Amount < 0 {
				return fmt.Errorf("spend account %q has a negative baseline", id)
			}
			keys[sync.BudgetKey] = true
		}

		ids := make(map[int64]bool, len(account.Calls))
		for _, call := range account.Calls {
			if call.ID <= 0 || ids[call.ID] {
				return fmt.Errorf("spend account %q has an invalid call id", id)
			}
			if call.Amount < 0 {
				return fmt.Errorf("spend account %q has a negative call amount", id)
			}
			if !knownCallState(call.State) {
				return fmt.Errorf("spend account %q has an unknown call state %q", id, call.State)
			}
			ids[call.ID] = true
			if call.ID >= account.NextCallID {
				return fmt.Errorf("spend account %q call sequence is behind its records", id)
			}
		}
	}
	return nil
}

func knownCallState(state string) bool {
	switch state {
	case "pending", "priced", "rejected", "unpriced", "bounded", "uncertain_429", "estimated", "partial":
		return true
	default:
		return false
	}
}
