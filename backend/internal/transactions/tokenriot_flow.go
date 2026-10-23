package transactions

import (
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"reflect"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
)

func tokenRiotBuild(b *Build) bool {
	if b == nil {
		return false
	}
	for _, l := range b.Listings {
		if l.Venue == "tokenriot" {
			return true
		}
	}
	return b.Offer != nil && b.Offer.Venue == "tokenriot" || b.Listing != nil && b.Listing.Venue == "tokenriot"
}
func tokenRiotAssets(value map[string]*big.Int) []cardano.Asset {
	if len(value) == 0 {
		return nil
	}
	keys := make([]string, 0, len(value))
	for unit := range value {
		keys = append(keys, unit)
	}
	sort.Strings(keys)
	out := make([]cardano.Asset, 0, len(keys))
	for _, unit := range keys {
		out = append(out, cardano.Asset{Unit: unit, Quantity: value[unit].String()})
	}
	return out
}
func tokenRiotSameAssets(a, b []cardano.Asset) bool {
	if len(a) != len(b) {
		return false
	}
	left, right := map[string]string{}, map[string]string{}
	for _, v := range a {
		if _, ok := left[v.Unit]; ok {
			return false
		}
		left[v.Unit] = v.Quantity
	}
	for _, v := range b {
		if _, ok := right[v.Unit]; ok {
			return false
		}
		right[v.Unit] = v.Quantity
	}
	return reflect.DeepEqual(left, right)
}

type tokenRiotOperation struct {
	rawPeer     bool
	build       Build
	plan        *foreignPlan
	pure        *cardano.TokenRiotPlan
	sources     []cardano.UTxO
	priceAssets []cardano.Asset
	config      *cardano.TokenRiotAuthenticatedConfig
	complete    *cardano.TokenRiotCompletePlan
}
type tokenRiotResolve func(cardano.Ref, string, string, string, string) (cardano.UTxO, *cardano.ForeignOrder, error)

