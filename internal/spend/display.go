package spend

import (
	"fmt"
	"time"
)

func (s Snapshot) Badge(separator string) string {
	amount := "~" + Dollars(s.Total())
	if s.BalanceMode {
		amount = "~" + Dollars(s.Remaining())
	}
	if !s.Synced || s.NeedsResync || s.Unpriced > 0 || s.Estimated > 0 || s.Uncertain429 > 0 {
		amount += "+?"
	}
	if s.Limit > 0 && !s.BalanceMode {
		amount += separator + Dollars(s.Remaining()) + " to threshold"
	}
	if s.targetReached() {
		amount += separator + "check spend"
	}
	return amount
}

func (s Snapshot) Lines(separator string) []string {
	rows := []string{"Spend account: " + s.Account}
	badge := s.Badge(separator)
	if s.BalanceMode {
		rows = append(rows, "Estimated balance: "+badge)
	} else if s.Synced {
		rows = append(rows, "Entered total: "+Dollars(s.Baseline)+" ("+s.Through.Local().Format(time.DateTime)+" local)", "GEKTOR since then: ~"+Dollars(s.Delta), "Estimated total: "+badge)
	} else {
		rows = append(rows, "No starting total entered; known GEKTOR calls only: "+badge)
	}
	rows = append(rows, "Spend tracking is advisory. It never pauses requests.")
	if !s.Synced || s.NeedsResync {
		rows = append(rows, "No current starting amount is on file. Enter a fresh amount from the provider dashboard in /spend.")
	}
	if s.Limit > 0 && !s.BalanceMode {
		rows = append(rows, "Warning threshold: "+Dollars(s.Limit))
	}
	if s.targetReached() {
		warning := "The estimated spend reached your warning threshold."
		if s.BalanceMode {
			warning = "The estimated balance reached zero."
		}
		rows = append(rows, warning+" Check the provider dashboard before incurring more charges.")
	}
	if s.Pending > 0 {
		rows = append(rows, fmt.Sprintf("Requests still being counted: %d. Wait for active requests to finish, then check /usage again. If this persists after all runs stop, see `gektor spend --help` for `--recover-pending`.", s.Pending))
	}
	if s.Unpriced > 0 {
		rows = append(rows, fmt.Sprintf("Calls missing a price or token count: %d. Compare with the provider dashboard and refresh the amount in /spend.", s.Unpriced))
	}
	if s.Bounded > 0 {
		rows = append(rows, fmt.Sprintf("Calls estimated conservatively because cache details were missing: %d. Use the provider dashboard for the actual charge.", s.Bounded))
	}
	if s.Estimated > 0 {
		rows = append(rows, fmt.Sprintf("Calls with estimated token counts: %d. Compare with the provider dashboard and refresh the amount in /spend.", s.Estimated))
	}
	if s.Uncertain429 > 0 {
		rows = append(rows, fmt.Sprintf("Rate-limited responses missing usage: %d. Check the provider dashboard for charges. If a provider cooldown is active, /retry waits it out.", s.Uncertain429))
	}
	if s.BalanceMode {
		return append(rows, "To refresh the estimate, open /spend and enter the current balance from the provider dashboard.")
	}
	return append(rows, "Only GEKTOR requests are added automatically. To refresh the estimate, enter the provider dashboard total in /spend.")
}
