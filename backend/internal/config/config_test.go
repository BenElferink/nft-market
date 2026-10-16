package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cleanEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"MEDIA_DELIVERY_PROVIDER", "MEDIA_GATEWAYS", "MEDIA_DELIVERY_ORIGIN", "MEDIA_DELIVERY_KEY_ID", "MEDIA_DELIVERY_SIGNING_KEY", "HISTORY_SOURCE", "NETWORK", "STOREFRONT_ORIGIN", "STOREFRONT_PREVIEW_ORIGINS", "API_ORIGIN", "ALLOW_LOCALHOST", "KUPO_URL", "KUPO_API_KEY", "OGMIOS_URL", "OGMIOS_API_KEY", "KOIOS_URL", "BLOCKFROST_PROJECT_ID", "CONTRACT_RELEASE_FILE", "DATABASE_URL", "DATABASE_SSL_CA_FILE", "DATABASE_SSL_SERVERNAME", "MEDIA_BUCKET", "ADA_USD_RATE", "LISTEN", "TRUSTED_PROXY_CIDRS", "TRUSTED_FRONTEND_IP"} {
		t.Setenv(key, "")
	}
}

func TestPublicConfigExcludesBackendCredentialsAndStartsWithoutRelease(t *testing.T) {
	cleanEnv(t)
	for _, key := range []string{"KUPO_API_KEY", "OGMIOS_API_KEY", "BLOCKFROST_PROJECT_ID", "DATABASE_URL"} {
		t.Setenv(key, "qa-private-secret")
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Public.Network != "mainnet" || c.Public.NetworkMagic != 764824073 || c.Public.TradingAvailable || c.Public.Release != nil {
		t.Fatalf("unsafe initial public configuration: %+v", c.Public)
	}
	b, err := json.Marshal(c.Public)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "qa-private-secret") || strings.Contains(string(b), "DATABASE_URL") {
		t.Fatal("backend credentials leaked into public configuration")
	}
	if !c.AllowedOrigins["https://aggro.pro"] || c.AllowedOrigins["http://localhost:3000"] {
		t.Fatal("unexpected default allowed origins")
	}
	t.Setenv("ALLOW_LOCALHOST", "true")
	c, err = Load()
	if err != nil || !c.AllowedOrigins["http://localhost:3000"] {
		t.Fatalf("explicit local development origin unavailable: %v", err)
	}
}

func TestRejectsUnknownNetworkAndUnsafeOrigins(t *testing.T) {
	for _, test := range []struct{ key, value string }{{"NETWORK", "wrong"}, {"STOREFRONT_ORIGIN", "http://aggro.pro"}, {"STOREFRONT_ORIGIN", "https://user:pass@aggro.pro"}, {"API_ORIGIN", "https://api.aggro.pro/path"}, {"API_ORIGIN", "https://api.aggro.pro?secret=x"}, {"KUPO_URL", "http://remote.example"}, {"OGMIOS_URL", "wss://user:pass@remote.example"}, {"KOIOS_URL", "https://remote.example/path?token=x"}} {
		t.Run(test.key+test.value, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv(test.key, test.value)
			if _, err := Load(); err == nil {
				t.Fatal("unsafe configuration accepted")
			}
		})
	}
}

func release() Release {
	r := Release{ID: "qa-release", Network: "mainnet", Seed: strings.Repeat("a", 64) + "#0", BlueprintSHA256: strings.Repeat("b", 64), ServiceAddress: "addr1_service", Scripts: map[string]Script{}}
	for _, name := range []string{"ask", "bid", "registry"} {
		r.Scripts[name] = Script{CBOR: "00", Hash: strings.Repeat("c", 56), Address: "addr1_script", Language: "PlutusV3"}
	}
	return r
}

