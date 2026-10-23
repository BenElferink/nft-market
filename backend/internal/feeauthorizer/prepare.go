package feeauthorizer

import (
	"github.com/benelferink/nft-market/backend/internal/transactions"
	"net/http"
)

func (s *Server) prepareTransaction(r *http.Request) (any, error) {
	var body transactions.PrepareRequest
	if err := readJSON(r, &body, 300000); err != nil {
		return nil, err
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	result, err := s.transactionService().Prepare(r.Context(), body)
	if err != nil {
		return nil, transactionError(err)
	}
	return result, nil
}
