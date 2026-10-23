package transactions

import (
	"context"
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/registry"
)

func listingIdentity(l Listing) registry.MarketOrderIdentity {
	return registry.MarketOrderIdentity{Venue: l.Venue, Profile: l.MarketProfile}
}

func listingComposition(listings []Listing, action string) error {
	orders := make([]registry.MarketOrderIdentity, len(listings))
	for i, l := range listings {
		orders[i] = listingIdentity(l)
	}
	return registry.MarketComposition(orders, action)
}

func sourceOfferComposition(b *Build) error {
	if b == nil || b.Offer == nil {
		return errors.New("offer is required")
	}
	var source *registry.MarketOrderIdentity
	if b.Listing != nil {
		identity := listingIdentity(*b.Listing)
		source = &identity
		if b.Action != "accept-offer" {
			return errors.New("source listings are only allowed when accepting an offer")
		}
	}
	return registry.SourceOfferCompatibility(source, registry.MarketOrderIdentity{Venue: b.Offer.Venue, Profile: b.Offer.MarketProfile})
}

func (s Service) aggroPreparedTerms(ctx context.Context, l Listing, action string, wallet Wallet) (cardano.UTxO, *MarketTerms, []Payout, error) {
	rows, err := s.Provider.Resolve(ctx, []cardano.Ref{l.UTxO})
	if err != nil {
		return cardano.UTxO{}, nil, nil, err
	}
	if len(rows) != 1 || rows[0].Ref != l.UTxO {
		return cardano.UTxO{}, nil, nil, errors.New("Aggro source is spent or changed")
	}
	c := &check{s: s, r: Request{Intent: Intent{Build: &Build{Action: action}}, Wallet: wallet}, inputs: map[string]cardano.UTxO{l.UTxO.String(): rows[0]}, scriptInputs: map[string]bool{}}
	u, a, err := c.ask(l)
	if err != nil {
		return u, nil, nil, err
	}
	var record *cardano.Registry
	if action == "buy" {
		record, err = c.liveRegistry(ctx, a.Policy)
		if err != nil {
			return u, nil, nil, err
		}
	}
	terms, payouts, err := aggroMarketTerms(s, u, a, l, action, wallet.ChangeAddress, record)
	if err != nil {
		return u, nil, nil, err
	}
	owner := false
	for _, address := range append([]string{wallet.ChangeAddress}, wallet.Addresses...) {
		key, e := paymentKey(address, s.Network)
		if e != nil {
			return u, nil, nil, e
		}
		owner = owner || key == a.Seller
	}
	if action == "unlist" && !owner || action == "buy" && owner {
		return u, nil, nil, errors.New("connected wallet does not satisfy the Aggro source ownership requirement")
	}
	return u, terms, payouts, nil
}

// Financial components intentionally separate sale proceeds from returned
// source ADA, even though the Aggro seller ledger output combines them.
func aggroMarketTerms(s Service, u cardano.UTxO, a *cardano.Ask, l Listing, action, wallet string, record *cardano.Registry) (*MarketTerms, []Payout, error) {
	seller, err := cardano.FromKeys(a.Seller, a.Stake, s.Network)
	if err != nil {
		return nil, nil, err
	}
	if l.MarketProfile != "" || l.MarketAddress != "" && l.MarketAddress != u.Address || l.MarketOwnerKey != "" && l.MarketOwnerKey != a.Seller || l.Seller != seller {
		return nil, nil, errors.New("Aggro listing metadata differs from its pinned source")
	}
	terms := &MarketTerms{Escrow: u.Lovelace, Deposit: u.Lovelace, Seller: "0", Royalty: "0", VenueFee: "0", NFTDeposit: "0", Payouts: []Payout{}}
	payouts := []Payout{}
	add := func(address, raw, label, side string) {
		terms.Payouts = append(terms.Payouts, Payout{Address: address, Lovelace: raw, Label: label})
		payouts = append(payouts, Payout{Address: address, Lovelace: raw, Label: label, Side: side})
	}
	if action == "unlist" {
		add(wallet, u.Lovelace, "Returned to you", "info")
		add("", a.Price.String(), "Ask", "info")
		return terms, payouts, nil
	}
	if action != "buy" || record == nil || record.Policy != a.Policy || big.NewInt(record.RoyaltyBPS).Cmp(a.MaxRoyaltyBPS) > 0 {
		return nil, nil, errors.New("Aggro royalty record exceeds the seller-authorized ceiling")
	}
	net, royalty, err := split(a.Price, record.RoyaltyBPS)
	if err != nil {
		return nil, nil, err
	}
	terms.Seller, terms.Royalty, terms.NFTDeposit = net.String(), royalty.String(), twoADA.String()
	add(seller, net.String(), "Seller", "debit")
	if royalty.Sign() > 0 {
		address, e := cardano.FromKeys(record.Owner, record.Stake, s.Network)
		if e != nil {
			return nil, nil, e
		}
		add(address, royalty.String(), "Collection royalties", "debit")
	}
	add(seller, u.Lovelace, "Source escrow returned to owner", "debit")
	add(wallet, twoADA.String(), "ADA with your NFT", "debit")
	return terms, payouts, nil
}

