package indexer

import (
	"context"
	"encoding/hex"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// Only confirmed branch and settlement evidence may populate sales/volume.
// Historical provider rows without a redeemer still reconcile the book.
type SpendEvidence struct {
	Action string
	Unit   string
}

func (e *Engine) spendEvidence(ctx context.Context, m provider.Match, venue string, produced []provider.Match) (SpendEvidence, error) {
	none := SpendEvidence{}
	if m.Spent == nil || m.Spent.Redeemer == "" {
		return none, nil
	}
	data, err := cardano.Datum(m.Spent.Redeemer)
	if err != nil {
		return none, nil
	}
	branch, fields, ok := cardano.Constr(data)
	if !ok {
		return none, nil
	}
	u := m.UTxO()
	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, err = e.historyDatum(ctx, u.DatumHash)
		if err != nil {
			return none, err
		}
	}
	if venue != "aggro" {
		return e.externalSaleEvidence(m, venue, u, branch, len(fields), produced), nil
	}
	release := e.Provider.Config.Public.Release
	if release == nil || release.Network != e.Provider.Config.Public.Network {
		return none, nil
	}
	if err = cardano.VerifyRelease(release); err != nil {
		return none, err
	}
	if branch != 2 || (m.Address != release.Scripts["ask"].Address && m.Address != release.Scripts["bid"].Address) {
		return none, nil
	}
	tagged := map[int64]cardano.UTxO{}
	royaltyCount := 0
	var service cardano.UTxO
	hasService := false
	for _, row := range produced {
		out := row.UTxO()
		if out.DatumType != "inline" {
			continue
		}
		if out.Datum == nil && out.DatumHash != "" {
			out.Datum, err = e.historyDatum(ctx, out.DatumHash)
			if err != nil {
				return none, err
			}
		}
		raw, datumErr := cardano.Datum(out.Datum)
		if datumErr == nil {
			constructor, markerFields, isConstructor := cardano.Constr(raw)
			if isConstructor && constructor == 2 && len(markerFields) == 0 {
				if hasService {
					return none, nil
				}
				service, hasService = out, true
				continue
			}
		}
		tag, err := cardano.DecodePayTag(out.Datum)
		if err != nil || tag.Ref != u.Ref {
			continue
		}
		paymentRole := int64(0)
		if m.Address == release.Scripts["bid"].Address {
			paymentRole = 4
		}
		if tag.Role != paymentRole && tag.Role != 1 && tag.Role != 3 {
			continue
		}
		if tag.Role == 1 {
			royaltyCount++
			if royaltyCount > 1 {
				continue
			}
		}
		if _, duplicate := tagged[tag.Role]; duplicate {
			return none, nil
		}
		tagged[tag.Role] = out
	}
	nft, hasNFT := tagged[3]
	if !hasNFT {
		return none, nil
	}
	// Successful execution of the pinned holder-v1 spending script authenticates
	// its zero/one waiver on chain. Legacy scripts still require their 2 ADA floor.
	minimum := int64(2000000)
	if release.ServiceFeeVersion == "holder-v1" && cardano.Policy.MatchString(release.FeeAuthorizationKeyHash) {
		minimum = 1000000
	} else if !hasService {
		return none, nil
	}
	if hasService && (cardano.Enterprise(service.Address) == "" || cardano.Enterprise(service.Address) != cardano.Enterprise(release.ServiceAddress) || coins(service).Cmp(big.NewInt(minimum)) < 0) {
		return none, nil
	}
	if m.Address == release.Scripts["ask"].Address {
		ask, err := cardano.DecodeAsk(u.Datum)
		if err != nil || len(fields) != 2 {
			return none, nil
		}
		key, ok := fields[0].([]byte)
		if !ok || len(key) != 28 {
			return none, nil
		}
		stake := ""
		option, values, ok := cardano.Constr(fields[1])
		if !ok || (option != 0 && option != 1) || (option == 1 && len(values) != 0) || (option == 0 && len(values) != 1) {
			return none, nil
		}
		if option == 0 {
			b, ok := values[0].([]byte)
			if !ok || len(b) != 28 {
				return none, nil
			}
			stake = hex.EncodeToString(b)
		}
		buyer, err := cardano.FromKeys(hex.EncodeToString(key), stake, release.Network)
		if err != nil {
			return none, nil
		}
		seller, _ := cardano.FromKeys(ask.Seller, ask.Stake, release.Network)
		paid, hasPaid := tagged[0]
		unit := ask.Policy + ask.Name
		// The confirmed Buy branch enforces the historical royalty record and
		// split. Check observable tagged minima without consulting today's
		// registry, whose owner/BPS may have changed since this transaction.
		minimum := new(big.Int).Add(ask.Price, coins(u))
		total := new(big.Int).Add(coins(paid), coins(tagged[1]))
		if !hasPaid || paid.Address != seller || nft.Address != buyer || u.Quantity(unit).Sign() <= 0 || nft.Quantity(unit).Cmp(u.Quantity(unit)) != 0 || coins(paid).Cmp(coins(u)) <= 0 || total.Cmp(minimum) < 0 || (coins(paid).Cmp(minimum) < 0 && royaltyCount > 1) {
			return none, nil
		}
		return SpendEvidence{Action: "buy", Unit: unit}, nil
	}
	bid, err := cardano.DecodeBid(u.Datum)
	if err != nil || len(fields) != 0 {
		return none, nil
	}
	buyer, _ := cardano.FromKeys(bid.Offeror, bid.Stake, release.Network)
	owner, hasOwner := tagged[4]
	if _, err = cardano.Address(owner.Address, release.Network, true); err != nil || !hasOwner || nft.Address != buyer || coins(owner).Sign() <= 0 || new(big.Int).Add(coins(owner), coins(tagged[1])).Cmp(bid.Amount) < 0 || (coins(owner).Cmp(bid.Amount) < 0 && royaltyCount > 1) {
		return none, nil
	}
	unit := ""
	for _, asset := range nft.Assets {
		if asset.Quantity != "1" || len(asset.Unit) < 56 || asset.Unit[:56] != bid.Policy || (bid.Kind == "asset" && asset.Unit != bid.Policy+bid.Name) {
			continue
		}
		if unit != "" {
			return none, nil
		}
		unit = asset.Unit
	}
	if unit == "" {
		return none, nil
	}
	return SpendEvidence{Action: "accept", Unit: unit}, nil
}

