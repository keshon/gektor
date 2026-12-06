package settings

import (
	"fmt"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/providers"
	fieldform "github.com/keshon/gektor/pkg/tui/components/fields"
)

// Provider resolves a copied picker request within this settings edit session.
func (f *Model) Provider(request fieldform.DiscoveryRequest) (config.Provider, error) {
	if request.Source == "model" {
		return config.Provider{
			Kind:      request.Values["kind"],
			URL:       request.Values["endpoint"],
			APIKeyEnv: request.Values["key-env"],
			KeyMode:   providers.KeyMode(request.Values["auth"]),
		}, nil
	}
	if f.EditSession == nil {
		return config.Provider{}, fmt.Errorf("reasoning options unavailable")
	}

	profile := f.EditSession.Draft.Base()
	if initial, ok := f.EditSession.Draft.Fields("model"); ok {
		values := make(map[string]string, len(initial))
		for _, field := range initial {
			values[field.Key] = field.Value
		}
		err := config.ApplySection(&profile, "model", values)
		if err != nil {
			return config.Provider{}, err
		}
	}
	return profile.Provider, nil
}
