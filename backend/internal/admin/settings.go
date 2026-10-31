package admin

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"

	"github.com/benelferink/nft-market/backend/internal/config"
)

type Settings struct {
	Origin, PasswordHash, AssetDir, Listen string
	Development                            bool
	RuntimePlatform                        string
	Activation                             config.Activation
}

func LoadSettings() (Settings, error) {
	s := Settings{Origin: os.Getenv("CONSOLE_ORIGIN"), PasswordHash: os.Getenv("CONSOLE_PASSWORD_HASH"), AssetDir: os.Getenv("CONSOLE_ASSET_DIR"), Listen: os.Getenv("LISTEN"), Development: os.Getenv("CONSOLE_DEV_LOOPBACK") == "true"}
	s.RuntimePlatform = os.Getenv("RUNTIME_PLATFORM")
	if s.RuntimePlatform != "" && s.RuntimePlatform != config.RuntimeRender {
		return s, errors.New("invalid console runtime platform")
	}
	activation, err := config.LoadActivation()
	if err != nil {
		return s, err
	}
	s.Activation = activation
	if s.RuntimePlatform == config.RuntimeRender {
		if s.Development {
			return s, errors.New("Render console cannot use development authentication mode")
		}
		if err = validateRenderConsoleEnvironment(); err != nil {
			return s, err
		}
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
	return s, nil
}
func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, e := netip.ParseAddr(host)
	return e == nil && ip.IsLoopback()
}

// Render diagnostics are SQL-only. Reject stale Google/native management config
// instead of silently retaining a credential surface from an old deployment.
func validateRenderConsoleEnvironment() error {
	for _, key := range []string{"CONSOLE_CLOUD_PROJECT", "CONSOLE_CLOUD_REGION", "CONSOLE_CLOUD_RUN_SERVICES", "CONSOLE_CLOUD_RUN_WORKER_POOL", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_SQL_INSTANCE_CONNECTION_NAME", "GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT", "RENDER_API_KEY", "RENDER_API_TOKEN", "TRUSTED_PROXY_CIDRS", "TRUSTED_FRONTEND_IP"} {
		if os.Getenv(key) != "" {
			return errors.New("Render console must not contain Google or platform management configuration")
		}
	}
	return nil
}
