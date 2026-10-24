// Package feeauthorizer is the private wallet-proof and fee-authorization
// boundary. The public API may forward requests but cannot write its records.
package feeauthorizer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/transactions"
	"google.golang.org/api/idtoken"
)

type Server struct {
	DB                    *store.DB
	Provider              *provider.Client
	Config                config.Config
	Engine                *indexer.Engine
	Loyalty               *loyalty.Service
	Signer                transactions.FeeSigner
	Audience, CallerEmail string
	Transport             string
	// VerifyCaller is supplied only by local tests. Production uses Google OIDC.
	VerifyCaller    func(context.Context, string) error
	validateIDToken func(context.Context, string, string) (*idtoken.Payload, error)
	inFlight        atomic.Int32
}

type publicError struct {
	Status  int
	Message string
}

func (e publicError) Error() string { return e.Message }
func invalid(s string) error        { return publicError{400, s} }
func unavailable(s string) error    { return publicError{503, s} }

type operation func(*http.Request) (any, error)

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func readJSON(r *http.Request, v any, limit int64) error {
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if e != nil || int64(len(b)) > limit {
		return invalid("Request body exceeds its limit.")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return invalid("Invalid request body.")
	}
	return nil
}
func (s *Server) transactionService() transactions.Service {
	return transactions.Service{Provider: s.Provider, Release: s.Config.Public.Release, Network: s.Config.Public.Network, Loyalty: s.Loyalty, Signer: s.Signer}
}
func (s *Server) verify(ctx context.Context) error {
	if s.Engine == nil {
		return unavailable("Chain verification unavailable.")
	}
	return s.Provider.Verify(ctx, s.Engine.ProofAddresses())
}
func (s *Server) caller(ctx context.Context, authorization string) error {
	if s.VerifyCaller != nil {
		return s.VerifyCaller(ctx, authorization)
	}
	if len(authorization) > 8192 || len(authorization) < 8 || authorization[:7] != "Bearer " || s.Audience == "" || s.CallerEmail == "" {
		return errors.New("private caller unavailable")
	}
	validate := s.validateIDToken
	if validate == nil {
		validate = idtoken.Validate
	}
	p, e := validate(ctx, authorization[7:], s.Audience)
	if e != nil {
		return e
	}
	email, ok := p.Claims["email"].(string)
	verified, _ := p.Claims["email_verified"].(bool)
	if !ok || !verified || email != s.CallerEmail || p.Subject == "" || (p.Issuer != "https://accounts.google.com" && p.Issuer != "accounts.google.com") {
		return errors.New("unauthorized private caller")
	}
	return nil
}
func (s *Server) wrap(fn operation) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := int32(16)
		if s.Transport == CloudRunPlatformTLS {
			limit = 4
		}
		if s.inFlight.Add(1) > limit {
			s.inFlight.Add(-1)
			respond(w, 503, store.Document{"error": "Authorizer is busy."})
			return
		}
		defer s.inFlight.Add(-1)
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		r = r.WithContext(provider.WithAdmissionClass(ctx, provider.AdmissionTransaction))
		if err := s.privateContext(r); err != nil {
			respond(w, 403, store.Document{"error": "Private request context is not authorized."})
			return
		}
		if (s.VerifyCaller == nil && len(r.Header.Values("Authorization")) != 1) || s.caller(ctx, r.Header.Get("Authorization")) != nil {
			respond(w, 403, store.Document{"error": "Private caller is not authorized."})
			return
		}
		v, e := fn(r)
		if e != nil {
			status, message := 503, "Fee authorization unavailable."
			var p publicError
			var capacity provider.AdmissionError
			if errors.As(e, &capacity) {
				status, message = 429, "Chain provider is busy."
				w.Header().Set("Retry-After", strconv.Itoa(capacity.RetryAfterSeconds()))
			} else if errors.As(e, &p) {
				status, message = p.Status, p.Message
			}
			slog.Warn("fee authorization rejected", "operation", r.URL.Path, "error", e)
			respond(w, status, store.Document{"error": message})
			return
		}
		respond(w, 200, v)
	}
}
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, store.Document{"ok": true}) })
	mux.HandleFunc("GET /health/ready", s.wrap(func(r *http.Request) (any, error) {
		if s.Loyalty == nil || s.Signer == nil {
			return nil, unavailable("Authorizer configuration is unavailable.")
		}
		if e := s.DB.Pool.Ping(r.Context()); e != nil {
			return nil, e
		}
		return store.Document{"ok": true}, nil
	}))
	for path, fn := range map[string]operation{"/loyalty/challenge": s.loyaltyChallenge, "/loyalty/verify": s.loyaltyVerify, "/loyalty/summary": s.loyaltySummary, "/loyalty/quote": s.loyaltyQuote, "/loyalty/holder/challenge": s.holderChallenge, "/loyalty/holder/verify": s.holderVerify, "/transactions/prepare": s.prepareTransaction, "/transactions/validate": s.validateTransaction, "/transactions/submit": s.submitTransaction, "/registry/validate": s.validateRegistry, "/registry/submit": s.submitRegistry} {
		mux.HandleFunc("POST "+path, s.wrap(fn))
	}
	return mux
}
func (s *Server) holderChallenge(r *http.Request) (any, error) {
	var b struct {
		Wallet       loyalty.Wallet `json:"wallet"`
		SessionToken string         `json:"sessionToken"`
		Address      string         `json:"address"`
	}
	if e := readJSON(r, &b, 30000); e != nil {
		return nil, e
	}
	v, e := s.Loyalty.PaymentChallenge(r.Context(), s.Config.Public.Network, b.Wallet, b.SessionToken, b.Address)
	return v, loyaltyError(e)
}
func (s *Server) holderVerify(r *http.Request) (any, error) {
	var b struct {
		ChallengeID string `json:"challengeId"`
		Signature   string `json:"signature"`
		Key         string `json:"key"`
	}
	if e := readJSON(r, &b, 30000); e != nil {
		return nil, e
	}
	v, e := s.Loyalty.VerifyPayment(r.Context(), s.Config.Public.Network, b.ChallengeID, b.Signature, b.Key)
	return v, loyaltyError(e)
}
