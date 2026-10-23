package transactions

import (
	"errors"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func composableValueBuild(b *Build) bool {
	if b == nil || b.Action != "buy" && b.Action != "unlist" || len(b.Listings) < 2 {
		return false
	}
	for _, listing := range b.Listings {
		if listing.MarketOrder != nil && (listing.MarketProfile == "jpg-v3-ask" || listing.MarketProfile == "wayup-ask") {
			return true
		}
	}
	return false
}

// Every script input in a complete-basket composition must be an exact source
// declared by this operation. Its own iteration independently authenticates
// datum, complete Value, action, delivery and payouts. Ordinary co-funding stays
// within connected-wallet authority; a listed outref is never just funding.
func (c *check) composableValueInputs(source cardano.UTxO) error {
	b := c.r.Intent.Build
	if b == nil || b.Action != "buy" && b.Action != "unlist" || c.s.Release == nil || c.s.Release.ServiceFeeVersion != "holder-v1" || b.Action == "buy" && (c.s.Loyalty == nil || c.r.FeeQuoteID == "" || c.serviceAmount == nil) || c.legacySettlement != nil || c.cnftSettlement != nil || len(b.SelectedPayments) > 0 || len(b.SelectedReceives) > 0 && len(b.Listings) > 1 || c.tx.Ledger.AssetMint() != nil {
		return errors.New("complete ADA basket composition requires its declared source orders without mint or selections")
	}
	if err := listingComposition(b.Listings, b.Action); err != nil {
		return err
	}
	declared := map[cardano.Ref]Listing{}
	for _, listing := range b.Listings {
		if _, duplicate := declared[listing.UTxO]; duplicate {
			return errors.New("duplicate complete-basket source")
		}
		declared[listing.UTxO] = listing
	}
	for _, in := range c.inputs {
		if listing, ok := declared[in.Ref]; ok {
			if listing.Venue == "aggro" {
				if in.Address != c.s.Release.Scripts["ask"].Address {
					return errors.New("composed Aggro source deployment differs")
				}
				continue
			}
			profile, err := cardano.MarketProfileForAddress(in.Address, c.s.Network)
			if err != nil || profile.ID != listing.MarketProfile || profile.Venue != listing.Venue || profile.ID != "jpg-v3-ask" && profile.ID != "wayup-ask" {
				return errors.New("undeclared or incompatible complete-basket script")
			}
			continue
		}
		key, err := paymentKey(in.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || in.DatumType == "inline" || in.DatumHash != "" || in.Datum != nil && in.Datum != "" || in.ReferenceScript != nil {
			return errors.New("composed funding must be ordinary connected-wallet Value")
		}
	}
	if _, declared := declared[source.Ref]; !declared {
		return errors.New("complete-basket source is not declared")
	}
	return nil
}

// This is the same economic presentation as the dedicated Wayup Value plan.
// It excludes source ADA and current minimum funding from the order price.
func composableVenuePresentation(action, wallet string, p *foreignPlan) []Payout {
	rows := []Payout{}
	if action == "unlist" {
		out := p.Outputs[0]
		rows = append(rows, Payout{Address: out.Address, Lovelace: out.Coins.String(), Assets: payoutAssetRows(out.Assets), Label: "Returned to you", Side: "info"})
		extra := new(big.Int).Sub(out.Coins, mustAmount(p.UTxO.Lovelace))
		if extra.Sign() > 0 {
			rows = append(rows, Payout{Address: wallet, Lovelace: extra.String(), Label: "Additional output funding", Side: "debit"})
		}
		return rows
	}
	for _, pay := range p.Order.VenueValue.Payments {
		rows = append(rows, venueValueViewPayment(pay, "debit")...)
	}
	rows = append(rows, Payout{Address: p.Order.Seller, Lovelace: p.UTxO.Lovelace, Label: "Source escrow returned to owner", Side: "info"})
	extra := new(big.Int).Neg(mustAmount(p.UTxO.Lovelace))
	for _, out := range p.Outputs {
		extra.Add(extra, out.Coins)
	}
	extra.Sub(extra, p.Order.Price).Sub(extra, p.NFTDeposit)
	if extra.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: extra.String(), Label: "Additional output funding", Side: "debit"})
	}
	rows = append(rows, Payout{Address: wallet, Lovelace: p.NFTDeposit.String(), Label: "ADA with received assets", Side: "debit"}, Payout{Address: wallet, Lovelace: "0", Assets: append([]cardano.Asset{}, p.MarketOrder.Offered...), Label: "Assets delivered to you", Side: "credit"})
	return rows
}
