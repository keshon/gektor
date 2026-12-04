package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/spend"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) supportsSpend() bool {
	supported, err := app.SpendSupported(m.launch.Env.BackendKind, m.launch.BackendURL)
	return err == nil && supported
}

func (m *Model) openSpend(reconcile bool) {
	switch {
	case !m.supportsSpend():
		m.chrome.Open("API spend", []string{"Available for HTTPS OpenAI-compatible and OpenRouter API connections, not ChatGPT plans or local providers."})
	case !m.toolsIdle():
		m.chrome.Open("API spend", []string{"Finish or stop the current run before changing spend settings."})
	case reconcile:
		m.openSpendSync()
	default:
		m.openSpendSettings()
	}
}

func (m *Model) openSpendSettings() {
	path, _, pathErr := spend.Paths()
	if pathErr != nil {
		m.chrome.Open("API spend", []string{pathErr.Error()})
		return
	}
	cfg, loadErr := spend.Load(path)
	if loadErr != nil {
		m.chrome.Open("API spend", []string{loadErr.Error()})
		return
	}

	endpoint := m.launch.BackendURL
	id, account := cfg.Match(endpoint)
	existing := id != ""
	if !existing {
		id = "api-spend"
		if strings.TrimRight(endpoint, "/") == "https://api.openai.com/v1" {
			id = "openai-personal"
		}
	}
	tracking := "on"
	if account.Disabled {
		tracking = "off"
	}
	dialog := screen.Form{
		Title: "API spend",
		Hint:  "Leave the limit blank to monitor only. The spend total does not reset automatically.",
		Fields: []form.Field{
			{Key: "tracking", Label: "Track API spend", Value: tracking},
			{Key: "limit", Label: "Stop at (USD, optional)", Value: account.LimitUSD},
			{Key: "account", Label: "Spend account ID", Value: id, ReadOnly: existing},
			{Key: "endpoint", Label: "API root", Value: endpoint, ReadOnly: true},
		},
		Choices:       map[string][]string{"tracking": {"on", "off"}},
		InlineChoices: map[string]int{"tracking": 2},
		ApplyLabel:    "Save and restart",
	}
	restart := m.application != nil && !m.application.Temporary
	if !restart {
		dialog.ApplyLabel = "Save for next launch"
	}
	m.openForm(dialog, func(values map[string]string) error {
		var err error
		if !m.toolsIdle() {
			return fmt.Errorf("finish or stop the current run first")
		}
		if restart && m.workflows != nil && m.workflows.Dirty() {
			return fmt.Errorf("save or discard the retained workflow before restarting")
		}
		settings := account
		settings.Endpoint = endpoint
		settings.Disabled = values["tracking"] == "off"
		if !settings.Disabled {
			settings.LimitUSD = strings.TrimSpace(values["limit"])
		}
		accountID := id
		if !existing {
			accountID = strings.TrimSpace(values["account"])
		}

		var snapshot *ModeChange
		if restart {
			snapshot, err = m.agent.Snapshot()
			if err != nil {
				return fmt.Errorf("retaining the session: %w", err)
			}
			snapshot.Preferences = m.application.Preferences
		}
		err = spend.SaveAccount(path, accountID, settings)
		if err != nil {
			return fmt.Errorf("saving spend settings: %w", err)
		}

		if snapshot == nil {
			m.chrome.Open("API spend saved", []string{"Restart GEKTOR before sending more requests. The current connection still uses its previous spend settings."})
			return nil
		}
		m.modeChange = snapshot
		m.commands = append(m.commands, tea.Quit)
		return nil
	})
}

func (m *Model) openSpendSync() {
	var meter *spend.Meter
	if client, ok := m.launch.Env.Client.(interface{ SpendMeter() *spend.Meter }); ok {
		meter = client.SpendMeter()
	}
	if meter == nil {
		m.chrome.Open("Sync API spend", []string{"Turn on tracking in /spend first, then sync the total from your provider panel."})
		return
	}

	hint := meter.AccountID() + " · Enter the panel total and the time through which it includes charges."
	m.openForm(screen.Form{
		Title:      "Sync API spend",
		Hint:       hint,
		ApplyLabel: "Sync panel total",
		Fields: []form.Field{
			{Key: "amount", Label: "Already spent (USD)"},
			{Key: "through", Label: "Panel cutoff (RFC3339)"},
		},
	}, func(values map[string]string) error {
		if !m.toolsIdle() {
			return fmt.Errorf("finish or stop the current run first")
		}
		through, err := time.Parse(time.RFC3339, strings.TrimSpace(values["through"]))
		if err != nil {
			return fmt.Errorf("enter the panel's cutoff with timezone, for example 2026-12-04T18:00:00Z")
		}

		ctx, cancel := context.WithTimeout(m.base, 2*time.Second)
		defer cancel()
		amount := strings.TrimSpace(values["amount"])
		err = meter.Sync(ctx, amount, through, time.Now(), false)
		if err != nil {
			return err
		}
		m.chrome.Open("API spend synced", []string{"Panel total saved. See /usage for the updated estimate."})
		return nil
	})
}
