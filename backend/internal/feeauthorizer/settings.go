package feeauthorizer

import (
	"errors"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/config"
)

const (
	ApplicationTLS      = "application-tls"
	CloudRunPlatformTLS = "cloud-run"
)

type Settings struct {
	URL, Audience, CallerEmail, CAFile, KMSVersion, TLSCert, TLSKey, Listen string
	Transport                                                               string
}

var serviceAccountEmail = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]@[a-z][a-z0-9-]{4,62}[a-z0-9]\.iam\.gserviceaccount\.com$`)
var runHostname = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.run\.app$`)

func LoadSettings() (Settings, error) {
	s := Settings{URL: os.Getenv("FEE_AUTHORIZER_URL"), Audience: os.Getenv("FEE_AUTHORIZER_AUDIENCE"), CallerEmail: os.Getenv("FEE_AUTHORIZER_CALLER_EMAIL"), CAFile: os.Getenv("FEE_AUTHORIZER_CA_FILE"), KMSVersion: os.Getenv("FEE_AUTHORIZER_KMS_KEY_VERSION"), TLSCert: os.Getenv("FEE_AUTHORIZER_TLS_CERT"), TLSKey: os.Getenv("FEE_AUTHORIZER_TLS_KEY"), Transport: os.Getenv("FEE_AUTHORIZER_TRANSPORT")}
	if s.Transport == "" {
		s.Transport = ApplicationTLS
	}
	if s.Transport != ApplicationTLS && s.Transport != CloudRunPlatformTLS {
		return s, errors.New("unsupported fee authorizer transport")
	}
	fallback := ":8443"
	if s.Transport == CloudRunPlatformTLS {
		fallback = ":8080"
		if os.Getenv("RUNTIME_PLATFORM") != config.RuntimeCloudRun || os.Getenv("K_SERVICE") == "" || os.Getenv("PORT") == "" {
			return s, errors.New("platform authorizer transport requires the explicit Cloud Run runtime")
		}
	}
	var err error
	s.Listen, err = config.ListenAddress(os.Getenv("PORT"), os.Getenv("FEE_AUTHORIZER_LISTEN"), fallback)
	if err != nil {
		return s, err
	}
	// The legacy API may intentionally run with no authorizer configured.
	if s.Transport == ApplicationTLS && s.URL == "" && s.Audience == "" && s.KMSVersion == "" {
		return s, nil
	}
	if _, err = s.endpoint(); err != nil {
		return s, err
	}
	if s.CallerEmail != "" && !serviceAccountEmail.MatchString(s.CallerEmail) {
		return s, errors.New("invalid fee authorizer caller identity")
	}
	if s.Transport == CloudRunPlatformTLS && (s.CallerEmail == "" || s.CAFile != "" || s.TLSCert != "" || s.TLSKey != "") {
		return s, errors.New("platform authorizer requires its exact caller and system TLS roots without application TLS settings")
	}
	return s, nil
}

func (s Settings) endpoint() (*url.URL, error) {
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" || u.User != nil || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || strings.Contains(s.URL, "#") || s.Audience != s.URL {
		return nil, errors.New("fee authorizer requires exact HTTPS endpoint and audience")
	}
	if s.Transport == CloudRunPlatformTLS && (u.Host != u.Hostname() || u.Host != strings.ToLower(u.Host) || (len(u.Host) > 253 || !runHostname.MatchString(u.Host))) {
		return nil, errors.New("platform authorizer requires its exact HTTPS run.app service origin")
	}
	return u, nil
}

// ValidateServer keeps container HTTP explicit and restricted to Cloud Run. The
// release/key checks remain the caller's separate immutable signing boundary.
func (s Settings) ValidateServer(platform string) error {
	if _, err := s.endpoint(); err != nil {
		return err
	}
	if !serviceAccountEmail.MatchString(s.CallerEmail) {
		return errors.New("private authorizer requires its exact API service-account caller")
	}
	switch s.Transport {
	case ApplicationTLS:
		if platform == config.RuntimeCloudRun || s.TLSCert == "" || s.TLSKey == "" {
			return errors.New("application authorizer requires serving TLS outside Cloud Run")
		}
	case CloudRunPlatformTLS:
		if platform != config.RuntimeCloudRun || s.CAFile != "" || s.TLSCert != "" || s.TLSKey != "" {
			return errors.New("container HTTP authorizer requires explicit platform TLS without application keys")
		}
	default:
		return errors.New("unsupported fee authorizer transport")
	}
	return nil
}
