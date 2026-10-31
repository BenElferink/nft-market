package feeauthorizer

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
)

func TestInactiveAuthorizerBlocksSubmissionBeforeDependencies(t *testing.T) {
	s := Server{Config: config.Config{Public: config.Public{Release: &config.Release{ID: "installed"}}}, Origin: fixtureAuthorizerOrigin}
	for _, path := range []string{"/transactions/submit", "/registry/submit"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, privateRequest("POST", path, strings.NewReader(`{"operation":{"action":"initialize"}}`)))
		if w.Code != 503 || !strings.Contains(w.Body.String(), "Market activation is disabled") {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	// Malformed passive/authentication requests still reach their normal parser.
	for _, path := range []string{"/transactions/validate", "/registry/validate", "/transactions/prepare", "/loyalty/verify", "/loyalty/holder/verify"} {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, privateRequest("POST", path, strings.NewReader(`!`)))
		if w.Code != 400 {
			t.Fatalf("%s unexpectedly gated: %d %s", path, w.Code, w.Body.String())
		}
	}
	if !errors.Is(s.transactionService().Activation.RequireLive(), config.ErrMarketInactive) {
		t.Fatal("service lost activation state")
	}
	s.Config.Activation.MarketIsLive = true
	if err := s.transactionService().Activation.RequireLive(); err != nil {
		t.Fatal(err)
	}
}

// The inactive Render service remains available for wallet authentication, but
// readiness cannot admit a wrong private service or an active missing signer.
func TestInactiveRenderReadinessRequiresPrivateAPIAndDatabase(t *testing.T) {
	db := &store.DB{Pool: testdb.Open(t)}
	s := &Server{DB: db, Config: config.Config{Runtime: config.DatabaseRuntime{Platform: config.RuntimeRender}}, Loyalty: &loyalty.Service{DB: db}, Origin: "https://authorizer.internal"}
	request := func(role serviceauth.Role) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", s.Origin+"/health/ready", nil)
		uri, _ := url.Parse(role.URI())
		leaf := &x509.Certificate{URIs: []*url.URL{uri}}
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	if w := request(serviceauth.API); w.Code != 200 {
		t.Fatalf("inactive readiness: %d %s", w.Code, w.Body.String())
	}
	if w := request(serviceauth.Broker); w.Code != 403 {
		t.Fatalf("wrong caller readiness: %d", w.Code)
	}
	s.Config.Activation.MarketIsLive = true
	if w := request(serviceauth.API); w.Code != 503 {
		t.Fatalf("active signerless readiness: %d", w.Code)
	}
}
