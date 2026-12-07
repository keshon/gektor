# Working on API spend

`Meter` counts locally metered API calls. It keeps no open handle between
operations. `storage.go` owns one versioned `ledger.json`; `internal/filelock`
serializes writers through a hidden `.lock`, and writes replace the file through
a synced temporary file, so snapshots never see partial JSON. Amounts stay in
integer micro-USD and times are stored as UTC timestamps. The old `ledger.sqlite`
is not read; this store starts from `ledger.json`.

`accounts.json` holds account settings and names the active budget key. The
ledger holds that key's baseline and the calls started after its inclusive
cutoff. `spend.go` stages a replacement baseline under a negative revision;
`budget.go` publishes it by replacing the account settings, so a failed
publication leaves the old total active.

The meter is advisory: thresholds and incomplete accounting never gate
inference. Ledger errors are logged without changing the provider result.
`Sync` moves the baseline and cutoff only when the new cutoff
does not cover a pending request; `--recover-pending` is the explicit override.
Interrupted inference still finishes its ledger entry because cancellation is
removed from the completion context.

Reconciliation removes finished calls once all recorded baselines cover them.
Open windows can still read older baselines. Repeated snapshots reuse the last
result while the ledger file is unchanged.

Test files carry a `zz_` prefix. Run `go test -race ./internal/spend` and
`go vet ./internal/spend`.
