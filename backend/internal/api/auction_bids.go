package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func cnftAuctionRef(document store.Document) (cardano.Ref, error) {
	var r cardano.Ref
	if json.Unmarshal(store.JSON(document["utxo"]), &r) != nil || !cardano.Hash.MatchString(r.TxHash) || r.Index > 65535 {
		return r, errors.New("invalid auction output reference")
	}
	return r, nil
}
func (s *Server) auctionOriginalSources(ctx context.Context, rows []cardano.UTxO) ([]cardano.UTxO, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	out := append([]cardano.UTxO(nil), rows...)
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var once sync.Once
	var failure error
	for i := range out {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if out[i].DatumType != "hash" || out[i].DatumHash == "" {
				return
			}
			if out[i].Datum == nil {
				raw, e := s.Provider.Datum(ctx, out[i].DatumHash)
				if e != nil {
					once.Do(func() { failure = e; cancel() })
					return
				}
				out[i].Datum = raw
			}
		}(i)
	}
	wg.Wait()
	if failure == nil && ctx.Err() != nil {
		failure = ctx.Err()
	}
	return out, failure
}
func qualifiedCNFTAuctionBids(auction *cardano.CNFTAuctionDatum, rows []cardano.UTxO, network string) []store.Document {
	result := []store.Document{}
	for _, u := range rows {
		b, e := cardano.ParseCNFTBoundAuctionBid(u, network)
		if e != nil || cardano.QualifyCNFTAuctionBid(auction, b) != nil {
			continue
		}
		_, d, handled, e := cardano.CNFTAuctionDocuments(u, network)
		if e == nil && handled && d != nil {
			result = append(result, d)
		}
	}
	return result
}
func (s *Server) auctionBids(r *http.Request) (any, error) {
	if s.Config.Public.Network != "mainnet" || s.Provider == nil {
		return nil, unavailable("Auction discovery is unavailable on this network.")
	}
	id := r.PathValue("id")
	if len(id) > 160 || !strings.HasPrefix(id, "cnft-v3-auction:") {
		return nil, invalid("Invalid auction identity.")
	}
	indexed, e := s.DB.AuctionListing(r.Context(), id)
	if e != nil {
		return nil, e
	}
	if indexed == nil {
		return nil, publicError{404, "Auction is no longer listed."}
	}
	ref, e := cnftAuctionRef(indexed)
	if e != nil {
		return nil, invalid("Invalid indexed auction source.")
	}
	canonical, e := cardano.CanonicalMarketOrderID("cnft-v3-auction", ref)
	if e != nil || canonical != id {
		return nil, invalid("Auction identity differs from source.")
	}
	source, e := s.Provider.Resolve(r.Context(), []cardano.Ref{ref})
	if e != nil {
		return nil, e
	}
	if len(source) != 1 || source[0].Ref != ref {
		return nil, publicError{404, "Auction source is already spent."}
	}
	source, e = s.auctionOriginalSources(r.Context(), source)
	if e != nil {
		return nil, e
	}
	_, _, handled, e := cardano.CNFTAuctionDocuments(source[0], "mainnet")
	if e != nil || !handled {
		return nil, invalid("Auction source does not authenticate its complete advertised Value.")
	}
	auction, e := cardano.ParseCNFTAuction(source[0], "mainnet")
	if e != nil {
		return nil, invalid("Auction source does not authenticate its advertised state.")
	}
	_, members := cardano.CNFTValueAssets(auction.Value)
	if len(members) == 0 {
		return nil, invalid("Auction has no indexed native target.")
	}
	candidates, next, more, e := s.DB.AuctionBidCandidates(r.Context(), members[0].Unit, cardano.CNFTAuctionHash, cardano.CNFTBidPolicy, r.URL.Query().Get("cursor"))
	if e != nil {
		if errors.Is(e, store.ErrAuctionBidCursor) {
			return nil, invalid("Invalid auction bid page.")
		}
		return nil, e
	}
	refs := []cardano.Ref{}
	for _, d := range candidates {
		ref, e := cnftAuctionRef(d)
		if e != nil {
			return nil, invalid("Invalid indexed auction bid.")
		}
		refs = append(refs, ref)
	}
	result := store.Document{"bids": []store.Document{}, "hasMore": more}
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
	ordered := []cardano.UTxO{}
	for _, ref := range refs {
		if u, ok := byRef[ref]; ok {
			ordered = append(ordered, u)
		}
	}
	result["bids"] = qualifiedCNFTAuctionBids(auction, ordered, "mainnet")
	return result, nil
}
