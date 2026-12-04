package agent

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/keshon/gektor/internal/llm"
)

func (m *Model) activeUsage() *llm.SessionUsage {
	if m.sessionUsage == nil {
		m.sessionUsage = &llm.SessionUsage{}
	}
	return m.sessionUsage
}

func (m *Model) usageSnapshot() llm.UsageSnapshot {
	if m.sessionUsage == nil {
		return llm.UsageSnapshot{}
	}
	return m.sessionUsage.Snapshot()
}

func usageNotice(err error) string {
	if errors.Is(err, llm.ErrSessionBudget) {
		return "Session token budget reached. See /usage."
	}
	if api, ok := llm.AsAPIError(err); ok && api.Status == http.StatusTooManyRequests {
		return "Provider rate or billing limit (429). See the transcript."
	}
	return ""
}

func (m *Model) openUsage() {
	usage := m.usageSnapshot()
	budget := "Off"
	if usage.Limit > 0 {
		budget = fmt.Sprintf("%d / %d (%d left)", usage.Tokens(), usage.Limit, max(usage.Limit-usage.Tokens(), 0))
	}
	billing := "Provider billing dashboard"
	if m.backendKind == "chatgpt" {
		billing = "ChatGPT → Usage"
	}
	rows := []string{
		"Backend   " + nonEmpty(m.backendKind),
		"Model     " + nonEmpty(m.displayedModel()),
		"",
		fmt.Sprintf("Attempts  %d", usage.Requests),
		fmt.Sprintf("Input     %d tokens (%d cached)", usage.PromptTokens, usage.CachedTokens),
		fmt.Sprintf("Output    %d tokens", usage.CompletionTokens),
		"Budget    " + budget,
		"Billing   " + billing,
	}
	if usage.Estimated {
		rows = append(rows, "Includes estimated counts.")
	}
	if usage.Unreported > 0 {
		rows = append(rows, fmt.Sprintf("%d attempts had no token counts.", usage.Unreported))
	}
	if api, ok := llm.AsAPIError(m.runErr); ok && api.Status == http.StatusTooManyRequests {
		rows = append(rows, "", "Last request hit a provider rate or billing limit (429). See transcript.")
	}
	if spend := m.spendLines(); len(spend) > 0 {
		rows = append(append(rows, ""), spend...)
	}
	m.chrome.Open("Session usage", rows)
}

func (m *Model) setUsageBudget(arg string) {
	arg = strings.TrimSpace(arg)
	if strings.EqualFold(arg, "off") {
		m.activeUsage().SetLimit(0)
		return
	}
	limit, err := strconv.Atoi(arg)
	if err != nil || limit <= 0 {
		m.appendBlock(errorBlock("Use /budget <positive token count> or /budget off"))
		return
	}
	m.activeUsage().SetLimit(limit)
}
