package admin

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	consoleOrigin        = "https://console.aggro.pro"
	cookieName           = "console_session"
	sessionTTL           = 12 * time.Hour
	maxSessionFailures   = 8
	sessionFailureWindow = 15 * time.Minute
)

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

type limiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

func (l *limiter) blocked(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(ip, now)
	return len(l.hits[ip]) >= maxSessionFailures
}

func (l *limiter) add(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(ip, now)
	l.hits[ip] = append(l.hits[ip], now)
	if len(l.hits) <= 1024 {
		return
	}
	for key := range l.hits {
		if key != ip {
			delete(l.hits, key)
			return
		}
	}
}

func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, ip)
}

func (l *limiter) prune(ip string, now time.Time) {
	if l.hits == nil {
		l.hits = map[string][]time.Time{}
	}
	cutoff := now.Add(-sessionFailureWindow)
	kept := make([]time.Time, 0, len(l.hits[ip]))
	for _, ts := range l.hits[ip] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(l.hits, ip)
		return
	}
	l.hits[ip] = kept
}

func samePassword(got, want string) bool {
	sum := sha256.Sum256([]byte(got))
	other := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(sum[:], other[:]) == 1
}

func signClaims(secret string, claims map[string]any) (string, error) {
	if len(secret) < 32 {
		return "", errors.New("jwt secret is unavailable")
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	body := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func signToken(secret string, exp time.Time) (string, error) {
	return signClaims(secret, map[string]any{
		"aud": consoleOrigin,
		"exp": exp.Unix(),
		"iat": exp.Add(-sessionTTL).Unix(),
	})
}

func verifyToken(secret, token string, now time.Time) bool {
	if len(secret) < 32 || len(token) < 20 || len(token) > 4096 {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[2])
	signatureOK := err == nil && len(got) == len(expected) && hmac.Equal(got, expected)
	if !signatureOK {
		hmac.Equal(expected, expected)
		return false
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	dec := json.NewDecoder(strings.NewReader(string(headerJSON)))
	dec.DisallowUnknownFields()
	if dec.Decode(&header) != nil || header.Alg != "HS256" {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	claimsDec := json.NewDecoder(strings.NewReader(string(payload)))
	claimsDec.UseNumber()
	var claims map[string]any
	if claimsDec.Decode(&claims) != nil {
		return false
	}
	aud, _ := claims["aud"].(string)
	if aud != consoleOrigin {
		return false
	}
	expNum, _ := claims["exp"].(json.Number)
	exp, err := expNum.Int64()
	if err != nil || exp <= now.Unix() || exp > now.Add(sessionTTL+time.Minute).Unix() {
		return false
	}
	return true
}

func (s *Server) authenticate(r *http.Request) bool {
	cookie, err := r.Cookie(cookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	return verifyToken(s.JWTSecret, cookie.Value, s.now())
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if s.limit.blocked(ip, s.now()) {
		respond(w, http.StatusTooManyRequests, messageBody{Error: "Too many attempts."})
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := readJSON(r, &body, 1024); err != nil {
		respond(w, http.StatusBadRequest, messageBody{Error: "Invalid request body."})
		return
	}
	if !samePassword(body.Password, s.Password) {
		s.limit.add(ip, s.now())
		respond(w, http.StatusUnauthorized, okBody{OK: false})
		return
	}
	token, err := signToken(s.JWTSecret, s.now().Add(sessionTTL))
	if err != nil {
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Session is unavailable."})
		return
	}
	s.limit.reset(ip)
	setSessionCookie(w, token, int(sessionTTL.Seconds()))
	respond(w, http.StatusOK, okBody{OK: true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	clearSessionCookie(w)
	if !s.authenticate(r) {
		respond(w, http.StatusUnauthorized, okBody{OK: false})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	if !s.authenticate(r) {
		respond(w, http.StatusUnauthorized, okBody{OK: false})
		return
	}
	respond(w, http.StatusOK, okBody{OK: true})
}

func setSessionCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	setSessionCookie(w, "", -1)
}

func originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || origin == consoleOrigin
}

func apiPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/")
}

// clientIP trusts X-Forwarded-For only when the peer is a configured Gateway
// proxy and the appended frontend address matches. Otherwise the dialed peer
// is the bucket, so a spoofed header cannot dodge the failure limit.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	peer = peer.Unmap()
	trusted := false
	for _, prefix := range s.Config.TrustedProxyCIDRs {
		if prefix.Contains(peer) {
			trusted = true
			break
		}
	}
	if !trusted || !s.Config.TrustedFrontendIP.IsValid() {
		return peer.String()
	}
	parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	if len(parts) < 2 {
		return peer.String()
	}
	frontend, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil || frontend.Unmap() != s.Config.TrustedFrontendIP {
		return peer.String()
	}
	client, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-2]))
	if err != nil || !client.IsGlobalUnicast() {
		return peer.String()
	}
	return client.Unmap().String()
}