// Used by both pure Aggro and mixed dispatch, so adding a foreign input never
// bypasses Aggro ownership, tag, royalty-ceiling or asset checks.
func (c *check) aggroListingSettlement(l Listing) (cardano.UTxO, *cardano.Ask, error) {
	u, a, err := c.ask(l)
	if err != nil {
		return u, nil, err
	}
	c.summary.Ask.Add(c.summary.Ask, a.Price)
	if c.r.Intent.Build.Action == "unlist" {
		if err = c.requireSigner(a.Seller); err != nil {
			return u, a, err
		}
		for i, out := range c.tx.Ledger.Outputs() {
			address, err := cardano.OutputAddress(out)
			if err != nil {
				return u, a, err
			}
			if !c.usedOutputs[i] && address == c.r.Wallet.ChangeAddress && out.Datum() == nil && out.DatumHash() == nil && out.ScriptRef() == nil && equalAssets(assets(out), inputAssets(u)) && out.Amount().Cmp(mustAmount(u.Lovelace)) >= 0 {
				c.usedOutputs[i] = true
				return u, a, nil
			}
		}
		return u, a, errors.New("unlist does not return the entire script value")
	}
	key, _ := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err = c.requireSigner(key); err != nil {
		return u, a, err
	}
	if c.walletKeys[a.Seller] {
		return u, a, errors.New("seller cannot buy their own listing")
	}
	record, err := c.registry(a.Policy)
	if err != nil {
		return u, a, err
	}
	if big.NewInt(record.RoyaltyBPS).Cmp(a.MaxRoyaltyBPS) > 0 {
		return u, a, errors.New("royalty exceeds the seller-authorized ceiling")
	}
	seller, err := cardano.FromKeys(a.Seller, a.Stake, c.s.Network)
	if err != nil {
		return u, a, err
	}
	unit, extra := a.Policy+a.Name, inputAssets(u)
	delete(extra, unit)
	if err = c.payRoyalties(u, a.Price, a.Policy, seller, 0, mustAmount(u.Lovelace), extra); err != nil {
		return u, a, err
	}
	if err = c.tagged(u, 3, c.r.Wallet.ChangeAddress, twoADA, map[string]*big.Int{unit: u.Quantity(unit)}); err != nil {
		return u, a, err
	}
	c.summary.NFTDeposit.Add(c.summary.NFTDeposit, twoADA)
	return u, a, nil
}

func (c *check) mixedAggroListing(l Listing) (string, []Payout, error) {
	u, a, err := c.aggroListingSettlement(l)
	if err != nil {
		return "", nil, err
	}
	var record *cardano.Registry
	if c.r.Intent.Build.Action == "buy" {
		record, err = c.registry(a.Policy)
		if err != nil {
			return "", nil, err
		}
	}
	terms, payouts, err := aggroMarketTerms(c.s, u, a, l, c.r.Intent.Build.Action, c.r.Wallet.ChangeAddress, record)
	if err != nil {
		return "", nil, err
	}
	if !reflect.DeepEqual(l.MarketTerms, terms) {
		return "", nil, errors.New("Aggro source amounts changed; refresh and confirm")
	}
	if c.r.Intent.Build.Action == "buy" {
		c.summary.EscrowContribution.Add(c.summary.EscrowContribution, mustAmount(u.Lovelace))
	}
	return a.Policy + a.Name, payouts, nil
}

func planJPGV2Source(u cardano.UTxO, order *cardano.ForeignOrder, offerUTxO cardano.UTxO, offer *cardano.ForeignOrder, unit string) (*foreignPlan, error) {
	if order.Profile.ID != "jpg-v2-swap" || offer.Profile.ID != order.Profile.ID || order.Kind != "ask" || offer.Kind == "ask" || order.Owner == offer.Owner || u.Ref == offerUTxO.Ref || order.Policy+order.Name != unit || u.Quantity(unit).String() != "1" {
		return nil, errors.New("listed JPG V2 source does not satisfy this existing offer")
	}
	value := inputAssets(u)
	delete(value, unit)
	terms := &MarketTerms{Payouts: []Payout{{Address: order.Seller, Lovelace: u.Lovelace, Label: "Source escrow returned to owner"}}, Escrow: u.Lovelace, Deposit: u.Lovelace, Seller: "0", Royalty: "0", VenueFee: "0", NFTDeposit: "0"}
	return &foreignPlan{UTxO: u, Order: order, Terms: terms, Outputs: []foreignOutput{{Address: order.Seller, Coins: mustAmount(u.Lovelace), Assets: value, Label: "Source escrow returned to owner"}}, NFTDeposit: new(big.Int), Refund: mustAmount(u.Lovelace)}, nil
}

