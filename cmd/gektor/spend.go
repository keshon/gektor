package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/keshon/gektor/internal/spend"
)

func runSpend(args []string) error {
	const help = "usage: gektor spend init | status ACCOUNT | sync ACCOUNT AMOUNT [THROUGH_RFC3339 [--recover-pending]]"
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(help)
		return nil
	}

	config, ledger, err := spend.Paths()
	if err != nil {
		return err
	}
	if args[0] == "init" && len(args) == 1 {
		return initSpend(config)
	}

	recoverPending := args[0] == "sync" && len(args) == 5 && args[4] == "--recover-pending"
	sync := args[0] == "sync" && (len(args) == 3 || len(args) == 4 && args[3] != "--recover-pending" || recoverPending)
	status := args[0] == "status" && len(args) == 2
	if !sync && !status {
		return errors.New(help)
	}

	cfg, err := spend.Load(config)
	if err != nil {
		return err
	}
	id := args[1]
	account, ok := cfg.Accounts[id]
	if !ok {
		return fmt.Errorf("unknown spend account %q in %s", id, config)
	}

	now := time.Now()
	cutoff := now
	if sync && len(args) >= 4 {
		cutoff, err = time.Parse(time.RFC3339, args[3])
		if err != nil {
			return errors.New("use the panel's inclusive cutoff in RFC3339, e.g. 2026-12-04T18:00:00Z")
		}
	}

	meter, err := spend.Open(ledger, id, account)
	if err != nil {
		return err
	}
	defer meter.Close() // Charges and reconciliation are committed before close.

	ctx := context.Background()
	if sync {
		err = meter.Sync(ctx, args[2], cutoff, now, recoverPending)
		if err != nil {
			return err
		}
	}
	s, err := meter.Snapshot(ctx)
	if err != nil {
		return err
	}
	for _, line := range s.Lines(" · ") {
		fmt.Println(line)
	}
	return nil
}

func initSpend(path string) error {
	err := os.MkdirAll(filepath.Dir(path), 0700)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}

	const example = `{
  "accounts": {
    "openai-personal": {
      "endpoint": "https://api.openai.com/v1"
    }
  }
}
`
	_, writeErr := f.WriteString(example)
	closeErr := f.Close()
	err = errors.Join(writeErr, closeErr)
	if err != nil {
		return errors.Join(err, os.Remove(path))
	}
	fmt.Printf("Created %s\nOptional: add \"limit_usd\": \"20.00\" for a warning threshold. Sync with your provider dashboard for a useful estimate; tracking never blocks requests.\n", path)
	return nil
}
