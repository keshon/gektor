package spend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/filelock"
	"github.com/keshon/gektor/internal/userdirs"
)

func Paths() (config, ledger string, err error) {
	dir := userdirs.Sub("spend")
	if !filepath.IsAbs(dir) {
		return "", "", errors.New("spend tracking needs an absolute home directory")
	}
	return filepath.Join(dir, "accounts.json"), filepath.Join(dir, "ledger.json"), nil
}

const micro = 1_000_000 // money in the ledger is in millionths of a USD

type Config struct {
	Accounts map[string]Account `json:"accounts"`
}

type Account struct {
	Endpoint       string          `json:"endpoint"`
	LimitUSD       string          `json:"limit_usd,omitempty"`
	BalanceMode    bool            `json:"balance_mode,omitempty"`
	BudgetRevision int64           `json:"budget_revision,omitempty"`
	Disabled       bool            `json:"disabled,omitempty"`
	SyncAfter      int64           `json:"sync_after_unix_micro,omitempty"`
	Rates          map[string]Rate `json:"rates,omitempty"`
}

// Rates are USD per million tokens. Omitted cache prices mean the input rate.
type Rate struct {
	Input                *float64 `json:"input"`
	Output               *float64 `json:"output"`
	Cached               *float64 `json:"cached,omitempty"`
	Write30m             *float64 `json:"write_30m,omitempty"`
	Write12h             *float64 `json:"write_12h,omitempty"`
	LongInputAbove       int      `json:"long_input_above,omitempty"`
	LongInputMultiplier  float64  `json:"long_input_multiplier,omitempty"`
	LongOutputMultiplier float64  `json:"long_output_multiplier,omitempty"`
}

const openAI = "https://api.openai.com/v1"

func usd(s string) (int64, error) {
	whole, fraction, _ := strings.Cut(s, ".")
	if whole == "" || len(whole) > 7 || len(fraction) > 2 || strings.HasSuffix(s, ".") {
		return 0, fmt.Errorf("use a USD amount like 20 or 4.32")
	}
	for _, c := range whole + fraction {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("use a nonnegative USD amount with a decimal point")
		}
	}
	n, _ := strconv.ParseInt(whole+fraction+strings.Repeat("0", 2-len(fraction)), 10, 64)
	return n * 10_000, nil
}

func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	// Accept legacy budget fields on read; saves only contain active settings.
	var stored struct {
		Accounts map[string]struct {
			Account
			BillingDay int  `json:"billing_day"`
			NoReset    bool `json:"no_reset"`
			Soft429    bool `json:"soft_429"`
		} `json:"accounts"`
	}
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	err = d.Decode(&stored)
	if err != nil {
		return Config{}, fmt.Errorf("spend configuration: %w", err)
	}
	if d.Decode(new(any)) != io.EOF || stored.Accounts == nil {
		return Config{}, fmt.Errorf("spend configuration: expected one object with accounts")
	}
	c := Config{Accounts: make(map[string]Account, len(stored.Accounts))}
	for id, entry := range stored.Accounts {
		c.Accounts[id] = entry.Account
	}
	err = c.validate()
	if err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c Config) validate() error {
	endpoints := map[string]bool{}
	for id, a := range c.Accounts {
		a.Endpoint = strings.TrimRight(a.Endpoint, "/")
		if !SupportsEndpoint(a.Endpoint) || id == "" || strings.ContainsAny(id, " \t\r\n") || endpoints[a.Endpoint] {
			return fmt.Errorf("spend account %q needs a unique HTTPS API root and an ID without spaces", id)
		}
		endpoints[a.Endpoint] = true
		if a.BalanceMode && a.LimitUSD == "" {
			return fmt.Errorf("spend account %q: balance mode requires a balance", id)
		}
		if a.LimitUSD != "" {
			n, err := usd(a.LimitUSD)
			if err != nil || (n == 0 && !a.BalanceMode) {
				return fmt.Errorf("spend account %q: limit_usd must be a positive USD amount (up to two decimal places) or omitted", id)
			}
		}
		for model, r := range a.Rates {
			valid := func(n float64) bool { return n >= 0 && n <= 100_000 && !math.IsNaN(n) }
			if model == "" || r.Input == nil || r.Output == nil || !valid(*r.Input) || !valid(*r.Output) || r.LongInputAbove < 0 || !valid(r.LongInputMultiplier) || !valid(r.LongOutputMultiplier) || (r.LongInputAbove > 0 && (r.LongInputMultiplier < 1 || r.LongOutputMultiplier < 1)) || (r.LongInputAbove == 0 && (r.LongInputMultiplier != 0 || r.LongOutputMultiplier != 0)) {
				return fmt.Errorf("invalid spend tariff for %s/%s", id, model)
			}
			for _, p := range []*float64{r.Cached, r.Write30m, r.Write12h} {
				if p != nil && !valid(*p) {
					return fmt.Errorf("invalid cache tariff for %s/%s", id, model)
				}
			}
		}
		c.Accounts[id] = a
	}
	return nil
}

func SupportsEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func (c Config) Match(endpoint string) (string, Account) {
	for id, a := range c.Accounts {
		if a.Endpoint == strings.TrimRight(endpoint, "/") {
			return id, a
		}
	}
	return "", Account{}
}

// SaveAccount updates basic settings without renaming an account or changing its tariffs.
func SaveAccount(path, id string, settings Account) error {
	return withAccountsLock(context.Background(), path, func() error {
		cfg, err := Load(path)
		if err != nil {
			return err
		}
		err = cfg.updateAccount(id, settings, time.Now())
		if err != nil {
			return err
		}
		return cfg.save(path)
	})
}

func withAccountsLock(ctx context.Context, path string, update func() error) error {
	// Budget publication can also lock the ledger while staging a baseline.
	dir := filepath.Join(filepath.Dir(path), ".accounts-lock")
	err := os.MkdirAll(dir, 0700)
	if err != nil {
		return err
	}
	return filelock.With(ctx, dir, update)
}

func (cfg *Config) updateAccount(id string, settings Account, now time.Time) error {
	boundID, account := cfg.Match(settings.Endpoint)
	if boundID != "" && boundID != id {
		return fmt.Errorf("this API root is already bound to spend account %q", boundID)
	}
	if _, used := cfg.Accounts[id]; used && boundID == "" {
		return fmt.Errorf("spend account %q already belongs to another API root", id)
	}
	if cfg.Accounts == nil {
		cfg.Accounts = make(map[string]Account)
	}

	account.Endpoint = settings.Endpoint
	account.LimitUSD = settings.LimitUSD
	account.BalanceMode = settings.BalanceMode
	// The previous baseline may omit spend while tracking was off.
	if account.Disabled && !settings.Disabled {
		account.SyncAfter = now.UnixMicro()
	}
	account.Disabled = settings.Disabled
	cfg.Accounts[id] = account
	return cfg.validate()
}

func (cfg Config) save(path string) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	err = os.MkdirAll(dir, 0700)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".accounts-*")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary) // Best-effort cleanup on a failed save.

	_, err = file.Write(append(data, '\n'))
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	err = errors.Join(err, closeErr)
	if err != nil {
		return err
	}
	return os.Rename(temporary, path)
}
