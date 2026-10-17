package config

import (
	"regexp"
	"strings"
)

// The first DNS label is nft-market-{deployment}-yulegent. The deployment
// portion is a nonempty ASCII DNS label fragment with alphanumeric edges.
var storefrontPreviewOrigin = regexp.MustCompile(`^https://nft-market-[a-z0-9]([a-z0-9-]*[a-z0-9])?-yulegent\.vercel\.app$`)

// AllowsOrigin checks the canonical and local origins plus the fixed Vercel
// preview naming rule. Preview access affects API admission, not public config.
func (c Config) AllowsOrigin(origin string) bool {
	if c.AllowedOrigins[origin] {
		return true
	}
	if !storefrontPreviewOrigin.MatchString(origin) {
		return false
	}
	firstLabel := strings.TrimPrefix(origin, "https://")
	labelEnd := strings.IndexByte(firstLabel, '.')
	return labelEnd > 0 && labelEnd <= 63
}
