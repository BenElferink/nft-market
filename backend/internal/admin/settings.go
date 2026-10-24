package admin

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

type Settings struct {
	Origin, PasswordHash, AssetDir, Listen string
	Development                            bool
	TrustedProxies                         []netip.Prefix
	Frontend                               netip.Addr
	RuntimePlatform                        string
}

func LoadSettings() (Settings, error) {
	s := Settings{Origin: os.Getenv("CONSOLE_ORIGIN"), PasswordHash: os.Getenv("CONSOLE_PASSWORD_HASH"), AssetDir: os.Getenv("CONSOLE_ASSET_DIR"), Listen: os.Getenv("LISTEN"), Development: os.Getenv("CONSOLE_DEV_LOOPBACK") == "true"}
	s.RuntimePlatform = os.Getenv("RUNTIME_PLATFORM")
	if s.RuntimePlatform != "" && s.RuntimePlatform != "legacy" && s.RuntimePlatform != "cloud-run" {
		return s, errors.New("invalid console runtime platform")
	}
	if s.Origin == "" {
		s.Origin = "https://console.aggro.pro"
	}
	if s.AssetDir == "" {
		s.AssetDir = "/app/console"
	}
	if s.Listen == "" {
		s.Listen = ":8080"
	}
	u, err := url.Parse(s.Origin)
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return s, errors.New("invalid CONSOLE_ORIGIN")
	}
	if s.Development {
		host, _, e := net.SplitHostPort(s.Listen)
		if e != nil || !loopback(host) || !loopback(u.Hostname()) || u.Scheme != "http" {
			return s, errors.New("development console requires an HTTP loopback origin and loopback listener")
		}
	} else if u.Scheme != "https" {
		return s, errors.New("console origin requires HTTPS")
	}
	if _, err = parseHash(s.PasswordHash); err != nil {
		return s, errors.New("CONSOLE_PASSWORD_HASH must be a valid bounded Argon2id hash")
	}
	for _, raw := range strings.Split(os.Getenv("TRUSTED_PROXY_CIDRS"), ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		prefix, e := netip.ParsePrefix(strings.TrimSpace(raw))
		if e != nil {
			return s, errors.New("invalid trusted console proxy range")
		}
		s.TrustedProxies = append(s.TrustedProxies, prefix)
	}
	if raw := os.Getenv("TRUSTED_FRONTEND_IP"); raw != "" {
		s.Frontend, err = netip.ParseAddr(raw)
		if err != nil {
			return s, errors.New("invalid trusted console frontend")
		}
	}
	return s, nil
}
func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, e := netip.ParseAddr(host)
	return e == nil && ip.IsLoopback()
}
