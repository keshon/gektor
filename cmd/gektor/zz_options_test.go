package main

import (
	"errors"
	"flag"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/config"
)

func TestLaunchDefaultsMatchFirstRunProfile(t *testing.T) {
	o, err := parseLaunchOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	provider := config.DefaultProfile().Provider
	if o.backendKind != "llama" || o.backendKind != provider.Kind || o.backendURL != provider.URL {
		t.Fatalf("CLI and first-run profile differ: %+v vs %+v", o, provider)
	}
}

func TestBrowserCursorPreferenceAndLaunchOverride(t *testing.T) {
	for _, tt := range []struct {
		flag string
		hide bool
		want bool
	}{
		{want: true},
		{hide: true},
		{flag: "-browser-cursor", hide: true, want: true},
		{flag: "-browser-cursor=false"},
	} {
		var args []string
		if tt.flag != "" {
			args = append(args, tt.flag)
		}
		prefs := config.Preferences{HideBrowserCursor: tt.hide}
		resolved, err := resolveLaunch(launchRequest{args: args, preferences: prefs})
		if err != nil || resolved.browserCursor != tt.want {
			t.Fatalf("%+v: cursor=%v, err=%v", tt, resolved.browserCursor, err)
		}
		options := relaunchOptions(resolved.launchOptions, prefs, false)
		reopened, err := resolveLaunch(launchRequest{options: &options, preferences: prefs})
		if err != nil || reopened.browserCursor != tt.want {
			t.Fatalf("%+v after relaunch: cursor=%v, err=%v", tt, reopened.browserCursor, err)
		}
	}
}

