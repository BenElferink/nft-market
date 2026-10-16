package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
)

func (c *Config) loadMediaDelivery() error {
	c.Public.MediaGateways = []string{"https://gateway.pinata.cloud/ipfs/"}
	if raw := os.Getenv("MEDIA_GATEWAYS"); raw != "" {
		var gateways []string
		if err := json.Unmarshal([]byte(raw), &gateways); err != nil || len(gateways) == 0 || len(gateways) > 8 {
			return errors.New("invalid MEDIA_GATEWAYS")
		}
		seen := map[string]bool{}
		for _, base := range gateways {
			u, err := url.Parse(base)
			if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Port() != "" || privateMediaHost(u.Hostname()) || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || u.Path != "/ipfs/" || seen[base] {
				return errors.New("MEDIA_GATEWAYS requires distinct HTTPS /ipfs/ bases")
			}
			seen[base] = true
		}
		c.Public.MediaGateways = gateways
	}
	origin, kid, key := os.Getenv("MEDIA_DELIVERY_ORIGIN"), os.Getenv("MEDIA_DELIVERY_KEY_ID"), os.Getenv("MEDIA_DELIVERY_SIGNING_KEY")
	if origin == "" && kid == "" && key == "" {
		return nil
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Port() != "" || privateMediaHost(u.Hostname()) || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(kid) {
		return errors.New("invalid media delivery origin or key ID")
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(key)
	if err != nil || len(b) < 32 || len(b) > 128 || strings.TrimSpace(key) != key {
		return errors.New("MEDIA_DELIVERY_SIGNING_KEY must be base64url with 32 to 128 bytes")
	}
	c.MediaDeliveryOrigin, c.MediaDeliveryKeyID, c.MediaDeliverySigningKey = origin, kid, b
	return nil
}

func privateMediaHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
	}
	return false
}
