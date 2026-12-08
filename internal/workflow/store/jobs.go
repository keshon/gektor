package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type Job struct {
	ScheduledFor   *time.Time                 `json:"scheduled_for,omitempty"`
	ID             string                     `json:"id"`
	RecipePath     string                     `json:"recipe_path"`
	Source         json.RawMessage            `json:"source"`
	Inputs         map[string]json.RawMessage `json:"inputs,omitempty"`
	Status         string                     `json:"status"`
	Created        time.Time                  `json:"created"`
	RunID          string                     `json:"run_id,omitempty"`
	Error          string                     `json:"error,omitempty"`
	Cancel         bool                       `json:"cancel_requested,omitempty"`
	Schedule       string                     `json:"schedule,omitempty"`
	SubmissionKey  string                     `json:"submission_key,omitempty"`
	SubmissionHash string                     `json:"submission_hash,omitempty"`
}
type Schedule struct {
	Revision   uint64                     `json:"revision"`
	ID         string                     `json:"id"`
	RecipePath string                     `json:"recipe_path"`
	Source     json.RawMessage            `json:"source"`
	Inputs     map[string]json.RawMessage `json:"inputs,omitempty"`
	Cron       string                     `json:"cron"`
	Timezone   string                     `json:"timezone"`
	Next       time.Time                  `json:"next"`
	Paused     bool                       `json:"paused"`
	Missed     string                     `json:"missed"`
	Overlap    string                     `json:"overlap"`
}
type control struct {
	tx               *sql.Tx
	ScheduleRevision uint64
	Jobs             map[string]Job
	Schedules        map[string]Schedule
}

func (s *Store) Enqueue(ctx context.Context, path string, source json.RawMessage, inputs map[string]json.RawMessage) (Job, error) {
	return s.EnqueueOnce(ctx, path, source, inputs, "", "")
}

var ErrSubmissionConflict = errors.New("idempotency key already used for a different submission")

// EnqueueOnce deduplicates retained jobs atomically. Keys are opaque hashes supplied
// by ingress; eviction of terminal jobs also ends their deduplication window.
func (s *Store) EnqueueOnce(ctx context.Context, path string, source json.RawMessage, inputs map[string]json.RawMessage, key, hash string) (Job, error) {
	j := Job{ID: rand.Text(), RecipePath: path, Source: source, Inputs: inputs, Status: "queued", Created: time.Now().UTC()}
	if len(key) > 128 || len(hash) > 128 || (key == "") != (hash == "") {
		return Job{}, fmt.Errorf("invalid submission identity")
	}
	j.SubmissionKey, j.SubmissionHash = key, hash
	err := s.control(ctx, func(c *control) error {
		if key != "" {
			for _, previous := range c.Jobs {
				if previous.SubmissionKey == key {
					if previous.SubmissionHash != hash {
						return ErrSubmissionConflict
					}
					j = previous
					return nil
				}
			}
		}
		if err := makeJobRoom(c); err != nil {
			return err
		}
		if err := validateSnapshot(source, inputs); err != nil {
			return err
		}
		c.Jobs[j.ID] = j
		return nil
	})
	return j, err
}
func (s *Store) Jobs(ctx context.Context) ([]Job, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, record FROM jobs")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var id string
		var raw []byte
		err = rows.Scan(&id, &raw)
		if err != nil {
			return nil, err
		}
		job, err := decodeJob(id, raw)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	err = rows.Err()
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].Created.Before(jobs[j].Created) })
	return jobs, err
}

// JobForRun finds the linked queue entry without decoding unrelated jobs.
func (s *Store) JobForRun(ctx context.Context, runID string) (*Job, error) {
	var id string
	var raw []byte
	row := s.db.QueryRowContext(ctx, `SELECT id, record FROM jobs
		WHERE json_extract(CAST(record AS TEXT), '$.run_id') = ? LIMIT 1`, runID)
	err := row.Scan(&id, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	job, err := decodeJob(id, raw)
	if err != nil {
		return nil, err
	}
	return &job, nil
}

// Job reads one saved job without loading schedules or unrelated recipe snapshots.
func (s *Store) Job(ctx context.Context, id string) (Job, error) {
	row := s.db.QueryRowContext(ctx, "SELECT record FROM jobs WHERE id = ?", id)
	return readJob(row, id)
}

func readJob(row *sql.Row, id string) (Job, error) {
	var raw []byte
	err := row.Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, fmt.Errorf("unknown job %s", id)
	}
	if err != nil {
		return Job{}, err
	}
	return decodeJob(id, raw)
}

func decodeJob(id string, raw []byte) (Job, error) {
	var job Job
	err := json.Unmarshal(raw, &job)
	if err != nil {
		return Job{}, err
	}
	if job.ID != id {
		return Job{}, fmt.Errorf("job identity mismatch")
	}
	return job, nil
}

