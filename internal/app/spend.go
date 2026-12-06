package app

import (
	"github.com/keshon/gektor/internal/providers"
	"github.com/keshon/gektor/internal/spend"
)

// SpendSupported excludes subscription and local-provider routes from API billing.
func SpendSupported(kind, endpoint string) (bool, error) {
	d, err := providers.Lookup(kind)
	if err != nil {
		return false, err
	}
	return (d.ID == "openai" || d.ID == "openrouter") && spend.SupportsEndpoint(endpoint), nil
}

// OpenSpend binds eligible API connections to the user's local ledger. A nil
// meter means the route has not opted in. The caller owns a nonnil meter.
func OpenSpend(kind, endpoint string) (*spend.Meter, error) {
	supported, err := SpendSupported(kind, endpoint)
	if err != nil || !supported {
		return nil, err
	}

	config, ledger, err := spend.Paths()
	if err != nil {
		return nil, err
	}
	cfg, err := spend.Load(config)
	if err != nil {
		return nil, err
	}
	id, account := cfg.Match(endpoint)
	if id == "" || account.Disabled {
		return nil, nil
	}

	return spend.Open(ledger, id, account)
}
