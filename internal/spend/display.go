package spend

import (
	"fmt"
	"time"
)

func (s Snapshot) Badge() string {
	amount := "~" + Dollars(s.Total())
	if s.BalanceMode {
		amount = "~" + Dollars(s.Remaining())
	}
	if !s.Synced || s.NeedsResync || s.Unpriced > 0 || s.Estimated > 0 || s.Uncertain429 > 0 {
		amount += "+?"
	}
	if s.capped() {
		if !s.BalanceMode {
			amount += " · " + Dollars(s.Remaining()) + " left"
		}
		if !s.Synced || s.NeedsResync || s.Total() >= s.Limit || s.Unpriced > 0 || s.Estimated > 0 || (!s.Soft429 && s.Uncertain429 > 0) {
			amount += " STOP"
		}
	}
	return amount
}

func (s Snapshot) Lines() []string {
	rows := []string{"Spend account: " + s.Account}
	if s.BalanceMode {
		rows = append(rows, "Estimated balance: "+s.Badge())
	} else if s.Synced {
		rows = append(rows, "Entered total: "+Dollars(s.Baseline)+" ("+s.Through.Local().Format(time.DateTime)+" local)", "GEKTOR since then: ~"+Dollars(s.Delta), "Estimated total: "+s.Badge())
	} else {
		rows = append(rows, "No starting total entered; known GEKTOR calls only: "+s.Badge())
	}
	if s.NeedsResync {
		rows = append(rows, "Tracking was re-enabled; enter a fresh amount in /spend.")
	}
	if s.capped() {
		if !s.BalanceMode {
			rows = append(rows, "Stop at: "+Dollars(s.Limit)+" (before the next request; not a provider cap)")
		}
		switch {
		case !s.Synced || s.NeedsResync:
			rows = append(rows, "Requests paused: enter a starting amount in /spend.")
		case s.Total() >= s.Limit:
			rows = append(rows, "Requests paused: threshold reached.")
		case s.Unpriced > 0:
			rows = append(rows, "Requests paused: reconcile unpriced calls.")
		case s.Estimated > 0:
			rows = append(rows, "Requests paused: reconcile calls with uncertain token counts.")
		case !s.Soft429 && s.Uncertain429 > 0:
			rows = append(rows, "Requests paused: reconcile rate-limited responses with incomplete usage.")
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
	if s.Uncertain429 > 0 {
		rows = append(rows, fmt.Sprintf("Rate-limited responses with incomplete usage: %d", s.Uncertain429))
	}
	if s.capped() && s.Soft429 {
		rows = append(rows, "Soft 429 policy: partial rate-limited responses do not pause requests by themselves. Actual spend can exceed the threshold.")
	}
	return append(rows, "Only GEKTOR requests are added automatically. Update the entered total in /spend.")
}
