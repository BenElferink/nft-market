package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/broker"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Synthetic certificates, never a deployed service identity or signing key.
func standbyCertificates(t *testing.T) func(serviceauth.Role) serviceauth.Credentials {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return func(role serviceauth.Role) serviceauth.Credentials {
		t.Helper()
		pub, leafKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		uri, _ := url.Parse(role.URI())
		cert := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"broker.internal"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, URIs: []*url.URL{uri}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
		der, err := x509.CreateCertificate(rand.Reader, cert, ca, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		rawKey, err := x509.MarshalPKCS8PrivateKey(leafKey)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		c := serviceauth.Credentials{Role: role, CAFile: caPath, CertFile: filepath.Join(dir, "leaf.pem"), KeyFile: filepath.Join(dir, "key.pem")}
		for path, data := range map[string][]byte{c.CertFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), c.KeyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rawKey})} {
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return c
	}
}
func standbyClient(t *testing.T, credentials serviceauth.Credentials) *http.Client {
	t.Helper()
	tlsConfig, err := credentials.ClientTLS("broker.internal", serviceauth.Broker)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{TLSClientConfig: tlsConfig}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: time.Second}
}
func checkStandbyResponse(t *testing.T, client *http.Client, origin, method, path string, status int) {
	t.Helper()
	// Invalid JSON must never reach a provider operation's decoder.
	req, err := http.NewRequest(method, origin+path, strings.NewReader("{invalid"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if strings.HasPrefix(path, "/v1/") {
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || string(raw) != "{\"code\":\"admission-unavailable\"}\n" || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: status=%d body=%q err=%v", method, path, resp.StatusCode, raw, err)
		}
		return
	}
	var result struct {
		OK    bool   `json:"ok"`
		Ready bool   `json:"ready"`
		Mode  string `json:"mode"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != status || result.Mode != config.BrokerStandby || result.Ready || result.OK != (status == 200) || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s: status=%d result=%+v", method, path, resp.StatusCode, result)
	}
}
func TestRenderStandbyRealMTLSRejectsProviderOperationsAndOtherRoles(t *testing.T) {
	credentials := standbyCertificates(t)
	c := credentials(serviceauth.Broker)
	server, err := renderPrivateHTTP("", renderStandbyHandler(), c)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(server.Handler)
	ts.TLS = server.TLSConfig
	ts.StartTLS()
	defer ts.Close()
	for _, role := range []serviceauth.Role{serviceauth.API, serviceauth.Authorizer} {
		client := standbyClient(t, credentials(role))
		checkStandbyResponse(t, client, ts.URL, "GET", "/health/live", 200)
		checkStandbyResponse(t, client, ts.URL, "GET", "/health/ready", 503)
		for _, op := range []string{"protocol", "tip", "clock", "verify", "resolve-addresses", "resolve", "by-ref", "utxos", "raw-utxos", "by-unit", "raw-by-unit", "datum", "script", "transaction-matches", "canonical-point", "holder-snapshot", "evaluate", "submit", "expired-unspent", "unknown"} {
			checkStandbyResponse(t, client, ts.URL, "POST", "/v1/"+op, 503)
		}
	}
	for _, role := range []serviceauth.Role{serviceauth.Console, serviceauth.Broker} {
		client := standbyClient(t, credentials(role))
		for _, path := range []string{"/health/live", "/health/ready", "/v1/submit"} {
			resp, err := client.Get(ts.URL + path)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 403 {
				t.Fatalf("role %s admitted: %d", role, resp.StatusCode)
			}
		}
	}
	noCert := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: time.Second}
	defer noCert.CloseIdleConnections()
	if resp, err := noCert.Get(ts.URL + "/health/live"); err == nil {
		resp.Body.Close()
		t.Fatal("missing client certificate admitted")
	}
	untrusted := standbyClient(t, standbyCertificates(t)(serviceauth.API))
	if resp, err := untrusted.Get(ts.URL + "/health/live"); err == nil {
		resp.Body.Close()
		t.Fatal("untrusted certificate admitted")
	}
}

func TestRenderStandbyRestrictedPG18StartsOnlySQLObserverAndMTLS(t *testing.T) {
	owner := testdb.Open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ownerConn, err := owner.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const password = "standby_fixture_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	err = baseline.ProvisionLogin(ctx, ownerConn.Conn(), "aggro_render_broker", password)
	ownerConn.Release()
	if err != nil {
		t.Fatal(err)
	}
	pc := owner.Config().Copy()
	pc.ConnConfig.User = "aggro_render_broker_login"
	pc.ConnConfig.Password = password
	pc.MaxConns = 1
	pc.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { return baseline.Verify(ctx, c, "aggro_render_broker") }
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	credentials := standbyCertificates(t)
	brokerCredentials := credentials(serviceauth.Broker)
	t.Setenv("SERVICE_CA_FILE", brokerCredentials.CAFile)
	t.Setenv("SERVICE_CERT_FILE", brokerCredentials.CertFile)
	t.Setenv("SERVICE_KEY_FILE", brokerCredentials.KeyFile)
	// These invalid settings would fail if standby tried to initialize archive/AWS.
	t.Setenv("EVIDENCE_ARCHIVE_ENABLED", "true")
	t.Setenv("EVIDENCE_ARCHIVE_BUCKET", "")
	t.Setenv("AWS_REGION", "invalid")
	t.Setenv("AWS_ROLE_ARN", "invalid")
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "/absent/standby-fixture-token")
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { upstreamCalls.Add(1); w.WriteHeader(500) }))
	defer upstream.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	c := config.Config{BrokerMode: config.BrokerStandby, HistorySource: "adder", Listen: address, Public: config.Public{Network: "mainnet"}, OgmiosURL: upstream.URL, KupoURL: upstream.URL, UTxORPCURL: upstream.URL, AdderBridgePath: "/absent/standby-fixture-bridge"}
	done := make(chan error, 1)
	client := standbyClient(t, credentials(serviceauth.API))
	go func() { done <- runRenderBroker(ctx, ctx, &store.DB{Pool: pool}, c) }()
	defer func() {
		client.CloseIdleConnections()
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("standby failed to drain")
		}
	}()
	origin := "https://" + address
	for {
		resp, err := client.Get(origin + "/health/live")
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("standby listener did not start")
		case <-time.After(20 * time.Millisecond):
		}
	}
	checkStandbyResponse(t, client, origin, "GET", "/health/live", 200)
	checkStandbyResponse(t, client, origin, "GET", "/health/ready", 503)
	checkStandbyResponse(t, client, origin, "POST", "/v1/tip", 503)
	for {
		var count int
		if err := owner.QueryRow(ctx, "SELECT count(*) FROM console_observe.snapshots WHERE section IN ('pipeline','database','databaseActivity')").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 3 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("standby SQL observer did not publish")
		case <-time.After(20 * time.Millisecond):
		}
	}
	for _, table := range []string{"operations.indexer_jobs", "operations.provider_admission_ports", "operations.provider_admission_waiters", "operations.chain_history_cursor", "catalogue.chain_history_transactions"} {
		var count int
		if err := owner.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("standby mutated %s: count=%d err=%v", table, count, err)
		}
	}
	if upstreamCalls.Load() != 0 {
		t.Fatal("standby contacted provider")
	}
}

func TestRenderStandbyRuntimeRejectsActiveTrading(t *testing.T) {
	err := runRenderStandbyBroker(context.Background(), nil, config.Config{BrokerMode: config.BrokerStandby, HistorySource: "adder", Activation: config.Activation{MarketIsLive: true}})
	if err == nil {
		t.Fatal("live standby admitted")
	}
}

// Exercise the real strict decoder, not a fake Remote returning the expected
// error. A standby health payload used to fail decoding before this sentinel.
func TestRenderStandbyOwnerLookupPreservesUnavailable(t *testing.T) {
	credentials := standbyCertificates(t)
	server, err := renderPrivateHTTP("", renderStandbyHandler(), credentials(serviceauth.Broker))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(server.Handler)
	ts.TLS = server.TLSConfig
	ts.StartTLS()
	defer ts.Close()
	remote, err := broker.NewClient(ts.URL, credentials(serviceauth.API))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := remote.Verify(provider.WithPublicBudget(ctx), nil); !errors.Is(err, provider.ErrAdmissionUnavailable) {
		t.Fatalf("standby error lost its typed unavailable contract: %v", err)
	}
	cfg := config.Config{Public: config.Public{Network: "mainnet"}}
	upstream := provider.New(cfg)
	upstream.Remote = remote
	public := (&api.Server{Config: cfg, Provider: upstream}).Handler()
	req := httptest.NewRequest(http.MethodGet, "/assets/cardano/"+strings.Repeat("a", 56)+"01/owner", nil).WithContext(ctx)
	response := httptest.NewRecorder()
	public.ServeHTTP(response, req)
	if response.Code != http.StatusServiceUnavailable || response.Body.String() != "{\"error\":\"Service temporarily unavailable.\"}\n" || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("owner must remain unavailable, never a fabricated/null successful holder: status=%d body=%q", response.Code, response.Body.String())
	}
}
