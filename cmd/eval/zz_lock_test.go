package main

import (
	"strings"
	"testing"
)

func TestBackendLockUsesServerAddress(t *testing.T) {
	dir := t.TempDir()
	release, err := lockBackend(dir, "http://localhost:9931", false)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	_, err = lockBackend(dir, "http://127.0.0.1:9931/v1", false)
	if err == nil || !strings.Contains(err.Error(), "another eval") {
		t.Fatalf("same server did not share the lock: %v", err)
	}
	other, err := lockBackend(dir, "http://localhost:9932/v1", false)
	if err != nil {
		t.Fatal(err)
	}
	other()
}

func TestForcedRunLeavesExistingBackendLockAlone(t *testing.T) {
	dir := t.TempDir()
	const endpoint = "http://localhost:9931"
	owner, err := lockBackend(dir, endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	defer owner()

	forced, err := lockBackend(dir, endpoint, true)
	if err != nil {
		t.Fatal(err)
	}
	forced()
	_, err = lockBackend(dir, endpoint, false)
	if err == nil {
		t.Fatal("forced run released the owner's lock")
	}

	owner()
	next, err := lockBackend(dir, endpoint, false)
	if err != nil {
		t.Fatal(err)
	}
	defer next()
	owner()
	_, err = lockBackend(dir, endpoint, false)
	if err == nil {
		t.Fatal("old owner released the new owner's lock")
	}
}
