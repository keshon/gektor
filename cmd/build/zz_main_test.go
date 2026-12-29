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

func TestCheckEnvironmentExcludesLiveSettings(t *testing.T) {
	t.Setenv("GEKTOR_WEB_LIVE", "1")
	t.Setenv("gektor_live_backend", "example")
	t.Setenv("BUILD_TEST_VALUE", "GEKTOR_WEB_LIVE")
	env := checkEnvironment()
	if slices.Contains(env, "GEKTOR_WEB_LIVE=1") || slices.Contains(env, "gektor_live_backend=example") || !slices.Contains(env, "BUILD_TEST_VALUE=GEKTOR_WEB_LIVE") {
		t.Fatal("check must isolate project settings and preserve unrelated variables")
	}
}
