package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

const testPassword = "console-browser-only-password"

var testHashOnce sync.Once
var testHash string

func passwordFixture(t *testing.T) string {
	t.Helper()
	testHashOnce.Do(func() {
		var e error
		testHash, e = HashPassword(testPassword)
		if e != nil {
			panic(e)
		}
	})
	return testHash
}

type memorySessions struct {
	mu       sync.Mutex
	attempts map[string]int
	sessions map[string]struct {
		version string
		expiry  time.Time
	}
}

func (s *memorySessions) Reserve(ctx context.Context, k string, n time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempts == nil {
		s.attempts = map[string]int{}
	}
	if s.attempts[k] >= 8 {
		return false, nil
	}
	s.attempts[k]++
	return true, nil
}
func (s *memorySessions) Create(ctx context.Context, k, v string, e time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = map[string]struct {
			version string
			expiry  time.Time
		}{}
	}
	s.sessions[k] = struct {
		version string
		expiry  time.Time
	}{v, e}
	return nil
}
func (s *memorySessions) Find(ctx context.Context, k, v string, n time.Time) (time.Time, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, ok := s.sessions[k]
	return x.expiry, ok && x.version == v && x.expiry.After(n), nil
}
func (s *memorySessions) Delete(ctx context.Context, k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, k)
	return nil
}
func testServer(t *testing.T) *Server {
	t.Helper()
	s := NewServer(nil, Settings{Origin: "https://console.aggro.pro", PasswordHash: passwordFixture(t)}, fstest.MapFS{"index.html": {Data: []byte("<html>console</html>")}, "assets/index-hash.js": {Data: []byte("console.log('test')")}})
	s.Auth = &memorySessions{}
	s.Now = func() time.Time { return time.Date(2026, 10, 18, 12, 0, 0, 0, time.UTC) }
	s.Observe = func(ctx context.Context, key string) (Observation, error) {
		return Observation{Source: key, Status: "unavailable", Data: json.RawMessage(`{}`)}, nil
	}
	return s
}
func request(s *Server, method, path, body, cookie, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, s.Settings.Origin+path, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("Content-Type", "application/json")
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: cookie})
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}
func loginFixture(t *testing.T, s *Server) string {
	t.Helper()
	w := request(s, "POST", "/api/v1/session", `{"password":"`+testPassword+`"}`, "", s.Settings.Origin)
	if w.Code != 200 {
		t.Fatalf("login status %d: %s", w.Code, w.Body.String())
	}
	return w.Result().Cookies()[0].Value
}
func TestOpaqueSessionLifecycle(t *testing.T) {
	s := testServer(t)
	cookie := loginFixture(t, s)
	if len(cookie) != 64 {
		t.Fatal("token is not 256-bit opaque")
	}
	rec := request(s, "GET", "/api/v1/session", "", cookie, "")
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	c := request(s, "POST", "/api/v1/session", `{"password":"`+testPassword+`"}`, "", s.Settings.Origin).Result().Cookies()[0]
	if !c.Secure || !c.HttpOnly || c.Domain != "" || c.Path != "/" || c.SameSite != http.SameSiteStrictMode || c.MaxAge != 43200 {
		t.Fatalf("unsafe cookie %+v", c)
	}
	if request(s, "DELETE", "/api/v1/session", "", cookie, s.Settings.Origin).Code != 204 {
		t.Fatal("logout failed")
	}
	if request(s, "GET", "/api/v1/session", "", cookie, "").Code != 401 {
		t.Fatal("copied token survived logout")
	}
	cookie = loginFixture(t, s)
	s.Now = func() time.Time { return time.Date(2026, 10, 19, 1, 0, 0, 0, time.UTC) }
	if request(s, "GET", "/api/v1/session", "", cookie, "").Code != 401 {
		t.Fatal("expired session accepted")
	}
	s = testServer(t)
	cookie = loginFixture(t, s)
	s.Settings.PasswordHash += "changed"
	if request(s, "GET", "/api/v1/session", "", cookie, "").Code != 401 {
		t.Fatal("credential replacement did not invalidate session")
	}
}
func TestRequestBoundaries(t *testing.T) {
	s := testServer(t)
	for _, origin := range []string{"", "https://aggro.pro", "https://console.aggro.pro.attacker.example"} {
		if request(s, "POST", "/api/v1/session", `{"password":"anything"}`, "", origin).Code != 403 {
			t.Fatal("invalid login origin accepted")
		}
	}
	for _, path := range []string{"/api/v1/pipeline/children?parent=stage:history", "/api/v1/pipeline/node?id=stage:history", "/api/v1/database/activity", "/api/v1/database/storage", "/api/v1/overview", "/api/v1/infrastructure", "/api/v1/indexers", "/api/v1/database", "/api/v1/failures", "/api/v1/sources", "/api/v1/history", "/api/v1/details/policies"} {
		w := request(s, "GET", path, "", "", "")
		if w.Code != 401 || strings.Contains(w.Body.String(), testHash) {
			t.Fatalf("unprotected route %s %d", path, w.Code)
		}
	}
	for _, body := range []string{`{"password":"x","role":"admin"}`, `{"password":"x"} {}`, `{"password":"` + strings.Repeat("x", 1100) + `"}`} {
		if request(s, "POST", "/api/v1/session", body, "", s.Settings.Origin).Code != 400 {
			t.Fatal("malformed body accepted")
		}
	}
	if request(s, "GET", "/health/live", "", "", "").Body.String() != "{\"ok\":true}\n" {
		t.Fatal("health leaked state")
	}
	w := request(s, "GET", "/", "", "", "")
	if w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing security headers")
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS enabled")
	}
	if request(s, "GET", "/assets/missing.js", "", "", "").Code != 404 {
		t.Fatal("asset fallback returned shell")
	}
	if request(s, "GET", "/indexers/policy/example", "", "", "").Code != 200 {
		t.Fatal("deep route failed")
	}
}
func TestProxyAttribution(t *testing.T) {
	s := testServer(t)
	s.Settings.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("130.211.0.0/22")}
	s.Settings.Frontend = netip.MustParseAddr("203.0.113.8")
	r := httptest.NewRequest("POST", s.Settings.Origin+"/api/v1/session", nil)
	r.RemoteAddr = "192.0.2.5:123"
	r.Header.Set("X-Forwarded-For", "198.51.100.6, 203.0.113.8")
	if s.clientIP(r) != "192.0.2.5" {
		t.Fatal("untrusted header spoofed limiter")
	}
	r.RemoteAddr = "130.211.1.4:123"
	if s.clientIP(r) != "198.51.100.6" {
		t.Fatal("trusted chain unresolved")
	}
	r.Header.Set("X-Forwarded-For", "198.51.100.6, 203.0.113.99")
	if s.clientIP(r) != "130.211.1.4" {
		t.Fatal("wrong frontend trusted")
	}
}
func TestAttemptLimitAndConcurrentLogin(t *testing.T) {
	s := testServer(t)
	for i := 0; i < 8; i++ {
		if w := request(s, "POST", "/api/v1/session", `{"password":"wrong"}`, "", s.Settings.Origin); w.Code != 401 {
			t.Fatalf("attempt %d=%d", i, w.Code)
		}
	}
	if request(s, "POST", "/api/v1/session", `{"password":"`+testPassword+`"}`, "", s.Settings.Origin).Code != 429 {
		t.Fatal("exhausted limit accepted correct password")
	}
	s = testServer(t)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := request(s, "POST", "/api/v1/session", `{"password":"wrong"}`, "", s.Settings.Origin)
			if w.Code != 401 && w.Code != 429 {
				t.Errorf("unexpected status %d", w.Code)
			}
		}()
	}
	wg.Wait()
	m := s.Auth.(*memorySessions)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.attempts {
		if n > 8 {
			t.Fatal("concurrent guesses exceeded cap")
		}
	}
}
func TestSettingsAndPasswordBounds(t *testing.T) {
	for _, raw := range []string{"", "$argon2id$v=19$m=999999999,t=3,p=1$x$x", "$argon2id$v=19$m=65536,t=1,p=1$x$x"} {
		if _, e := parseHash(raw); e == nil {
			t.Fatal("unbounded hash accepted")
		}
	}
	if !verifyPassword(testPassword, passwordFixture(t)) || verifyPassword("wrong", passwordFixture(t)) {
		t.Fatal("password comparison failed")
	}
	t.Setenv("CONSOLE_PASSWORD_HASH", passwordFixture(t))
	t.Setenv("CONSOLE_DEV_LOOPBACK", "true")
	t.Setenv("CONSOLE_ORIGIN", "http://127.0.0.1:18121")
	t.Setenv("LISTEN", "127.0.0.1:18121")
	if _, e := LoadSettings(); e != nil {
		t.Fatal(e)
	}
	t.Setenv("LISTEN", ":18121")
	if _, e := LoadSettings(); e == nil {
		t.Fatal("development listener exposed on all interfaces")
	}
	if _, e := HashPassword("too short"); e == nil {
		t.Fatal("weak password allowed")
	}
}

func TestBundleAndPasswordInputValidation(t *testing.T) {
	for _, input := range []string{strings.Repeat("a", 256) + "\r\ntrailing", strings.Repeat("a", 259), "first-password-long-enough\nsecond"} {
		if _, e := readPasswordInput(strings.NewReader(input)); e == nil {
			t.Fatal("trailing password input accepted")
		}
	}
	if value, e := readPasswordInput(strings.NewReader(testPassword + "\n")); e != nil || value != testPassword {
		t.Fatal("valid input rejected", e)
	}
	for _, assets := range []fstest.MapFS{{"index.html": {Mode: 0}}, {"index.html": {Data: []byte("<html></html>")}}, {"index.html": {Data: []byte(`<script src="/assets/missing.js"></script>`)}}} {
		if e := ValidateAssets(assets); e == nil {
			t.Fatal("invalid bundle passed startup")
		}
	}
	if e := ValidateAssets(fstest.MapFS{"index.html": {Data: []byte(`<script src="/assets/app.js"></script>`)}, "assets/app.js": {Data: []byte("test")}}); e != nil {
		t.Fatal("valid bundle rejected", e)
	}
}
