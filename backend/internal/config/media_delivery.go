package config

import (
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"os"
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
	// Reject retired settings even when provider delivery is disabled: operators
	// must remove the old Worker configuration rather than silently retain secrets.
	for _, key := range []string{"MEDIA_DELIVERY_ORIGIN", "MEDIA_DELIVERY_KEY_ID", "MEDIA_DELIVERY_SIGNING_KEY"} {
		if os.Getenv(key) != "" {
			return errors.New(key + " is obsolete; remove Worker signing settings and use optional MEDIA_DELIVERY_PROVIDER=wsrv")
		}
	}
	provider := os.Getenv("MEDIA_DELIVERY_PROVIDER")
	if provider != "" && provider != "wsrv" {
		return errors.New("MEDIA_DELIVERY_PROVIDER must be empty (disabled) or wsrv")
	}
	c.MediaDeliveryProvider = provider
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
