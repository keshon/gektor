// Package spend estimates API charges locally. It does not query provider billing.
package spend

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/keshon/gektor/internal/llm"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS spend_sync (
 account TEXT NOT NULL, period INTEGER NOT NULL, through INTEGER NOT NULL,
 amount INTEGER NOT NULL, PRIMARY KEY(account, period)
);
CREATE TABLE IF NOT EXISTS spend_calls (
 id INTEGER PRIMARY KEY, account TEXT NOT NULL, started INTEGER NOT NULL,
 amount INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS spend_calls_account_time ON spend_calls(account, started);
`

type Meter struct {
	db      *sql.DB
	id      string
	account Account
	limit   int64
}

func Open(path, id string, account Account) (*Meter, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("spend ledger needs an absolute home directory")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	uriPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" {
		uriPath = "/" + uriPath
	}
	uri := url.URL{Scheme: "file", Path: uriPath, RawQuery: "_pragma=busy_timeout%285000%29"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	var limit int64
	if account.LimitUSD != "" {
		limit, err = usd(account.LimitUSD)
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Meter{db: db, id: id, account: account, limit: limit}, nil
}

func (m *Meter) Close() error      { return m.db.Close() }
func (m *Meter) AccountID() string { return m.id }
func (m *Meter) capped() bool      { return m.limit > 0 || m.account.BalanceMode }

// Keep the old no-reset key so existing reconciliations survive the upgrade.
const budgetKey int64 = -62135596800000000 // time.Time{}.UnixMicro()

func (m *Meter) budgetKey() int64 {
	if m.account.BudgetRevision != 0 {
		return m.account.BudgetRevision
	}
	return budgetKey
}

func (m *Meter) stageBaseline(ctx context.Context, amount string, now time.Time) (int64, error) {
	n, err := usd(amount)
	if err != nil {
		return 0, err
	}

	// Legacy monthly keys are positive. Never overwrite a staged revision.
	cutoff := now.UnixMicro()
	revision := -cutoff
	var staged int64
	err = m.db.QueryRowContext(ctx, totals+`INSERT INTO spend_sync(account,period,through,amount)
 SELECT ?1,?3,?4,?5 FROM ledger WHERE ?4>=cutoff AND pending=0
 RETURNING period`, m.id, m.budgetKey(), revision, cutoff, n).Scan(&staged)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errors.New("starting amount not saved: check for pending requests or a newer reconciliation")
	}
	return staged, err
}

// Sync replaces the account's baseline. Recover permits clearing an
// abandoned pending entry; the operator must first stop all relevant runs.
func (m *Meter) Sync(ctx context.Context, amount string, through, now time.Time, recoverPending bool) error {
	n, err := usd(amount)
	if err != nil {
		return err
	}
	if through.After(now) {
		return fmt.Errorf("panel cutoff is in the future (current time %s)", now.UTC().Format(time.RFC3339))
	}
	res, err := m.db.ExecContext(ctx, `INSERT INTO spend_sync(account,period,through,amount)
 SELECT ?1,?2,?3,?4 WHERE ?5 OR NOT EXISTS (
   SELECT 1 FROM spend_calls WHERE account=?1 AND state='pending' AND started<=?3
   AND started>COALESCE((SELECT through FROM spend_sync WHERE account=?1 AND period=?2),?2-1)
 ) ON CONFLICT(account,period) DO UPDATE SET through=excluded.through,amount=excluded.amount
 WHERE excluded.through>=spend_sync.through`, m.id, m.budgetKey(), through.UnixMicro(), n, recoverPending)
	if err != nil {
		return err
	}
	if rows, err := res.RowsAffected(); err != nil {
		return err
	} else if rows == 0 {
		return errors.New("sync not applied: cutoff predates the last sync or covers a pending request; check spend status")
	}
	return nil
}

// A sync covers calls started through its cutoff, inclusive.
const totals = `WITH bounds AS (
 SELECT COALESCE((SELECT through FROM spend_sync WHERE account=?1 AND period=?2),?2-1) AS cutoff,
        (SELECT amount FROM spend_sync WHERE account=?1 AND period=?2) AS baseline
), totals AS (
 SELECT COALESCE(SUM(amount),0) AS delta,
        COUNT(CASE WHEN state='pending' THEN 1 END) AS pending,
        COUNT(CASE WHEN state='unpriced' THEN 1 END) AS unpriced,
        COUNT(CASE WHEN state='bounded' THEN 1 END) AS bounded,
        COUNT(CASE WHEN state='uncertain_429' THEN 1 END) AS uncertain429,
        COUNT(CASE WHEN state IN ('estimated','partial') THEN 1 END) AS estimated
 FROM spend_calls LEFT JOIN bounds ON TRUE
 WHERE account=?1 AND started>cutoff
), ledger AS (
 SELECT delta,pending,unpriced,bounded,estimated,uncertain429,bounds.baseline,bounds.cutoff FROM totals CROSS JOIN bounds
) `

type Snapshot struct {
	Account                               string
	Baseline, Delta, Limit                int64
	Synced, NeedsResync, Soft429          bool
	BalanceMode                           bool
	Uncertain429                          int
	Through                               time.Time
	Pending, Unpriced, Bounded, Estimated int
}

func (s Snapshot) Total() int64     { return s.Baseline + s.Delta }
func (s Snapshot) Remaining() int64 { return max(0, s.Limit-s.Total()) }
func (s Snapshot) capped() bool     { return s.Limit > 0 || s.BalanceMode }
func Dollars(amount int64) string   { return fmt.Sprintf("$%.2f", float64(amount)/micro) }

func (m *Meter) Snapshot(ctx context.Context) (Snapshot, error) {
	s := Snapshot{Account: m.id, Limit: m.limit, Soft429: m.account.Soft429, BalanceMode: m.account.BalanceMode}
	var baseline sql.NullInt64
	var cutoff int64
	err := m.db.QueryRowContext(ctx, totals+`SELECT baseline,cutoff,delta,pending,unpriced,bounded,estimated,uncertain429 FROM ledger`, m.id, m.budgetKey()).
		Scan(&baseline, &cutoff, &s.Delta, &s.Pending, &s.Unpriced, &s.Bounded, &s.Estimated, &s.Uncertain429)
	if err != nil {
		return Snapshot{}, err
	}
	s.Synced, s.Baseline = baseline.Valid, baseline.Int64
	s.NeedsResync = s.Synced && cutoff < m.account.SyncAfter
	if s.Synced {
		s.Through = time.UnixMicro(cutoff).UTC()
	}
	return s, nil
}

func (m *Meter) begin(ctx context.Context, now time.Time) (int64, error) {
	// One write statement serializes the check + reservation across processes.
	// While capped, another in-flight request must finish before admission.
	var id int64
	err := m.db.QueryRowContext(ctx, totals+`INSERT INTO spend_calls(account,started,state)
 SELECT ?1,?3,'pending' FROM ledger WHERE ?3>cutoff AND (NOT ?7 OR
 (baseline IS NOT NULL AND cutoff>=?5 AND baseline+delta<?4 AND pending=0 AND unpriced=0 AND estimated=0
  AND (?6 OR uncertain429=0)))
 RETURNING id`, m.id, m.budgetKey(), now.UnixMicro(), m.limit, m.account.SyncAfter, m.account.Soft429, m.capped()).Scan(&id)
	if !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	return 0, fmt.Errorf("spend limit for %s: request not sent; check the entered total, limit, and uncertain usage in /usage or `gektor spend status %s`", m.id, m.id)
}

func (m *Meter) Call(ctx context.Context, model string, call func(context.Context) (llm.ChatResponse, error)) (llm.ChatResponse, error) {
	rate, priced := m.account.rate(model)
	if !priced && m.capped() {
		return llm.ChatResponse{}, fmt.Errorf("spend limit for %s: no tariff for %s; request not sent", m.id, model)
	}
	id, err := m.begin(ctx, time.Now())
	if err != nil {
		return llm.ChatResponse{}, fmt.Errorf("spend: %w", err)
	}
	callCtx, attempts := llm.TrackRequestAttempts(ctx, !m.capped())
	response, callErr := call(callCtx)
	// Cancellation of inference must not cancel completion of the ledger entry.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancel()
	amount, partial, unpriced := rate.quote(response.Usage)
	state := "priced"
	api, isAPI := llm.AsAPIError(callErr)
	noUsage := response.Usage.PromptTokens == 0 && response.Usage.CompletionTokens == 0
	msg := response.Message
	hasOutput := msg.Content != "" || msg.Reasoning != "" || len(msg.ToolCalls) != 0
	rejected := noUsage && !hasOutput && isAPI && api.Status >= 400 && api.Status < 500 && api.Status != 408
	switch {
	case errors.Is(callErr, llm.ErrStreamUnsupported), rejected:
		state = "rejected"
		amount = 0
	case priced && hasOutput && isAPI && api.Status == http.StatusTooManyRequests && (noUsage || (!unpriced && response.Usage.Estimated)):
		// Preserve uncertainty; only an explicit policy opts out of the pause.
		state = "uncertain_429"
	case !priced || unpriced:
		state = "unpriced"
		amount = 0
	case response.Usage.Estimated:
		state = "estimated"
	case partial:
		state = "bounded"
	}
	err = m.finish(finish, id, amount, state, attempts)
	if err != nil {
		return response, errors.Join(callErr, fmt.Errorf("spend ledger update failed: %w", err))
	}
	return response, callErr
}

func (m *Meter) finish(ctx context.Context, id, amount int64, state string, attempts *llm.RequestAttempts) error {
	replaced, finalStart := attempts.Replaced()
	if len(replaced) == 0 {
		_, err := m.db.ExecContext(ctx, `UPDATE spend_calls SET amount=?,state=? WHERE id=?`, amount, state, id)
		return err
	}

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // A failed update leaves the original reservation pending.
	for _, started := range replaced {
		_, err = tx.ExecContext(ctx, `INSERT INTO spend_calls(account,started,state) VALUES (?,?,'unpriced')`, m.id, started.UnixMicro())
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE spend_calls SET started=?,amount=?,state=? WHERE id=?`, finalStart.UnixMicro(), amount, state, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}
