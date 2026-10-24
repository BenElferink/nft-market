package api

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/feeauthorizer"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"net/http"
	"time"
)

func (s *Server) forwardFee(r *http.Request, path string, b any) (any, error) {
	if s.Authorizer == nil {
		return nil, unavailable("Fee authorization is unavailable.")
	}
	v, e := s.Authorizer.Call(r.Context(), path, b)
	if e != nil {
		var capacity provider.AdmissionError
		if errors.As(e, &capacity) {
			return nil, e
		}
		var remote *feeauthorizer.RemoteError
		if errors.As(e, &remote) && remote.Status == 429 {
			return nil, provider.AdmissionError{RetryAfter: time.Second}
		}
		if errors.As(e, &remote) && remote.Status == 400 {
			return nil, invalid(remote.Message)
		}
		return nil, unavailable("Fee authorization is unavailable. Retry after verification recovers.")
	}
	return v, nil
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
	return s.forwardFee(r, "/loyalty/holder/challenge", b)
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
	return s.forwardFee(r, "/loyalty/holder/verify", b)
}
