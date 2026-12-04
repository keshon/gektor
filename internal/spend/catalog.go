package spend

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode"
)

const catalogVersion = 1

//go:embed catalog.json
var catalogJSON string

var catalogRate = mustLoadCatalog(catalogJSON)

func mustLoadCatalog(raw string) func(string) (Rate, bool) {
	rates, err := parseCatalog(raw)
	if err != nil {
		panic(fmt.Errorf("invalid embedded OpenAI spend catalog: %w", err))
	}

	// Keep the index private and never share its price pointers with callers.
	return func(model string) (Rate, bool) {
		r, ok := rates[model]
		for _, price := range []**float64{&r.Input, &r.Output, &r.Cached, &r.Write30m, &r.Write12h} {
			if *price != nil {
				copy := **price
				*price = &copy
			}
		}
		return r, ok
	}
}

func parseCatalog(raw string) (map[string]Rate, error) {
	var catalog struct {
		Version  int    `json:"version"`
		Endpoint string `json:"endpoint"`
		Models   []struct {
			ID     string `json:"id"`
			Source string `json:"source"`
			Rate
		} `json:"models"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&catalog)
	if err != nil {
		return nil, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("expected a single catalog object")
	}
	if catalog.Version != catalogVersion || catalog.Endpoint != openAI || len(catalog.Models) == 0 {
		return nil, fmt.Errorf("expected version %d, endpoint %s and at least one model", catalogVersion, openAI)
	}

	rates := make(map[string]Rate, len(catalog.Models))
	for _, model := range catalog.Models {
		if model.ID == "" || strings.ContainsFunc(model.ID, unicode.IsSpace) {
			return nil, fmt.Errorf("invalid catalog model ID %q", model.ID)
		}
		if _, exists := rates[model.ID]; exists {
			return nil, fmt.Errorf("duplicate catalog model %q", model.ID)
		}
		source, err := url.Parse(model.Source)
		if err != nil || source.Scheme != "https" || source.Host != "developers.openai.com" || source.User != nil || source.Path == "" {
			return nil, fmt.Errorf("catalog model %q needs an official OpenAI source URL", model.ID)
		}
		rates[model.ID] = model.Rate
	}

	cfg := Config{Accounts: map[string]Account{"openai": {Endpoint: openAI, Rates: rates}}}
	err = cfg.validate()
	if err != nil {
		return nil, err
	}
	return rates, nil
}

func (a Account) rate(model string) (Rate, bool) {
	if r, ok := a.Rates[model]; ok {
		return r, true
	}
	if a.Endpoint != openAI {
		return Rate{}, false
	}
	return catalogRate(model)
}