func tokenRiotOperationPlan(ctx context.Context, s Service, b *Build, wallet Wallet, p provider.Protocol, validity cardano.TokenRiotValidity, resolve tokenRiotResolve) (*tokenRiotOperation, error) {
	result := &tokenRiotOperation{build: *b}
	result.build.Listings = append([]Listing(nil), b.Listings...)
	if b.Listing != nil {
		copy := *b.Listing
		result.build.Listing = &copy
	}
	if b.Offer != nil {
		copy := *b.Offer
		result.build.Offer = &copy
	}
	var u cardano.UTxO
	var order *cardano.ForeignOrder
	var err error
	configuration := func() error { result.config, err = resolveTokenRiotConfiguration(ctx, s); return err }
	switch b.Action {
	case "buy", "unlist":
		if len(b.Listings) != 1 || b.Listings[0].Venue != "tokenriot" || b.Offer != nil || b.Listing != nil {
			return nil, errors.New("Token Riot requires one source listing")
		}
		l := &result.build.Listings[0]
		u, order, err = resolve(l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, b.Action)
		if err != nil {
			return nil, err
		}
		if order.TokenRiotValue != nil || l.MarketOrder != nil {
			err = tokenRiotCompleteListing(*l, u, order, b.Action)
		} else {
			err = checkForeignListing(*l, u, order)
		}
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(l.NativePrice, cardano.TokenRiotNativePrice(order.TokenRiot)) {
			return nil, errors.New("Token Riot native price changed")
		}
		if b.Action == "buy" {
			if err = configuration(); err != nil {
				return nil, err
			}
			if order.TokenRiotValue != nil {
				unit, e := tokenRiotCompletePaymentUnit(b, order)
				if e != nil {
					return nil, e
				}
				result.complete, err = cardano.PlanTokenRiotCompleteBuy(u, result.config.Input, wallet.ChangeAddress, unit, &validity, s.Network)
				if err == nil {
					result.pure = result.complete.TokenRiotPlan
					result.priceAssets = result.complete.PriceAssets
				}
			} else if order.TokenRiot.Payment.PolicyID != "" {
				var plan *cardano.TokenRiotTokenBuyPlan
				plan, err = cardano.TokenRiotPlanTokenBuy(u, result.config.Input, wallet.ChangeAddress, b.SelectedPaymentUnit, validity, s.Network)
				if err == nil {
					result.pure = plan.TokenRiotPlan
					result.priceAssets = plan.PriceAssets
				}
			} else {
				result.pure, err = cardano.TokenRiotPlanBuy(u, result.config.Input, wallet.ChangeAddress, validity, s.Network)
			}
		} else {
			var owner string
			owner, err = foreignPaymentOwnerAddress(order, wallet, s.Network)
			if err != nil {
				return nil, err
			}
			outside, e := true, error(nil)
			if order.TokenRiot.Time != nil {
				outside, e = cardano.TokenRiotOutsideTimeLock(*order.TokenRiot.Time, validity)
			}
			if e != nil {
				return nil, e
			}
			if order.TokenRiotValue != nil {
				var config *cardano.UTxO
				if !outside {
					if err = configuration(); err != nil {
						return nil, err
					}
					config = &result.config.Input
				}
				result.complete, err = cardano.PlanTokenRiotCompleteRemove(u, config, owner, validity, s.Network)
				if err == nil {
					result.pure = result.complete.TokenRiotPlan
				}
			} else if outside {
				result.pure, err = cardano.TokenRiotPlanRemove(u, owner, validity, s.Network)
			} else {
				if err = configuration(); err != nil {
					return nil, err
				}
				result.pure, err = cardano.TokenRiotPlanCancelTimeLock(u, result.config.Input, owner, validity, s.Network)
			}
		}
		if err != nil {
			return nil, err
		}
		result.sources = []cardano.UTxO{u}
	case "accept-offer", "cancel-offer":
		if len(b.Listings) != 0 || b.Offer == nil || b.Offer.Venue != "tokenriot" {
			return nil, errors.New("Token Riot offer operation requires one offer")
		}
		o := result.build.Offer
		u, order, err = resolve(o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, b.Action)
		if err != nil {
			return nil, err
		}
		if order.TokenRiot.Kind != "offer" || o.Kind != "asset" || o.Amount != u.Lovelace || o.Offeror != order.Seller || !tokenRiotSameAssets(o.AmountAssets, u.Assets) || o.TargetListing == nil || order.TokenRiot.Target == nil || *o.TargetListing != *order.TokenRiot.Target {
			return nil, errors.New("Token Riot offer Value or exact target changed")
		}
		if err = validateForeignMetadata(order, o.Venue, o.MarketProfile, o.MarketAddress); err != nil {
			return nil, err
		}
		result.sources = []cardano.UTxO{u}
		if b.Action == "cancel-offer" {
			if b.Listing != nil {
				return nil, errors.New("Token Riot cancellation does not consume its target")
			}
			var owner string
			owner, err = foreignPaymentOwnerAddress(order, wallet, s.Network)
			if err != nil {
				return nil, err
			}
			if o.MarketOrder != nil {
				if _, err = tokenRiotCompleteOfferMetadata(o, u, nil, b.Action); err != nil {
					return nil, err
				}
				result.complete, err = cardano.PlanTokenRiotCompleteRemove(u, nil, owner, validity, s.Network)
				if err == nil {
					result.pure = result.complete.TokenRiotPlan
				}
			} else {
				result.pure, err = cardano.TokenRiotPlanCancelValueOffer(u, owner, s.Network)
			}
		} else if b.SourceOrder != nil {
			if err = tokenRiotRawPeerPlan(ctx, s, result, u, wallet, validity, resolve); err != nil {
				return nil, err
			}
		} else {
			l := result.build.Listing
			if l == nil || l.Venue != "tokenriot" || l.UTxO != *order.TokenRiot.Target {
				return nil, errors.New("Token Riot acceptance requires the exact live target listing")
			}
			ask, askOrder, e := resolve(l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, "unlist")
			if e != nil {
				return nil, e
			}
			complete := askOrder.TokenRiotValue != nil || l.MarketOrder != nil || o.MarketOrder != nil
			if complete {
				e = tokenRiotCompleteListing(*l, ask, askOrder, b.Action)
			} else {
				e = checkForeignListing(*l, ask, askOrder)
			}
			if e != nil {
				return nil, e
			}
			if complete {
				if o.MarketOrder == nil || l.MarketOrder == nil {
					return nil, errors.New("Token Riot complete pair needs both source manifests")
				}
				if _, e = tokenRiotCompleteOfferMetadata(o, u, &ask, b.Action); e != nil {
					return nil, e
				}
				if ask.Quantity(o.PolicyID+o.Name).Sign() <= 0 || b.AssetUnit != "" && ask.Quantity(b.AssetUnit).Sign() <= 0 {
					return nil, errors.New("Token Riot focused offer target is absent from the complete source")
				}
			} else if o.PolicyID != askOrder.Policy || o.Name != askOrder.Name || b.AssetUnit != askOrder.Policy+askOrder.Name {
				return nil, errors.New("Token Riot offer target NFT changed")
			}
			owner, e := foreignPaymentOwnerAddress(askOrder, wallet, s.Network)
			if e != nil {
				return nil, e
			}
			if err = configuration(); err != nil {
				return nil, err
			}
			var plan *cardano.TokenRiotValueOfferPlan
			if complete {
				result.complete, err = cardano.PlanTokenRiotCompleteOffer(ask, u, result.config.Input, owner, &validity, s.Network)
				if err == nil {
					result.pure = result.complete.TokenRiotPlan
					result.priceAssets = result.complete.PriceAssets
				}
			} else {
				plan, err = cardano.TokenRiotPlanValueOffer(ask, u, result.config.Input, owner, validity, s.Network)
				if err == nil {
					result.pure = plan.TokenRiotPlan
					result.priceAssets = plan.PriceAssets
				}
			}
			result.sources = append(result.sources, ask)
			l.MarketOwnerKey = askOrder.Owner
		}
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unsupported Token Riot operation")
	}
	order.TokenRiotPlan = result.pure
	result.plan, err = planForeignTokenRiot(u, order, b.Action, p)
	if err != nil {
		return nil, err
	}
	if err = tokenRiotCompletePrepared(result); err != nil {
		return nil, err
	}
	if b.Action == "buy" || b.Action == "unlist" {
		l := &result.build.Listings[0]
		l.MarketOwnerKey = order.Owner
		l.MarketTerms = result.plan.Terms
		l.PriceAssets = append([]cardano.Asset(nil), result.priceAssets...)
		if b.Action == "buy" {
			l.Price = planPrice(result.plan).String()
		} else {
			l.Price = order.Price.String()
		}
	} else {
		result.build.Offer.MarketTerms = result.plan.Terms
	}
	return result, nil
}

