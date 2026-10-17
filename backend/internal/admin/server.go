// Package admin is the read-only owner console. It serves a password session,
// indexer aggregates, and cluster metrics. It does not pause work, mutate
// queues, scale workloads, or resync jobs.
package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

type Server struct {
	DB         *store.DB
	Provider   *provider.Client
	Config     config.Config
	Password   string
	JWTSecret  string
	Now        func() time.Time
	Tip        func(context.Context) (int64, error)
	Cluster    workloadSource
	Monitor    metricSource
	PolicyPage int

	limit  limiter
	tips   tipCache
	flight atomic.Int32
}

type tipCache struct {
	mu   sync.Mutex
	at   time.Time
	slot int64
	ok   bool
}

type okBody struct {
	OK bool `json:"ok"`
}

type messageBody struct {
	Error string `json:"error"`
}

func New(db *store.DB, p *provider.Client, c config.Config, settings Settings) *Server {
	return &Server{
		DB:        db,
		Provider:  p,
		Config:    c,
		Password:  settings.Password,
		JWTSecret: settings.JWTSecret,
		Now:       time.Now,
		Cluster:   inClusterKube(),
		Monitor:   newMonitor(),
	}
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) Start(ctx context.Context) {
	go s.sampleLoop(ctx)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", s.live)
	mux.HandleFunc("GET /health/ready", s.ready)
	mux.HandleFunc("POST /api/session", s.login)
	mux.HandleFunc("DELETE /api/session", s.logout)
	mux.HandleFunc("GET /api/session", s.session)
	mux.HandleFunc("GET /api/cluster/series", s.authed(s.series))
	mux.HandleFunc("GET /api/cluster", s.authed(s.cluster))
	mux.HandleFunc("GET /api/indexers/chain/policies/{policy}", s.authed(s.policyDetail))
	mux.HandleFunc("GET /api/indexers/chain/policies", s.authed(s.policies))
	mux.HandleFunc("GET /api/indexers/market/addresses/{address}", s.authed(s.addressDetail))
	mux.HandleFunc("GET /api/indexers/errors", s.authed(s.errorList))
	mux.HandleFunc("GET /api/indexers", s.authed(s.indexers))
	mux.HandleFunc("/api/", s.authed(func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusNotFound, messageBody{Error: "Not found."})
	}))
	mux.HandleFunc("/", s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if apiPath(r.URL.Path) && !originAllowed(r) {
			respond(w, http.StatusForbidden, messageBody{Error: "Origin is not allowed."})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) authed(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authenticate(r) {
			respond(w, http.StatusUnauthorized, okBody{OK: false})
			return
		}
		if s.flight.Add(1) > 8 {
			s.flight.Add(-1)
			respond(w, http.StatusServiceUnavailable, messageBody{Error: "Console is busy."})
			return
		}
		defer s.flight.Add(-1)
		fn(w, r)
	}
}

func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, okBody{OK: true})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if s.DB == nil || s.DB.Pool == nil {
		respond(w, http.StatusServiceUnavailable, okBody{OK: false})
		return
	}
	if err := s.DB.Pool.Ping(r.Context()); err != nil {
		slog.Warn("console readiness ping failed")
		respond(w, http.StatusServiceUnavailable, okBody{OK: false})
		return
	}
	respond(w, http.StatusOK, okBody{OK: true})
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any, limit int64) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		return errors.New("invalid body")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid body")
	}
	return nil
}

func (s *Server) tip(ctx context.Context) (int64, bool) {
	s.tips.mu.Lock()
	if s.tips.ok && s.now().Sub(s.tips.at) < 10*time.Second {
		slot := s.tips.slot
		s.tips.mu.Unlock()
		return slot, true
	}
	s.tips.mu.Unlock()
	slot, err := s.fetchTip(ctx)
	if err != nil || slot <= 0 {
		return 0, false
	}
	s.tips.mu.Lock()
	s.tips.ok = true
	s.tips.slot = slot
	s.tips.at = s.now()
	s.tips.mu.Unlock()
	return slot, true
}

func (s *Server) fetchTip(ctx context.Context) (int64, error) {
	if s.Tip != nil {
		return s.Tip(ctx)
	}
	if s.Provider == nil {
		return 0, errUnavailable
	}
	return s.Provider.Tip(ctx)
}
