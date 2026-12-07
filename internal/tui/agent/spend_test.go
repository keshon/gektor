package agent

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/roles"
	"github.com/keshon/gektor/internal/spend"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func TestSpendBadgeAndUsageDialog(t *testing.T) {
	defer screen.SetModern(false)
	const endpoint = "https://api.openai.com/v1"
	client, err := app.NewBackend(t.Context(), app.BackendOptions{Kind: "openai", URL: endpoint, Model: "gpt-6.2-sol", APIKey: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	account := spend.Account{Endpoint: endpoint, LimitUSD: "20"}
	path := filepath.Join(t.TempDir(), "ledger.json")
	meter, err := spend.Open(path, "personal", account)
	if err != nil {
		t.Fatal(err)
	}
	defer meter.Close()
	now := time.Now()
	err = meter.Sync(t.Context(), "4.32", now, now, false)
	if err != nil {
		t.Fatal(err)
	}

	client.AttachSpend(meter)
	cfg := Config{SessionsRoot: t.TempDir(), Env: roles.Env{Client: client, Model: "gpt-6.2-sol"}}
	m := sizeModelTo(t, newModel(t.Context(), cfg), 100, 30)
	m.state = stDone
	m.applyAppearance(config.Appearance{Style: "modern"})
	poll := m.pollSpend(0)
	m.Update(poll())
	wide := ansi.Strip(m.testView().Content)
	if !strings.Contains(wide, "~$4.32 ▪ $15.68 to threshold") {
		t.Fatalf("missing estimate in composer:\n%s", wide)
	}

	m.command("/usage")
	dialog := ansi.Strip(m.testView().Content)
	for _, text := range []string{"Spend account: personal", "Entered total: $4.32", "~$4.32 ▪ $15.68 to threshold", "Warning threshold: $20.00", "Spend tracking is advisory"} {
		if !strings.Contains(dialog, text) {
			t.Errorf("missing %q in dialog:\n%s", text, dialog)
		}
	}
	m.chrome.Close()
	sizeModelTo(t, m, 24, 30)
	narrow := ansi.Strip(m.testView().Content)
	if strings.Contains(narrow, "$4.32") {
		t.Fatal("spend badge should yield to existing badges on a narrow terminal")
	}
}