func jpgV2SourcePresentation(plan *foreignPlan) []Payout {
	return []Payout{{Address: plan.Order.Seller, Lovelace: plan.UTxO.Lovelace, Label: "Source escrow returned to owner", Side: "info"}}
}

// normalizeJPGV2PairProceeds preserves funded residuals. Only a residual that
// ordinary minimum normalization already raised uses the source-bound v1 floor.
// Economic proceeds stay raw; the extra owned-wallet ADA is output funding.
func normalizeJPGV2PairProceeds(plan, source *foreignPlan, protocol provider.Protocol) error {
	if plan == nil || source == nil || plan.Order == nil || source.Order == nil || plan.Terms == nil || plan.Order.Profile.ID != "jpg-v2-swap" || plan.Order.Kind == "ask" || source.Order.Profile.ID != "jpg-v2-swap" || source.Order.Kind != "ask" || source.Order.Owner == plan.Order.Owner {
		return errors.New("listed JPG V2 proceeds require their exact source pair")
	}
	residual := mustAmount(plan.UTxO.Lovelace)
	for _, payout := range plan.Order.Payouts {
		residual.Sub(residual, payout.Lovelace)
	}
	if residual.Sign() <= 0 {
		return errors.New("listed JPG V2 offer has no positive seller proceeds")
	}
	if mustAmount(plan.Terms.Seller).Cmp(residual) == 0 {
		return nil
	}
	if residual.Cmp(big.NewInt(cardano.JPGV2PairSellerFloor)) >= 0 || mustAmount(plan.Terms.Seller).Cmp(residual) < 0 {
		return errors.New("listed JPG V2 seller normalization exceeds the supported floor")
	}
	tag, err := cardano.JPGV2PairProceedsTag(source.UTxO.Ref, plan.UTxO.Ref)
	if err != nil {
		return err
	}
	outputIndex, termIndex := -1, -1
	for i, output := range plan.Outputs {
		if output.Label == "Seller" {
			if outputIndex != -1 || output.Address != source.Order.Seller || len(output.Assets) != 0 || output.Datum != nil {
				return errors.New("ambiguous JPG seller output")
			}
			outputIndex = i
		}
	}
	for i, payout := range plan.Terms.Payouts {
		if payout.Label == "Seller" {
			if termIndex != -1 || payout.Address != source.Order.Seller {
				return errors.New("ambiguous JPG seller terms")
			}
			termIndex = i
		}
	}
	if outputIndex < 0 || termIndex < 0 {
		return errors.New("JPG seller output is missing")
	}
	floor := big.NewInt(cardano.JPGV2PairSellerFloor)
	actual, err := outputMinimum(source.Order.Seller, floor, nil, tag, protocol.CoinsPerUtxoByte)
	if err != nil {
		return err
	}
	if actual.Cmp(floor) != 0 {
		return errors.New("current JPG seller output minimum exceeds the versioned floor")
	}
	plan.Outputs[outputIndex].Coins, plan.Outputs[outputIndex].Datum = floor, tag
	plan.Terms.Payouts[termIndex].Lovelace = floor.String()
	plan.Terms.Seller = residual.String()
	return nil
}

// jpgV2PairMinimumFunding separates self-funded seller output ADA from the
// economic credit in a freshly regenerated pair plan. Signing validation still
// compares the complete exact source-bound output independently.
func jpgV2PairMinimumFunding(plan *foreignPlan) *big.Int {
	zero := new(big.Int)
	if plan == nil || plan.Order == nil || plan.Terms == nil || plan.Order.Profile.ID != "jpg-v2-swap" || plan.Order.Kind == "ask" {
		return zero
	}
	residual := mustAmount(plan.UTxO.Lovelace)
	for _, payout := range plan.Order.Payouts {
		residual.Sub(residual, payout.Lovelace)
	}
	floor := big.NewInt(cardano.JPGV2PairSellerFloor)
	if residual.Sign() <= 0 || residual.Cmp(floor) >= 0 || mustAmount(plan.Terms.Seller).Cmp(residual) != 0 {
		return zero
	}
	found := false
	for _, output := range plan.Outputs {
		if output.Label != "Seller" {
			continue
		}
		marker, ok := output.Datum.([]byte)
		if found || !ok || len(marker) != 32 || output.Coins == nil || output.Coins.Cmp(floor) != 0 || len(output.Assets) != 0 {
			return zero
		}
		found = true
	}
	if !found {
		return zero
	}
	return new(big.Int).Sub(floor, residual)
}
