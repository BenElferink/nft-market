package feeauthorizer

import (
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
)

const fixtureAuthorizerOrigin = "https://aggro-fixture-authorizer-123456789012.us-central1.run.app"
const fixtureAPICaller = "aggro-api@example-project.iam.gserviceaccount.com"

func clearAuthorizerSettings(t *testing.T) {
	t.Helper()
	for _, name := range []string{"FEE_AUTHORIZER_URL", "FEE_AUTHORIZER_AUDIENCE", "FEE_AUTHORIZER_CALLER_EMAIL", "FEE_AUTHORIZER_CA_FILE", "FEE_AUTHORIZER_KMS_KEY_VERSION", "FEE_AUTHORIZER_TLS_CERT", "FEE_AUTHORIZER_TLS_KEY", "FEE_AUTHORIZER_LISTEN", "FEE_AUTHORIZER_TRANSPORT", "RUNTIME_PLATFORM", "K_SERVICE", "PORT"} {
		t.Setenv(name, "")
	}
}
func cloudAuthorizerSettings(t *testing.T) {
	t.Helper()
	clearAuthorizerSettings(t)
	for name, value := range map[string]string{"FEE_AUTHORIZER_URL": fixtureAuthorizerOrigin, "FEE_AUTHORIZER_AUDIENCE": fixtureAuthorizerOrigin, "FEE_AUTHORIZER_CALLER_EMAIL": fixtureAPICaller, "FEE_AUTHORIZER_TRANSPORT": CloudRunPlatformTLS, "RUNTIME_PLATFORM": config.RuntimeCloudRun, "K_SERVICE": "aggro-fixture-api", "PORT": "8080"} {
		t.Setenv(name, value)
	}
}
func TestAuthorizerTransportModesRemainExplicit(t *testing.T) {
	clearAuthorizerSettings(t)
	s, err := LoadSettings()
	if err != nil || s.Transport != ApplicationTLS || s.Listen != ":8443" || s.URL != "" {
		t.Fatal("unconfigured legacy API changed", s, err)
	}
	origin := "https://fee-authorizer.cardano.svc:8443"
	for name, value := range map[string]string{"FEE_AUTHORIZER_URL": origin, "FEE_AUTHORIZER_AUDIENCE": origin, "FEE_AUTHORIZER_CALLER_EMAIL": fixtureAPICaller, "FEE_AUTHORIZER_CA_FILE": "fixture-ca.pem", "FEE_AUTHORIZER_TLS_CERT": "fixture.crt", "FEE_AUTHORIZER_TLS_KEY": "fixture.key"} {
		t.Setenv(name, value)
	}
	s, err = LoadSettings()
	if err != nil || s.ValidateServer(config.RuntimeLegacy) != nil || s.Transport != ApplicationTLS || s.Listen != ":8443" {
		t.Fatal("legacy serving transport changed", s, err)
	}
	if s.ValidateServer(config.RuntimeCloudRun) == nil {
		t.Fatal("application TLS was silently treated as platform HTTP")
	}
	cloudAuthorizerSettings(t)
	s, err = LoadSettings()
	if err != nil || s.Transport != CloudRunPlatformTLS || s.Listen != "0.0.0.0:8080" || s.ValidateServer(config.RuntimeCloudRun) != nil {
		t.Fatal("explicit Cloud Run transport unavailable", s, err)
	}
	if s.ValidateServer(config.RuntimeLegacy) == nil {
		t.Fatal("container HTTP escaped the explicit Cloud Run boundary")
	}
}
func TestCloudAuthorizerRefusesMixedOrUnboundTransportSettings(t *testing.T) {
	for _, tc := range []struct{ name, value string }{
		{"FEE_AUTHORIZER_TRANSPORT", "auto"}, {"RUNTIME_PLATFORM", ""}, {"K_SERVICE", ""}, {"PORT", ""}, {"PORT", "0"},
		{"FEE_AUTHORIZER_LISTEN", "127.0.0.1:8080"}, {"FEE_AUTHORIZER_LISTEN", ":8443"},
		{"FEE_AUTHORIZER_URL", ""}, {"FEE_AUTHORIZER_URL", "http://authorizer.run.app"},
		{"FEE_AUTHORIZER_URL", fixtureAuthorizerOrigin + "/"}, {"FEE_AUTHORIZER_URL", fixtureAuthorizerOrigin + ":443"},
		{"FEE_AUTHORIZER_URL", fixtureAuthorizerOrigin + "?"}, {"FEE_AUTHORIZER_URL", fixtureAuthorizerOrigin + "?token=fixture"},
		{"FEE_AUTHORIZER_URL", fixtureAuthorizerOrigin + "#fragment"}, {"FEE_AUTHORIZER_URL", fixtureAuthorizerOrigin + "#"}, {"FEE_AUTHORIZER_URL", "https://user:fixture@authorizer.run.app"},
		{"FEE_AUTHORIZER_URL", "https://authorizer.example"}, {"FEE_AUTHORIZER_URL", "https://authorizer.RUN.app"},
		{"FEE_AUTHORIZER_URL", "https://authorizer..run.app"}, {"FEE_AUTHORIZER_URL", "https://authorizer.run.app.evil.invalid"},
		{"FEE_AUTHORIZER_AUDIENCE", "https://other.run.app"}, {"FEE_AUTHORIZER_CALLER_EMAIL", ""},
		{"FEE_AUTHORIZER_CALLER_EMAIL", "owner@example.com"}, {"FEE_AUTHORIZER_CALLER_EMAIL", fixtureAPICaller + "\n"},
		{"FEE_AUTHORIZER_CA_FILE", "ca.pem"}, {"FEE_AUTHORIZER_TLS_CERT", "tls.crt"}, {"FEE_AUTHORIZER_TLS_KEY", "tls.key"},
	} {
		t.Run(tc.name+"/"+tc.value, func(t *testing.T) {
			cloudAuthorizerSettings(t)
			t.Setenv(tc.name, tc.value)
			if tc.name == "FEE_AUTHORIZER_URL" {
				t.Setenv("FEE_AUTHORIZER_AUDIENCE", tc.value)
			}
			if _, err := LoadSettings(); err == nil {
				t.Fatal("unqualified authorizer transport accepted")
			}
		})
	}
}
