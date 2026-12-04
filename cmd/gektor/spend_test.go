package main

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/spend"
)

func TestSpendCommandsAndRouteBinding(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	args := []string{"spend", "init"}
	err := runApplication(args)
	if err != nil {
		t.Fatal(err)
	}
	err = runApplication(args)
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("init should not replace an existing configuration: %v", err)
	}

	through := time.Now().UTC().Truncate(time.Second)
	cutoff := through.Format(time.RFC3339)
	err = runApplication([]string{"spend", "sync", "openai-personal", "4.32", cutoff})
	if err != nil {
		t.Fatal(err)
	}

	const openAI = "https://api.openai.com/v1"
	meter, err := app.OpenSpend("openai", openAI+"/")
	if meter == nil || err != nil {
		t.Fatalf("configured route did not attach: meter=%v err=%v", meter, err)
	}
	defer meter.Close()
	snapshot, err := meter.Snapshot(t.Context())
	if err != nil || !snapshot.Synced || !snapshot.Through.Equal(through) || spend.Dollars(snapshot.Total()) != "$4.32" {
		t.Fatalf("unexpected persisted total: %+v, %v", snapshot, err)
	}

	for _, route := range []struct{ kind, endpoint string }{
		{"chatgpt", openAI},
		{"openai", "https://proxy.example/v1"},
		{"llama", "http://127.0.0.1:9931"},
	} {
		other, err := app.OpenSpend(route.kind, route.endpoint)
		if other != nil || err != nil {
			t.Fatalf("meter attached to unconfigured route %+v: %v", route, err)
		}
	}
}
