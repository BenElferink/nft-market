package api

import (
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"net/http"
)

func (s *Server) walletOffers(r *http.Request) (any, error) {
	if err := chain(r); err != nil {
		return nil, err
	}
	address := r.URL.Query().Get("address")
	if _, err := cardano.Address(address, s.Config.Public.Network, false); err != nil {
		return nil, invalid("Invalid wallet address.")
	}
	addresses, keys, err := walletListingAddresses(r.URL.Query()["paymentAddresses"], s.Config.Public.Network)
	if err != nil {
		return nil, err
	}
	return s.DB.WalletOffers(r.Context(), address, addresses, keys)
}
