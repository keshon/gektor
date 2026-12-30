package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/capabilities/media/apps"
	"github.com/keshon/gektor/internal/mcpmanager"
	"github.com/keshon/gektor/internal/spend"
	"github.com/keshon/gektor/internal/userdirs"
	"time"
)

func manageServers(ctx context.Context, m *mcpmanager.Manager, raw json.RawMessage) (any, error) {
	var q struct {
		Action, ID, Import string
		Server             mcpmanager.Server
		Confirm            bool
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return nil, err
	}
	if q.Action != "" && !q.Confirm {
		return nil, fmt.Errorf("confirmation required")
	}
	var err error
	switch q.Action {
	case "":
	case "save":
		if q.ID != "" {
			old, e := m.Get(q.ID)
			if e != nil {
				return nil, e
			}
			if old.ID != q.Server.ID {
				return nil, fmt.Errorf("server ID cannot change")
			}
			old.URL, old.Command = q.Server.URL, q.Server.Command
			q.Server = old
		} else if _, e := m.Get(q.Server.ID); e == nil {
			return nil, fmt.Errorf("server already exists")
		}
		err = m.Save(q.Server)
	case "configure":
		err = m.Configure(q.Server)
	case "import":
		_, err = m.Import([]byte(q.Import))
	case "delete":
		err = m.Delete(q.ID)
	case "connect":
		timed, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		_, err = m.Connect(timed, q.ID)
	case "disconnect":
		err = m.Disconnect(q.ID)
	default:
		return nil, fmt.Errorf("unknown MCP action")
	}
	return m.List(), err
}

func manageSpend(ctx context.Context, o resolvedLaunch, raw json.RawMessage) (any, error) {
	ok, err := app.SpendSupported(o.backendKind, o.backendURL)
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]any{"state": "Local backend"}, nil
	}
	path, ledger, err := spend.Paths()
	if err != nil {
		return nil, err
	}
	cfg, err := spend.Load(path)
	if err != nil {
		return nil, err
	}
	id, account := cfg.Match(o.backendURL)
	var q struct {
		Mode, Amount, Starting string
		Confirm                bool
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return nil, err
	}
	if q.Confirm {
		if id == "" {
			id = "api-spend"
			for n := 2; ; n++ {
				if _, taken := cfg.Accounts[id]; !taken {
					break
				}
				id = fmt.Sprintf("api-spend-%d", n)
			}
		}
		if q.Mode != "Budget" && q.Mode != "Balance" && q.Mode != "Off" {
			return nil, fmt.Errorf("invalid tracking mode")
		}
		if q.Mode == "Balance" {
			q.Starting, q.Amount = q.Amount, ""
		}
		err := spend.SaveBudget(ctx, path, ledger, spend.BudgetUpdate{AccountID: id, Endpoint: o.backendURL, Disabled: q.Mode == "Off", BalanceMode: q.Mode == "Balance", StartingAmount: q.Starting, LimitUSD: q.Amount})
		return struct{}{}, err
	}
	result := map[string]any{"state": "Connected", "account": id, "mode": "Off", "amount": account.LimitUSD}
	if id == "" {
		result["account"] = "No account"
	}
	meter, err := app.OpenSpend(o.backendKind, o.backendURL)
	if err != nil || meter == nil {
		return result, err
	}
	snapshot, err := meter.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	result["mode"] = "Budget"
	if account.BalanceMode {
		result["mode"] = "Balance"
		result["amount"] = ""
	}
	if snapshot.Synced {
		result["spent"] = float64(snapshot.Total()) / 1e6
		result["updated"] = snapshot.Through
	}
	if snapshot.NeedsResync {
		result["state"] = "Stale data"
	}
	return result, nil
}

func executablePreferences(raw json.RawMessage) (any, error) {
	var q struct {
		Name    string
		Setting apps.Setting
		Confirm bool
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return nil, err
	}
	resolver := apps.New(userdirs.Sub("applications.json"))
	cfg, err := resolver.Load()
	if err != nil {
		return nil, err
	}
	if q.Confirm {
		if cfg.Applications == nil {
			cfg.Applications = map[string]apps.Setting{}
		}
		cfg.Applications[q.Name] = q.Setting
		if err := resolver.Save(cfg); err != nil {
			return nil, err
		}
	}
	return map[string]any{"names": apps.Applications(), "values": cfg.Applications}, nil
}
