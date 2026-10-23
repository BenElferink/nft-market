package transactions

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func cnftDirectCloseOperands(b *Build) bool { return b != nil && b.CNFTAction != "" }
func sameCNFTClose(a, b *cardano.CNFTCloseState) bool {
	x, e := json.Marshal(a)
	y, f := json.Marshal(b)
	return e == nil && f == nil && string(x) == string(y)
}

func cnftDirectCloseSource(b *Build) (cardano.Ref, string, error) {
	bad := errors.New("CNFT close requires one explicit existing DirectSale source and no unrelated operands")
	if !cnftDirectCloseOperands(b) || b.CNFTAction != "close" && b.CNFTAction != "emergency-close" || len(b.Offers) != 0 || b.Listing != nil || len(b.Items) != 0 || b.MigrationOrder != nil || b.Auction != nil || b.AuctionAction != "" || len(b.Bids) != 0 || b.SelectedReceives != nil || len(b.SelectedPayments) != 0 || b.SelectedPaymentUnit != "" || b.AssetUnit != "" || b.Target != nil || b.NewPrice != "" || b.Amount != "" || b.Offeror != "" {
		return cardano.Ref{}, "", bad
	}
	if b.Action == "unlist" && len(b.Listings) == 1 && b.Offer == nil {
		l := b.Listings[0]
		if l.Venue == "cnftio" && l.MarketProfile == "cnft-v3-direct" {
			return l.UTxO, l.MarketAddress, nil
		}
	}
	if b.Action == "cancel-offer" && b.Offer != nil && len(b.Listings) == 0 && b.Offer.Venue == "cnftio" && b.Offer.MarketProfile == "cnft-v3-direct" {
		return b.Offer.UTxO, b.Offer.MarketAddress, nil
	}
	return cardano.Ref{}, "", bad
}

// Returns the independently decoded original source and its reviewed close
// plan. Closing never derives owner authorization from the caller's wallet.
func (s Service) cnftDirectClosePlan(ctx context.Context, b *Build, wallet Wallet, protocol provider.Protocol, live map[string]cardano.UTxO, tx *cardano.Transaction, prepare bool) (*foreignPlan, error) {
	id, address, err := cnftDirectCloseSource(b)
	if err != nil {
		return nil, err
	}
	var u cardano.UTxO
	if live == nil {
		rows, e := s.Provider.Resolve(ctx, []cardano.Ref{id})
		if e != nil {
			return nil, e
		}
		if len(rows) != 1 || rows[0].Ref != id {
			return nil, errors.New("CNFT close source is no longer live")
		}
		u = rows[0]
	} else {
		var ok bool
		u, ok = live[id.String()]
		if !ok {
			return nil, errors.New("CNFT close source is not consumed")
		}
	}
	profile, err := cardano.MarketProfileForAddress(u.Address, s.Network)
	if err != nil || u.Address != address || profile.ID != "cnft-v3-direct" || profile.Venue != "cnftio" || profile.Language != "PlutusV1" || !profile.Allows(foreignAction(b.Action)) {
		return nil, errors.New("CNFT close requires its admitted exact mainnet DirectSale deployment")
	}
	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, err = s.Provider.Datum(ctx, u.DatumHash)
		if err != nil {
			return nil, err
		}
	}
	o, err := cardano.DecodeForeignOrder(u, s.Network)
	if err != nil || o.CNFT == nil || o.CNFT.Direct == nil {
		return nil, errors.New("CNFT close original datum is unavailable or incompatible")
	}
	keys := []string{}
	if s.Release != nil && s.Release.ServiceFeeVersion == "holder-v1" {
		keys = append(keys, s.Release.FeeAuthorizationKeyHash)
	}
	if err = cardano.QualifyCNFTValueOrder(u, o.CNFT, keys...); err != nil {
		return nil, err
	}
	o.Policy, o.Name, o.RecoveryOnly, o.Price = o.CNFT.Policy, o.CNFT.Name, o.CNFT.RecoveryOnly, new(big.Int).Set(o.CNFT.Price)
	state := cardano.CNFTCloseStateForOrder(o.CNFT)
	if state == nil {
		return nil, errors.New("CNFT source has no configured close authority")
	}
	var manifest *cardano.MarketOrderManifest
	var modelID string
	var terms *MarketTerms
	if b.Action == "unlist" {
		l := b.Listings[0]
		if err = checkForeignListing(l, u, o); err != nil {
			return nil, err
		}
		if l.CNFTClose != nil && !sameCNFTClose(l.CNFTClose, state) || !prepare && l.CNFTClose == nil {
			return nil, errors.New("CNFT configured close terms changed")
		}
		manifest, modelID, terms = l.MarketOrder, l.ID, l.MarketTerms
	} else {
		if err = checkForeignOffer(*b.Offer, u, o); err != nil {
			return nil, err
		}
		if b.Offer.CNFTClose != nil && !sameCNFTClose(b.Offer.CNFTClose, state) || !prepare && b.Offer.CNFTClose == nil {
			return nil, errors.New("CNFT configured close terms changed")
		}
		manifest, modelID, terms = b.Offer.MarketOrder, b.Offer.ID, b.Offer.MarketTerms
	}
	if tx == nil {
		v, e := tokenRiotPreparationValidity(ctx, s)
		if e != nil {
			return nil, e
		}
		o.CNFT.ValidFrom, o.CNFT.ValidTo = v.From, v.Until
	} else {
		v, e := tokenRiotBodyValidity(tx.Ledger.ValidityIntervalStart(), tx.Ledger.TTL())
		if e != nil {
			return nil, e
		}
		o.CNFT.ValidFrom, o.CNFT.ValidTo = v.From, v.Until
	}
	actor := wallet.ChangeAddress
	if b.CNFTAction == "emergency-close" {
		actor = ""
		for _, address := range append([]string{wallet.ChangeAddress}, wallet.Addresses...) {
			key, e := paymentKey(address, s.Network)
			if e == nil && key == state.EmergencyKey {
				actor = address
				break
			}
		}
		if actor == "" {
			return nil, errors.New("connected wallet does not control the configured CNFT emergency key")
		}
	}
	plan, err := planForeignCNFT(u, o, b.Action, "", actor, protocol, b.CNFTAction)
	if err != nil {
		return nil, err
	}
	if err = cnftValueReview(manifest, modelID, plan, prepare); err != nil {
		return nil, err
	}
	if !prepare && !reflect.DeepEqual(terms, plan.Terms) {
		return nil, errors.New("CNFT configured close output terms changed")
	}
	return plan, nil
}

