package spend

import (
	"math"

	"github.com/keshon/gektor/internal/llm"
)

func value(p *float64, fallback float64) float64 {
	if p != nil {
		return *p
	}
	return fallback
}

// quote returns estimated micro-USD. When the cache split is absent, price
// the affected tokens at the highest applicable rate rather than at zero.
func (r Rate) quote(u llm.Usage) (amount int64, uncertain, unpriced bool) {
	n, cached, out := u.PromptTokens, u.CachedTokens, u.CompletionTokens
	if n < 0 || n > 1_000_000_000 || out < 0 || out > 1_000_000_000 || cached < 0 || cached > n || n+out == 0 {
		return 0, false, true
	}
	if r.Input == nil || r.Output == nil {
		return 0, false, true
	}
	base := *r.Input
	read := value(r.Cached, base)
	short := value(r.Write30m, base)
	long := value(r.Write12h, base)
	left := n - cached
	input := float64(cached) * read
	writes := u.CacheWriteTokens
	if writes == nil && (u.CacheWrite30mTokens != nil || u.CacheWrite12hTokens != nil) {
		return 0, false, true
	}
	if !u.CacheReadKnown && read != base {
		// With no read count, the reported cached count may itself be an estimate.
		input = float64(cached) * max(read, base, short, long)
		uncertain = true
	}
	uncached := base
	if !u.CacheReadKnown {
		uncached = max(base, read)
	}
	if writes == nil {
		input += float64(left) * max(uncached, short, long)
		uncertain = uncertain || left > 0 && (short != base || long != base)
	} else {
		if *writes < 0 || *writes > left {
			return 0, false, true
		}
		input += float64(left-*writes) * uncached
		remaining := *writes
		for _, part := range []struct {
			count *int
			rate  float64
		}{{u.CacheWrite30mTokens, short}, {u.CacheWrite12hTokens, long}} {
			if part.count != nil {
				if *part.count < 0 || *part.count > remaining {
					return 0, false, true
				}
				remaining -= *part.count
				input += float64(*part.count) * part.rate
			}
		}
		input += float64(remaining) * max(short, long)
		uncertain = uncertain || remaining > 0 && short != long
	}
	output := float64(out) * *r.Output
	if r.LongInputAbove > 0 && n > r.LongInputAbove {
		input *= r.LongInputMultiplier
		output *= r.LongOutputMultiplier
	}
	switch u.ServiceTier {
	case "", "auto", "default", "standard":
	case "fast", "priority":
		// No provider-independent interpretation of nonstandard service tiers.
		return 0, false, true
	default:
		return 0, false, true
	}
	if input+output >= float64(1<<62) {
		return 0, false, true
	}
	return int64(math.Round(input + output)), uncertain || u.Estimated, false
}
