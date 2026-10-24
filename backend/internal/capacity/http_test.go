package capacity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/idtoken"
)

func TestPrivateHandlerRejectsWrongCallerAudienceIssuerAndTargetBeforeSQL(t *testing.T) {
	target := fixtureTarget()
	cfg := HTTPConfig{Target: target, Audience: "https://aggro-controller.example.run.app", CallerIdentity: "aggro-scheduler@aggro-example.iam.gserviceaccount.com", ControllerIdentity: "aggro-controller@aggro-example.iam.gserviceaccount.com"}
	for _, name := range []string{"forged", "wrong-email", "unverified-email", "wrong-audience", "wrong-issuer", "empty-subject", "missing-token", "fake-identity-header", "wrong-target", "body-target"} {
		t.Run(name, func(t *testing.T) {
			payload := &idtoken.Payload{Audience: cfg.Audience, Issuer: "https://accounts.google.com", Subject: "verified-subject", Claims: map[string]any{"email": cfg.CallerIdentity, "email_verified": true}}
			controller := &Controller{Target: target}
			body := ""
			expected := http.StatusUnauthorized
			validate := func(context.Context, string, string) (*idtoken.Payload, error) { return payload, nil }
			switch name {
			case "forged":
				validate = func(context.Context, string, string) (*idtoken.Payload, error) {
					return nil, errors.New("invalid signature")
				}
			case "wrong-email":
				payload.Claims["email"] = "other@aggro-example.iam.gserviceaccount.com"
			case "unverified-email":
				payload.Claims["email_verified"] = false
			case "wrong-audience":
				payload.Audience = "https://wrong.example"
			case "wrong-issuer":
				payload.Issuer = "https://attacker.example"
			case "empty-subject":
				payload.Subject = ""
			case "wrong-target":
				controller.Target.WorkerUID = "wrong"
				expected = http.StatusServiceUnavailable
			case "body-target":
				body = `{"armed":true,"workers":2}`
				expected = http.StatusBadRequest
			}
			r := httptest.NewRequest(http.MethodPost, "https://controller/reconcile", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer fixture-token")
			if name == "missing-token" {
				r.Header.Del("Authorization")
			}
			if name == "fake-identity-header" {
				r.Header.Del("Authorization")
				r.Header.Set("X-Goog-Authenticated-User-Email", cfg.CallerIdentity)
			}
			w := httptest.NewRecorder()
			Handler{Controller: controller, Config: cfg, Validate: validate}.ServeHTTP(w, r)
			if w.Code != expected || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
	// Exercise the actual native JWT verifier's malformed-token rejection; no
	// metadata, credentials, certificates or external network are needed.
	r := httptest.NewRequest(http.MethodPost, "https://controller/reconcile", nil)
	r.Header.Set("Authorization", "Bearer not-a-jwt")
	w := httptest.NewRecorder()
	Handler{Controller: &Controller{Target: target}, Config: cfg}.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
}

func TestHTTPConfigRequiresExactTargetsAndExplicitActivation(t *testing.T) {
	target := fixtureTarget()
	t.Setenv("CAPACITY_TARGET_JSON", string(marshal(target)))
	t.Setenv("CAPACITY_AUDIENCE", "https://aggro-controller.example.run.app")
	t.Setenv("CAPACITY_CALLER_SERVICE_ACCOUNT", "aggro-scheduler@aggro-example.iam.gserviceaccount.com")
	t.Setenv("CAPACITY_CONTROLLER_SERVICE_ACCOUNT", "aggro-controller@aggro-example.iam.gserviceaccount.com")
	t.Setenv("CAPACITY_EXECUTION_ENABLED", "")
	c, err := LoadHTTPConfig()
	if err != nil || c.AllowMutations {
		t.Fatal(c, err)
	}
	t.Setenv("CAPACITY_AUDIENCE", "https://aggro-controller.example.run.app?target=other")
	if _, err = LoadHTTPConfig(); err == nil {
		t.Fatal("query audience accepted")
	}
	t.Setenv("CAPACITY_AUDIENCE", "https://aggro-controller.example.run.app")
	t.Setenv("CAPACITY_EXECUTION_ENABLED", "yes")
	if _, err = LoadHTTPConfig(); err == nil {
		t.Fatal("ambiguous activation accepted")
	}
}
