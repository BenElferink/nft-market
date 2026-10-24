// Package admin serves owner-only observations without operational mutation authority.
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var errInput = errors.New("invalid input")

type Server struct {
	Settings         Settings
	DB               *store.DB
	Auth             SessionStore
	Now              func() time.Time
	Observe          func(context.Context, string) (Observation, error)
	History          func(context.Context, string, string) (HistoryResponse, error)
	Detail           func(context.Context, string, string, string, int) (DetailPage, error)
	Coverage         func(context.Context) (map[string]HistoryCoverage, error)
	PipelineChildren func(context.Context, string, string, string, int) (PipelinePage, error)
	PipelineNode     func(context.Context, string) (PipelineNode, error)
	Assets           fs.FS
	flight           chan struct{}
	runtimeCache     runtimeCache
}

func NewServer(db *store.DB, settings Settings, assets fs.FS) *Server {
	return &Server{DB: db, Settings: settings, Assets: assets, Auth: SQLSessions{db}, Now: time.Now, Coverage: func(ctx context.Context) (map[string]HistoryCoverage, error) { return ReadHistoryCoverage(ctx, db) }, flight: make(chan struct{}, 8), PipelineChildren: func(ctx context.Context, parent, cursor, state string, limit int) (PipelinePage, error) {
		return ReadPipelineChildren(ctx, db, parent, cursor, state, limit)
	}, PipelineNode: func(ctx context.Context, id string) (PipelineNode, error) { return ReadPipelineDetail(ctx, db, id) }, Observe: func(ctx context.Context, k string) (Observation, error) {
		o, err := ReadObservation(ctx, db, k)
		return legacyRuntimeObservation(o, k, settings.RuntimePlatform), err
	}, History: func(ctx context.Context, r, e string) (HistoryResponse, error) { return ReadHistory(ctx, db, r, e) }, Detail: func(ctx context.Context, k, c, e string, l int) (DetailPage, error) {
		return ReadDetail(ctx, db, k, c, e, l)
	}}
}
func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func reply(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, map[string]bool{"ok": true}) })
	mux.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		ok := s.DB != nil && s.DB.Pool.Ping(ctx) == nil
		code := 200
		if !ok {
			code = 503
		}
		reply(w, code, map[string]bool{"ok": ok})
	})
	mux.HandleFunc("POST /api/v1/session", s.login)
	mux.HandleFunc("GET /api/v1/session", s.session)
	mux.HandleFunc("DELETE /api/v1/session", s.logout)
	mux.HandleFunc("GET /api/v1/overview", s.authed(s.overview))
	mux.HandleFunc("GET /api/v1/sources", s.authed(s.sources))
	mux.HandleFunc("GET /api/v1/runtime", s.authed(s.runtime))
	for _, name := range []string{"infrastructure", "indexers", "database", "exporter", "backups"} {
		section := name
		mux.HandleFunc("GET /api/v1/"+section, s.authed(func(w http.ResponseWriter, r *http.Request) {
			o, e := s.Observe(r.Context(), section)
			if e != nil {
				reply(w, 503, map[string]string{"error": "Observation is unavailable."})
				return
			}
			reply(w, 200, o)
		}))
	}
	mux.HandleFunc("GET /api/v1/history", s.authed(s.history))
	mux.HandleFunc("GET /api/v1/pipeline/children", s.authed(s.pipelineChildren))
	mux.HandleFunc("GET /api/v1/pipeline/node", s.authed(s.pipelineNode))
	mux.HandleFunc("GET /api/v1/database/activity", s.authed(s.databaseActivity))
	mux.HandleFunc("GET /api/v1/database/storage", s.authed(s.databaseStorage))
	mux.HandleFunc("GET /api/v1/details/{kind}", s.authed(s.detail))
	mux.HandleFunc("GET /api/v1/failures", s.authed(func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("kind", "failures"); s.detail(w, r) }))
	mux.HandleFunc("/api/", s.authed(func(w http.ResponseWriter, r *http.Request) { reply(w, 404, map[string]string{"error": "Not found."}) }))
	mux.HandleFunc("/", s.static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Cache-Control", "no-store")
		if !s.Settings.Development {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			origin := r.Header.Get("Origin")
			mutation := r.Method != "GET" && r.Method != "HEAD"
			expectedHost := strings.TrimPrefix(strings.TrimPrefix(s.Settings.Origin, "https://"), "http://")
			if r.Host != expectedHost || (origin != "" && origin != s.Settings.Origin) || (mutation && origin != s.Settings.Origin) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				reply(w, 403, map[string]string{"error": "Origin is not allowed."})
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *Server) authed(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, ok, e := s.authenticated(r)
		if e != nil {
			reply(w, 503, map[string]string{"error": "Session is unavailable."})
			return
		}
		if !ok {
			s.setCookie(w, "", -1)
			reply(w, 401, map[string]bool{"authenticated": false})
			return
		}
		select {
		case s.flight <- struct{}{}:
			defer func() { <-s.flight }()
		default:
			reply(w, 503, map[string]string{"error": "Console is busy."})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		fn(w, r.WithContext(ctx))
	}
}
func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	data := map[string]Observation{}
	for key, section := range map[string]string{"pipeline": "pipeline", "infrastructure": "kubernetes", "database": "database", "exporter": "exporter", "backups": "backups"} {
		o, e := s.Observe(r.Context(), section)
		if e != nil {
			o = Observation{Source: section, Status: "unavailable", Reason: "Observation is unavailable", Data: json.RawMessage(`null`)}
		}
		data[key] = o
	}
	reply(w, 200, map[string]any{"data": data})
}
func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	coverage := map[string]HistoryCoverage{}
	if s.Coverage != nil {
		if value, err := s.Coverage(r.Context()); err == nil {
			coverage = value
		}
	}
	for _, key := range []string{"pipeline", "kubernetes", "database", "databaseActivity", "exporter", "backups"} {
		o, e := s.Observe(r.Context(), key)
		if e != nil {
			o = Observation{Source: key, Status: "unavailable", Reason: "Observation is unavailable"}
		}
		out = append(out, map[string]any{"section": key, "source": o.Source, "status": o.Status, "sampledAt": observedTime(o), "lastSuccessAt": o.LastSuccessAt, "intervalSeconds": o.IntervalSeconds, "reason": o.Reason, "historyCoverage": coverageFor(coverage, key)})
	}
	reply(w, 200, map[string]any{"data": map[string]any{"sources": out}})
}
func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	span := r.URL.Query().Get("range")
	if span == "" {
		span = "1h"
	}
	entity := r.URL.Query().Get("entity")
	result, e := s.History(r.Context(), span, entity)
	if e != nil {
		if errors.Is(e, ErrInvalidObservationRequest) {
			reply(w, 400, map[string]string{"error": "Invalid history range or entity."})
		} else {
			reply(w, 503, map[string]string{"error": "History is unavailable."})
		}
		return
	}
	reply(w, 200, result)
}
func (s *Server) detail(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 100 {
			reply(w, 400, map[string]string{"error": "Invalid page limit."})
			return
		}
		limit = n
	}
	result, e := s.Detail(r.Context(), r.PathValue("kind"), r.URL.Query().Get("cursor"), r.URL.Query().Get("entity"), limit)
	if e != nil {
		if errors.Is(e, ErrInvalidObservationRequest) {
			reply(w, 400, map[string]string{"error": "Invalid detail request."})
		} else {
			reply(w, 503, map[string]string{"error": "Detail is unavailable."})
		}
		return
	}
	reply(w, 200, result)
}
