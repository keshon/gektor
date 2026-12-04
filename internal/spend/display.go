package spend

import (
	"fmt"
	"time"
)

func (s Snapshot) Badge() string {
	amount := "~" + Dollars(s.Total())
	if !s.Synced || s.NeedsResync || s.Unpriced > 0 || s.Estimated > 0 {
		amount += "+?"
	}
	if s.Limit > 0 {
		amount += "/" + Dollars(s.Limit)
		if !s.Synced || s.NeedsResync || s.Total() >= s.Limit || s.Unpriced > 0 || s.Estimated > 0 {
			amount += " STOP"
		}
	}
	return amount
}

func (s Snapshot) Lines() []string {
	rows := []string{"Spend account: " + s.Account}
	if s.Synced {
		rows = append(rows, "Panel: "+Dollars(s.Baseline)+" through "+s.Through.Format(time.RFC3339Nano), "GEKTOR since cutoff: ~"+Dollars(s.Delta), "Estimated total: "+s.Badge())
	} else {
		rows = append(rows, "No panel sync for this budget; known GEKTOR calls only: "+s.Badge())
	}
	if s.NeedsResync {
		rows = append(rows, "Spend settings changed; sync a fresh panel total for this budget.")
	}
	if s.Limit > 0 {
		rows = append(rows, "Stop at: "+Dollars(s.Limit)+" (before the next request; not a provider cap)")
		switch {
		case !s.Synced || s.NeedsResync:
			rows = append(rows, "Requests paused until this budget is reconciled.")
		case s.Total() >= s.Limit:
			rows = append(rows, "Requests paused: threshold reached.")
		case s.Unpriced > 0:
			rows = append(rows, "Requests paused: reconcile unpriced calls.")
		case s.Estimated > 0:
			rows = append(rows, "Requests paused: reconcile calls with uncertain token counts.")
		}
	}
	if s.Pending > 0 {
		rows = append(rows, fmt.Sprintf("In flight or interrupted without final accounting: %d", s.Pending))
	}
	if s.Unpriced > 0 {
		rows = append(rows, fmt.Sprintf("Calls without a usable price or token count: %d", s.Unpriced))
	}
	if s.Bounded > 0 {
		rows = append(rows, fmt.Sprintf("Calls priced conservatively because cache details were missing: %d", s.Bounded))
	}
	if s.Estimated > 0 {
		rows = append(rows, fmt.Sprintf("Calls with estimated usage or older incomplete accounting: %d", s.Estimated))
	}
	return append(rows, "External usage is included only through the panel cutoff.")
}