func TestReleaseLoadingDoesNotEnableTradingAndRejectsMismatch(t *testing.T) {
	cleanEnv(t)
	filename := filepath.Join(t.TempDir(), "release.json")
	t.Setenv("CONTRACT_RELEASE_FILE", filename)
	r := release()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load()
	if err == nil || c.Public.Release != nil || !strings.Contains(err.Error(), "not pinned") {
		t.Fatalf("unreviewed release was accepted: %+v %v", c.Public, err)
	}
	r.Network = "preview"
	data, _ = json.Marshal(r)
	if err = os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(); err == nil {
		t.Fatal("release from another network accepted")
	}
}

func TestRejectsMalformedIncompleteAndUnknownReleaseFields(t *testing.T) {
	for _, kind := range []string{"unknown", "missing-script", "bad-seed", "bad-cbor", "bad-language"} {
		t.Run(kind, func(t *testing.T) {
			cleanEnv(t)
			r := release()
			switch kind {
			case "missing-script":
				delete(r.Scripts, "bid")
			case "bad-seed":
				r.Seed = "not-an-outref"
			case "bad-cbor":
				s := r.Scripts["ask"]
				s.CBOR = "abc"
				r.Scripts["ask"] = s
			case "bad-language":
				s := r.Scripts["ask"]
				s.Language = "PlutusV2"
				r.Scripts["ask"] = s
			}
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "unknown" {
				data = append(data[:len(data)-1], []byte(`,"secret":"unexpected"}`)...)
			}
			filename := filepath.Join(t.TempDir(), "release.json")
			if err = os.WriteFile(filename, data, 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CONTRACT_RELEASE_FILE", filename)
			if _, err = Load(); err == nil {
				t.Fatal("invalid release accepted")
			}
		})
	}
}

func TestTrustedProxyConfigurationRequiresBoundedRangesAndExactFrontend(t *testing.T) {
	for _, c := range []struct {
		cidrs, frontend string
		valid           bool
	}{{"35.191.0.0/16,130.211.0.0/22", "34.1.2.3", true}, {"0.0.0.0/0", "34.1.2.3", false}, {"::/0", "34.1.2.3", false}, {"bad", "34.1.2.3", false}, {"35.191.0.0/16", "", false}, {"35.191.0.0/16", "127.0.0.1", false}, {"35.191.0.0/16", "0.0.0.0", false}} {
		t.Run(c.cidrs+c.frontend, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("TRUSTED_PROXY_CIDRS", c.cidrs)
			t.Setenv("TRUSTED_FRONTEND_IP", c.frontend)
			cfg, err := Load()
			if (err == nil) != c.valid {
				t.Fatalf("valid=%v error=%v", c.valid, err)
			}
			if c.valid && (len(cfg.TrustedProxyCIDRs) != 2 || cfg.TrustedFrontendIP.String() != c.frontend) {
				t.Fatalf("proxy configuration not retained: %+v", cfg.TrustedProxyCIDRs)
			}
		})
	}
}

func TestHistorySourceIsPrivateAndExplicit(t *testing.T) {
	cleanEnv(t)
	c, err := Load()
	if err != nil || c.HistorySource != "ogmios" {
		t.Fatal(c.HistorySource, err)
	}
	t.Setenv("HISTORY_SOURCE", "kupo")
	c, err = Load()
	if err != nil || c.HistorySource != "kupo" {
		t.Fatal(c.HistorySource, err)
	}
	t.Setenv("HISTORY_SOURCE", "health-header")
	if _, err = Load(); err == nil {
		t.Fatal("unknown history source accepted")
	}
}

