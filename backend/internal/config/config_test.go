package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func cleanEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"MEDIA_DELIVERY_PROVIDER", "MEDIA_GATEWAYS", "MEDIA_DELIVERY_ORIGIN", "MEDIA_DELIVERY_KEY_ID", "MEDIA_DELIVERY_SIGNING_KEY", "BLOCKFROST_FALLBACK_UNTIL", "HISTORY_SOURCE", "NETWORK", "STOREFRONT_ORIGIN", "STOREFRONT_PREVIEW_ORIGINS", "API_ORIGIN", "ALLOW_LOCALHOST", "KUPO_URL", "KUPO_API_KEY", "OGMIOS_URL", "OGMIOS_API_KEY", "KOIOS_URL", "KOIOS_API_KEY", "BLOCKFROST_PROJECT_ID", "CONTRACT_RELEASE_FILE", "DATABASE_URL", "DATABASE_SSL_CA_FILE", "DATABASE_SSL_SERVERNAME", "MEDIA_BUCKET", "ADA_USD_RATE", "LISTEN", "TRUSTED_PROXY_CIDRS", "TRUSTED_FRONTEND_IP"} {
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

func TestFixedPreviewOriginRuleAndRetiredEnv(t *testing.T) {
	cleanEnv(t)
	for _, raw := range []string{"", `[]`, `["https://unrelated.example"]`, `not JSON`} {
		t.Setenv("STOREFRONT_PREVIEW_ORIGINS", raw)
		c, err := Load()
		if err != nil {
			t.Fatalf("retired environment setting affected Load: %v", err)
		}
		if c.Public.StorefrontOrigin != "https://aggro.pro" || c.Public.Release != nil || c.Public.TradingAvailable {
			t.Fatal("preview rule changed canonical or trading configuration")
		}
		for _, origin := range []string{
			"https://aggro.pro",
			"https://nft-market-git-codex-ipfs-media-delivery-yulegent.vercel.app",
			"https://nft-market-89xtqjsko-yulegent.vercel.app",
			"https://nft-market-git-codex-storefront-experience-yulegent.vercel.app",
			"https://nft-market-main-yulegent.vercel.app",
			"https://nft-market-fix--123-yulegent.vercel.app",
			"https://nft-market-" + strings.Repeat("a", 43) + "-yulegent.vercel.app",
		} {
			if !c.AllowsOrigin(origin) {
				t.Fatalf("expected origin admitted: %q", origin)
			}
		}
		if c.AllowsOrigin("https://unrelated.example") || c.AllowedOrigins["https://nft-market-main-yulegent.vercel.app"] {
			t.Fatal("retired environment setting extended exact allowlist")
		}
		public, err := json.Marshal(c.Public)
		if err != nil || strings.Contains(string(public), "vercel.app") || strings.Contains(string(public), "unrelated.example") {
			t.Fatal("preview origin leaked into public configuration")
		}
	}
	t.Setenv("ALLOW_LOCALHOST", "true")
	c, err := Load()
	if err != nil || !c.AllowsOrigin("http://localhost:3000") || !c.AllowsOrigin("http://127.0.0.1:3000") {
		t.Fatal("explicit localhost origins unavailable")
	}
}

func TestFixedPreviewOriginRuleRejectsMalformedAndLookalikes(t *testing.T) {
	c := Config{AllowedOrigins: map[string]bool{"https://aggro.pro": true}}
	valid := "https://nft-market-main-yulegent.vercel.app"
	for _, origin := range []string{
		"", "null", "*", "https://unrelated.example", "https://nft-market--yulegent.vercel.app",
		"https://nft-market--main-yulegent.vercel.app", "https://nft-market-main--yulegent.vercel.app",
		"https://nft-market-" + strings.Repeat("a", 44) + "-yulegent.vercel.app",
		"https://nft-market-main-yulegent.vercel.app.evil.example", "https://x.nft-market-main-yulegent.vercel.app",
		"https://evil-nft-market-main-yulegent.vercel.app", "https://nft-market-main-yulegent.evil-vercel.app",
		"https://nft-market-main-yulegent.vercel.app.", "https://nft-market-main-yulegent.vercel.app:443",
		"http://nft-market-main-yulegent.vercel.app", "HTTPS://nft-market-main-yulegent.vercel.app",
		"https://NFT-MARKET-main-yulegent.vercel.app", "https://nft-market-maïn-yulegent.vercel.app",
		"https://user@" + strings.TrimPrefix(valid, "https://"), valid + "/", valid + "/path",
		valid + "?query=1", valid + "#fragment", valid + " ", " " + valid, valid + "\n", valid + "\\evil",
	} {
		if c.AllowsOrigin(origin) {
			t.Errorf("malformed or unrelated origin admitted: %q", origin)
		}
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

func TestBlockfrostEmergencyWindowValidation(t *testing.T) {
	for _, scenario := range []string{"off", "expired", "valid", "too-far", "malformed", "missing-key"} {
		t.Run(scenario, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("BLOCKFROST_PROJECT_ID", "private")
			switch scenario {
			case "expired":
				t.Setenv("BLOCKFROST_FALLBACK_UNTIL", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339))
			case "valid", "missing-key":
				t.Setenv("BLOCKFROST_FALLBACK_UNTIL", time.Now().Add(30*time.Minute).UTC().Format(time.RFC3339))
			case "too-far":
				t.Setenv("BLOCKFROST_FALLBACK_UNTIL", time.Now().Add(2*time.Hour).UTC().Format(time.RFC3339))
			case "malformed":
				t.Setenv("BLOCKFROST_FALLBACK_UNTIL", "tomorrow")
			}
			if scenario == "missing-key" {
				t.Setenv("BLOCKFROST_PROJECT_ID", "")
			}
			c, err := Load()
			bad := scenario == "too-far" || scenario == "malformed" || scenario == "missing-key"
			if (err != nil) != bad {
				t.Fatalf("config error %v", err)
			}
			if scenario == "off" && !c.BlockfrostFallbackUntil.IsZero() {
				t.Fatal("key enabled fallback")
			}
		})
	}
}

func TestKoiosTokenIsOptionalPrivateAndRejectsHeaderInjection(t *testing.T) {
	cleanEnv(t)
	t.Setenv("KOIOS_API_KEY", "  private-koios-token  ")
	c, err := Load()
	if err != nil || c.KoiosKey != "private-koios-token" {
		t.Fatalf("token load failed: %v", err)
	}
	b, _ := json.Marshal(c.Public)
	if strings.Contains(string(b), c.KoiosKey) {
		t.Fatal("Koios token leaked into public config")
	}
	t.Setenv("KOIOS_API_KEY", "secret\r\nInjected: value")
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe token accepted or leaked")
	}
}
