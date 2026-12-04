package spend

import (
	"strings"
	"testing"
)

func TestCatalogLookup(t *testing.T) {
	const model = "gpt-6.2-sol"
	for _, test := range []struct {
		endpoint, model string
		priced          bool
	}{
		{openAI, model, true},
		{openAI, "GPT-6.2-SOL", false},
		{openAI, model + "-snapshot", false},
		{openAI, model + " ", false},
		{openAI + "/", model, false},
		{"https://API.OPENAI.COM/v1", model, false},
		{"https://proxy.example/v1", model, false},
	} {
		account := Account{Endpoint: test.endpoint}
		_, ok := account.rate(test.model)
		if ok != test.priced {
			t.Errorf("pricing %q at %q: priced = %t, want %t", test.model, test.endpoint, ok, test.priced)
		}
	}

	input, output := 0.0, 42.0
	for _, endpoint := range []string{openAI, "https://proxy.example/v1"} {
		account := Account{Endpoint: endpoint, Rates: map[string]Rate{model: {Input: &input, Output: &output}}}
		r, ok := account.rate(model)
		if !ok || r.Input == nil || *r.Input != input || r.Output == nil || *r.Output != output || r.Cached != nil {
			t.Errorf("account override was not used as-is at %q: %+v", endpoint, r)
		}
	}
}

func TestCatalogRateDoesNotSharePrices(t *testing.T) {
	account := Account{Endpoint: openAI}
	r, ok := account.rate("gpt-6.2-sol")
	if !ok {
		t.Fatal("missing built-in tariff")
	}
	for _, price := range []*float64{r.Input, r.Output, r.Cached, r.Write30m, r.Write12h} {
		if price == nil {
			t.Fatal("missing built-in price")
		}
		*price = 0
	}

	r, ok = account.rate("gpt-6.2-sol")
	if !ok {
		t.Fatal("missing built-in tariff after modifying a returned rate")
	}
	for i, price := range []*float64{r.Input, r.Output, r.Cached, r.Write30m, r.Write12h} {
		want := [...]float64{2, 10, .1, 2.5, 5}[i]
		if price == nil || *price != want {
			t.Errorf("price %d after modifying returned rate: want %g", i, want)
		}
	}
}

func TestParseCatalogRejectsInvalidData(t *testing.T) {
	const row = `{"id":"example","source":"https://developers.openai.com/model","input":1,"output":2}`
	const valid = `{"version":1,"endpoint":"https://api.openai.com/v1","models":[` + row + `]}`
	_, err := parseCatalog(valid)
	if err != nil {
		t.Fatalf("valid fixture: %v", err)
	}

	for _, test := range []struct{ name, old, new string }{
		{"version", `"version":1`, `"version":2`},
		{"endpoint", openAI, openAI + "/"},
		{"empty", row, ``},
		{"duplicate ID", row, row + "," + row},
		{"blank ID", `"example"`, `" "`},
		{"missing source", `"source":"https://developers.openai.com/model",`, ``},
		{"missing output", `,"output":2`, ``},
		{"negative cache rate", `"output":2`, `"output":2,"cached":-1`},
		{"incomplete long-context tariff", `"output":2`, `"output":2,"long_input_above":1`},
		{"unknown field", `"input":1`, `"inpt":1`},
		{"trailing data", valid, valid + ` {}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := strings.Replace(valid, test.old, test.new, 1)
			_, err := parseCatalog(invalid)
			if err == nil {
				t.Fatalf("accepted %s", invalid)
			}
		})
	}
}
