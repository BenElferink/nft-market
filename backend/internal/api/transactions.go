package api

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/transactions"
	"net/http"
	"regexp"
)

// Cached quotes cannot outlive an undetected stable-prefix rollback. Reprove
// the exact history point on each production validation/submission request.
func (s *Server) verifyFeeAccounting(ctx context.Context) error {
	if s.Engine == nil {
		return unavailable("Stable fee accounting verification is unavailable.")
	}
	if _, err := s.Engine.HistoryPoint(ctx); err != nil {
		return unavailable("Stable fee accounting verification is unavailable.")
	}
	return nil
}

func submissionResponse(hash string, err error) (any, error) {
	var pending *transactions.PendingSubmissionError
	if errors.As(err, &pending) {
		return store.Document{"txHash": pending.Hash, "pending": true}, nil
	}
	if err != nil {
		return nil, transactionError(err)
	}
	return store.Document{"txHash": hash}, nil
}

func transactionError(err error) error {
	if errors.Is(err, config.ErrMarketInactive) {
		return unavailable("Market activation is disabled.")
	}
	var capacity provider.AdmissionError
	if errors.As(err, &capacity) || errors.Is(err, provider.ErrAdmissionUnavailable) || errors.Is(err, provider.ErrAdmissionLeaseLost) {
		return err
	}
	message := err.Error()
	if regexp.MustCompile(`^Listing price changed\. Live price: [0-9]+ lovelace\.$`).MatchString(message) || regexp.MustCompile(`^An exact payout or bid is below the minimum UTxO \([0-9]+ lovelace\)\.`).MatchString(message) {
		return invalid(message)
	}
	return invalid("Transaction validation failed. Refresh the market and rebuild before signing.")
}
func (s *Server) validateTransaction(r *http.Request) (any, error) {
	var b transactions.Request
	if e := readJSON(r, &b, 300000); e != nil {
		return nil, e
	}
	if b.Witnesses != "" {
		return nil, invalid("Wallet witnesses belong only on the submission endpoint.")
	}
	return s.forwardFee(r, "/transactions/validate", b)
}

// Preparation resolves public live terms before confirmation. It grants no
// wallet or fee-signing authority; validation independently repeats the checks.
func (s *Server) prepareTransaction(r *http.Request) (any, error) {
	var body transactions.PrepareRequest
	if err := readJSON(r, &body, 300000); err != nil {
		return nil, err
	}
	return s.forwardFee(r, "/transactions/prepare", body)
}
func (s *Server) submitTransaction(r *http.Request) (any, error) {
	if err := s.Config.Activation.RequireLive(); err != nil {
		return nil, unavailable("Market activation is disabled.")
	}
	var b transactions.Request
	if e := readJSON(r, &b, 360000); e != nil {
		return nil, e
	}
	return s.forwardFee(r, "/transactions/submit", b)
}
func (s *Server) validateRegistry(r *http.Request) (any, error) {
	var b transactions.RegistryRequest
	if e := readJSON(r, &b, 300000); e != nil {
		return nil, e
	}
	if b.Witnesses != "" {
		return nil, invalid("Wallet witnesses belong only on the submission endpoint.")
	}
	return s.forwardFee(r, "/registry/validate", b)
}
func (s *Server) submitRegistry(r *http.Request) (any, error) {
	if err := s.Config.Activation.RequireLive(); err != nil {
		return nil, unavailable("Market activation is disabled.")
	}
	var b transactions.RegistryRequest
	if e := readJSON(r, &b, 360000); e != nil {
		return nil, e
	}
	return s.forwardFee(r, "/registry/submit", b)
}
