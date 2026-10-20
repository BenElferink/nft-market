package indexer

import (
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func legacyJPGFee(price, perMille *big.Int) *big.Int {
	// Ledger amounts must meet rational fee minima, so round upward exactly.
	fee := legacyJPGFeeNumerator(price, perMille)
	return fee.Add(fee, big.NewInt(999)).Quo(fee, big.NewInt(1000))
}

func legacyJPGFeeNumerator(price, perMille *big.Int) *big.Int {
	fee := new(big.Int).Mul(price, perMille)
	if fee.Cmp(big.NewInt(1000000000)) < 0 {
		fee.SetInt64(1000000000)
	}
	return fee
}

func (e *Engine) legacyJPGSaleEvidence(m provider.Match, input cardano.UTxO, branch uint64, fieldCount int, produced []provider.Match) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || fieldCount != 0 || m.Spent == nil || !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
		return none
	}
	pinned := false
	for _, venue := range e.Venues {
		if venue.Venue == "jpg-v2" && venue.Address == cardano.LegacyJPGAddress {
			pinned = true
		}
	}
	if !pinned {
		return none
	}
	network := e.Provider.Config.Public.Network
	sale, err := cardano.DecodeLegacyJPGSale(input, network)
	if err != nil {
		return none
	}
	market := legacyJPGFee(sale.Price, big.NewInt(20))
	royalty := new(big.Int)
	royaltyNumerator := new(big.Int)
	if sale.RoyaltyPerMille.Sign() > 0 {
		royalty = legacyJPGFee(sale.Price, sale.RoyaltyPerMille)
		royaltyNumerator = legacyJPGFeeNumerator(sale.Price, sale.RoyaltyPerMille)
	}
	// The deployed validator subtracts a minimum royalty even when its rate is
	// zero. Do not let that unused allowance fabricate a partially paid sale.
	// Round the seller's rational minimum independently. Subtracting already
	// rounded fees would permit less than the validator's seller requirement.
	seller := new(big.Int).Mul(sale.Price, big.NewInt(1000))
	seller.Sub(seller, legacyJPGFeeNumerator(sale.Price, big.NewInt(20))).Sub(seller, royaltyNumerator)
	if seller.Sign() < 0 {
		return none
	}
	seller.Add(seller, big.NewInt(999)).Quo(seller, big.NewInt(1000))
	required := map[string]*big.Int{}
	for _, role := range []struct {
		key    string
		amount *big.Int
	}{{sale.Seller, seller}, {cardano.LegacyJPGMarketplaceKey, market}, {sale.Royalty, royalty}} {
		address, _ := cardano.FromKeys(role.key, "", network)
		if required[address] == nil {
			required[address] = new(big.Int)
		}
		required[address].Add(required[address], role.amount)
	}
	paid := map[string]*big.Int{}
	seen := map[cardano.Ref]bool{}
	unit := sale.Policy + sale.AssetName
	sellerAddress, _ := cardano.FromKeys(sale.Seller, "", network)
	moved := false
	for _, row := range produced {
		out := row.UTxO()
		if out.Ref.TxHash != m.Spent.TxHash || seen[out.Ref] {
			return none
		}
		seen[out.Ref] = true
		address := ""
		if _, err := cardano.Address(out.Address, network, true); err == nil {
			address = cardano.Enterprise(out.Address)
		}
		if qty := out.Quantity(unit); qty.Sign() != 0 {
			if qty.Cmp(big.NewInt(1)) != 0 || moved || address == "" || address == sellerAddress {
				return none
			}
			moved = true
		}
		if required[address] != nil {
			if paid[address] == nil {
				paid[address] = new(big.Int)
			}
			paid[address].Add(paid[address], coins(out))
		}
	}
	if !moved {
		return none
	}
	for address, amount := range required {
		if amount.Sign() > 0 && (paid[address] == nil || paid[address].Cmp(amount) < 0) {
			return none
		}
	}
	return SpendEvidence{Action: "buy", Unit: unit}
}
