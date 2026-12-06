package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestWithSerializesWriters(t *testing.T) {
	directory := t.TempDir()
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)

	go func() {
		done <- With(context.Background(), directory, func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := With(ctx, directory, func() error {
		t.Error("second writer entered")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second writer: %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, Name))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("lock mode is %o", info.Mode().Perm())
	}
}

func TestWithReturnsWorkError(t *testing.T) {
	want := errors.New("work failed")
	err := With(t.Context(), t.TempDir(), func() error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("work error: %v", err)
	}
}
