package api

import (
	"context"
	"encoding/json"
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
	if q.Has("view") || q.Has("q") || q.Has("sort") || q.Has("venue") || q.Has("traits") || q.Has("dir") || q.Has("cursor") {
		o, err := browseOptions(q, false)
		if err != nil {
			return nil, err
		}
		if store.ValidateDeskCursor(p, o) != nil {
			return nil, invalid("Invalid desk cursor.")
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
	image, unit, err := s.DB.StoredLatestMint(r.Context(), p)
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
	case "", "aggro", "jpg-v2", "jpg-v3", "wayup", "flipr", "jamonbread", "crashr", "tokhun", "cnftio", "genesishouse", "tokenriot", "spacebudz":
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

const (
	concurrentSearches = 2
	searchTurnWait     = 8 * time.Second
)

// searchTurn admits one search or feed read: at most concurrentSearches run at
// once, so this work cannot occupy the API's whole database pool. A read waits
// up to searchTurnWait for a turn instead of being refused (#373).
func (s *Server) searchTurn(ctx context.Context, busy string) (func(), error) {
	s.searchOnce.Do(func() { s.searchSlots = make(chan struct{}, concurrentSearches) })
	limit := searchTurnWait
	if s.searchWait > 0 {
		limit = s.searchWait
	}
	wait := time.NewTimer(limit)
	defer wait.Stop()
	select {
	case s.searchSlots <- struct{}{}:
		return func() { <-s.searchSlots }, nil
	case <-wait.C:
		return nil, publicError{503, busy}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// searchesInUse reports admitted search and feed reads.
func (s *Server) searchesInUse() int {
	s.searchOnce.Do(func() { s.searchSlots = make(chan struct{}, concurrentSearches) })
	return len(s.searchSlots)
}

func (s *Server) search(r *http.Request) (any, error) {
	// The read cache coalesces identical queries before this admission.
	release, err := s.searchTurn(r.Context(), "Search busy. Try again shortly.")
	if err != nil {
		return nil, err
	}
	defer release()
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind != "" && kind != "collection" && kind != "asset" {
		return nil, invalid("Search kind must be collection or asset.")
	}
	// An asset page costs about offset+limit heap fetches (no sort), so depth is
	// bounded: 40 pages of 24.
	limit, offset := boundedInt(q.Get("limit"), 12, 1, 50), boundedInt(q.Get("offset"), 0, 0, 960)
	rows, partial, err := s.DB.SearchPage(r.Context(), q.Get("q"), kind, limit, offset)
	if err != nil || !partial {
		return rows, err
	}
	// The body stays the plain hit array. Clients that know the header can tell a
	// timed-out asset search from one with no matches.
	return headed{value: rows, header: http.Header{"X-Search-Partial": {"assets"}}}, nil
}

// lookupOwner reads the asset's current holder at one fresh ledger point.
func (s *Server) lookupOwner(ctx context.Context, u string) (store.Document, error) {
	// Kupo supplies only exact outref candidates; the broker authenticates their
	// current unit/address/datum at one fresh acquired Ogmios ledger point.
	rows, err := s.Provider.OwnerSnapshot(ctx, u)
	if err != nil {
		return nil, err
	}
	best := new(big.Int)
	address := ""
	var venues []indexer.Venue
	json.Unmarshal(registry.Venues, &venues)
	if s.Engine != nil {
		// A stale gated flag only omits gated venues; never fail the read on it.
		_ = s.Engine.RefreshWatchActivation(ctx)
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
					holder, err = s.venueSeller(ctx, v, row, u)
					if err != nil {
						return nil, err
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

// venueSeller is the seller of an asset held at a venue script output. When
// the output's datum is a hash whose preimage no provider serves yet, the
// seller our indexer recorded for that exact outref answers instead (#373).
func (s *Server) venueSeller(ctx context.Context, v indexer.Venue, row cardano.UTxO, u string) (string, error) {
	if row.Datum == nil && row.DatumHash != "" {
		datum, err := s.Provider.Datum(ctx, row.DatumHash)
		if err != nil {
			seller, indexed := s.indexedSeller(ctx, u, row.Ref)
			if indexed {
				return seller, nil
			}
			return "", err
		}
		row.Datum = datum
	}
	l, _, e := cardano.DecodeMarket(v.Venue, row, s.Config.Public.Network, s.Config.Public.Release)
	if e != nil {
		return "", nil
	}
	return store.String(l, "seller"), nil
}

func (s *Server) indexedSeller(ctx context.Context, u string, ref cardano.Ref) (string, bool) {
	if s.DB == nil {
		return "", false
	}
	seller, err := s.DB.ListingSellerAt(ctx, u, ref.TxHash, ref.Index)
	return seller, err == nil && seller != ""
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
