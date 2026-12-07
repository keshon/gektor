package spend

import (
	"context"
	"errors"
	"time"
)

// BudgetUpdate accepts the amounts as entered, not the ledger's representation.
// An empty StartingAmount keeps the current estimate.
type BudgetUpdate struct {
	AccountID      string
	Endpoint       string
	Disabled       bool
	BalanceMode    bool
	StartingAmount string
	LimitUSD       string
}

// SaveBudget publishes the entered amount and limit together. The config names
// the active baseline; a staged baseline is invisible until the config is replaced.
func SaveBudget(ctx context.Context, configPath, ledgerPath string, input BudgetUpdate) error {
	return withAccountsLock(ctx, configPath, func() error {
		return saveBudget(ctx, configPath, ledgerPath, input)
	})
}

func saveBudget(ctx context.Context, configPath, ledgerPath string, input BudgetUpdate) error {
	cfg, err := Load(configPath)
	if err != nil {
		return err
	}

	id := input.AccountID
	account := cfg.Accounts[id]
	previous := account
	account.Endpoint = input.Endpoint
	account.Disabled = input.Disabled
	amount := input.StartingAmount
	if !input.Disabled {
		account.BalanceMode = input.BalanceMode
		account.LimitUSD = input.LimitUSD
		if input.BalanceMode {
			account.LimitUSD = previous.LimitUSD
			if amount != "" {
				account.LimitUSD, amount = amount, "0"
			}
		}
		if amount == "" && (previous.BalanceMode != input.BalanceMode || (input.BalanceMode && previous.Disabled)) {
			return errors.New("enter a starting amount for this mode (use 0 if nothing)")
		}
	}

	now := time.Now()
	err = cfg.updateAccount(id, account, now)
	if err != nil {
		return err
	}
	if input.Disabled || (amount == "" && account.LimitUSD == "") {
		return cfg.save(configPath)
	}

	account = cfg.Accounts[id]
	meter, err := Open(ledgerPath, id, account)
	if err != nil {
		return err
	}

	if amount == "" {
		snapshot, snapshotErr := meter.Snapshot(ctx)
		if snapshotErr != nil {
			return snapshotErr
		}
		if !snapshot.Synced || snapshot.NeedsResync {
			return errors.New("enter how much you have already spent (use 0 if nothing) before setting a limit")
		}
		return cfg.save(configPath)
	}

	revision, err := meter.stageBaseline(ctx, amount, now)
	if err != nil {
		return err
	}
	account.BudgetRevision = revision
	cfg.Accounts[id] = account
	return cfg.save(configPath)
}
