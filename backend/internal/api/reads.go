package api

import (
	"context"
	"encoding/json"
	"math"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func (s *Server) publicConfig(r *http.Request) (any, error) {
	c := s.Config.Public
	c.Benefits = config.HolderBenefits(c.Network)
	c.TradingAvailable = false
	if s.Config.Activation.MarketIsLive && c.Release != nil {
		if err := cardano.VerifyRelease(c.Release); err != nil {
			return nil, unavailable("Contract release is invalid.")
		}
		if err := s.verify(r.Context()); err != nil {
			return nil, err
		}
		available, err := s.registryInitialized(r.Context())
		if err != nil {
			return nil, err
		}
		c.TradingAvailable = available && s.Authorizer != nil
	}
	return c, nil
}
func (s *Server) collections(r *http.Request) (any, error) {
	q := r.URL.Query()
	after := strings.ToLower(q.Get("after"))
	if after != "" && !cardano.Policy.MatchString(after) {
		return nil, invalid("Invalid collection cursor.")
	}
	if q.Has("sort") || q.Has("q") || q.Has("policy") || q.Has("offset") || q.Has("dir") {
		o, err := browseOptions(q, true)
		if err != nil {
			return nil, err
		}
		return s.DB.BrowseCollections(r.Context(), after, o)
	}
	return s.DB.Collections(r.Context(), boundedInt(q.Get("limit"), 200, 1, 500), after)
}
func (s *Server) collectionBatch(r *http.Request) (any, error) {
	var body struct {
		PolicyIDs []string `json:"policyIds"`
	}
	if err := readJSON(r, &body, 40000); err != nil {
		return nil, err
	}
	if len(body.PolicyIDs) > 240 {
		return nil, invalid("Too many collections.")
	}
	for i, p := range body.PolicyIDs {
		p = strings.ToLower(p)
		if !cardano.Policy.MatchString(p) {
			return nil, invalid("Invalid policy ID.")
		}
		body.PolicyIDs[i] = p
	}
	rows, err := s.DB.CollectionBatch(r.Context(), body.PolicyIDs)
	return store.Document{"collections": rows}, err
}
func (s *Server) assetBatch(r *http.Request) (any, error) {
	var body struct {
		Assets []struct {
			Chain string `json:"chain"`
			Unit  string `json:"unit"`
		} `json:"assets"`
	}
	if err := readJSON(r, &body, 64000); err != nil {
		return nil, err
	}
	if len(body.Assets) > 240 {
		return nil, invalid("Too many assets.")
	}
	units := []string{}
	seen := map[string]bool{}
	for _, ref := range body.Assets {
		u := strings.ToLower(ref.Unit)
		if ref.Chain != "cardano" || !cardano.Unit.MatchString(u) {
			return nil, invalid("Invalid asset reference.")
		}
		if seen[u] {
			continue
		}
		seen[u] = true
		units = append(units, u)
	}
	return s.DB.ResolveAssets(r.Context(), units)
}
func (s *Server) collection(r *http.Request) (any, error) {
	p, err := policy(r)
	if err != nil {
		return nil, err
	}
	row, err := s.DB.Collection(r.Context(), p)
	if err != nil {
		return nil, err
	}
	if row == nil {
		row = store.Document{"policyId": p, "chain": "cardano", "title": "", "description": "", "logo": "", "banner": "", "socials": store.Document{}, "ownerAddress": "", "royaltyBps": 0, "revision": int64(0)}
	} else {
		var rev int64
		if err = s.DB.Pool.QueryRow(r.Context(), `SELECT cms_revision FROM collections WHERE chain='cardano' AND policy_id=$1`, p).Scan(&rev); err != nil {
			return nil, err
		}
		row["revision"] = rev
	}
	if r.URL.Query().Get("ownership") == "live" {
		stake, address, royalty, err := s.liveOwner(r.Context(), p)
		if err != nil {
			return nil, err
		}
		row["ownerStakeKey"] = stake
		row["ownerAddress"] = address
		row["royaltyBps"] = royalty
	}
	delete(row, "catalogWindow")
	return row, nil
}
func (s *Server) desk(r *http.Request) (any, error) {
	p, err := policy(r)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	if q.Has("view") || q.Has("q") || q.Has("sort") || q.Has("venue") || q.Has("traits") || q.Has("dir") {
		o, err := browseOptions(q, false)
		if err != nil {
			return nil, err
		}
		return s.DB.BrowseDesk(r.Context(), p, o)
	}
	return s.DB.Desk(r.Context(), p, boundedInt(q.Get("limit"), 50, 1, 100), boundedInt(q.Get("offset"), 0, 0, 500000))
}
func (s *Server) mintImage(r *http.Request) (any, error) {
	p, err := policy(r)
	if err != nil {
		return nil, err
	}
	image, err := s.DB.LatestMint(r.Context(), p)
	if err != nil {
		return nil, err
	}
	unit, err := s.DB.LatestMintUnit(r.Context(), p)
	if err != nil {
		return nil, err
	}
	out := store.Document{"image": image}
	if unit != "" {
		out["unit"] = unit
	}
	return out, nil
}
func (s *Server) asset(r *http.Request) (any, error) {
	u, err := assetUnit(r)
	if err != nil {
		return nil, err
	}
	page, err := s.DB.AssetPage(r.Context(), u)
	if err != nil {
		return nil, err
	}
	events, err := s.DB.Activity(r.Context(), "", u)
	if err != nil {
		return nil, err
	}
	catalog, _ := page["catalog"].(map[string]any)
	page["story"] = store.AssetStory(events, catalog, u)
	return page, nil
}
func (s *Server) activity(r *http.Request) (any, error) {
	p, u := strings.ToLower(r.URL.Query().Get("policy")), strings.ToLower(r.URL.Query().Get("unit"))
	if p != "" && !cardano.Policy.MatchString(p) || u != "" && !cardano.Unit.MatchString(u) {
		return nil, invalid("Invalid activity filter.")
	}
	return s.DB.Activity(r.Context(), p, u)
}
func (s *Server) activityPage(r *http.Request) (any, error) {
	q := r.URL.Query()
	for _, key := range []string{"chain", "venue", "cursor", "limit"} {
		if len(q[key]) > 1 {
			return nil, invalid("Activity filters must have one value.")
		}
	}
	o := store.ActivityPageOptions{Chain: q.Get("chain"), Venue: q.Get("venue"), Cursor: q.Get("cursor"), Limit: 36}
	if o.Chain != "" && o.Chain != "cardano" && o.Chain != "midnight" {
		return nil, invalid("Invalid activity chain.")
	}
	switch o.Venue {
	case "", "aggro", "jpg-v2", "jpg-v3", "wayup", "flipr", "jamonbread", "crashr", "tokhun", "cnftio", "genesishouse", "tokenriot":
	default:
		return nil, invalid("Invalid activity venue.")
	}
	if q.Has("limit") {
		limit, err := strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 {
			return nil, invalid("Activity page limit must be between 1 and 100.")
		}
		o.Limit = limit
	}
	if store.ValidateActivityCursor(o) != nil {
		return nil, invalid("Invalid activity cursor.")
	}
	return s.DB.ActivityPage(r.Context(), o)
}
func (s *Server) search(r *http.Request) (any, error) {
	if s.searches.Add(1) > 2 {
		s.searches.Add(-1)
		return nil, publicError{429, "Search busy. Try again shortly."}
	}
	defer s.searches.Add(-1)
	return s.DB.Search(r.Context(), r.URL.Query().Get("q"))
}
func (s *Server) owner(r *http.Request) (any, error) {
	u, err := assetUnit(r)
	if err != nil {
		return nil, err
	}
	// Kupo supplies only exact outref candidates; the broker authenticates their
	// current unit/address/datum at one fresh acquired Ogmios ledger point.
	rows, err := s.Provider.OwnerSnapshot(r.Context(), u)
	if err != nil {
		return nil, err
	}
	best := new(big.Int)
	address := ""
	var venues []indexer.Venue
	json.Unmarshal(registry.Venues, &venues)
	if s.Engine != nil {
		venues = s.Engine.Watch()
	}
	for _, row := range rows {
		qty := row.Quantity(u)
		if qty.Cmp(best) <= 0 {
			continue
		}
		holder := ""
		if _, e := cardano.Address(row.Address, s.Config.Public.Network, true); e == nil {
			holder = row.Address
		} else {
			for _, v := range venues {
				if v.Address == row.Address {
					if row.Datum == nil && row.DatumHash != "" {
						row.Datum, err = s.Provider.Datum(r.Context(), row.DatumHash)
						if err != nil {
							return nil, err
						}
					}
					l, _, e := cardano.DecodeMarket(v.Venue, row, s.Config.Public.Network, s.Config.Public.Release)
					if e == nil {
						holder = store.String(l, "seller")
					}
					break
				}
			}
		}
		if holder != "" {
			best = qty
			address = holder
		}
	}
	if address == "" {
		return store.Document{"address": nil, "stakeAddress": nil}, nil
	}
	var stake any
	if v := cardano.Stake(address); v != "" {
		stake = v
	}
	return store.Document{"address": address, "stakeAddress": stake}, nil
}
func (s *Server) holdings(r *http.Request) (any, error) {
	if err := chain(r); err != nil {
		return nil, err
	}
	address := r.URL.Query().Get("address")
	stakeLookup := strings.HasPrefix(address, "stake") && cardano.Stake(address) == address
	var paymentAddresses []string
	if stakeLookup {
		if a, err := cardano.Address(address, s.Config.Public.Network, false); err != nil || a.Type() != common.AddressTypeNoneKey {
			return nil, invalid("Invalid key stake address or network.")
		}
	} else {
		var err error
		paymentAddresses, _, err = walletListingAddresses([]string{address}, s.Config.Public.Network)
		if err != nil {
			return nil, err
		}
	}
	if err := s.verify(r.Context()); err != nil {
		return nil, err
	}
	var rows []cardano.UTxO
	var err error
	if stakeLookup {
		rows, err = s.Provider.RawUTxOs(r.Context(), address, "")
	} else {
		// Exact payment address plus its same-key enterprise projection. This
		// public lookup never fabricates a stake key or grants signing control.
		rows, err = s.Provider.ResolveAddresses(r.Context(), paymentAddresses)
	}
	if err != nil {
		return nil, err
	}
	if len(rows) > 5000 {
		return nil, invalid("Wallet lookup exceeds its safe limit.")
	}
	enterprises := map[string]bool{}
	for _, u := range rows {
		if _, err := cardano.Address(u.Address, s.Config.Public.Network, true); err == nil {
			if e := cardano.Enterprise(u.Address); e != "" {
				enterprises[e] = true
			}
		}
	}
	if len(enterprises) > 200 {
		return nil, invalid("Wallet address lookup exceeds its safe limit.")
	}
	if stakeLookup && len(enterprises) > 0 {
		addresses := []string{}
		for e := range enterprises {
			addresses = append(addresses, e)
		}
		extra, err := s.Provider.ResolveAddresses(r.Context(), addresses)
		if err != nil {
			return nil, err
		}
		rows = append(rows, extra...)
		if len(rows) > 50000 {
			return nil, invalid("Wallet lookup exceeds its safe limit.")
		}
	}
	units := map[string]*big.Int{}
	addresses := []string{}
	seen, addrSeen := map[string]bool{}, map[string]bool{}
	for _, u := range rows {
		if seen[u.Ref.String()] {
			continue
		}
		seen[u.Ref.String()] = true
		if _, err := cardano.Address(u.Address, s.Config.Public.Network, true); err != nil {
			continue
		}
		if !addrSeen[u.Address] {
			addresses = append(addresses, u.Address)
			addrSeen[u.Address] = true
		}
		for _, a := range u.Assets {
			if units[a.Unit] == nil {
				units[a.Unit] = new(big.Int)
			}
			n, _ := new(big.Int).SetString(a.Quantity, 10)
			if n == nil {
				return nil, unavailable("Invalid wallet quantity.")
			}
			units[a.Unit].Add(units[a.Unit], n)
		}
	}
	assets := []store.Document{}
	for u, n := range units {
		if n.String() == "1" && !strings.HasPrefix(u[56:], "000643b0") && !strings.HasPrefix(u[56:], "0014df10") && !strings.HasPrefix(u[56:], "001bc280") {
			assets = append(assets, store.Document{"unit": u, "policyId": u[:56], "assetName": u[56:], "quantity": n.String(), "name": cardano.DisplayName(u[56:], u[:8])})
		}
	}
	var stakeAddress any
	if stakeLookup {
		stakeAddress = address
	}
	return store.Document{"assets": assets, "addresses": addresses, "stakeAddress": stakeAddress}, nil
}
func (s *Server) walletListings(r *http.Request) (any, error) {
	if err := chain(r); err != nil {
		return nil, err
	}
	a := r.URL.Query().Get("address")
	if _, err := cardano.Address(a, s.Config.Public.Network, false); err != nil {
		return nil, invalid("Invalid wallet address.")
	}
	addresses, keys, err := walletListingAddresses(r.URL.Query()["paymentAddresses"], s.Config.Public.Network)
	if err != nil {
		return nil, err
	}
	return s.DB.WalletListings(r.Context(), a, cardano.Stake(a), addresses, keys)
}
func (s *Server) rate(r *http.Request) (any, error) {
	valid := func(n float64) bool { return n > 0 && n <= 1000 && !math.IsNaN(n) && !math.IsInf(n, 0) }
	if override := s.Config.ADAUSDOverride; override != "" {
		n, err := strconv.ParseFloat(override, 64)
		if err != nil || !valid(n) {
			return nil, unavailable("ADA rate unavailable.")
		}
		return store.Document{"usdPerAda": n}, nil
	}
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	if time.Since(s.rateUpdated) < 120*time.Second && valid(s.rateValue) {
		return store.Document{"usdPerAda": s.rateValue}, nil
	}
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var gecko struct {
		Cardano struct {
			USD float64 `json:"usd"`
		} `json:"cardano"`
	}
	geckoCtx, stopGecko := context.WithTimeout(ctx, 4*time.Second)
	err := s.Provider.Request(geckoCtx, "GET", "https://api.coingecko.com/api/v3/simple/price?ids=cardano&vs_currencies=usd", "", nil, &gecko, 10000)
	stopGecko()
	rate := gecko.Cardano.USD
	if err != nil || !valid(rate) {
		var coinbase struct {
			Data struct {
				Rates map[string]string `json:"rates"`
			} `json:"data"`
		}
		err = s.Provider.Request(ctx, "GET", "https://api.coinbase.com/v2/exchange-rates?currency=ADA", "", nil, &coinbase, 10000)
		if err != nil {
			return nil, unavailable("ADA rate unavailable.")
		}
		rate, err = strconv.ParseFloat(coinbase.Data.Rates["USD"], 64)
		if err != nil || !valid(rate) {
			return nil, unavailable("ADA rate unavailable.")
		}
	}
	s.rateValue = rate
	s.rateUpdated = time.Now()
	return store.Document{"usdPerAda": rate}, nil
}
