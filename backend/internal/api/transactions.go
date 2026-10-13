package api

import (
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/transactions"
	"net/http"
	"regexp"
)

func transactionError(err error) error {
	message := err.Error()
	if regexp.MustCompile(`^Listing price changed\. Live price: [0-9]+ lovelace\.$`).MatchString(message) || regexp.MustCompile(`^An exact payout or bid is below the minimum UTxO \([0-9]+ lovelace\)\.`).MatchString(message) {
		return invalid(message)
	}
	return invalid("Transaction validation failed. Refresh the market and rebuild before signing.")
}
func (s *Server) validateTransaction(r *http.Request) (any, error) {
	var body transactions.Request
	if err := readJSON(r, &body, 300000); err != nil {
		return nil, err
	}
	if body.Witnesses != "" {
		return nil, invalid("Wallet witnesses belong only on the submission endpoint.")
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	initialized, err := s.registryInitialized(r.Context())
	if err != nil {
		return nil, err
	}
	if !initialized {
		return nil, unavailable("Aggro trading is unavailable until its registry is initialized.")
	}
	service := transactions.Service{Provider: s.Provider, Release: s.Config.Public.Release, Network: s.Config.Public.Network}
	result, err := service.Validate(r.Context(), body)
	if err != nil {
		return nil, transactionError(err)
	}
	return result, nil
}
func (s *Server) submitTransaction(r *http.Request) (any, error) {
	var body transactions.Request
	if err := readJSON(r, &body, 360000); err != nil {
		return nil, err
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	initialized, err := s.registryInitialized(r.Context())
	if err != nil {
		return nil, err
	}
	if !initialized {
		return nil, unavailable("Aggro trading is unavailable until its registry is initialized.")
	}
	service := transactions.Service{Provider: s.Provider, Release: s.Config.Public.Release, Network: s.Config.Public.Network}
	hash, err := service.Submit(r.Context(), body)
	if err != nil {
		return nil, transactionError(err)
	}
	return store.Document{"txHash": hash}, nil
}

func (s *Server) validateRegistry(r *http.Request) (any, error) {
	var body transactions.RegistryRequest
	if err := readJSON(r, &body, 300000); err != nil {
		return nil, err
	}
	if body.Witnesses != "" {
		return nil, invalid("Wallet witnesses belong only on the submission endpoint.")
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	service := transactions.Service{Provider: s.Provider, Release: s.Config.Public.Release, Network: s.Config.Public.Network}
	result, err := service.ValidateRegistry(r.Context(), body)
	if err != nil {
		return nil, transactionError(err)
	}
	return result, nil
}
func (s *Server) submitRegistry(r *http.Request) (any, error) {
	var body transactions.RegistryRequest
	if err := readJSON(r, &body, 360000); err != nil {
		return nil, err
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	service := transactions.Service{Provider: s.Provider, Release: s.Config.Public.Release, Network: s.Config.Public.Network}
	hash, err := service.SubmitRegistry(r.Context(), body)
	if err != nil {
		return nil, transactionError(err)
	}
	return store.Document{"txHash": hash}, nil
}