func (s *Store) UpdateJob(ctx context.Context, id string, fn func(*Job) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // Commit ends the transaction; earlier returns leave the job unchanged.
	row := tx.QueryRowContext(ctx, "SELECT record FROM jobs WHERE id = ?", id)
	job, err := readJob(row, id)
	if err != nil {
		return err
	}
	err = fn(&job)
	if err != nil {
		return err
	}
	err = writeJob(ctx, tx, id, job)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func writeJob(ctx context.Context, tx *sql.Tx, id string, job Job) error {
	if job.ID != id {
		return fmt.Errorf("job identity mismatch")
	}
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE jobs SET record = ? WHERE id = ?", raw, id)
	return err
}

func (s *Store) Claim(ctx context.Context) (Job, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, false, err
	}
	defer tx.Rollback() // The immediate transaction owns selection through status update.
	rows, err := tx.QueryContext(ctx, `SELECT id, json_extract(CAST(record AS TEXT), '$.created')
		FROM jobs WHERE json_extract(CAST(record AS TEXT), '$.status') = 'queued'`)
	if err != nil {
		return Job{}, false, err
	}
	var chosenID string
	var oldest time.Time
	for rows.Next() {
		var id, created string
		err = rows.Scan(&id, &created)
		if err != nil {
			break
		}
		var timestamp time.Time
		timestamp, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			break
		}
		if chosenID == "" || timestamp.Before(oldest) || (timestamp.Equal(oldest) && id < chosenID) {
			chosenID, oldest = id, timestamp
		}
	}
	rowsErr := rows.Err()
	closeErr := rows.Close()
	err = errors.Join(err, rowsErr, closeErr)
	if err != nil || chosenID == "" {
		return Job{}, false, err
	}

	row := tx.QueryRowContext(ctx, "SELECT record FROM jobs WHERE id = ?", chosenID)
	chosen, err := readJob(row, chosenID)
	if err != nil {
		return Job{}, false, err
	}
	chosen.Status = "running"
	err = writeJob(ctx, tx, chosenID, chosen)
	if err != nil {
		return Job{}, false, err
	}
	err = tx.Commit()
	return chosen, err == nil, err
}
func (s *Store) CancelJob(ctx context.Context, id string) error {
	return s.control(ctx, func(c *control) error {
		job, ok := c.Jobs[id]
		if !ok {
			return fmt.Errorf("unknown job %s", id)
		}
		j := &job
		if j.Status == "waiting" {
			_, err := c.tx.ExecContext(ctx, "UPDATE wakeups SET due = ? WHERE run_id = ?", time.Now().UnixMilli(), j.RunID)
			if err != nil {
				return err
			}
			j.Cancel = true
		}
		if j.Status == "waiting_review" {
			return fmt.Errorf("job awaits operator review; reject its pending run step")
		}
		if j.Status == "queued" {
			j.Status = "cancelled"
		}
		if j.Status == "running" {
			j.Cancel = true
		}
		c.Jobs[id] = job
		return nil
	})
}

// RecoverJobs reconciles stale queue state against the durable run, without
// interrupting a continuation owned by another live CLI process.
func (s *Store) RecoverJobs(ctx context.Context) error { return s.recoverJobs(ctx, true) }

// ReconcileRuns repairs abandoned CLI continuations while the daemon stays alive.
// Unlinked claims belong to the active worker and are only recovered at startup.
func (s *Store) ReconcileRuns(ctx context.Context) error { return s.recoverJobs(ctx, false) }
func (s *Store) recoverJobs(ctx context.Context, includeUnlinked bool) error {
	return s.control(ctx, func(c *control) error {
		for id, j := range c.Jobs {
			if j.Status != "running" && j.Status != "waiting_review" && j.Status != "waiting" {
				continue
			}
			if j.RunID != "" {
				if !validKey(j.RunID) {
					return fmt.Errorf("invalid linked run ID")
				}
				lease, err := s.lock(filepath.Join("runs", j.RunID, "lock"))
				if errors.Is(err, errLocked) {
					continue
				}
				if err != nil {
					return err
				}
				run, err := runMetadata(c.tx, j.RunID)
				lease.Close()
				if err != nil {
					return err
				}
				if run.RunID != j.RunID || run.Workspace != s.workspace {
					return fmt.Errorf("run identity mismatch")
				}
				switch run.Status {
				case "completed", "failed", "cancelled", "waiting_review", "waiting":
					j.Status = run.Status
				default:
					j.Status = "interrupted"
				}
			} else {
				if !includeUnlinked {
					continue
				}
				j.Status = "interrupted"
			}
			if j.Status == "waiting" && j.Cancel {
				// Cancellation may arrive while execution is committing its wait.
				_, err := c.tx.ExecContext(ctx, "UPDATE wakeups SET due = ? WHERE run_id = ?", time.Now().UnixMilli(), j.RunID)
				if err != nil {
					return err
				}
			}
			if j.Status == "interrupted" {
				j.Error = "execution stopped; inspect effects before recovery"
			}
			c.Jobs[id] = j
		}
		return nil
	})
}

// DaemonLease prevents two local schedulers from claiming the same workspace.
func (s *Store) DaemonLease() (*os.File, error) { return s.lock("daemon.lock") }

// WorkerLeaseHeld reports ownership, not worker health or successful execution.
func (s *Store) WorkerLeaseHeld() (bool, error) {
	lease, err := s.DaemonLease()
	if errors.Is(err, errLocked) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, lease.Close()
}

// Retain the newest 1000 jobs; active jobs are never evicted. Run records remain.
func makeJobRoom(c *control) error {
	if len(c.Jobs) < 1000 {
		return nil
	}
	var oldest Job
	for _, j := range c.Jobs {
		terminal := j.Status == "completed" || j.Status == "failed" || j.Status == "cancelled"
		if terminal && (oldest.ID == "" || j.Created.Before(oldest.Created)) {
			oldest = j
		}
	}
	if oldest.ID == "" {
		return fmt.Errorf("queue limit reached (1000 active jobs)")
	}
	delete(c.Jobs, oldest.ID)
	return nil
}
func validateSnapshot(source json.RawMessage, inputs map[string]json.RawMessage) error {
	if len(source) > 64<<10 || !json.Valid(source) {
		return fmt.Errorf("invalid recipe snapshot")
	}
	b, err := json.Marshal(struct {
		Source json.RawMessage
		Inputs map[string]json.RawMessage
	}{source, inputs})
	if err != nil {
		return err
	}
	if len(inputs) > 32 || len(b) > 128<<10 {
		return fmt.Errorf("snapshot exceeds 32 input values or 128 KiB encoded")
	}
	return nil
}
