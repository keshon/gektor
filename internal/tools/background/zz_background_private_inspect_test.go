package background

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	commandrun "github.com/keshon/gektor/internal/tools/command"
	tooloutput "github.com/keshon/gektor/internal/tools/output"
)

func TestStopRetainsExitedProcessWithoutCallingItsGroup(t *testing.T) {
	procs := New()
	cmd := exec.Command(os.Args[0], "--literal-args", "done")
	cmd.Env = append(os.Environ(), "GEKTOR_EXEC_HELPER=1")
	id, _ := procs.start(t.Context(), cmd)
	proc := procs.procs[id]
	select {
	case <-proc.done:
	case <-time.After(5 * time.Second):
		procs.StopAll()
		t.Fatal("finite command did not finish")
	}
	// Any attempt to signal this retired group after Wait panics.
	proc.cmd = nil
	err := procs.Stop(id)
	if err != nil {
		t.Fatal(err)
	}
	procs.StopAll()
	info, output, err := procs.Inspect(id)
	if err != nil || !info.Exited || info.Stopped || !strings.Contains(output, "done") {
		t.Fatalf("retired process = %+v, output = %q, err = %v", info, output, err)
	}
}

func TestBackgroundManagerSnapshotAndConcurrentStop(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	procs := New()
	defer procs.StopAll()
	owner := filepath.Join(t.TempDir(), "session-one", "state.json")
	store := tooloutput.New(owner)
	cmd := commandrun.Shell(t.Context(), longRunningCommand)
	cmd.Dir = t.TempDir()
	id, _ := procs.start(store.Context(t.Context()), cmd)
	rows := procs.List()
	if len(rows) != 1 || rows[0].ID != id || rows[0].PID <= 0 || rows[0].Session != owner || rows[0].Directory != cmd.Dir || rows[0].Started.IsZero() || rows[0].Exited {
		t.Fatal(rows)
	}
	rows[0].Args[0] = "changed"
	if procs.List()[0].Args[0] == "changed" {
		t.Fatal("caller changed owned process arguments")
	}
	procs.mu.Lock()
	procs.procs[id].output.Write([]byte("captured marker\n"))
	procs.mu.Unlock()
	for range 2 {
		if _, out, err := procs.Inspect(id); err != nil || !strings.Contains(out, "captured marker") {
			t.Fatal(out, err)
		}
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := procs.Stop(id); err != nil {
				t.Error(err)
			}
		})
	}
	for range 20 {
		procs.List()
		procs.Inspect(id)
	}
	wg.Wait()
	info, _, err := procs.Inspect(id)
	if err != nil || !info.Exited || !info.Stopped {
		t.Fatal(info, err)
	}
	if _, _, err := procs.Inspect("1234"); err == nil {
		t.Fatal("accepted arbitrary PID")
	}
	if err := procs.Stop("not-owned"); err == nil {
		t.Fatal("accepted unmanaged ID")
	}
	if notes := procs.Notifications(store.Context(t.Context())); len(notes) != 1 {
		t.Fatal("inspection consumed session notifications", notes)
	}
}

func TestBackgroundManagerListsFailedStart(t *testing.T) {
	procs := New()
	cmd := exec.Command(filepath.Join(t.TempDir(), "does-not-exist.exe"))
	id, _ := procs.start(t.Context(), cmd)
	info, _, err := procs.Inspect(id)
	if err != nil || !info.Exited || info.Error == "" || info.PID != 0 {
		t.Fatal(info, err)
	}
	// Listing must not pull unrelated OS processes into a new registry.
	if got := New().List(); len(got) != 0 {
		t.Fatal(got)
	}
}
