package agent

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/keshon/gektor/internal/spend"
	"github.com/keshon/gektor/pkg/tui/screen"
)

type spendView struct {
	snapshot spend.Snapshot
	err      error
}

func (m *Model) pollSpend(wait time.Duration) tea.Cmd {
	meter, base := m.spendMeter, m.base
	if meter == nil {
		return nil
	}
	return func() tea.Msg {
		if wait > 0 {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-base.Done():
				return nil
			case <-timer.C:
			}
		}
		ctx, cancel := context.WithTimeout(base, 2*time.Second)
		defer cancel()
		s, err := meter.Snapshot(ctx)
		return spendView{snapshot: s, err: err}
	}
}

func (m *Model) spendBadge() string {
	if m.spendMeter == nil {
		return ""
	}
	if m.spendView.err != nil {
		return "Spend ?"
	}
	if m.spendView.snapshot.Account == "" {
		return ""
	}
	return m.spendView.snapshot.Badge(screen.Separator())
}

func (m *Model) spendLines() []string {
	if m.spendMeter == nil {
		return nil
	}
	if m.spendView.err != nil {
		return []string{"API spend estimate unavailable. Requests can continue. Check the ledger file and its permissions, then reopen /usage.", m.spendView.err.Error()}
	}
	if m.spendView.snapshot.Account == "" {
		return []string{"Loading spend estimate…"}
	}
	return m.spendView.snapshot.Lines(screen.Separator())
}
