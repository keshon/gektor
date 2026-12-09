package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/internal/workspace"
)

func TestCancellationOnlyKeepsJoinedFailures(t *testing.T) {
	persist := errors.New("writer close failed")
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"cancelled", context.Canceled, true},
		{"wrapped deadline", fmt.Errorf("worker: %w", context.DeadlineExceeded), true},
		{"joined cancellation", errors.Join(context.Canceled, context.DeadlineExceeded), true},
		{"cleanup failure", persist, false},
		{"joined cleanup failure", errors.Join(context.Canceled, persist), false},
		{"wrapped joined cleanup failure", fmt.Errorf("worker: %w", errors.Join(context.Canceled, persist)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cancellationOnly(tc.err); got != tc.want {
				t.Fatalf("cancellationOnly(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

func TestServiceCancellationAndRunLink(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	directory := t.TempDir()
	s, err := store.OpenStore(directory, ws.Root())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	started := make(chan struct{})
	registry, err := workflow.NewRegistry(workflow.Node{Name: "wait", Version: 1, InputSchema: json.RawMessage(`{"type":"object"}`), Resources: func(json.RawMessage) ([]string, error) { return nil, nil }, Execute: func(ctx context.Context, _ json.RawMessage) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}})
	if err != nil {
		t.Fatal(err)
	}
	job, err := s.Enqueue(t.Context(), "recipe.json", json.RawMessage(`{"version":4,"name":"cancel","steps":[{"id":"wait","tool":"wait","args":{}}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, s, service.Service{WS: ws, StoreDir: directory, Registry: registry, AuthorizeResource: func(context.Context, string, string, json.RawMessage) error { return nil }}, Config{})
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("job never started")
	}
	if err := s.CancelJob(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		jobs, err := s.Jobs(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if jobs[0].Status == "cancelled" {
			if jobs[0].RunID == "" {
				t.Fatal("missing run linkage")
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal(jobs)
		case <-time.After(20 * time.Millisecond):
		}
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestWorkerPublishesSchedulerProgressAndRetainsTickAfterShutdown(t *testing.T) {
	node := workflow.Node{
		Name: "probe", Version: 1,
		InputSchema: json.RawMessage(`{"type":"object"}`),
		Resources:   func(json.RawMessage) ([]string, error) { return nil, nil },
		Execute:     func(context.Context, json.RawMessage) (string, error) { return `{}`, nil },
	}
	db, svc := poolService(t, node)
	err := db.SaveWorkerTick(t.Context(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	joined := false
	t.Cleanup(func() {
		cancel()
		if !joined {
			<-done
		}
	})
	started := time.Now()
	go func() { done <- Serve(ctx, db, svc, Config{}) }()
	deadline := time.After(5 * time.Second)
	var observed time.Time
	for {
		status, statusErr := db.Status(t.Context())
		if statusErr != nil {
			t.Fatal(statusErr)
		}
		if status.WorkerLeaseHeld && status.LastWorkerTick != nil && !status.LastWorkerTick.Before(started) {
			observed = *status.LastWorkerTick
			break
		}
		select {
		case err = <-done:
			joined = true
			t.Fatal("worker stopped before its first successful tick", err)
		case <-deadline:
			t.Fatal("scheduler did not report progress", status)
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	err = <-done
	joined = true
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	status, err := db.Status(t.Context())
	if err != nil || status.WorkerLeaseHeld || status.LastWorkerTick == nil || status.LastWorkerTick.Before(observed) {
		t.Fatal("shutdown lost the last observation or retained the lease", status, err)
	}
}