func TestPreviewOriginsExtendOnlyExactCORSOrigins(t *testing.T) {
	cleanEnv(t)
	for _, raw := range []string{"", "[]", `["https://qa.vercel.app","https://qa.example:8443"]`} {
		t.Setenv("STOREFRONT_PREVIEW_ORIGINS", raw)
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if c.Public.StorefrontOrigin != "https://aggro.pro" || c.Public.Release != nil || c.Public.TradingAvailable || !c.AllowedOrigins["https://aggro.pro"] {
			t.Fatal("preview configuration changed canonical or trading configuration")
		}
		if c.AllowedOrigins["https://qa.vercel.app"] != strings.Contains(raw, "qa.vercel.app") {
			t.Fatal("preview allowlist not applied")
		}
		if c.AllowedOrigins["https://qa.vercel.app.evil.example"] || c.AllowedOrigins["https://unlisted.vercel.app"] {
			t.Fatal("preview origin matched nonexact origin")
		}
		public, _ := json.Marshal(c.Public)
		if strings.Contains(string(public), "qa.vercel.app") {
			t.Fatal("preview allowlist leaked into public configuration")
		}
	}
	origins := make([]string, 8)
	for i := range origins {
		origins[i] = "https://preview" + string(rune('a'+i)) + ".example"
	}
	data, _ := json.Marshal(origins)
	t.Setenv("STOREFRONT_PREVIEW_ORIGINS", string(data))
	if _, err := Load(); err != nil {
		t.Fatalf("eight origins rejected: %v", err)
	}
	origins = append(origins, "https://ninth.example")
	data, _ = json.Marshal(origins)
	t.Setenv("STOREFRONT_PREVIEW_ORIGINS", string(data))
	if _, err := Load(); err == nil {
		t.Fatal("nine origins accepted")
	}
}

func TestPreviewOriginsRejectUnsafeOrMalformedConfiguration(t *testing.T) {
	for _, raw := range []string{`null`, `{}`, `"https://qa.example"`, `[1]`, `["https://qa.example"] trailing`, `["https://qa.example","https://qa.example"]`, strings.Repeat(" ", 4097) + `[]`} {
		t.Run(raw[:min(len(raw), 80)], func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("STOREFRONT_PREVIEW_ORIGINS", raw)
			if _, err := Load(); err == nil {
				t.Fatal("malformed preview configuration accepted")
			}
		})
	}
	for _, origin := range []string{"*", "https://*.vercel.app", "http://qa.example", "https://user:pass@qa.example", "https://qa.example/", "https://qa.example/path", "https://qa.example?", "https://qa.example?q=x", "https://qa.example#", "https://qa.example#x", "https://localhost", "https://127.0.0.1", "https://10.0.0.1", "https://[::1]", "https://[qa.example]", "https://QA.example", "https://qa.example:443", "https://qa.example:0443", "https://qa.example:08443", "https://0x7f.0x0.0x0.0x1", "https://8.8.8.8", "https://[2606:4700:4700::1111]", "https://[::ffff:127.0.0.1]", "https://127.1", "https://2130706433", "https://0x7f.1", "https://internal", "https://qa.local", "https://qa.localhost", "https://qa.internal", "https://bad_host.example", "https://-bad.example", "https://qa.example.", "https://qa.example:", "https://qa.example:0", "https://qa.example:65536", "https://qa.example:bad", "https://qa.example\\evil", " https://qa.example", "https://qa.example\n"} {
		t.Run(origin, func(t *testing.T) {
			cleanEnv(t)
			raw, _ := json.Marshal([]string{origin})
			t.Setenv("STOREFRONT_PREVIEW_ORIGINS", string(raw))
			if _, err := Load(); err == nil {
				t.Fatal("unsafe preview origin accepted")
			}
		})
	}
}

func TestRetiredMediaSettingsAreIgnoredAndAbsentFromPublicConfig(t *testing.T) {
	cleanEnv(t)
	t.Setenv("MEDIA_DELIVERY_PROVIDER", "wsrv")
	t.Setenv("MEDIA_GATEWAYS", `["https://retired.example/ipfs/"]`)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(c.Public)
	if err != nil || strings.Contains(string(raw), "mediaGateways") || strings.Contains(string(raw), "wsrv") || strings.Contains(string(raw), "retired.example") {
		t.Fatal(string(raw), err)
	}
}