func tokenRiotPresentation(operation *tokenRiotOperation, wallet string) []Payout {
	if rows := tokenRiotCompletePresentation(operation, wallet); rows != nil {
		return rows
	}
	result := []Payout{}
	action := operation.build.Action
	total, escrow, fees := new(big.Int), new(big.Int), new(big.Int)
	for _, source := range operation.sources {
		escrow.Add(escrow, mustAmount(source.Lovelace))
	}
	for _, output := range operation.plan.Outputs {
		total.Add(total, output.Coins)
		side := "info"
		if action == "buy" && output.Label != "ADA with your NFT" {
			side = "debit"
		}
		if (action == "accept-offer" && output.Label == "Seller") || output.Label == "Returned to you" {
			side = "credit"
		}
		result = append(result, Payout{Address: output.Address, Lovelace: output.Coins.String(), Assets: tokenRiotAssets(output.Assets), Label: output.Label, Side: side})
		if action == "buy" && output.Label != "ADA with your NFT" {
			fees.Add(fees, output.Coins)
		}
	}
	extra := new(big.Int).Sub(total, escrow)
	extra.Sub(extra, fees)
	if extra.Sign() > 0 {
		result = append(result, Payout{Address: wallet, Lovelace: extra.String(), Label: "Additional ADA funding", Side: "debit"})
	}
	return result
}

