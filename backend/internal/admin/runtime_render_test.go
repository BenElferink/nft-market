package admin

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestRenderSettingsActivationAndCredentialBoundary(t *testing.T) {
	t.Setenv("RUNTIME_PLATFORM", config.RuntimeRender)
	t.Setenv("CONSOLE_PASSWORD_HASH", passwordFixture(t))
	t.Setenv("MARKET_IS_LIVE", "")
	s, err := LoadSettings()
	if err != nil || s.Activation.MarketIsLive {
		t.Fatal("default-off Render settings", err)
	}
	t.Setenv("MARKET_IS_LIVE", "true")
	s, err = LoadSettings()
	if err != nil || !s.Activation.MarketIsLive {
		t.Fatal("explicit activation not reflected", err)
	}
	t.Setenv("MARKET_IS_LIVE", "TRUE")
	if _, err = LoadSettings(); err == nil {
		t.Fatal("ambiguous activation accepted")
	}
	t.Setenv("MARKET_IS_LIVE", "false")
	t.Run("development mode", func(t *testing.T) {
		t.Setenv("CONSOLE_DEV_LOOPBACK", "true")
		t.Setenv("CONSOLE_ORIGIN", "http://127.0.0.1:18121")
		t.Setenv("LISTEN", "127.0.0.1:18121")
		if _, err := LoadSettings(); err == nil {
			t.Fatal("Render accepted insecure development cookies before listener override")
		}
	})
	for _, key := range []string{"CONSOLE_CLOUD_PROJECT", "CONSOLE_CLOUD_REGION", "CONSOLE_CLOUD_RUN_SERVICES", "CONSOLE_CLOUD_RUN_WORKER_POOL", "GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_SQL_INSTANCE_CONNECTION_NAME", "GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT", "RENDER_API_KEY", "RENDER_API_TOKEN", "TRUSTED_PROXY_CIDRS", "TRUSTED_FRONTEND_IP"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "must-not-appear-in-error")
			if _, err := LoadSettings(); err == nil || strings.Contains(err.Error(), "must-not-appear") {
				t.Fatal("credential boundary", err)
			}
		})
	}
}

func TestRenderRuntimeOwnerSQLOnlyAndUnknownNativeEvidence(t *testing.T) {
	s := testServer(t)
	s.Settings.RuntimePlatform = config.RuntimeRender
	if w := request(s, "GET", "/api/v1/runtime?refresh=platform", "", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	cookie := loginFixture(t, s)
	for _, path := range []string{"/api/v1/runtime"} {
		w := request(s, "GET", path, "", cookie, "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var d RuntimeDiagnostics
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		if d.Platform != config.RuntimeRender || !d.ReadOnly {
			t.Fatal(d)
		}
		for _, key := range []string{"cloudRun", "cloudSQL", "cloudBackups", "cloudRecovery", "cloudMetrics", "kubernetes", "capacity"} {
			_, exists := d.Sources[key]
			if exists {
				t.Fatal("obsolete source", key)
			}
		}
		for _, key := range []string{"renderPlatform", "renderRecovery", "workers"} {
			x := d.Sources[key]
			if x.Status != "unavailable" || x.SampledAt != nil || string(x.Data) != "null" {
				t.Fatal(key, x)
			}
		}
		var a map[string]any
		if err := json.Unmarshal(d.Sources["activation"].Data, &a); err != nil {
			t.Fatal(err)
		}
		if a["consoleMarketIsLive"] != false || a["operatorActivationAvailable"] != false || a["apiMarketIsLive"] != nil || a["brokerMarketIsLive"] != nil || a["authorizerMarketIsLive"] != nil {
			t.Fatal(a)
		}
	}
	if w := request(s, "GET", "/api/v1/runtime?refresh=platform", "", cookie, ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := request(s, "POST", "/api/v1/runtime", "", cookie, s.Settings.Origin); w.Code == 200 {
		t.Fatal("mutation route exposed")
	}
}

func TestRemovedPlatformRoutesAndObservationContracts(t *testing.T) {
	s := testServer(t)
	cookie := loginFixture(t, s)
	for _, path := range []string{"/api/v1/infrastructure", "/api/v1/exporter", "/api/v1/backups", "/api/v1/database/storage"} {
		if w := request(s, "GET", path, "", cookie, ""); w.Code != 404 {
			t.Fatal(path, w.Code)
		}
		if w := request(s, "GET", path, "", "", ""); w.Code != 401 {
			t.Fatal("unauthenticated", path, w.Code)
		}
	}
	for _, section := range []string{"kubernetes", "exporter", "backups", "infrastructure"} {
		if _, err := ReadObservation(t.Context(), nil, section); err != ErrInvalidObservationRequest {
			t.Fatal(section, err)
		}
	}
	if !runtimeStale(time.Now().Add(-46*time.Second), 45*time.Second) || runtimeStale(time.Now(), 45*time.Second) || !runtimeStale(time.Now().Add(2*time.Minute), 45*time.Second) {
		t.Fatal("invalid freshness classification")
	}
}