func (s Service) prepareCNFTDirectClose(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	if !cnftDirectCloseOperands(intent.Build) {
		return intent, false, nil
	}
	if intent.Kind != intent.Build.Action || intent.Venue != "cnftio" || intent.AggroService || intent.FeeQuote != nil {
		return intent, true, errors.New("CNFT configured exits are explicit service-free recoveries")
	}
	b := *intent.Build
	b.Listings = append([]Listing{}, b.Listings...)
	if b.Offer != nil {
		offer := *b.Offer
		b.Offer = &offer
	}
	plan, err := s.cnftDirectClosePlan(ctx, &b, r.Wallet, protocol, nil, nil, true)
	if err != nil {
		return intent, true, err
	}
	state := cardano.CNFTCloseStateForOrder(plan.Order.CNFT)
	if b.Action == "unlist" {
		b.Listings[0].ID, b.Listings[0].MarketOrder, b.Listings[0].MarketTerms, b.Listings[0].CNFTClose = plan.MarketOrder.OrderID, plan.MarketOrder, plan.Terms, state
	} else {
		b.Offer.ID, b.Offer.MarketOrder, b.Offer.MarketTerms, b.Offer.CNFTClose = plan.MarketOrder.OrderID, plan.MarketOrder, plan.Terms, state
	}
	intent.Build, intent.Payouts = &b, cnftPresentation(b.Action, r.Wallet.ChangeAddress, plan)
	return intent, true, nil
}

func (c *check) bindCNFTDirectClose(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if !cnftDirectCloseOperands(b) {
		return false, nil
	}
	if c.r.Intent.Kind != b.Action || c.r.Intent.Venue != "cnftio" || c.r.Intent.AggroService || c.r.Intent.FeeQuote != nil || c.r.FeeQuoteID != "" {
		return true, errors.New("CNFT configured exits cannot use fee authority")
	}
	plan, err := c.s.cnftDirectClosePlan(ctx, b, c.r.Wallet, c.protocol, c.inputs, c.tx, false)
	if err != nil {
		return true, err
	}
	c.cnftSettlement = &cnftSettlementContext{Source: plan.UTxO.Ref, Plan: plan.Order.CNFT.Plan}
	c.inputs[plan.UTxO.Ref.String()] = plan.UTxO
	if err = c.requireSigner(plan.Order.CNFT.Plan.Actor); err != nil {
		return true, err
	}
	return true, c.cnftContext(plan.UTxO, plan.Order)
}

func (c *check) settleCNFTDirectClose(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if !cnftDirectCloseOperands(b) {
		return false, nil
	}
	id, address, err := cnftDirectCloseSource(b)
	if err != nil {
		return true, err
	}
	if _, _, err = c.foreignInput(ctx, id, "cnftio", "cnft-v3-direct", address, b.Action); err != nil {
		return true, err
	}
	plan, err := c.s.cnftDirectClosePlan(ctx, b, c.r.Wallet, c.protocol, c.inputs, c.tx, false)
	if err != nil {
		return true, err
	}
	if err = c.transactionService(big.NewInt(0)); err != nil {
		return true, err
	}
	for i, output := range plan.Outputs {
		index, e := c.matchForeignOutput(output)
		if e != nil || index != i {
			return true, errors.New("CNFT complete owner recovery output changed")
		}
	}
	for i, output := range c.tx.Ledger.Outputs() {
		if c.usedOutputs[i] {
			continue
		}
		address, e := cardano.OutputAddress(output)
		if e != nil || address != c.r.Wallet.ChangeAddress || output.Datum() != nil || output.DatumHash() != nil || output.ScriptRef() != nil {
			return true, errors.New("CNFT close surplus must return to ordinary active wallet change")
		}
	}
	if err = c.cnftRedeemers(); err != nil {
		return true, err
	}
	return true, c.foreignConfirmation(cnftPresentation(b.Action, c.r.Wallet.ChangeAddress, plan), false)
}
