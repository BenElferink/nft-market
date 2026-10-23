package transactions

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/fxamacker/cbor/v2"
)

func hasForeignBuild(b *Build) bool {
	if b == nil {
		return false
	}
	if b.Auction != nil || b.Action == "settle-auction" || b.Action == "redeem-activity" {
		return true
	}
	if b.Listing != nil && b.Listing.Venue != "aggro" {
		return true
	}
	if b.Offer != nil && b.Offer.Venue != "aggro" {
		return true
	}
	for _, l := range b.Listings {
		if l.Venue != "aggro" {
			return true
		}
	}
	return false
}

// serviceRequired derives policy from the operation, never from a client fee
// flag. Service-free foreign exits/fills cannot acquire Aggro fee authority.
func serviceRequired(r Request, registry *RegistryOperation) (bool, error) {
	if registry != nil {
		return registry.Action != "initialize", nil
	}
	b := r.Intent.Build
	if err := validateBuildOperands(b); err != nil {
		return false, err
	}
	if b == nil {
		return false, errors.New("missing market operation")
	}
	if (b.Action == "list" || b.Action == "offer") && r.Intent.Venue != "aggro" {
		return false, errors.New("new listings and offers must use Aggro")
	}
	if b.Action == "redeem-activity" {
		return false, cnftExchangeBuild(b)
	}
	if b.Action == "settle-auction" {
		if b.Auction == nil || b.Auction.Venue != "cnftio" || b.Auction.MarketProfile != "cnft-v3-auction" {
			return false, errors.New("CNFT settlement requires its existing auction source")
		}
		return false, nil
	}
	if !hasForeignBuild(b) {
		return true, nil
	}
	switch b.Action {
	case "buy", "migrate":
		return true, nil
	case "unlist":
		for _, l := range b.Listings {
			if l.Venue == "aggro" {
				return true, nil
			}
		}
		return false, nil
	case "accept-offer", "cancel-offer":
		if escrowBatchOperands(b) {
			return false, nil
		}
		if b.Offer == nil || b.Offer.Venue == "aggro" {
			return false, errors.New("foreign offers require a wallet NFT and a separate source confirmation")
		}
		if b.Listing != nil {
			if err := sourceOfferComposition(b); err != nil {
				return false, err
			}
		}
		return false, nil
	default:
		return false, errors.New("unsupported third-party operation; new listings and offers use Aggro")
	}
}

type foreignOutput struct {
	Address string
	Coins   *big.Int
	Assets  map[string]*big.Int
	Datum   any
	Label   string
}
type foreignPlan struct {
	GeneralPayments []cardano.MarketOrderPayment
	MinimumFunding  *big.Int
	MarketOrder     *cardano.MarketOrderManifest
	PriceAssets     []cardano.Asset
	UTxO            cardano.UTxO
	Order           *cardano.ForeignOrder
	Terms           *MarketTerms
	Outputs         []foreignOutput
	NFTDeposit      *big.Int
	Refund          *big.Int
}

// outputMinimum computes the builder's exact output size: compact Shelley
// form for ordinary payouts, Babbage form for inline datums, with full assets. Integer encodings reach a fixed
// point before the user is asked to confirm.
func outputMinimum(address string, coins *big.Int, value map[string]*big.Int, datum any, coinsPer string) (*big.Int, error) {
	rate, err := positive(coinsPer)
	if err != nil {
		return nil, err
	}
	addressBytes, err := cardano.PaymentAddressBytes(address)
	if err != nil {
		return nil, err
	}
	candidate := new(big.Int).Set(coins)
	for i := 0; i < 8; i++ {
		if !candidate.IsUint64() {
			return nil, errors.New("payout exceeds ledger bounds")
		}
		var amount any = candidate.Uint64()
		if len(value) > 0 {
			multi := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
			for unit, q := range value {
				if !cardano.Unit.MatchString(unit) || !q.IsUint64() || q.Sign() <= 0 {
					return nil, errors.New("invalid output asset")
				}
				p, _ := hex.DecodeString(unit[:56])
				n, _ := hex.DecodeString(unit[56:])
				pk, nk := cbor.ByteString(p), cbor.ByteString(n)
				if multi[pk] == nil {
					multi[pk] = map[cbor.ByteString]*big.Int{}
				}
				multi[pk][nk] = q
			}
			amount = []any{candidate.Uint64(), multi}
		}
		out := map[uint64]any{0: addressBytes, 1: amount}
		if hashed, ok := datum.(cnftHashedDatum); ok {
			out[2] = []any{uint64(0), mustHex(hashed.Hash)}
		} else if datum != nil {
			raw, err := cardano.PlutusDataCBOR(datum)
			if err != nil {
				return nil, err
			}
			out[2] = []any{uint64(1), cbor.Tag{Number: 24, Content: raw}}
		}
		var wire any = out
		if datum == nil {
			wire = []any{addressBytes, amount}
		} else if hashed, ok := datum.(cnftHashedDatum); ok {
			wire = []any{addressBytes, amount, mustHex(hashed.Hash)}
		}
		raw, err := cardano.Encode(wire)
		if err != nil {
			return nil, err
		}
		minimum := new(big.Int).Mul(rate, big.NewInt(int64(160+len(raw))))
		if candidate.Cmp(minimum) >= 0 {
			return candidate, nil
		}
		candidate = minimum
	}
	return nil, errors.New("payout minimum failed to converge")
}
func foreignAction(action string) string {
	switch action {
	case "accept-offer":
		return "acceptOffer"
	case "cancel-offer":
		return "cancelOffer"
	}
	return action
}
func validateForeignMetadata(order *cardano.ForeignOrder, venue, id, address string) error {
	if order.Profile.Venue != venue || order.Profile.ID != id || address == "" {
		return errors.New("foreign order must identify its exact market profile and address")
	}
	return nil
}
func resolveForeign(ctx context.Context, s Service, id cardano.Ref, venue, profile, address, action string) (cardano.UTxO, *cardano.ForeignOrder, error) {
	rows, err := s.Provider.Resolve(ctx, []cardano.Ref{id})
	if err != nil {
		return cardano.UTxO{}, nil, err
	}
	if len(rows) != 1 || rows[0].Ref != id || rows[0].Address != address {
		return cardano.UTxO{}, nil, errors.New("foreign order is spent or its address changed")
	}
	u := rows[0]
	pinned, err := cardano.MarketProfileForAddress(u.Address, s.Network)
	if err != nil {
		return u, nil, err
	}
	if pinned.ID != profile || pinned.Venue != venue {
		return u, nil, errors.New("foreign profile differs from its current script")
	}
	if !pinned.Allows(foreignAction(action)) {
		return u, nil, fmt.Errorf("%s is disabled for %s; acceptance evidence is tracked in %s", action, pinned.ID, pinned.Evidence.Ticket)
	}
	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, err = s.Provider.Datum(ctx, u.DatumHash)
		if err != nil {
			return u, nil, err
		}
	}
	order, err := cardano.DecodeForeignOrder(u, s.Network)
	if err == nil && order.CNFT != nil {
		err = bindCNFTOrder(ctx, s, order, nil, u)
	}
	if err == nil {
		err = recoveryAction(order, action)
	}
	if err == nil && (action == "buy" || action == "migrate" || action == "accept-offer") && s.isFeeReceiptPolicy(order.Policy) {
		return u, nil, errors.New("fee authorization receipts cannot be traded")
	}
	return u, order, err
}

