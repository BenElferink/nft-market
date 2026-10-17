package admin

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	testPassword = "test-console-password"
	testSecret   = "test-console-jwt-secret-32bytes-min"
)

func newTestServer() *Server {
	return &Server{Password: testPassword, JWTSecret: testSecret, Now: time.Now}
}

func perform(s *Server, method, target, cookie, origin, addr string, body any) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = strings.NewReader(string(raw))
	}
	req := httptest.NewRequest(method, target, reader)
	if addr == "" {
		addr = "192.0.2.1:1234"
	}
	req.RemoteAddr = addr
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: cookie})
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func loginCookie(t *testing.T, s *Server) string {
	t.Helper()
	rec := perform(s, http.MethodPost, "/api/session", "", consoleOrigin, "", map[string]string{"password": testPassword})
	if rec.Code != http.StatusOK {
		t.Fatalf("login status %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Value == "" {
		t.Fatal("login did not set a session cookie")
	}
	return cookies[0].Value
}

func TestLoginRejectsWrongPasswordAndSetsCookieFlags(t *testing.T) {
	s := newTestServer()
	wrong := perform(s, http.MethodPost, "/api/session", "", consoleOrigin, "", map[string]string{"password": "incorrect-password"})
	if wrong.Code != http.StatusUnauthorized || len(wrong.Result().Cookies()) != 0 {
		t.Fatalf("wrong password status %d cookies %d", wrong.Code, len(wrong.Result().Cookies()))
	}
	if strings.Contains(wrong.Body.String(), "incorrect-password") || strings.Contains(wrong.Body.String(), testSecret) {
		t.Fatal("rejection echoed a credential")
	}
	if perform(s, http.MethodPost, "/api/session", "", consoleOrigin, "", map[string]string{"password": testPassword, "admin": "true"}).Code != http.StatusBadRequest {
		t.Fatal("unknown login field accepted")
	}
	ok := perform(s, http.MethodPost, "/api/session", "", consoleOrigin, "", map[string]string{"password": testPassword})
	if ok.Code != http.StatusOK || strings.TrimSpace(ok.Body.String()) != `{"ok":true}` {
		t.Fatalf("login body %s status %d", ok.Body.String(), ok.Code)
	}
	if ok.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("console enabled CORS")
	}
	cookie := ok.Result().Cookies()[0]
	if cookie.Name != cookieName || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.MaxAge != int(sessionTTL.Seconds()) {
		t.Fatalf("cookie flags name=%s httpOnly=%v secure=%v sameSite=%v maxAge=%d", cookie.Name, cookie.HttpOnly, cookie.Secure, cookie.SameSite, cookie.MaxAge)
	}
	parts := strings.Split(cookie.Value, ".")
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || len(parts) != 3 {
		t.Fatal("session token is not a JWT")
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil || claims["aud"] != consoleOrigin {
		t.Fatal("session audience mismatch")
	}
	exp := int64(claims["exp"].(float64))
	delta := exp - time.Now().Add(sessionTTL).Unix()
	if delta > 120 || delta < -120 {
		t.Fatalf("session expiry delta %d", delta)
	}
	if strings.Contains(ok.Body.String(), cookie.Value) || strings.Contains(ok.Body.String(), testPassword) {
		t.Fatal("login response included a credential")
	}
	session := perform(s, http.MethodGet, "/api/session", cookie.Value, consoleOrigin, "", nil)
	if session.Code != http.StatusOK || strings.TrimSpace(session.Body.String()) != `{"ok":true}` {
		t.Fatalf("session probe %d %s", session.Code, session.Body.String())
	}
	if perform(s, http.MethodGet, "/api/session", "", "", "", nil).Code != http.StatusUnauthorized {
		t.Fatal("anonymous session probe succeeded")
	}
}

func TestSessionExpiryAudienceAndAlgorithm(t *testing.T) {
	s := newTestServer()
	now := time.Now()
	cases := []struct {
		name   string
		secret string
		claims map[string]any
	}{
		{"expired", testSecret, map[string]any{"aud": consoleOrigin, "exp": now.Add(-time.Minute).Unix()}},
		{"too long", testSecret, map[string]any{"aud": consoleOrigin, "exp": now.Add(48 * time.Hour).Unix()}},
		{"audience", testSecret, map[string]any{"aud": "https://aggro.pro", "exp": now.Add(time.Hour).Unix()}},
		{"audience list", testSecret, map[string]any{"aud": []string{consoleOrigin}, "exp": now.Add(time.Hour).Unix()}},
		{"other secret", "another-test-secret-that-is-32-bytes", map[string]any{"aud": consoleOrigin, "exp": now.Add(time.Hour).Unix()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token, err := signClaims(tc.secret, tc.claims)
			if err != nil {
				t.Fatal(err)
			}
			if perform(s, http.MethodGet, "/api/session", token, consoleOrigin, "", nil).Code != http.StatusUnauthorized {
				t.Fatal("rejected token was accepted")
			}
		})
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"aud":"https://console.aggro.pro","exp":9999999999}`))
	if perform(s, http.MethodGet, "/api/session", header+"."+payload+".", consoleOrigin, "", nil).Code != http.StatusUnauthorized {
		t.Fatal("unsigned token was accepted")
	}
	valid, err := signToken(testSecret, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if perform(s, http.MethodGet, "/api/cluster", valid, consoleOrigin, "", nil).Code != http.StatusOK {
		t.Fatal("fresh signed session was rejected")
	}
}

func TestOriginIsRequiredWhenPresent(t *testing.T) {
	s := newTestServer()
	if perform(s, http.MethodPost, "/api/session", "", "https://evil.example", "", map[string]string{"password": testPassword}).Code != http.StatusForbidden {
		t.Fatal("foreign origin logged in")
	}
	if perform(s, http.MethodPost, "/api/session", "", "https://console.aggro.pro.evil", "", map[string]string{"password": testPassword}).Code != http.StatusForbidden {
		t.Fatal("lookalike origin logged in")
	}
	cookie := loginCookie(t, s)
	denied := perform(s, http.MethodGet, "/api/cluster", cookie, "https://aggro.pro", "", nil)
	if denied.Code != http.StatusForbidden || strings.Contains(denied.Body.String(), "namespaces") {
		t.Fatalf("foreign data request status %d", denied.Code)
	}
	if perform(s, http.MethodGet, "/api/indexers", "", consoleOrigin, "", nil).Code != http.StatusUnauthorized {
		t.Fatal("anonymous indexer read succeeded")
	}
	live := perform(s, http.MethodGet, "/health/live", "", "https://evil.example", "", nil)
	if live.Code != http.StatusOK || strings.TrimSpace(live.Body.String()) != `{"ok":true}` || strings.Contains(live.Body.String(), "cpuMillis") {
		t.Fatalf("live probe %d %s", live.Code, live.Body.String())
	}
	ready := perform(s, http.MethodGet, "/health/ready", "", "", "", nil)
	if ready.Code != http.StatusServiceUnavailable || strings.Contains(ready.Body.String(), "slot") {
		t.Fatalf("ready without database %d %s", ready.Code, ready.Body.String())
	}
}

func TestLoginFailureRateLimit(t *testing.T) {
	s := newTestServer()
	for i := 0; i < maxSessionFailures; i++ {
		if perform(s, http.MethodPost, "/api/session", "", "", "192.0.2.8:9", map[string]string{"password": "incorrect-password"}).Code != http.StatusUnauthorized {
			t.Fatalf("failure %d was not rejected", i+1)
		}
	}
	locked := perform(s, http.MethodPost, "/api/session", "", "", "192.0.2.8:9", map[string]string{"password": testPassword})
	if locked.Code != http.StatusTooManyRequests || len(locked.Result().Cookies()) != 0 {
		t.Fatalf("locked login status %d", locked.Code)
	}
	other := perform(s, http.MethodPost, "/api/session", "", "", "192.0.2.9:9", map[string]string{"password": "incorrect-password"})
	if other.Code != http.StatusUnauthorized {
		t.Fatalf("unrelated address status %d", other.Code)
	}
}

func TestLogoutClearsCookie(t *testing.T) {
	s := newTestServer()
	cookie := loginCookie(t, s)
	cleared := perform(s, http.MethodDelete, "/api/session", cookie, consoleOrigin, "", nil)
	if cleared.Code != http.StatusNoContent {
		t.Fatalf("logout status %d", cleared.Code)
	}
	gone := cleared.Result().Cookies()
	if len(gone) != 1 || gone[0].MaxAge > 0 || !gone[0].HttpOnly {
		t.Fatal("logout did not expire the cookie")
	}
	if perform(s, http.MethodGet, "/api/session", "", consoleOrigin, "", nil).Code != http.StatusUnauthorized {
		t.Fatal("logged out session still valid")
	}
}

func TestStaticShellDoesNotServeAPIData(t *testing.T) {
	s := newTestServer()
	home := perform(s, http.MethodGet, "/", "", "", "", nil)
	if home.Code != http.StatusOK || !strings.Contains(home.Body.String(), "Aggro owner console") || strings.Contains(home.Header().Get("Content-Type"), "json") {
		t.Fatalf("shell status %d type %s", home.Code, home.Header().Get("Content-Type"))
	}
	route := perform(s, http.MethodGet, "/indexers/chain", "", "", "", nil)
	if route.Code != http.StatusOK || !strings.Contains(route.Body.String(), "Aggro owner console") {
		t.Fatal("client route did not receive the shell")
	}
	missing := perform(s, http.MethodGet, "/api/not-a-route", "", consoleOrigin, "", nil)
	if missing.Code != http.StatusUnauthorized || strings.Contains(missing.Body.String(), "Aggro owner console") {
		t.Fatalf("anonymous unknown api %d", missing.Code)
	}
	cookie := loginCookie(t, s)
	unknown := perform(s, http.MethodGet, "/api/not-a-route", cookie, consoleOrigin, "", nil)
	if unknown.Code != http.StatusNotFound || strings.TrimSpace(unknown.Body.String()) != `{"error":"Not found."}` {
		t.Fatalf("unknown api %d %s", unknown.Code, unknown.Body.String())
	}
	if perform(s, http.MethodGet, "/api/cluster/series?range=nope", cookie, "", "", nil).Code != http.StatusBadRequest {
		t.Fatal("invalid series range accepted")
	}
}

func TestLoadSettingsHidesSecrets(t *testing.T) {
	secret := "jwt-secret-do-not-leak-0123456789"
	t.Setenv("CONSOLE_JWT_SECRET", secret)
	t.Setenv("CONSOLE_PASSWORD", "")
	if _, err := LoadSettings(); err == nil || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "CONSOLE_PASSWORD") {
		t.Fatalf("missing password error leaked or was accepted: %v", err)
	}
	t.Setenv("CONSOLE_PASSWORD", "owner-password")
	t.Setenv("CONSOLE_JWT_SECRET", "short")
	if _, err := LoadSettings(); err == nil || strings.Contains(err.Error(), "short") || strings.Contains(err.Error(), "owner-password") {
		t.Fatalf("short secret error leaked or was accepted: %v", err)
	}
	t.Setenv("CONSOLE_JWT_SECRET", secret)
	settings, err := LoadSettings()
	if err != nil || len(settings.JWTSecret) < 32 || settings.Password == "" {
		t.Fatal("valid console settings were rejected")
	}
	if os.Getenv("CONSOLE_PASSWORD") != settings.Password {
		t.Fatal("password was altered while loading")
	}
}
