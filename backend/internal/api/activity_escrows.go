package api

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math/big"
	"net/http"
	"strings"
)

func (s *Server) activityEscrows(r *http.Request) (any, error) {
	if s.Config.Public.Network != "mainnet" || s.Provider == nil {
		return nil, unavailable("Activity redemption discovery is unavailable on this network.")
	}
	id := r.PathValue("id")
	if len(id) > 160 || !strings.HasPrefix(id, "cnft-v3-exchanger:") {
		return nil, invalid("Invalid Activity escrow identity.")
	}
	indexed, e := s.DB.ActivityEscrow(r.Context(), id)
	if e != nil {
		return nil, e
	}
	if indexed == nil {
		return nil, publicError{404, "Activity escrow is no longer indexed."}
	}
	ref, e := cnftAuctionRef(indexed)
	if e != nil {
		return nil, invalid("Invalid indexed Activity source.")
	}
	canonical, e := cardano.CanonicalMarketOrderID("cnft-v3-exchanger", ref)
	if e != nil || canonical != id {
		return nil, invalid("Activity escrow identity differs from source.")
	}
	seed, e := s.Provider.Resolve(r.Context(), []cardano.Ref{ref})
	if e != nil {
		return nil, e
	}
	if len(seed) != 1 || seed[0].Ref != ref {
		return nil, publicError{404, "Activity escrow source is spent."}
	}
	seed, e = s.auctionOriginalSources(r.Context(), seed)
	if e != nil {
		return nil, e
	}
	if _, e = cardano.CNFTExchangeEscrowDocument(seed[0]); e != nil {
		return nil, invalid("Activity source does not authenticate its owner and original value.")
	}
	return s.activityEscrowInventory(r, &seed[0])
}
func (s *Server) marketActivityEscrows(r *http.Request) (any, error) {
	return s.activityEscrowInventory(r, nil)
}
func (s *Server) activityEscrowInventory(r *http.Request, seed *cardano.UTxO) (any, error) {
	if s.Config.Public.Network != "mainnet" || s.Provider == nil {
		return nil, unavailable("Activity redemption discovery is unavailable on this network.")
	}
	singleton, e := s.Provider.ByUnit(r.Context(), cardano.CNFTCounterUnit)
	if e != nil {
		return nil, e
	}
	if len(singleton) != 1 || singleton[0].Quantity(cardano.CNFTCounterUnit).Cmp(big.NewInt(1)) != 0 {
		return nil, unavailable("The current Activity counter singleton is unavailable.")
	}
	counter, e := s.Provider.Resolve(r.Context(), []cardano.Ref{singleton[0].Ref})
	if e != nil {
		return nil, e
	}
	if len(counter) != 1 || counter[0].Ref != singleton[0].Ref {
		return nil, unavailable("The Activity counter was spent. Reload current escrows.")
	}
	counter, e = s.auctionOriginalSources(r.Context(), counter)
	if e != nil {
		return nil, e
	}
	state, e := cardano.CNFTExchangeCounterState(counter[0], nil)
	if e != nil {
		return nil, invalid("Current Activity counter does not authenticate its configured program and value.")
	}
	if seed != nil && seed.Quantity(state.ActivityUnit).Sign() <= 0 {
		return nil, invalid("Activity source does not match the current counter policy.")
	}
	candidates, next, more, e := s.DB.ActivityEscrowCandidates(r.Context(), r.URL.Query().Get("cursor"))
	if e != nil {
		if errors.Is(e, store.ErrActivityEscrowCursor) {
			return nil, invalid("Invalid Activity escrow page.")
		}
		return nil, e
	}
	refs := []cardano.Ref{}
	for _, d := range candidates {
		ref, e := cnftAuctionRef(d)
		if e != nil {
			return nil, invalid("Invalid indexed Activity escrow.")
		}
		canonical, e := cardano.CanonicalMarketOrderID("cnft-v3-exchanger", ref)
		if e != nil || canonical != store.String(d, "id") {
			return nil, invalid("Indexed Activity escrow identity differs from source.")
		}
		refs = append(refs, ref)
	}
	result := store.Document{"escrows": []store.Document{}, "counter": state, "hasMore": more}
	if next != "" {
		result["nextCursor"] = next
	}
	if len(refs) == 0 {
		return result, nil
	}
	live, e := s.Provider.Resolve(r.Context(), refs)
	if e != nil {
		return nil, e
	}
	live, e = s.auctionOriginalSources(r.Context(), live)
	if e != nil {
		return nil, e
	}
	byRef := map[cardano.Ref]cardano.UTxO{}
	for _, u := range live {
		byRef[u.Ref] = u
	}
	qualified := []store.Document{}
	for _, ref := range refs {
		u, ok := byRef[ref]
		if !ok {
			continue
		}
		actor, _ := cardano.FromKeys(cardano.CNFTExchangerEmergencyKey, "", "mainnet")
		if _, e = cardano.PlanCNFTExchange(counter[0], []cardano.UTxO{u}, "mainnet", actor); e != nil {
			continue
		}
		d, e := cardano.CNFTExchangeEscrowDocument(u)
		if e == nil {
			qualified = append(qualified, d)
		}
	}
	result["escrows"] = qualified
	return result, nil
}
