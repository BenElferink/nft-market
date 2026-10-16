package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Preview access extends CORS only; the public canonical storefront stays fixed.
func (c *Config) loadPreviewOrigins() error {
	raw := os.Getenv("STOREFRONT_PREVIEW_ORIGINS")
	if raw == "" {
		return nil
	}
	var origins []string
	invalid := errors.New("STOREFRONT_PREVIEW_ORIGINS requires at most eight distinct public HTTPS origins")
	if len(raw) > 4096 || json.Unmarshal([]byte(raw), &origins) != nil || origins == nil || len(origins) > 8 {
		return invalid
	}
	seen := map[string]bool{}
	letter := regexp.MustCompile(`(?i)[a-z]`)
	hexNumber := regexp.MustCompile(`^0x[0-9a-f]+$`)
	label := regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	for _, origin := range origins {
		u, err := url.Parse(origin)
		if err != nil || u.Scheme != "https" || !strings.HasPrefix(origin, "https://") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawPath != "" || u.ForceQuery || u.RawQuery != "" || strings.Contains(origin, "#") || u.Opaque != "" || seen[origin] || privateMediaHost(u.Hostname()) {
			return invalid
		}
		host := u.Hostname()
		// DNS names avoid browser normalization of IP literals and legacy numeric hosts.
		if host != strings.ToLower(host) || strings.ContainsAny(u.Host, "[]") || len(host) > 253 || !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
			return invalid
		}
		parts := strings.Split(host, ".")
		last := parts[len(parts)-1]
		if !letter.MatchString(last) || hexNumber.MatchString(last) {
			return invalid
		}
		for _, part := range parts {
			if !label.MatchString(part) {
				return invalid
			}
		}
		if port := u.Port(); port != "" {
			n, err := strconv.Atoi(port)
			if err != nil || n < 1 || n > 65535 || n == 443 || strconv.Itoa(n) != port {
				return invalid
			}
		} else if strings.HasSuffix(u.Host, ":") {
			return invalid
		}
		seen[origin] = true
		c.AllowedOrigins[origin] = true
	}
	return nil
}
