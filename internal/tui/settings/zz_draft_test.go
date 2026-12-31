package settings

import (
	"testing"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/pkg/tui/components/form"
)

func profile() config.Profile {
	return config.Profile{
		Version:    1,
		Provider:   config.Provider{Kind: "llama", URL: "http://localhost:8080", Model: "local"},
		Generation: config.Generation{MaxTokens: 100, ContextLimit: 1000},
		Identity:   &config.Identity{UserName: "User"},
	}
}

func TestPageRoundTripPreservesUneditedValues(t *testing.T) {
	p := profile()
	p.Identity.Name = "GEKTOR"
	for _, section := range []string{"generation", "you"} {
		t.Run(section, func(t *testing.T) {
			d := New(p)
			_, fields := PageFields(p, section, config.Preferences{})
			d.Visit(section, fields)
			if section == "generation" {
				fields[1].Value = "200"
			} else {
				fields[0].Value = "Alice"
				fields[1].Value = "true"
			}
			d.Store(section, fields)
			got, err := d.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			if got.Identity.Name != "GEKTOR" || got.Generation.Temperature != 0 {
				t.Fatalf("untouched values changed: %+v", got)
			}
			if section == "generation" && got.Generation.MaxTokens != 200 {
				t.Fatal("budget edit lost")
			}
			if section == "you" && (got.Identity.UserName != "Alice" || !got.Identity.ShareUserName) {
				t.Fatal("name edit lost")
			}
		})
	}
}

func TestDraftOwnsPageEditsAndObservesUnstoredActiveEditor(t *testing.T) {
	d := New(profile())
	fields := []form.Field{{Key: "user", Value: "User"}, {Key: "persona"}}
	page := d.Visit("you", fields)
	page[0].Value = "Alex"
	if !d.Dirty("you", page) {
		t.Fatal("active editor change was not detected")
	}
	if d.Dirty("", nil) {
		t.Fatal("observing active editor mutated the draft")
	}
	d.Store("you", page)
	page[0].Value = "unowned edit"
	stored := d.Visit("you", fields)
	if stored[0].Value != "Alex" || fields[0].Value != "User" {
		t.Fatal("page snapshots share mutable slices")
	}
	resolved, err := d.Resolve()
	if err != nil || resolved.Identity.UserName != "Alex" || d.Base().Identity.UserName != "User" {
		t.Fatalf("resolution changed its base or lost edits: %+v %v", resolved, err)
	}
}

func TestFailedResolutionCanBeCorrectedWithoutChangingBase(t *testing.T) {
	d := New(profile())
	fields := []form.Field{{Key: "temperature", Value: "0"}, {Key: "max", Value: "100"}, {Key: "context", Value: "1000"}}
	d.Visit("generation", fields)
	fields[0].Value = "0.8"
	fields[1].Value = "invalid"
	d.Store("generation", fields)
	if _, err := d.Resolve(); err == nil {
		t.Fatal("invalid edit resolved")
	}
	if d.Base().Generation.Temperature != 0 {
		t.Fatal("partly applied invalid edit leaked into base")
	}
	fields[1].Value = "200"
	d.Store("generation", fields)
	resolved, err := d.Resolve()
	if err != nil || resolved.Generation.Temperature != .8 || resolved.Generation.MaxTokens != 200 {
		t.Fatalf("corrected edit did not resolve: %+v %v", resolved.Generation, err)
	}
}

func TestProviderChangePrecedesSampling(t *testing.T) {
	p := profile()
	p.Provider.Kind = "kobold"
	d := New(p)
	for _, key := range []string{"generation", "model"} {
		_, fields := PageFields(p, key, config.Preferences{})
		d.Visit(key, fields)
		for i := range fields {
			switch fields[i].Key {
			case "kind":
				fields[i].Value = "llama"
			case "temperature":
				fields[i].Value = "0"
			}
		}
		d.Store(key, fields)
	}
	got, err := d.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	temp := got.Generation.Sampling.Temperature
	if temp == nil || *temp != 0 {
		t.Fatal("explicit llama zero lost when switching providers")
	}
}