// Flag parsing has three behaviours worth pinning: an explicit false, the
// name a flag was typed under, and the task text.
func TestParseLaunchOptionsKeepsExplicitNamesAndTaskText(t *testing.T) {
	o, err := parseLaunchOptions([]string{"-grammar=false", "-system-prompt", "be terse", "explain", "this"})
	if err != nil {
		t.Fatal(err)
	}
	if o.grammar || o.systemPrompt != "be terse" || o.task != "explain this" {
		t.Fatal("explicit false, override, or task changed")
	}
	// Precedence is keyed on the name as written, so a profile value never
	// overrides a flag the user actually passed.
	if !o.explicitFlags["system-prompt"] || o.explicitFlags["post-history"] {
		t.Fatal("explicit-name tracking is wrong")
	}
	if _, err := parseLaunchOptions([]string{"-help"}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
}

func TestResolveLaunchExplicitValuesOverrideProfile(t *testing.T) {
	p := config.Profile{
		Version:    1,
		Provider:   config.Provider{Kind: "llama", URL: "http://127.0.0.1:8080", Model: "profile-model"},
		Generation: config.Generation{MaxTokens: 256, ContextLimit: 4096, Temperature: .8},
		Identity:   &config.Identity{UserName: "Alex", SystemPrompt: "profile rules"},
	}
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := config.SaveCopy(p, path); err != nil {
		t.Fatal(err)
	}
	o, err := resolveLaunch(launchRequest{args: []string{"-profile", path, "-model", "override", "-temperature=0", "-system-prompt", "flag rules"}})
	if err != nil {
		t.Fatal(err)
	}
	if o.model != "override" || o.temperature != 0 || o.systemPrompt != "flag rules" {
		t.Fatal("explicit values lost to profile defaults")
	}
	if o.maxTokens != 256 || o.contextLimit != 4096 || o.userName != "Alex" {
		t.Fatal("missing values did not inherit profile settings")
	}
	if o.selectedProfile.Provider.Model != "override" || o.selectedProfile.Generation.Temperature != 0 || o.selectedProfile.Identity.SystemPrompt != "flag rules" {
		t.Fatal("effective profile disagrees with launch options")
	}
}

func TestResolveLaunchClonesHandoffProfile(t *testing.T) {
	p := config.Profile{
		Version:    1,
		Provider:   config.Provider{Kind: "llama", URL: "http://127.0.0.1:8080", Model: "local"},
		Generation: config.Generation{MaxTokens: 256, ContextLimit: 4096},
		Identity:   &config.Identity{UserName: "Alex"},
	}
	o, err := resolveLaunch(launchRequest{args: []string{"-profile", "missing.json", "-user-name", "Taylor"}, profile: &p})
	if err != nil {
		t.Fatal(err)
	}
	if o.userName != "Taylor" || p.Identity.UserName != "Alex" {
		t.Fatal("handoff profile was not resolved independently")
	}
	if _, err := resolveLaunch(launchRequest{args: []string{"-check-profile"}}); err == nil {
		t.Fatal("check-profile accepted without profile")
	}
}

// The generated profile must carry an identity. PrepareProfile
// substitutes one when it is missing but never writes it back, so a
// profile that omitted it reached the You page empty.
func TestGeneratedProfileCarriesAnIdentity(t *testing.T) {
	o, err := parseLaunchOptions([]string{"-tui", "-backend-kind", "llama", "-backend", "http://127.0.0.1:8080"})
	if err != nil {
		t.Fatal(err)
	}
	p := launchProfile(resolvedLaunch{launchOptions: o})
	if p.Identity == nil {
		t.Fatal("generated profile has no identity block")
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("generated profile rejected: %v", err)
	}
	if p.Identity.UserName != config.DefaultUserName || p.Identity.SystemPrompt != config.DefaultSystemPrompt {
		t.Fatalf("identity defaults: %+v", p.Identity)
	}
}

// The launch docs/reference/terminal.md shows has no -profile, and it still has to be
// configurable: without a profile the services handle and the Application
// both came back nil, which disabled every Settings row with nothing on
// screen saying why.
func TestLaunchWithoutProfileStillValid(t *testing.T) {
	o, err := resolveLaunch(launchRequest{args: []string{"-tui", "-backend-kind", "llama", "-backend", "http://127.0.0.1:8080", "-workspace", "."}})
	if err != nil {
		t.Fatal(err)
	}
	// The flag defaults alone must pass validation, or the fix would turn
	// a greyed menu into a startup failure.
	p := launchProfile(o)
	if err := p.Validate(); err != nil {
		t.Fatalf("generated profile rejected: %v", err)
	}
	if p.Version != 1 || p.Provider.Kind != "llama" || p.Provider.URL != "http://127.0.0.1:8080" || p.Provider.Model != o.model {
		t.Fatalf("generated profile lost the launch flags: %+v", p)
	}
	if p.Generation.MaxTokens != o.maxTokens || p.Generation.ContextLimit != o.contextLimit {
		t.Fatalf("generated generation: %+v", p.Generation)
	}
	if applicationControl(launchRequest{}, p, "", ".") == nil {
		t.Fatal("generated profile must still yield an Application")
	}
}

func TestLaunchProfilePreservesAutoAndExplicitContextCaps(t *testing.T) {
	for _, cap := range []int{0, 1000, 65536} {
		o := resolvedLaunch{launchOptions: launchOptions{backendKind: "llama", backendURL: "http://127.0.0.1:9931", model: "local", maxTokens: 100, contextLimit: cap}}
		p := launchProfile(o)
		err := p.Validate()
		if err != nil {
			t.Fatal(err)
		}
		if p.Generation.ContextLimit != cap {
			t.Fatalf("cap %d became %d", cap, p.Generation.ContextLimit)
		}
	}
}

func TestResumeRejectsIgnoredTask(t *testing.T) {
	_, err := parseLaunchOptions([]string{"-resume", "state.json", "new task"})
	if err == nil || !strings.Contains(err.Error(), "-fork") {
		t.Fatalf("resume with inline task: %v", err)
	}

	for _, args := range [][]string{{"-resume", "state.json", "-answer", "ok"}, {"-fork", "state.json", "new task"}} {
		_, err = parseLaunchOptions(args)
		if err != nil {
			t.Fatal(err)
		}
	}
}
