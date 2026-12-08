package main

import (
	"context"
	"slices"
	"testing"
)

func TestRunArguments(t *testing.T) {
	target := applicationTargets()[0]
	got, args, err := runArguments([]string{target, "--", "-flag", "value with spaces"})
	if err != nil || got != target || !slices.Equal(args, []string{"-flag", "value with spaces"}) {
		t.Fatalf("target=%q args=%q err=%v", got, args, err)
	}
	got, args, err = runArguments([]string{"--", "-help"})
	if err != nil || got != target || !slices.Equal(args, []string{"-help"}) {
		t.Fatalf("default target=%q args=%q err=%v", got, args, err)
	}
	_, _, err = runArguments([]string{"missing-target"})
	if err == nil {
		t.Fatal("unknown target accepted")
	}
	err = run(context.Background(), []string{"dist", "unexpected"})
	if err == nil {
		t.Fatal("dist accepted unused arguments")
	}
}