func planForeign(u cardano.UTxO, order *cardano.ForeignOrder, action, selectedUnit, wallet string, p provider.Protocol) (*foreignPlan, error) {
	if order.CNFT != nil {
		if err := recoveryAction(order, action); err != nil {
			return nil, err
		}
		return planForeignCNFT(u, order, action, selectedUnit, wallet, p)
	}
	if isJabLegacyOrder(order) {
		return planForeignJabLegacy(u, order, action, wallet, p)
	}
	if order.RecoveryOnly {
		if order.LegacyNamedValue == nil {
			return planForeignRecovery(u, order, action, p)
		}
		if err := recoveryAction(order, action); err != nil {
			return nil, err
		}
	}
	plan := &foreignPlan{UTxO: u, Order: order, Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: "0", Escrow: u.Lovelace, NFTDeposit: "0"}, NFTDeposit: new(big.Int), Refund: new(big.Int)}
	termsSeller, termsRoyalty, termsFee := new(big.Int), new(big.Int), new(big.Int)
	add := func(address string, coins *big.Int, value map[string]*big.Int, datum any, label string, includeTerms bool) error {
		normalized, err := outputMinimum(address, coins, value, datum, p.CoinsPerUtxoByte)
		if err != nil {
			return err
		}
		plan.Outputs = append(plan.Outputs, foreignOutput{address, normalized, value, datum, label})
		if includeTerms {
			plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: address, Lovelace: normalized.String(), Label: label})
			switch label {
			case "Seller":
				termsSeller.Add(termsSeller, normalized)
			case "Collection royalties":
				termsRoyalty.Add(termsRoyalty, normalized)
			case "Venue fee":
				termsFee.Add(termsFee, normalized)
			case "ADA with the offeror's NFT":
				plan.NFTDeposit.Set(normalized)
			}
		}
		return nil
	}
	if order.TokenRiot != nil {
		return planForeignTokenRiot(u, order, action, p)
	}
	if action == "unlist" || action == "cancel-offer" {
		if order.Legacy != nil {
			if order.RecoveryAddress != "" {
				wallet = order.RecoveryAddress
			}
			if _, err := cardano.PlanLegacyRecovery(u, "mainnet", wallet); err != nil {
				return nil, err
			}
		}
		if err := add(wallet, mustAmount(u.Lovelace), inputAssets(u), nil, "Returned to you", false); err != nil {
			return nil, err
		}
		plan.Refund.Set(plan.Outputs[0].Coins)
		plan.Terms.Deposit = plan.Refund.String()
		if order.LegacyNamedValue != nil {
			plan.MarketOrder = order.LegacyNamedValue
		}
		return plan, nil
	}
	if action == "migrate" {
		return plan, nil
	}
	if order.JabBuy != nil || order.JabOffer != nil {
		return planForeignJab(u, order, action, selectedUnit, wallet, p)
	}
	if action == "buy" && order.Kind != "ask" || action == "accept-offer" && order.Kind == "ask" {
		return nil, errors.New("foreign order kind does not match the requested action")
	}
	if action != "buy" && action != "accept-offer" {
		return nil, errors.New("unsupported foreign action")
	}
	requestedADA := new(big.Int)
	payouts, err := legacyBuyOutputs(u, order)
	if err != nil {
		return nil, err
	}
	for i, payout := range payouts {
		if payout.Label == "Source escrow returned to owner" {
			continue
		}
		value := map[string]*big.Int{}
		coins := new(big.Int).Set(payout.Lovelace)
		label := payout.Label
		var datum any
		if action == "accept-offer" && payout.Expected != nil {
			for policy, expected := range payout.Expected {
				if policy == "" {
					continue
				}
				if len(selectedUnit) < 56 || selectedUnit[:56] != policy || (order.Kind == "asset" && selectedUnit != order.Policy+order.Name) || !cardano.IsNFT(selectedUnit, "1") {
					return nil, errors.New("selected NFT does not satisfy the live foreign offer")
				}
				if expected.Wildcard.Cmp(big.NewInt(1)) == 0 || expected.Tokens[selectedUnit[56:]] != nil {
					value[selectedUnit] = big.NewInt(1)
					label = "ADA with the offeror's NFT"
					if coins.Cmp(twoADA) < 0 {
						coins = new(big.Int).Set(twoADA)
					}
				}
			}
		}
		requestedADA.Add(requestedADA, payout.Lovelace)
		if (order.Profile.ABI == "jpg-v3-ask" || order.Wayup != nil) && i == 0 {
			tag, err := cardano.JPGV3PaymentTag(u.Ref)
			if err != nil {
				return nil, err
			}
			datum = tag
		}
		if err := add(payout.Address, coins, value, datum, label, true); err != nil {
			return nil, err
		}
	}
	if action == "buy" {
		refundAssets := map[string]*big.Int{}
		if order.LegacyNamedValue != nil {
			for unit, q := range inputAssets(u) {
				if unit != order.Policy+order.Name {
					refundAssets[unit] = q
				}
			}
			plan.MarketOrder = order.LegacyNamedValue
		}
		if err := add(order.Seller, mustAmount(u.Lovelace), refundAssets, nil, "Source escrow returned to owner", false); err != nil {
			return nil, err
		}
		plan.Refund.Set(plan.Outputs[len(plan.Outputs)-1].Coins)
		plan.Terms.Deposit = plan.Refund.String()
		unit := order.Policy + order.Name
		if err := add(wallet, twoADA, map[string]*big.Int{unit: u.Quantity(unit)}, nil, "ADA with your NFT", false); err != nil {
			return nil, err
		}
		plan.NFTDeposit.Set(plan.Outputs[len(plan.Outputs)-1].Coins)
	} else {
		residual := new(big.Int).Sub(mustAmount(u.Lovelace), requestedADA)
		if residual.Sign() <= 0 {
			return nil, errors.New("offer payouts exhaust the escrow")
		}
		if err := add(wallet, residual, map[string]*big.Int{}, nil, "Seller", true); err != nil {
			return nil, err
		}
	}
	plan.Terms.Seller = termsSeller.String()
	plan.Terms.Royalty = termsRoyalty.String()
	plan.Terms.VenueFee = termsFee.String()
	plan.Terms.NFTDeposit = plan.NFTDeposit.String()
	return plan, nil
}
func planPrice(plan *foreignPlan) *big.Int {
	if plan.Order.TokenRiotValue != nil && plan.Order.TokenRiotPlan != nil {
		pure := plan.Order.TokenRiotPlan
		return new(big.Int).Add(new(big.Int).Add(new(big.Int).Set(pure.Price), pure.RoyaltyLovelace), pure.VenueFeeLovelace)
	}
	if plan.Order.JPGGeneralValue != nil || plan.Order.JPGV3Basket != nil || plan.Order.VenueValue != nil {
		return new(big.Int).Set(plan.Order.Price)
	}
	if plan.Order.JPGValueAsk != nil && !(len(plan.Outputs) == 1 && plan.Outputs[0].Label == "Returned to you") {
		return new(big.Int).Set(plan.Order.Price)
	}
	if isFliprNativeOrder(plan.Order) {
		return fliprNativePlanPrice(plan)
	}
	if plan.Order.CNFT != nil {
		return new(big.Int).Set(plan.Order.Price)
	}
	if isJabLegacyOrder(plan.Order) {
		return new(big.Int).Set(plan.Order.Price)
	}
	if plan.Order.JabBuy != nil && len(plan.Terms.Payouts) > 0 {
		sum := new(big.Int)
		for _, p := range plan.Terms.Payouts {
			sum.Add(sum, mustAmount(p.Lovelace))
		}
		return sum.Sub(sum, mustAmount(plan.UTxO.Lovelace))
	}
	if plan.Order.Kind != "ask" {
		return new(big.Int).Set(plan.Order.Price)
	}
	sum := new(big.Int)
	for _, p := range plan.Terms.Payouts {
		sum.Add(sum, mustAmount(p.Lovelace))
	}
	if sum.Sign() == 0 {
		return new(big.Int).Set(plan.Order.Price)
	}
	return sum
}

