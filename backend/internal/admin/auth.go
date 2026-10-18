package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

const sessionLifetime = 12 * time.Hour

var passwordSlots = make(chan struct{}, 2)

func digest(raw string) string { s := sha256.Sum256([]byte(raw)); return hex.EncodeToString(s[:]) }
func (s *Server) cookieName() string {
	if s.Settings.Development {
		return "console_dev_session"
	}
	return "__Host-console_session"
}
func (s *Server) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: value, Path: "/", HttpOnly: true, Secure: !s.Settings.Development, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}
func (s *Server) clientIP(r *http.Request) string {
	host, _, e := net.SplitHostPort(r.RemoteAddr)
	if e != nil {
		host = r.RemoteAddr
	}
	peer, e := netip.ParseAddr(host)
	if e != nil {
		return "unknown"
	}
	peer = peer.Unmap()
	trusted := false
	for _, p := range s.Settings.TrustedProxies {
		if p.Contains(peer) {
			trusted = true
			break
		}
	}
	if !trusted || !s.Settings.Frontend.IsValid() {
		return peer.String()
	}
	parts := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	if len(parts) < 2 {
		return peer.String()
	}
	front, e := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1]))
	if e != nil || front.Unmap() != s.Settings.Frontend.Unmap() {
		return peer.String()
	}
	client, e := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-2]))
	if e != nil || !client.IsGlobalUnicast() {
		return peer.String()
	}
	return client.Unmap().String()
}
func (s *Server) authenticated(r *http.Request) (time.Time, bool, error) {
	c, e := r.Cookie(s.cookieName())
	if e != nil || len(c.Value) != 64 {
		return time.Time{}, false, nil
	}
	if _, e = hex.DecodeString(c.Value); e != nil {
		return time.Time{}, false, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	return s.Auth.Find(ctx, digest(c.Value), digest(s.Settings.PasswordHash), s.now())
}
func readPassword(w http.ResponseWriter, r *http.Request) (string, error) {
	mt, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || mt != "application/json" {
		return "", errInput
	}
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var p struct {
		Password string `json:"password"`
	}
	if dec.Decode(&p) != nil || dec.Decode(new(any)) != io.EOF || len(p.Password) > 256 {
		return "", errInput
	}
	return p.Password, nil
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	password, e := readPassword(w, r)
	if e != nil {
		reply(w, 400, map[string]string{"error": "Invalid request body."})
		return
	}
	select {
	case passwordSlots <- struct{}{}:
		defer func() { <-passwordSlots }()
	default:
		w.Header().Set("Retry-After", "2")
		reply(w, 429, map[string]string{"error": "Sign-in is busy. Try again shortly."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	admitted, e := s.Auth.Reserve(ctx, digest(s.clientIP(r)), s.now())
	if e != nil {
		reply(w, 503, map[string]string{"error": "Session is unavailable."})
		return
	}
	if !admitted {
		w.Header().Set("Retry-After", "900")
		reply(w, 429, map[string]string{"error": "Too many attempts. Try again later."})
		return
	}
	if !verifyPassword(password, s.Settings.PasswordHash) {
		reply(w, 401, map[string]string{"error": "Password was not accepted."})
		return
	}
	token := make([]byte, 32)
	if _, e = rand.Read(token); e != nil {
		reply(w, 503, map[string]string{"error": "Session is unavailable."})
		return
	}
	raw := hex.EncodeToString(token)
	expiry := s.now().Add(sessionLifetime)
	if e = s.Auth.Create(ctx, digest(raw), digest(s.Settings.PasswordHash), expiry); e != nil {
		reply(w, 503, map[string]string{"error": "Session is unavailable."})
		return
	}
	s.setCookie(w, raw, int(sessionLifetime.Seconds()))
	reply(w, 200, map[string]any{"authenticated": true, "expiresAt": expiry})
}
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	expiry, ok, e := s.authenticated(r)
	if e != nil {
		reply(w, 503, map[string]string{"error": "Session is unavailable."})
		return
	}
	if !ok {
		s.setCookie(w, "", -1)
		reply(w, 401, map[string]bool{"authenticated": false})
		return
	}
	reply(w, 200, map[string]any{"authenticated": true, "expiresAt": expiry})
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, e := r.Cookie(s.cookieName()); e == nil && len(c.Value) == 64 {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if e = s.Auth.Delete(ctx, digest(c.Value)); e != nil {
			reply(w, 503, map[string]string{"error": "Sign-out is unavailable."})
			return
		}
	}
	s.setCookie(w, "", -1)
	w.WriteHeader(204)
}
