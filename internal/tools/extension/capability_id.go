package extension

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
)

var capabilityIdentifier = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func validateCapabilityID(id string) error {
	if !capabilityIdentifier.MatchString(id) {
		return fmt.Errorf("invalid capability/server ID %q: use 1–32 ASCII letters, digits, underscores or hyphens", id)
	}
	return nil
}

func boundedToolName(raw string) string {
	clean := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, raw)
	if clean != raw || len(clean) > mcpMaxToolName {
		sum := sha256.Sum256([]byte(raw))
		suffix := fmt.Sprintf("_%x", sum[:6])
		clean = clean[:min(len(clean), mcpMaxToolName-len(suffix))] + suffix
	}
	return clean
}