func (s Service) prepareTokenRiotOperation(ctx context.Context, r PrepareRequest, p provider.Protocol) (Intent, bool, error) {
	if !tokenRiotBuild(r.Intent.Build) {
		return r.Intent, false, nil
	}
	validity, err := tokenRiotPreparationValidity(ctx, s)
	if err != nil {
		return r.Intent, true, err
	}
	resolve := func(ref cardano.Ref, venue, profile, address, action string) (cardano.UTxO, *cardano.ForeignOrder, error) {
		rows, e := s.Provider.Resolve(ctx, []cardano.Ref{ref})
		if e != nil {
			return cardano.UTxO{}, nil, e
		}
		if len(rows) != 1 || rows[0].Ref != ref {
			return cardano.UTxO{}, nil, errors.New("Token Riot source is no longer live")
		}
		u := rows[0]
		pinned, e := cardano.MarketProfileForAddress(u.Address, s.Network)
		if e != nil || pinned.ID != "tokenriot-market" || venue != "tokenriot" || profile != pinned.ID || address != u.Address || !pinned.Allows(foreignAction(action)) {
			return u, nil, errors.New("unverified Token Riot operation")
		}
		order, e := cardano.ParseForeignTokenRiot(u, s.Network)
		if e != nil {
			return u, nil, e
		}
		order.Profile = pinned
		if (action == "buy" || action == "accept-offer") && s.isFeeReceiptPolicy(order.Policy) {
			return u, nil, errors.New("fee authorization receipts cannot be traded")
		}
		return u, order, nil
	}
	operation, err := tokenRiotOperationPlan(ctx, s, r.Intent.Build, r.Wallet, p, validity, resolve)
	if err != nil {
		return r.Intent, true, err
	}
	intent := r.Intent
	intent.Build = &operation.build
	intent.Payouts = []Payout{}
	for _, pay := range r.Intent.Payouts {
		if pay.Label == "Aggro service fee" && intent.AggroService {
			pay.Address = s.Release.ServiceAddress
			pay.Side = "debit"
			intent.Payouts = append(intent.Payouts, pay)
		}
	}
	intent.Payouts = append(intent.Payouts, tokenRiotPresentation(operation, r.Wallet.ChangeAddress)...)
	return intent, true, nil
}

