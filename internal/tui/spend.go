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

func (m *Model) openSpend() {
	switch {
	case !m.supportsSpend():
		m.chrome.Open("API spend", []string{"Available for HTTPS OpenAI-compatible and OpenRouter API connections, not ChatGPT plans or local providers."})
	case !m.toolsIdle():
		m.chrome.Open("API spend", []string{"Finish or stop the current run before changing spend settings."})
	default:
		m.openSpendSettings()
	}
}

func (m *Model) openSpendSettings() {
	path, ledger, pathErr := spend.Paths()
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
	if id == "" {
		id = "api-spend"
		if strings.TrimRight(endpoint, "/") == "https://api.openai.com/v1" {
			id = "openai-personal"
		}
		base := id
		for n := 2; ; n++ {
			if _, taken := cfg.Accounts[id]; !taken {
				break
			}
			id = fmt.Sprintf("%s-%d", base, n)
		}
	}
	tracking := "on"
	if account.Disabled {
		tracking = "off"
	}
	mode, limit := "spent", account.LimitUSD
	if account.BalanceMode {
		mode, limit = "balance", ""
	}
	dialog := screen.Form{
		Title: "API spend",
		Hint:  "Enter fresh amounts from your provider to start counting from now. No automatic billing reset. A blank limit means no stop threshold.",
		Fields: []form.Field{
			{Key: "mode", Label: "Mode", Value: mode},
			{Key: "amount", Label: "Already spent (USD)"},
			{Key: "limit", Label: "Limit (USD)", Value: limit},
			{Key: "balance", Label: "Current balance (USD)"},
			{Key: "tracking", Label: "Track API spend", Value: tracking},
		},
		Choices:       map[string][]string{"tracking": {"on", "off"}, "mode": {"spent", "balance"}},
		InlineChoices: map[string]int{"tracking": 2, "mode": 2},
		ShowWhen: map[string][]form.Condition{
			"amount":  {{Key: "mode", Value: "spent"}},
			"limit":   {{Key: "mode", Value: "spent"}},
			"balance": {{Key: "mode", Value: "balance"}},
		},
		ApplyLabel: "Save and restart",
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
		amountField := "amount"
		balanceMode := values["mode"] == "balance"
		if balanceMode {
			amountField = "balance"
		}
		input := spend.BudgetUpdate{
			AccountID:      id,
			Endpoint:       endpoint,
			Disabled:       values["tracking"] == "off",
			BalanceMode:    balanceMode,
			StartingAmount: strings.TrimSpace(values[amountField]),
			LimitUSD:       strings.TrimSpace(values["limit"]),
		}

		var snapshot *ModeChange
		if restart {
			retained, err := m.agent.Snapshot()
			if err != nil {
				return fmt.Errorf("retaining the session: %w", err)
			}
			snapshot = &ModeChange{RetainedSession: retained, Preferences: m.application.Preferences}
		}
		ctx, cancel := context.WithTimeout(m.base, 2*time.Second)
		defer cancel()
		err = spend.SaveBudget(ctx, path, ledger, input)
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
