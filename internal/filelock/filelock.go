// Package filelock serializes work in a directory with a hidden lock file.
package filelock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	// Name is the hidden lock file created in each directory.
	Name = ".lock"
	wait = 5 * time.Second
)

var ErrLocked = errors.New("file lock is in use")

// Try acquires path without waiting. Closing the returned file releases the
// lock. Keep the file on disk so other processes always lock the same file.
func Try(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = TryFile(file)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// TryFile locks an open file without waiting. Its caller owns the handle.
func TryFile(file *os.File) error { return lockFile(file) }

// With runs fn while holding the directory's exclusive lock. It waits for up
// to five seconds or until ctx is done.
func With(ctx context.Context, directory string, fn func() error) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	path := filepath.Join(directory, Name)
	for {
		err := ctx.Err()
		if err != nil {
			return err
		}

		file, err := Try(path)
		if err == nil {
			err = ctx.Err()
			if err != nil {
				return errors.Join(err, file.Close())
			}

			return errors.Join(fn(), file.Close())
		}

		if !errors.Is(err, ErrLocked) {
			return err
		}

		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