func coins(u cardano.UTxO) *big.Int {
	n, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !ok || n.Sign() < 0 {
		return new(big.Int)
	}
	return n
}

func (e *Engine) externalSaleEvidence(m provider.Match, venue string, input cardano.UTxO, branch uint64, fieldCount int, produced []provider.Match) SpendEvidence {
	if m.Address == cardano.LegacyJPGAddress {
		if venue != "jpg-v2" {
			return SpendEvidence{}
		}
		return e.legacyJPGSaleEvidence(m, input, branch, fieldCount, produced)
	}
	// These pinned venue interfaces distinguish InstantBuy (Constr 1)
	// from Cancel (Constr 0). Shared/unknown redeemers remain unverified.
	supported := map[string]bool{"flipr": true, "jpg-v2": true, "jpg-v3": true, "wayup": true, "crashr": true, "jamonbread": true, "genesishouse": true, "tokenriot": true}
	if !supported[venue] || branch != 1 || fieldCount != 0 {
		return SpendEvidence{}
	}
	pinned := false
	for _, v := range e.Venues {
		if v.Venue == venue && v.Address == m.Address {
			pinned = true
		}
	}
	if !pinned {
		return SpendEvidence{}
	}
	listing, _, err := cardano.DecodeMarket(venue, input, e.Provider.Config.Public.Network, e.Provider.Config.Public.Release)
	if err != nil || listing == nil {
		return SpendEvidence{}
	}
	unit := listingUnit(listing)
	price, ok := new(big.Int).SetString(store.String(listing, "priceLovelace"), 10)
	if !ok || price.Sign() <= 0 {
		return SpendEvidence{}
	}
	paid := new(big.Int)
	moved := false
	for _, row := range produced {
		out := row.UTxO()
		if SameWallet(out.Address, store.String(listing, "seller")) {
			paid.Add(paid, coins(out))
		}
		if out.Quantity(unit).Cmp(input.Quantity(unit)) == 0 && input.Quantity(unit).Sign() > 0 && !SameWallet(out.Address, store.String(listing, "seller")) {
			if _, err := cardano.Address(out.Address, e.Provider.Config.Public.Network, true); err == nil {
				moved = true
			}
		}
	}
	if !moved || paid.Cmp(price) < 0 {
		return SpendEvidence{}
	}
	return SpendEvidence{Action: "buy", Unit: unit}
}