// Prepare authenticates live foreign terms and protocol minima before fee
// quoting or wallet signing. It never constructs, signs or submits a body.
func (s Service) Prepare(ctx context.Context, r PrepareRequest) (Intent, error) {
	intent := r.Intent
	if s.Release == nil || s.Release.Network != s.Network {
		return intent, errors.New("valid Aggro release is required")
	}
	if err := cardano.VerifyRelease(s.Release); err != nil {
		return intent, err
	}
	if _, err := cardano.Address(r.Wallet.ChangeAddress, s.Network, true); err != nil {
		return intent, err
	}
	if len(r.Wallet.Addresses) > 200 {
		return intent, errors.New("too many wallet addresses")
	}
	if intent.Chain != "" && intent.Chain != "cardano" {
		return intent, errors.New("market preparation requires the Cardano network")
	}
	if err := validateBuildOperands(intent.Build); err != nil {
		return intent, err
	}
	if item, err := constrainedList(intent.Build, false); err != nil {
		return intent, err
	} else if item != nil {
		return s.prepareConstrainedList(ctx, r)
	}
	if intent.Build == nil || intent.Kind != intent.Build.Action || !hasForeignBuild(intent.Build) {
		return intent, errors.New("preparation requires a foreign market operation")
	}
	required, err := serviceRequired(Request{Intent: intent}, nil)
	if err != nil {
		return intent, err
	}
	intent.AggroService = required
	protocol, err := s.Provider.Protocol(ctx)
	if err != nil {
		return intent, err
	}
	if bundleMigrationBuild(intent.Build) {
		return s.prepareBundleMigration(ctx, PrepareRequest{Intent: intent, Wallet: r.Wallet}, protocol)
	}
	if prepared, handled, e := s.prepareJPGOwnerCancelBatch(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, e := s.prepareJPGGeneralBatch(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, e := s.prepareCNFTExchange(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, e := s.prepareCNFTDirectClose(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, e := s.prepareCNFTEscrowBatch(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, e := s.prepareJPGValueOffer(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, e := s.prepareLegacyJPGValue(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, e := s.prepareVenueValue(ctx, r, intent, protocol); handled {
		return prepared, e
	}
	if prepared, handled, err := s.prepareTokenRiotOperation(ctx, PrepareRequest{Intent: intent, Wallet: r.Wallet}, protocol); handled {
		return prepared, err
	}
	if intent.Build.Action == "settle-auction" {
		return s.prepareCNFTAuction(ctx, PrepareRequest{Intent: intent, Wallet: r.Wallet}, protocol)
	}
	build := *intent.Build
	build.Listings = append([]Listing(nil), build.Listings...)
	if build.Listing != nil {
		copy := *build.Listing
		build.Listing = &copy
	}
	if build.Offer != nil {
		copy := *build.Offer
		build.Offer = &copy
	}
	intent.Build = &build
	// The service quote is attached after this preparation, so it is preserved as
	// the existing preview amount and later rebound to the authoritative quote.
	payouts := []Payout{}
	for _, p := range intent.Payouts {
		if p.Label == "Aggro service fee" && required {
			p.Address = s.Release.ServiceAddress
			p.Side = "debit"
			payouts = append(payouts, p)
		}
	}
	hasJabSource := false
	addPlan := func(plan *foreignPlan) {
		if plan.Order.JabBuy != nil || plan.Order.JabOffer != nil {
			hasJabSource = true
		}
		payouts = append(payouts, foreignPresentation(build.Action, r.Wallet.ChangeAddress, plan)...)
	}

	if build.Action == "buy" || build.Action == "unlist" {
		if len(build.Listings) < 1 || len(build.Listings) > 10 {
			return intent, errors.New("foreign listing batch requires one to ten orders")
		}
		if err = listingComposition(build.Listings, build.Action); err != nil {
			return intent, err
		}
		seen := map[string]bool{}
		batchHash := ""
		restricted := false
		for i, l := range build.Listings {
			if seen[l.UTxO.String()] {
				return intent, errors.New("repeated source orders are not allowed")
			}
			seen[l.UTxO.String()] = true
			if l.Venue == "aggro" {
				_, terms, shown, e := s.aggroPreparedTerms(ctx, l, build.Action, r.Wallet)
				if e != nil {
					return intent, e
				}
				l.MarketTerms = terms
				build.Listings[i] = l
				payouts = append(payouts, shown...)
				continue
			}
			u, order, err := resolveForeign(ctx, s, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, build.Action)
			if err != nil {
				return intent, err
			}
			if (order.JPGValueAsk != nil || order.JPGGeneralValue != nil) && len(build.Listings) != 1 {
				return intent, errors.New("JPG native asks require one source operation")
			}
			if order.Profile.Composition == "single-order" && len(build.Listings) != 1 {
				return intent, errors.New("this venue requires a single-order transaction")
			}
			if batchHash != "" && batchHash != order.Profile.PaymentHash && (restricted || order.Profile.Composition == "same-script") {
				return intent, errors.New("this venue cannot be composed with another script hash")
			}
			if batchHash == "" {
				batchHash = order.Profile.PaymentHash
			}
			restricted = restricted || order.Profile.Composition == "same-script"
			if err = enforceForeignOrderCount(order.Profile, &build); err != nil {
				return intent, err
			}
			if err = checkForeignListing(l, u, order, build.Action); err != nil {
				return intent, err
			}
			ownerAddress := r.Wallet.ChangeAddress
			if build.Action == "unlist" && (order.Legacy != nil || order.TokenRiot != nil) {
				ownerAddress, err = foreignPaymentOwnerAddress(order, r.Wallet, s.Network)
				if err != nil {
					return intent, err
				}
				order.RecoveryAddress = ownerAddress
			}
			if order.TokenRiot != nil {
				validity, e := tokenRiotPreparationValidity(ctx, s)
				if e != nil {
					return intent, e
				}
				order.TokenRiotPlan, err = tokenRiotLivePlan(ctx, s, u, build.Action, ownerAddress, validity)
				if err != nil {
					return intent, err
				}
			}
			if err = bindCNFTSelection(order, &build); err != nil {
				return intent, err
			}
			plan, err := planForeignForService(s, u, order, build.Action, "", r.Wallet.ChangeAddress, protocol, build.SelectedPayments)
			if err != nil {
				return intent, err
			}
			if err = cnftValueReview(l.MarketOrder, l.ID, plan, true); err != nil {
				return intent, err
			}
			l.MarketOwnerKey = order.Owner
			l.MarketTerms = plan.Terms
			l.Price = planPrice(plan).String()
			if plan.MarketOrder != nil {
				l.MarketOrder = plan.MarketOrder
				if order.CNFT != nil {
					l.ID = plan.MarketOrder.OrderID
				}
				l.PriceAssets = plan.PriceAssets
			}
			build.Listings[i] = l
			addPlan(plan)
			if build.Action == "unlist" && order.FliprNative == nil && order.JPGValueAsk == nil {
				payouts = append(payouts, Payout{Address: "", Lovelace: l.Price, Label: "Ask", Side: "info"})
			}
		}
	} else if build.Action == "accept-offer" || build.Action == "cancel-offer" {
		o := build.Offer
		if o == nil {
			return intent, errors.New("foreign offer is required")
		}
		u, order, err := resolveForeign(ctx, s, o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, build.Action)
		if err != nil {
			return intent, err
		}
		if err = enforceForeignOrderCount(order.Profile, &build); err != nil {
			return intent, err
		}
		if err = checkForeignOffer(*o, u, order); err != nil {
			return intent, err
		}
		unit := build.AssetUnit
		if order.Kind == "asset" {
			unit = order.Policy + order.Name
		}
		settlementWallet := r.Wallet.ChangeAddress
		var sourcePlan *foreignPlan
		if build.Listing != nil {
			if err = sourceOfferComposition(&build); err != nil {
				return intent, err
			}
			l := build.Listing
			source, sourceOrder, e := resolveForeign(ctx, s, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, "unlist")
			if e != nil {
				return intent, e
			}
			if e = checkForeignListing(*l, source, sourceOrder); e != nil {
				return intent, e
			}
			if l.Price != sourceOrder.Price.String() {
				return intent, errors.New("source ask price changed; refresh and review")
			}
			if unit == "" {
				unit = l.Asset.Unit
			}
			sourcePlan, e = planJPGV2Source(source, sourceOrder, u, order, unit)
			if e != nil {
				return intent, e
			}
			controls := false
			for _, address := range append([]string{r.Wallet.ChangeAddress}, r.Wallet.Addresses...) {
				key, e := paymentKey(address, s.Network)
				if e != nil {
					return intent, e
				}
				if key == order.Owner {
					return intent, errors.New("offeror cannot accept their own offer")
				}
				controls = controls || key == sourceOrder.Owner
			}
			if !controls {
				return intent, errors.New("connected wallet cannot authorize the listed NFT source")
			}
			l.MarketOwnerKey, l.MarketTerms = sourceOrder.Owner, sourcePlan.Terms
			settlementWallet = sourceOrder.Seller
		}
		if build.Action == "cancel-offer" && order.Legacy != nil {
			order.RecoveryAddress, err = foreignPaymentOwnerAddress(order, r.Wallet, s.Network)
			if err != nil {
				return intent, err
			}
		}
		if err = bindCNFTSelection(order, &build); err != nil {
			return intent, err
		}
		plan, err := planForeignForService(s, u, order, build.Action, unit, settlementWallet, protocol)
		if err != nil {
			return intent, err
		}
		if sourcePlan != nil {
			if err = normalizeJPGV2PairProceeds(plan, sourcePlan, protocol); err != nil {
				return intent, err
			}
		}
		if err = cnftValueReview(o.MarketOrder, o.ID, plan, true); err != nil {
			return intent, err
		}
		if plan.MarketOrder != nil && order.CNFT != nil {
			o.MarketOrder = plan.MarketOrder
			o.ID = plan.MarketOrder.OrderID
		}
		o.MarketTerms = plan.Terms
		addPlan(plan)
		if sourcePlan != nil {
			payouts = append(payouts, jpgV2SourcePresentation(sourcePlan)...)
		}
	} else if build.Action == "migrate" {
		l := build.Listing
		if l == nil {
			return intent, errors.New("migration requires its source listing")
		}
		u, order, err := resolveForeign(ctx, s, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, build.Action)
		if err != nil {
			return intent, err
		}
		if err = enforceForeignOrderCount(order.Profile, &build); err != nil {
			return intent, err
		}
		if err = checkForeignListing(*l, u, order); err != nil {
			return intent, err
		}
		c := &check{s: s, r: Request{Intent: intent, Wallet: r.Wallet}, protocol: protocol}
		plan, err := c.migrationPlan(ctx, u, order, *l)
		if err != nil {
			return intent, err
		}
		l.MarketOwnerKey = order.Owner
		l.MarketTerms = plan.Terms
		payouts = append(payouts, migrationPresentation(s.Release.Scripts["ask"].Address, *l, u, plan)...)

	} else {
		return intent, errors.New("unsupported foreign preparation")
	}
	intent.Payouts = payouts
	if hasJabSource && (build.Action == "buy" || build.Action == "accept-offer") {
		note := "This transaction creates new venue treasury outputs; their minimum UTxO funding is included in the venue total."
		found := false
		for _, existing := range intent.Notes {
			if existing == note {
				found = true
			}
		}
		if !found {
			intent.Notes = append(append([]string(nil), intent.Notes...), note)
		}
	}
	return intent, nil
}

func checkForeignListing(l Listing, u cardano.UTxO, order *cardano.ForeignOrder, actions ...string) error {
	if order.LegacyNamedValue != nil && !sameMarketOrder(l.MarketOrder, order.LegacyNamedValue) {
		return errors.New("legacy named NFT complete source review differs")
	}
	if order.LegacyJPGValue != nil {
		return legacyJPGValueMetadata(l, nil, order, l.MarketOrder)
	}
	if order.JPGV3Basket != nil {
		return checkJPGV3BasketListing(l, u, order)
	}
	if order.VenueValue != nil {
		action := "migrate"
		if len(actions) > 0 {
			action = actions[0]
		}
		return venueValueMetadata(l, nil, order, l.MarketOrder, action)
	}
	if order.JPGGeneralValue != nil {
		return checkJPGGeneralListing(l, u, order)
	}
	if err := checkAdvertisedJPGSingletonManifest(l, u, order); err != nil {
		return err
	}
	if err := checkJPGValueAskListing(l, order); err != nil {
		return err
	}
	if err := checkFliprNativeListing(l, order); err != nil {
		return err
	}
	if order.CNFT != nil && (!reflect.DeepEqual(l.PriceAssets, order.CNFT.PriceAssets) || !reflect.DeepEqual(l.NativePrice, order.CNFT.NativePrice)) {
		return errors.New("CNFT native consideration differs from live source")
	}
	if l.RecoveryOnly != order.RecoveryOnly {
		return errors.New("owner recovery mode differs from its live source")
	}
	unit := order.Policy + order.Name
	if order.Kind != "ask" || (l.MarketOwnerKey != "" && l.MarketOwnerKey != order.Owner) || l.Chain != "" && l.Chain != "cardano" || l.Asset.Unit != unit || l.Asset.PolicyID != order.Policy || l.Asset.Name != order.Name || l.Asset.Quantity != u.Quantity(unit).String() || l.PolicyID != order.Policy || l.Seller != order.Seller {
		return errors.New("foreign listing differs from its live script datum or escrow")
	}
	return validateForeignMetadata(order, l.Venue, l.MarketProfile, l.MarketAddress)
}
func checkForeignOffer(o Offer, u cardano.UTxO, order *cardano.ForeignOrder) error {
	if order.LegacyJPGValue != nil {
		return legacyJPGValueMetadata(Listing{}, &o, order, o.MarketOrder)
	}
	if order.CNFT != nil && !reflect.DeepEqual(o.AmountAssets, order.CNFT.PriceAssets) {
		return errors.New("CNFT offered native Value differs from live source")
	}
	if o.RecoveryOnly != order.RecoveryOnly {
		return errors.New("offer recovery mode differs from its live source")
	}
	if order.Kind == "ask" || o.Chain != "" && o.Chain != "cardano" || o.Kind != order.Kind || o.PolicyID != order.Policy || o.Name != order.Name || o.Amount != order.Price.String() || o.Offeror != order.Seller {
		return errors.New("foreign offer differs from its live script datum or escrow")
	}
	return validateForeignMetadata(order, o.Venue, o.MarketProfile, o.MarketAddress)
}
func (c *check) foreignInput(ctx context.Context, id cardano.Ref, venue, profile, address, action string, managedTokenRiot ...bool) (cardano.UTxO, *cardano.ForeignOrder, error) {
	u, err := c.input(id, address)
	if err != nil {
		return u, nil, err
	}
	p, err := cardano.MarketProfileForAddress(address, c.s.Network)
	if err != nil {
		return u, nil, err
	}
	if p.ID != profile || p.Venue != venue || !p.Allows(foreignAction(action)) {
		return u, nil, errors.New("unverified foreign venue action is disabled")
	}
	if err = enforceForeignOrderCount(p, c.r.Intent.Build); err != nil {
		return u, nil, err
	}

	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, err = c.s.Provider.Datum(ctx, u.DatumHash)
		if err != nil {
			return u, nil, err
		}
	}
	order, err := cardano.DecodeForeignOrder(u, c.s.Network)
	if err == nil && order.CNFT != nil {
		err = bindCNFTOrder(ctx, c.s, order, c.tx, u)
	}
	if err == nil {
		err = recoveryAction(order, action)
	}
	if err != nil {
		return u, nil, err
	}
	if (action == "buy" || action == "migrate" || action == "accept-offer") && c.s.isFeeReceiptPolicy(order.Policy) {
		return u, nil, errors.New("fee authorization receipts cannot be traded")
	}
	ownerAddress := c.r.Wallet.ChangeAddress
	if (action == "unlist" || action == "cancel-offer") && (order.Legacy != nil || order.TokenRiot != nil) && c.r.Intent.Build.CNFTAction == "" {
		ownerAddress, err = foreignPaymentOwnerAddress(order, c.r.Wallet, c.s.Network)
		if err != nil {
			return u, nil, err
		}
		order.RecoveryAddress = ownerAddress
	}
	if order.TokenRiot != nil && (len(managedTokenRiot) == 0 || !managedTokenRiot[0]) {
		validity, err := tokenRiotBodyValidity(c.tx.Ledger.ValidityIntervalStart(), c.tx.Ledger.TTL())
		if err != nil {
			return u, nil, err
		}
		order.TokenRiotPlan, err = tokenRiotLivePlan(ctx, c.s, u, action, ownerAddress, validity)
		if err != nil {
			return u, nil, err
		}
		inputs := make([]cardano.UTxO, 0, len(c.inputs))
		for _, input := range c.inputs {
			inputs = append(inputs, input)
		}
		if err = cardano.CheckTokenRiotInputComposition(inputs, u.Address, 1); err != nil {
			return u, nil, err
		}
		if dependency := order.TokenRiotPlan.ConfigurationRef; dependency != nil {
			if _, spent := c.inputs[dependency.String()]; spent {
				return u, nil, errors.New("Token Riot configuration cannot be spent")
			}
			reference, ok := c.reference[dependency.String()]
			if !ok {
				return u, nil, errors.New("live Token Riot configuration reference is missing")
			}
			authenticated, e := cardano.AuthenticateTokenRiotConfig(reference, c.s.Network)
			if e != nil {
				return u, nil, e
			}
			live, e := resolveTokenRiotConfiguration(ctx, c.s)
			if e != nil {
				return u, nil, e
			}
			if reference.Ref != live.Input.Ref || authenticated.DatumCBOR != live.DatumCBOR || reference.Address != live.Input.Address || reference.Lovelace != live.Input.Lovelace || !reflect.DeepEqual(reference.Assets, live.Input.Assets) {
				return u, nil, errors.New("Token Riot configuration reference changed")
			}
			c.usedReferences[dependency.String()] = true
		}
	}
	if order.Legacy != nil {
		if err := c.legacyContext(u, order); err != nil {
			return u, nil, err
		}
	}
	// The ledger script language is part of admission. A script with matching
	// bytes in the wrong language has a different hash and cannot fill this role.
	resolved := []common.Utxo{}
	available := script.AvailablePlutusScripts(c.tx.Ledger, resolved)
	a, _ := cardano.Address(address, c.s.Network, false)
	hash := a.PayloadPayload().(common.AddressPayloadScriptHash).Hash
	program := available[hash]
	if program == nil {
		var selected *cardano.UTxO
		for _, reference := range c.reference {
			if reference.ReferenceScript == nil {
				continue
			}
			actual, err := cardano.ScriptHash(reference.ReferenceScript)
			if err != nil || actual != p.PaymentHash || reference.ReferenceScript.Language != p.Language {
				continue
			}
			copy := reference
			if selected == nil || c.usedReferences[reference.Ref.String()] {
				selected = &copy
			}
			if c.usedReferences[reference.Ref.String()] {
				break
			}
		}
		if selected != nil {
			raw, err := cardano.Bytes(selected.ReferenceScript.CBOR)
			if err != nil {
				return u, nil, err
			}
			switch p.Language {
			case "PlutusV1":
				program = common.PlutusV1Script(raw)
			case "PlutusV2":
				program = common.PlutusV2Script(raw)
			case "PlutusV3":
				program = common.PlutusV3Script(raw)
			}
			c.usedReferences[selected.Ref.String()] = true
		}
	}

	matches := false
	switch program.(type) {
	case common.PlutusV1Script:
		matches = p.Language == "PlutusV1"
	case common.PlutusV2Script:
		matches = p.Language == "PlutusV2"
	case common.PlutusV3Script:
		matches = p.Language == "PlutusV3"
	}
	if !matches {
		return u, nil, errors.New("foreign input requires the exact authenticated script and language witness")
	}
	if u.DatumType == "hash" {
		found := false
		for _, datum := range c.tx.Ledger.Witnesses().PlutusData() {
			if strings.EqualFold(datum.Hash().String(), u.DatumHash) {
				found = true
			}
		}
		if !found {
			return u, nil, errors.New("foreign datum witness is missing")
		}
	}
	return u, order, nil
}
func (c *check) matchForeignOutput(p foreignOutput) (int, error) {
	for i, out := range c.tx.Ledger.Outputs() {
		address, err := cardano.OutputAddress(out)
		if err != nil {
			return -1, err
		}
		if c.usedOutputs[i] || address != p.Address || out.Amount().Cmp(p.Coins) != 0 || !equalAssets(assets(out), p.Assets) || out.ScriptRef() != nil {
			continue
		}
		if hashed, ok := p.Datum.(cnftHashedDatum); ok {
			if !c.matchCNFTHashDatum(out, hashed) {
				continue
			}
		} else if p.Datum == nil {
			if out.Datum() != nil || out.DatumHash() != nil {
				continue
			}
		} else {
			expectedRaw, err := cardano.Encode(p.Datum)
			if err != nil {
				return -1, err
			}
			expected, err := cardano.Datum(hex.EncodeToString(expectedRaw))
			if err != nil {
				return -1, err
			}
			if !reflect.DeepEqual(outputDatum(out), expected) {
				continue
			}
		}
		c.usedOutputs[i] = true
		return i, nil
	}
	return -1, errors.New("foreign settlement differs from its prepared recipients, amounts, assets or datum")
}
func (c *check) foreignRedeemer(u cardano.UTxO, order *cardano.ForeignOrder, action string, offset int) error {
	if order.CNFT != nil {
		return c.cnftRedeemers()
	}
	inputs := script.SortInputs(c.tx.Ledger.Inputs())
	index := -1
	for i, in := range inputs {
		if ref(in) == u.Ref {
			index = i
		}
	}
	found := false
	for key, value := range c.tx.Ledger.Witnesses().Redeemers().Iter() {
		if key.Tag != common.RedeemerTagSpend || int(key.Index) != index {
			continue
		}
		raw, err := value.Data.MarshalCBOR()
		if err != nil {
			return err
		}
		v, err := cardano.Datum(hex.EncodeToString(raw))
		if err != nil {
			return err
		}
		branch, fields, ok := cardano.Constr(v)
		if !ok {
			return errors.New("invalid foreign spend redeemer")
		}
		cancel := action == "unlist" || action == "cancel-offer" || action == "migrate"
		switch order.Profile.ABI {
		case "jab-v1":
			wanted := uint64(0)
			if cancel {
				wanted = 1
			}
			if branch != wanted || len(fields) != 0 {
				return errors.New("JOB legacy canonical action redeemer changed")
			}
		case "tokenriot-v2":
			decoded, err := cardano.ParseTokenRiotRedeemer(v)
			if err != nil {
				return err
			}
			if cancel {
				if decoded.Kind != "remove" {
					return errors.New("Token Riot cancellation branch differs")
				}
			} else {
				buyer, err := cardano.TokenRiotPayToFromAddress(c.r.Wallet.ChangeAddress)
				if err != nil {
					return err
				}
				if decoded.Kind != "buy" || decoded.Buyer == nil || *decoded.Buyer != buyer || decoded.SpecificToken != "" {
					return errors.New("Token Riot buy recipient differs")
				}
			}
		case "jpg-v1-sale", "jpg-v1-offer", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "cnft-v2", "cnft-v3-direct", "flipr-v1", "flipr-v2":
			if order.Legacy == nil {
				return errors.New("legacy order datum is missing")
			}
			legacyAction := "buy"
			if cancel {
				legacyAction = "cancel"
			}
			expected, err := cardano.LegacyMarketRedeemer(order.Legacy.Profile, legacyAction)
			if err != nil {
				return err
			}
			i, expectedFields, valid := cardano.Constr(expected)
			if !valid || branch != i || len(fields) != len(expectedFields) {
				return errors.New("legacy action redeemer differs")
			}
		case "jpg-v2-swap":
			expected := uint64(1)
			if cancel {
				expected = 0
			}
			if branch != expected || len(fields) != 0 {
				return errors.New("foreign JPG v2 branch differs from confirmed action")
			}
		case "jab-v2-ib", "jab-v2-offer":
			if cancel {
				if branch != 1 || len(fields) != 0 {
					return errors.New("JOB cancellation redeemer differs")
				}
			} else {
				if branch != 0 || len(fields) != 1 {
					return errors.New("JOB acceptance redeemer differs")
				}
				treasuries, ok := fields[0].([]any)
				if !ok || len(treasuries) != 0 {
					return errors.New("JOB treasury inputs are disabled; use new treasury outputs")
				}
			}
		case "jpg-v3-ask", "wayup-v2":
			if cancel {
				if branch != 1 || len(fields) != 0 {
					return errors.New("foreign JPG v3 cancellation branch differs")
				}
			} else {
				n, ok := fieldsIndex(fields)
				if branch != 0 || !ok || n != uint64(offset) {
					return errors.New("foreign JPG v3 ordered payout offset differs")
				}
			}
		default:
			return errors.New("unsupported foreign redeemer profile")
		}
		found = true
	}
	if !found {
		return errors.New("foreign spending redeemer is missing")
	}
	return nil
}
func fieldsIndex(fields []any) (uint64, bool) {
	if len(fields) != 1 {
		return 0, false
	}
	n, ok := fields[0].(uint64)
	return n, ok
}

func (c *check) foreignSettlement(ctx context.Context) error {
	if handled, err := c.settleJPGOwnerCancelBatch(ctx); handled {
		return err
	}
	if handled, err := c.settleJPGGeneralBatch(ctx); handled {
		return err
	}
	if handled, err := c.settleCNFTExchange(ctx); handled {
		return err
	}
	if handled, err := c.settleCNFTDirectClose(ctx); handled {
		return err
	}
	if bundleMigrationBuild(c.r.Intent.Build) {
		return c.settleBundleMigration(ctx)
	}
	if c.r.Intent.Build.Action == "settle-auction" {
		return c.settleCNFTAuction()
	}
	expectedPayouts := []Payout{}
	b := c.r.Intent.Build
	required, err := serviceRequired(c.r, nil)
	if err != nil {
		return err
	}
	if handled, err := c.settleCNFTEscrowBatch(ctx, required); handled {
		return err
	}
	if handled, err := c.jpgValueOfferSettlement(ctx, required); handled {
		return err
	}
	if handled, err := c.settleLegacyJPGValue(ctx, required); handled {
		return err
	}
	if handled, err := c.venueValueSettlement(ctx, required); handled {
		return err
	}
	if handled, err := c.tokenRiotSettlement(ctx, required); handled {
		return err
	}
	if b.Action == "buy" || b.Action == "unlist" {
		if len(b.Listings) < 1 || len(b.Listings) > 10 {
			return errors.New("foreign batch requires one to ten orders")
		}
		if err = listingComposition(b.Listings, b.Action); err != nil {
			return err
		}
		if b.Action == "buy" && !composableValueBuild(b) {
			units := map[string]bool{}
			for _, l := range b.Listings {
				if units[l.Asset.Unit] {
					return errors.New("duplicate purchased asset")
				}
				units[l.Asset.Unit] = true
			}
		}
		seen := map[string]bool{}
		for _, l := range b.Listings {
			if l.Venue == "aggro" {
				_, shown, e := c.mixedAggroListing(l)
				if e != nil {
					return e
				}
				if seen[l.UTxO.String()] && b.Action == "buy" {
					return errors.New("duplicate purchased asset")
				}
				seen[l.UTxO.String()] = true
				expectedPayouts = append(expectedPayouts, shown...)
				continue
			}
			u, order, err := c.foreignInput(ctx, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, b.Action)
			if err != nil {
				return err
			}
			if err = checkForeignListing(l, u, order, b.Action); err != nil {
				return err
			}
			if seen[l.UTxO.String()] && b.Action == "buy" {
				return errors.New("duplicate purchased foreign asset")
			}
			seen[l.UTxO.String()] = true
			if order.Profile.Composition == "single-order" {
				for _, other := range c.inputs {
					if other.Ref == u.Ref || (order.CNFT != nil && order.CNFT.Counter != nil && other.Ref == order.CNFT.Counter.Ref) {
						continue
					}
					if _, err := paymentKey(other.Address, c.s.Network); err != nil {
						return errors.New("JOB requires exactly one order and no treasury inputs")
					}
				}
			}
			if order.Profile.Composition == "same-script" {
				for _, other := range c.inputs {
					if _, err := paymentKey(other.Address, c.s.Network); err == nil {
						continue
					}
					p, err := cardano.MarketProfileForAddress(other.Address, c.s.Network)
					if err != nil || p.PaymentHash != order.Profile.PaymentHash {
						return errors.New("foreign swap prohibits other spending script hashes")
					}
				}
			}
			key, _ := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
			if b.Action == "unlist" {
				if err = c.requireForeignOwner(order); err != nil {
					return err
				}
			} else {
				if c.walletControlsForeignOwner(order) {
					return errors.New("owner cannot buy their own foreign order")
				}
				if err = c.requireSigner(key); err != nil {
					return err
				}
			}
			if err = bindCNFTSelection(order, b); err != nil {
				return err
			}
			plan, err := planForeignForService(c.s, u, order, b.Action, "", c.r.Wallet.ChangeAddress, c.protocol, b.SelectedPayments)
			if err != nil {
				return err
			}
			if order.JPGValueAsk != nil && b.Action == "buy" {
				if err = c.jpgValueAskContext(u, order); err != nil {
					return err
				}
			}
			if order.VenueValue != nil && order.Profile.ID == "wayup-ask" {
				if err = c.composableValueInputs(u); err != nil {
					return err
				}
				if !sameMarketOrder(l.MarketOrder, plan.MarketOrder) {
					return errors.New("Wayup complete source allocations changed")
				}
				for _, pay := range order.VenueValue.Payments {
					if key, e := paymentKey(pay.Address, c.s.Network); b.Action == "buy" && e == nil && (c.walletKeys[key] || key == c.s.Release.FeeAuthorizationKeyHash) {
						return errors.New("Wayup payout aliases connected wallet or private authority")
					}
				}
			}
			if order.JPGV3Basket != nil {
				if err = c.jpgV3BasketContext(u, order); err != nil {
					return err
				}
				if b.Action == "buy" && !sameMarketOrder(l.MarketOrder, plan.MarketOrder) {
					return errors.New("JPG V3 complete source allocation changed after review")
				}
			}
			if order.JPGGeneralValue != nil && b.Action == "buy" {
				if err = c.jpgGeneralContext(u, order); err != nil {
					return err
				}
				if !sameMarketOrder(l.MarketOrder, plan.MarketOrder) || !reflect.DeepEqual(l.PriceAssets, plan.PriceAssets) {
					return errors.New("JPG complete receive/payment manifest changed after review")
				}
			}
			expectedPayouts = append(expectedPayouts, foreignPresentation(b.Action, c.r.Wallet.ChangeAddress, plan)...)
			if b.Action == "unlist" && order.FliprNative == nil && order.JPGValueAsk == nil {
				expectedPayouts = append(expectedPayouts, Payout{Address: "", Lovelace: l.Price, Label: "Ask", Side: "info"})
			}
			if err = cnftValueReview(l.MarketOrder, l.ID, plan, false); err != nil {
				return err
			}
			if l.Price != planPrice(plan).String() || !reflect.DeepEqual(l.MarketTerms, plan.Terms) {
				return errors.New("foreign price or protocol payout minima changed; refresh and confirm")
			}
			offset := -1
			for i, p := range plan.Outputs {
				found, err := c.matchForeignOutput(p)
				if err != nil {
					return err
				}
				if i == 0 {
					offset = found
				}
				if order.CNFT != nil && order.CNFT.Plan != nil && i < order.CNFT.Plan.ExactPayoutCount && found != i {
					return errors.New("CNFT fixed prefix position changed")
				}
				payoutCount := len(order.Payouts)
				if order.VenueValue != nil && order.VenueValue.Wayup != nil {
					payoutCount = len(order.VenueValue.Payments)
				}
				if (order.Profile.ABI == "jpg-v3-ask" || order.Wayup != nil) && b.Action == "buy" && i < payoutCount && found != offset+i {
					return errors.New("JPG v3 payout outputs must remain consecutive and ordered")
				}
			}
			if err = c.foreignRedeemer(u, order, b.Action, offset); err != nil {
				return err
			}
			c.summary.Ask.Add(c.summary.Ask, planPrice(plan))
			if b.Action == "buy" {
				c.summary.Seller.Add(c.summary.Seller, mustAmount(plan.Terms.Seller))
				c.summary.Royalty.Add(c.summary.Royalty, mustAmount(plan.Terms.Royalty))
				c.summary.VenueFee.Add(c.summary.VenueFee, mustAmount(plan.Terms.VenueFee))
				c.summary.NFTDeposit.Add(c.summary.NFTDeposit, plan.NFTDeposit)
				c.summary.EscrowContribution.Add(c.summary.EscrowContribution, mustAmount(u.Lovelace))
			}
		}
	} else if b.Action == "accept-offer" || b.Action == "cancel-offer" {
		o := b.Offer
		if o == nil {
			return errors.New("foreign offer needs a wallet NFT")
		}
		if b.Listing != nil {
			if err = sourceOfferComposition(b); err != nil {
				return err
			}
		}
		u, order, err := c.foreignInput(ctx, o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, b.Action)
		if err != nil {
			return err
		}
		if err = checkForeignOffer(*o, u, order); err != nil {
			return err
		}
		if order.Profile.Composition == "same-script" || order.Profile.Composition == "single-order" {
			for _, other := range c.inputs {
				if other.Ref == u.Ref || (order.CNFT != nil && order.CNFT.Counter != nil && other.Ref == order.CNFT.Counter.Ref) {
					continue
				}
				if b.Listing != nil && other.Ref == b.Listing.UTxO && order.Profile.ID == "jpg-v2-swap" {
					continue
				}
				if _, err := paymentKey(other.Address, c.s.Network); err != nil {
					return errors.New("foreign offer fill requires exactly one script order")
				}
			}
		}
		unit := b.AssetUnit
		if order.Kind == "asset" {
			unit = order.Policy + order.Name
		}
		var sourcePlan *foreignPlan
		settlementWallet := c.r.Wallet.ChangeAddress
		if b.Action == "cancel-offer" {
			if err = c.requireForeignOwner(order); err != nil {
				return err
			}
		} else if b.Listing != nil {
			l := b.Listing
			source, sourceOrder, e := c.foreignInput(ctx, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, "unlist")
			if e != nil {
				return e
			}
			if e = checkForeignListing(*l, source, sourceOrder); e != nil {
				return e
			}
			if l.Price != sourceOrder.Price.String() {
				return errors.New("source ask price changed; refresh and review")
			}
			if unit == "" {
				unit = l.Asset.Unit
			}
			sourcePlan, e = planJPGV2Source(source, sourceOrder, u, order, unit)
			if e != nil {
				return e
			}
			if c.walletControlsForeignOwner(order) {
				return errors.New("offeror cannot accept their own offer")
			}
			if e = c.requireForeignOwner(sourceOrder); e != nil {
				return e
			}
			if len(c.tx.Ledger.RequiredSigners()) != 1 || c.tx.Ledger.RequiredSigners()[0].String() != sourceOrder.Owner {
				return errors.New("listed JPG V2 fill requires only its source owner as operation signer")
			}
			if !reflect.DeepEqual(l.MarketTerms, sourcePlan.Terms) {
				return errors.New("source refund changed; refresh and confirm")
			}
			if e = c.foreignRedeemer(source, sourceOrder, "buy", 0); e != nil {
				return e
			}
			settlementWallet = sourceOrder.Seller
		} else if order.CNFT != nil && b.SelectedReceives != nil {
			key, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
			if err != nil {
				return err
			}
			if err = c.requireSigner(key); err != nil {
				return err
			}
		} else {
			nft, err := c.walletNFT(unit)
			if err != nil {
				return err
			}
			owner, _ := paymentKey(nft.Address, c.s.Network)
			if owner == order.Owner {
				return errors.New("offeror cannot accept their own offer")
			}
			if err = c.requireSigner(owner); err != nil {
				return err
			}
		}
		if err = bindCNFTSelection(order, b); err != nil {
			return err
		}
		plan, err := planForeignForService(c.s, u, order, b.Action, unit, settlementWallet, c.protocol)
		if err != nil {
			return err
		}
		if sourcePlan != nil {
			if err = normalizeJPGV2PairProceeds(plan, sourcePlan, c.protocol); err != nil {
				return err
			}
		}
		expectedPayouts = append(expectedPayouts, foreignPresentation(b.Action, c.r.Wallet.ChangeAddress, plan)...)
		if sourcePlan != nil {
			expectedPayouts = append(expectedPayouts, jpgV2SourcePresentation(sourcePlan)...)
		}
		if err = cnftValueReview(o.MarketOrder, o.ID, plan, false); err != nil {
			return err
		}
		if !reflect.DeepEqual(o.MarketTerms, plan.Terms) {
			return errors.New("foreign offer settlement or protocol minima changed; refresh and confirm")
		}
		for _, p := range plan.Outputs {
			if _, err = c.matchForeignOutput(p); err != nil {
				return err
			}
		}
		if sourcePlan != nil {
			for _, p := range sourcePlan.Outputs {
				if _, err = c.matchForeignOutput(p); err != nil {
					return err
				}
			}
		}
		if err = c.foreignRedeemer(u, order, b.Action, 0); err != nil {
			return err
		}
		c.summary.Bid.Set(order.Price)
		if b.Action == "cancel-offer" {
			c.summary.Bid.Set(plan.Refund)
		} else {
			c.summary.Seller.Set(mustAmount(plan.Terms.Seller))
			c.summary.Royalty.Set(mustAmount(plan.Terms.Royalty))
			c.summary.VenueFee.Set(mustAmount(plan.Terms.VenueFee))
			c.summary.NFTDeposit.Set(plan.NFTDeposit)
			c.summary.EscrowContribution.Set(mustAmount(u.Lovelace))
			if sourcePlan != nil {
				c.summary.EscrowContribution.Add(c.summary.EscrowContribution, mustAmount(sourcePlan.UTxO.Lovelace))
			}
		}
	} else if b.Action == "migrate" {
		l := b.Listing
		if l == nil {
			return errors.New("migration requires its source listing")
		}
		u, order, err := c.foreignInput(ctx, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, b.Action)
		if err != nil {
			return err
		}
		if err = checkForeignListing(*l, u, order); err != nil {
			return err
		}
		for _, other := range c.inputs {
			if other.Ref == u.Ref {
				continue
			}
			if _, err := paymentKey(other.Address, c.s.Network); err != nil {
				return errors.New("migration requires one foreign source order")
			}
		}
		if err = c.requireForeignOwner(order); err != nil {
			return err
		}
		if order.Wayup != nil {
			if err = c.requireSigner(migrationOwner(order, c.r.Wallet, c.s.Network)); err != nil {
				return err
			}
		}
		plan, err := c.migrationPlan(ctx, u, order, *l)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(l.MarketTerms, plan.Terms) {
			return errors.New("Aggro migration deposit changed; refresh and review")
		}
		expectedPayouts = append(expectedPayouts, migrationPresentation(c.s.Release.Scripts["ask"].Address, *l, u, plan)...)

		for _, p := range plan.Outputs {
			if _, err = c.matchForeignOutput(p); err != nil {
				return err
			}
		}
		if err = c.foreignRedeemer(u, order, b.Action, 0); err != nil {
			return err
		}
		c.summary.Ask.Set(mustAmount(l.Price))
		c.summary.EscrowContribution.Set(mustAmount(u.Lovelace))
	} else {
		return errors.New("foreign migration/action is not independently verified")
	}
	if err = c.foreignConfirmation(expectedPayouts, required); err != nil {
		return err
	}
	if required {
		return c.transactionService(serviceFee(max(1, len(b.Listings))))
	}
	return c.transactionService(new(big.Int))
}

func migrationStake(wallet Wallet, owner, source string, network string) string {
	for _, raw := range append(append([]string{wallet.ChangeAddress}, wallet.Addresses...), source) {
		a, err := cardano.Address(raw, network, true)
		if err != nil || a.PaymentKeyHash().String() != owner || a.Type() != common.AddressTypeKeyKey {
			continue
		}
		return a.StakeKeyHash().String()
	}
	return ""
}
func migrationDatum(order *cardano.ForeignOrder, price *big.Int, record *cardano.Registry, wallet Wallet, network string) any {
	ownerKey := migrationOwner(order, wallet, network)
	owner, _ := hex.DecodeString(ownerKey)
	policy, _ := hex.DecodeString(order.Policy)
	name, _ := hex.DecodeString(order.Name)
	stake := any(cbor.Tag{Number: 122, Content: []any{}})
	if hash := migrationStake(wallet, ownerKey, order.Seller, network); hash != "" {
		raw, _ := hex.DecodeString(hash)
		stake = cbor.Tag{Number: 121, Content: []any{raw}}
	}
	return cbor.Tag{Number: 121, Content: []any{owner, policy, name, price, stake, cbor.Tag{Number: 122, Content: []any{}}, big.NewInt(record.RoyaltyBPS)}}
}
func (c *check) migrationPlan(ctx context.Context, u cardano.UTxO, order *cardano.ForeignOrder, l Listing) (*foreignPlan, error) {
	if order.Kind != "ask" || order.Profile.Migration != "atomic" || order.Profile.Language == "PlutusV1" {
		return nil, errors.New("this venue requires a confirmed wallet recovery before a new Aggro listing")
	}
	price, err := positive(l.Price)
	if err != nil {
		return nil, err
	}
	record, err := c.liveRegistry(ctx, order.Policy)
	if err != nil {
		return nil, err
	}
	seller := order.Seller
	if order.Wayup != nil {
		seller = c.r.Wallet.ChangeAddress
	}
	if err = c.fillable(price, record, seller, twoADA, 0); err != nil {
		return nil, err
	}
	datum := migrationDatum(order, price, record, c.r.Wallet, c.s.Network)
	coins := mustAmount(u.Lovelace)
	if coins.Cmp(twoADA) < 0 {
		coins = new(big.Int).Set(twoADA)
	}
	value := map[string]*big.Int{order.Policy + order.Name: u.Quantity(order.Policy + order.Name)}
	coins, err = outputMinimum(c.s.Release.Scripts["ask"].Address, coins, value, datum, c.protocol.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	return &foreignPlan{UTxO: u, Order: order, Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: coins.String(), Escrow: u.Lovelace, NFTDeposit: "0"}, Outputs: []foreignOutput{{Address: c.s.Release.Scripts["ask"].Address, Coins: coins, Assets: value, Datum: datum, Label: "Ask"}}, NFTDeposit: new(big.Int), Refund: new(big.Int)}, nil
}

func planForeignJab(u cardano.UTxO, order *cardano.ForeignOrder, action, selectedUnit, wallet string, p provider.Protocol) (*foreignPlan, error) {
	var source *cardano.JabSettlementPlan
	var err error
	if action == "buy" && order.JabBuy != nil {
		source, err = cardano.JabPlanBuy(order.JabBuy, mustAmount(u.Lovelace), u.Assets, "mainnet")
	} else if action == "accept-offer" && order.JabOffer != nil {
		source, err = cardano.JabPlanAcceptOffer(order.JabOffer, mustAmount(u.Lovelace), u.Assets, selectedUnit, wallet, "mainnet")
	} else {
		return nil, errors.New("JOB datum kind differs from action")
	}
	if err != nil {
		return nil, err
	}
	plan := &foreignPlan{UTxO: u, Order: order, Terms: &MarketTerms{Payouts: []Payout{}, Royalty: source.RoyaltyLovelace.String(), Deposit: "0", Escrow: u.Lovelace, NFTDeposit: "0"}, NFTDeposit: new(big.Int), Refund: new(big.Int)}
	add := func(address string, coins *big.Int, value map[string]*big.Int, datum any, label string, terms bool) error {
		normal, err := outputMinimum(address, coins, value, datum, p.CoinsPerUtxoByte)
		if err != nil {
			return err
		}
		plan.Outputs = append(plan.Outputs, foreignOutput{address, normal, value, datum, label})
		if terms {
			plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: address, Lovelace: normal.String(), Label: label})
		}
		return nil
	}
	if err = add(source.SellerAddress, source.SellerLovelace, map[string]*big.Int{}, nil, "Seller", true); err != nil {
		return nil, err
	}
	seller := new(big.Int).Set(plan.Outputs[0].Coins)
	if action == "buy" {
		seller.Sub(seller, mustAmount(u.Lovelace))
		plan.Terms.Deposit = u.Lovelace
	}
	plan.Terms.Seller = seller.String()
	treasury := new(big.Int)
	for _, payment := range source.Provisions {
		if !cardano.JabTreasuryAddressIsValid(payment.Address) {
			return nil, errors.New("JOB payout treasury is not a published shard")
		}
		datum, err := cardano.Datum(payment.DatumCBOR)
		if err != nil {
			return nil, err
		}
		label := "Venue fee"
		if payment.RoyaltyLovelace.Sign() > 0 && payment.VenueFeeLovelace.Sign() > 0 {
			label = "Venue fee and royalties"
		} else if payment.RoyaltyLovelace.Sign() > 0 {
			label = "Collection royalties"
		}
		if err = add(payment.Address, payment.Lovelace, map[string]*big.Int{}, datum, label, true); err != nil {
			return nil, err
		}
		treasury.Add(treasury, plan.Outputs[len(plan.Outputs)-1].Coins)
	}
	plan.Terms.VenueFee = new(big.Int).Sub(treasury, source.RoyaltyLovelace).String()
	if action == "buy" {
		if err = add(wallet, twoADA, map[string]*big.Int{order.Policy + order.Name: big.NewInt(1)}, nil, "ADA with your NFT", false); err != nil {
			return nil, err
		}
		plan.NFTDeposit.Set(plan.Outputs[len(plan.Outputs)-1].Coins)
	} else {
		plan.Terms.Deposit = source.OfferorLovelace.String()
		coins := new(big.Int).Set(source.OfferorLovelace)
		if coins.Cmp(twoADA) < 0 {
			coins.Set(twoADA)
		}
		if err = add(source.OfferorAddress, coins, map[string]*big.Int{selectedUnit: big.NewInt(1)}, nil, "ADA with the offeror's NFT", true); err != nil {
			return nil, err
		}
		plan.NFTDeposit.Set(plan.Outputs[len(plan.Outputs)-1].Coins)
	}
	plan.Terms.NFTDeposit = plan.NFTDeposit.String()
	return plan, nil
}

func foreignPresentation(action, wallet string, plan *foreignPlan) []Payout {
	if plan.Order.VenueValue != nil && plan.Order.Profile.ID == "wayup-ask" {
		return composableVenuePresentation(action, wallet, plan)
	}
	if plan.Order.JPGV3Basket != nil && action == "buy" {
		return jpgV3BasketPresentation(wallet, plan)
	}
	if plan.Order.JPGGeneralValue != nil && action == "buy" {
		return jpgGeneralPresentation(wallet, plan)
	}
	if plan.Order.JPGValueAsk != nil && action == "buy" {
		return jpgValueAskPresentation(wallet, plan)
	}
	if isFliprNativeOrder(plan.Order) {
		return fliprNativePresentation(action, wallet, plan)
	}
	payouts := []Payout{}
	if plan.Order.CNFT != nil {
		return cnftPresentation(action, wallet, plan)
	}
	if action == "unlist" || action == "cancel-offer" {
		payouts = append(payouts, Payout{Address: plan.Outputs[0].Address, Lovelace: plan.Refund.String(), Assets: payoutAssetRows(plan.Outputs[0].Assets), Label: "Returned to you", Side: "info"})
		extra := new(big.Int).Sub(plan.Refund, mustAmount(plan.UTxO.Lovelace))
		if extra.Sign() > 0 {
			payouts = append(payouts, Payout{Address: wallet, Lovelace: extra.String(), Label: "Additional output funding", Side: "debit"})
		}
		return payouts
	}
	if action == "accept-offer" {
		for _, part := range []struct{ label, raw string }{{"Seller", plan.Terms.Seller}, {"Collection royalties", plan.Terms.Royalty}, {"Venue fee", plan.Terms.VenueFee}, {"ADA with the offeror's NFT", plan.NFTDeposit.String()}} {
			if mustAmount(part.raw).Sign() > 0 {
				side := "info"
				if part.label == "Seller" {
					side = "credit"
				}
				label := part.label
				if label == "Venue fee" && plan.Order.JabOffer != nil {
					label = "Venue fees and treasury funding"
				}
				payouts = append(payouts, Payout{Address: "", Lovelace: part.raw, Label: label, Side: side})
			}
		}
		additional := new(big.Int).Neg(mustAmount(plan.UTxO.Lovelace))
		for _, output := range plan.Outputs {
			additional.Add(additional, output.Coins)
		}
		if funded := jpgV2PairMinimumFunding(plan); funded.Sign() > 0 {
			additional.Sub(additional, funded)
			for _, output := range plan.Outputs {
				if output.Label == "Seller" {
					payouts = append(payouts, Payout{Address: output.Address, Lovelace: funded.String(), Label: "Seller output minimum funding", Side: "info"})
					break
				}
			}
		}
		if additional.Sign() > 0 {
			payouts = append(payouts, Payout{Address: "", Lovelace: additional.String(), Label: "Additional output funding", Side: "debit"})
		}
		return payouts
	}
	if plan.Order.JabBuy != nil || isJabLegacyOrder(plan.Order) {
		for _, part := range []struct{ label, raw string }{{"Seller", plan.Terms.Seller}, {"Collection royalties", plan.Terms.Royalty}, {"Venue fee", plan.Terms.VenueFee}} {
			if mustAmount(part.raw).Sign() > 0 {
				label := part.label
				if label == "Venue fee" && plan.Order.JabBuy != nil {
					label = "Venue fees and treasury funding"
				}
				address := ""
				if isJabLegacyOrder(plan.Order) {
					if part.label == "Seller" {
						address = plan.Order.Seller
					}
					if part.label == "Venue fee" {
						address = cardano.JabLegacyTreasuryAddress()
					}
					if part.label == "Collection royalties" {
						if pure, err := cardano.PlanJabLegacyPurchase(plan.UTxO, "mainnet"); err == nil {
							address = pure.Order.RoyaltyAddress
						}
					}
				}
				payouts = append(payouts, Payout{Address: address, Lovelace: part.raw, Label: label, Side: "debit"})
			}
		}
		if isJabLegacyOrder(plan.Order) && plan.Order.LegacyNamedValue != nil {
			assets := []cardano.Asset{}
			for _, asset := range plan.UTxO.Assets {
				if asset.Unit != plan.Order.Policy+plan.Order.Name {
					assets = append(assets, asset)
				}
			}
			payouts = append(payouts, Payout{Address: plan.Order.Seller, Lovelace: "0", Assets: assets, Label: "Native escrow returned to owner", Side: "info"})
		}
		escrowSide := "debit"
		if isJabLegacyOrder(plan.Order) {
			escrowSide = "info"
			if plan.MinimumFunding != nil && plan.MinimumFunding.Sign() > 0 {
				payouts = append(payouts, Payout{Address: wallet, Lovelace: plan.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
			}
		}
		payouts = append(payouts, Payout{Address: plan.Order.Seller, Lovelace: plan.UTxO.Lovelace, Label: "Source escrow returned to owner", Side: escrowSide}, Payout{Address: wallet, Lovelace: plan.NFTDeposit.String(), Label: "ADA with your NFT", Side: "debit"})
		return payouts
	}
	for _, p := range plan.Outputs {
		payouts = append(payouts, Payout{Address: p.Address, Lovelace: p.Coins.String(), Assets: payoutAssetRows(p.Assets), Label: p.Label, Side: "debit"})
	}
	return payouts
}

func migrationPresentation(address string, l Listing, u cardano.UTxO, plan *foreignPlan) []Payout {
	payouts := []Payout{{Address: address, Lovelace: l.Price, Label: "Ask", Side: "info"}}
	extra := new(big.Int).Sub(mustAmount(plan.Terms.Deposit), mustAmount(u.Lovelace))
	if extra.Sign() > 0 {
		payouts = append(payouts, Payout{Address: address, Lovelace: extra.String(), Label: "Additional output funding", Side: "debit"})
	}
	return payouts
}
func (c *check) foreignConfirmation(expected []Payout, service bool) error {
	actual := []Payout{}
	services := 0
	for _, p := range c.r.Intent.Payouts {
		if p.Label == "Aggro service fee" {
			services++
			if !service || services > 1 || p.Address != c.s.Release.ServiceAddress || p.Side != "debit" {
				return errors.New("foreign confirmation service recipient or direction differs")
			}
			continue
		}
		actual = append(actual, p)
	}
	if !reflect.DeepEqual(actual, expected) {
		return errors.New("foreign confirmation funding, recipient or direction differs from its live prepared plan")
	}
	return nil
}

func enforceForeignOrderCount(profile registry.MarketProfile, build *Build) error {
	count := 0
	if build != nil {
		for _, listing := range build.Listings {
			if listing.MarketProfile == profile.ID {
				count++
			}
		}
		if build.Listing != nil && build.Listing.MarketProfile == profile.ID {
			count++
		}
		if build.Offer != nil && build.Offer.MarketProfile == profile.ID {
			count++
		}
		// A Token Riot Offering names one exact original ask. Its C7/C4
		// settlement is one operation with two mandatory protocol inputs,
		// rather than a two-order batch. Live planning independently binds
		// the target datum, owners, complete Values and both redeemers.
		if profile.ID == "tokenriot-market" && count == 2 && build.Action == "accept-offer" && len(build.Listings) == 0 && build.Listing != nil && build.Offer != nil && build.Listing.MarketProfile == profile.ID && build.Offer.MarketProfile == profile.ID && build.Listing.Venue == profile.Venue && build.Offer.Venue == profile.Venue && build.Offer.TargetListing != nil && *build.Offer.TargetListing == build.Listing.UTxO && build.Offer.UTxO != build.Listing.UTxO {
			count = 1
		}
	}
	if count < 1 || profile.MaxOrders < 1 || count > profile.MaxOrders {
		return fmt.Errorf("%s permits at most %d verified orders in one transaction", profile.ID, profile.MaxOrders)
	}
	return nil
}
