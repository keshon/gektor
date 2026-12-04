package llm

// CacheDetails is the optional input breakdown shared by OpenAI wire formats.
// Missing counts must not be confused with measured zeroes when pricing.
type CacheDetails struct {
	Read  *int `json:"cached_tokens"`
	Write *int `json:"cache_write_tokens"`
	TTL   struct {
		Short *int `json:"ttl_30m_tokens"`
		Long  *int `json:"ttl_12h_tokens"`
	} `json:"cache_write_tokens_details"`
}

func (d CacheDetails) Apply(u *Usage) {
	if d.Read != nil {
		u.CachedTokens, u.CacheReadKnown = *d.Read, true
	}
	u.CacheWriteTokens, u.CacheWrite30mTokens, u.CacheWrite12hTokens = d.Write, d.TTL.Short, d.TTL.Long
}