func (c *check) tokenRiotSettlement(ctx context.Context, required bool) (bool, error) {
	if !tokenRiotBuild(c.r.Intent.Build) {
		return false, nil
	}
	validity, err := tokenRiotBodyValidity(c.tx.Ledger.ValidityIntervalStart(), c.tx.Ledger.TTL())
	if err != nil {
		return true, err
	}
	resolve := func(ref cardano.Ref, venue, profile, address, action string) (cardano.UTxO, *cardano.ForeignOrder, error) {
		return c.foreignInput(ctx, ref, venue, profile, address, action, true)
	}
	operation, err := tokenRiotOperationPlan(ctx, c.s, c.r.Intent.Build, c.r.Wallet, c.protocol, validity, resolve)
	if err != nil {
		return true, err
	}
	if !reflect.DeepEqual(c.r.Intent.Build, &operation.build) {
		return true, errors.New("Token Riot prepared terms changed; refresh and confirm")
	}
	if err = c.tokenRiotCompleteContext(operation); err != nil {
		return true, err
	}
	inputs := make([]cardano.UTxO, 0, len(c.inputs))
	for _, u := range c.inputs {
		inputs = append(inputs, u)
	}
	if err = cardano.CheckTokenRiotInputComposition(inputs, operation.sources[0].Address, len(operation.sources)); err != nil {
		return true, err
	}
	if err = c.requireSigner(operation.pure.RequiredSigner); err != nil {
		return true, err
	}
	if dependency := operation.pure.ConfigurationRef; dependency != nil {
		reference, ok := c.reference[dependency.String()]
		if !ok {
			return true, errors.New("Token Riot configuration reference missing")
		}
		if _, spent := c.inputs[dependency.String()]; spent {
			return true, errors.New("Token Riot configuration cannot be spent")
		}
		auth, e := cardano.AuthenticateTokenRiotConfig(reference, c.s.Network)
		if e != nil {
			return true, e
		}
		live := operation.config
		if live == nil || reference.Ref != live.Input.Ref || reference.Address != live.Input.Address || reference.Lovelace != live.Input.Lovelace || auth.DatumCBOR != live.DatumCBOR || !tokenRiotSameAssets(reference.Assets, live.Input.Assets) {
			return true, errors.New("Token Riot configuration changed")
		}
		c.usedReferences[dependency.String()] = true
	}
	for _, wanted := range operation.plan.Outputs {
		if _, err = c.matchForeignOutput(wanted); err != nil {
			return true, err
		}
	}
	for _, spend := range operation.pure.Spends {
		index := -1
		for i, input := range script.SortInputs(c.tx.Ledger.Inputs()) {
			if ref(input) == spend.Ref {
				index = i
			}
		}
		expected, e := cardano.Encode(spend.Redeemer)
		if e != nil {
			return true, e
		}
		found := false
		for key, value := range c.tx.Ledger.Witnesses().Redeemers().Iter() {
			if key.Tag != common.RedeemerTagSpend || int(key.Index) != index {
				continue
			}
			raw, e := value.Data.MarshalCBOR()
			if e != nil {
				return true, e
			}
			actual, e := cardano.Datum(hex.EncodeToString(raw))
			if e != nil {
				return true, e
			}
			canonical, e := cardano.Encode(actual)
			if e != nil || !reflect.DeepEqual(canonical, expected) {
				return true, errors.New("Token Riot action, recipient, or coupled redeemer changed")
			}
			found = true
		}
		if !found {
			return true, errors.New("Token Riot spending redeemer missing")
		}
	}
	if err = c.foreignConfirmation(tokenRiotPresentation(operation, c.r.Wallet.ChangeAddress), required); err != nil {
		return true, err
	}
	c.summary.VenueFee.Add(c.summary.VenueFee, mustAmount(operation.plan.Terms.VenueFee))
	c.summary.EscrowContribution.Add(c.summary.EscrowContribution, operation.pure.EscrowLovelace)
	if operation.build.Action == "buy" || operation.build.Action == "accept-offer" {
		c.summary.Seller.Add(c.summary.Seller, mustAmount(operation.plan.Terms.Seller))
		c.summary.Royalty.Add(c.summary.Royalty, mustAmount(operation.plan.Terms.Royalty))
		c.summary.NFTDeposit.Add(c.summary.NFTDeposit, operation.plan.NFTDeposit)
		if operation.build.Action == "buy" {
			c.summary.Ask.Add(c.summary.Ask, planPrice(operation.plan))
		} else {
			c.summary.Bid.Add(c.summary.Bid, operation.pure.Price)
		}
	}
	if operation.build.Action == "cancel-offer" {
		c.summary.Bid.Add(c.summary.Bid, operation.plan.Refund)
	}
	if required {
		return true, c.transactionService(serviceFee(1))
	}
	return true, c.transactionService(new(big.Int))
}
