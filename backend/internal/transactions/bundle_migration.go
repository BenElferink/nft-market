package transactions

import (
	"context"
	"errors"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func bundleMigrationBuild(b *Build) bool {
	return b != nil && b.Action == "migrate" && len(b.Items) > 0
}

func (c *check) bundleMigrationPlan(ctx context.Context, u cardano.UTxO, order *cardano.ForeignOrder, reviewed bool) (*foreignPlan, []Item, []Payout, error) {
	b := c.r.Intent.Build
	if !bundleMigrationBuild(b) || b.Listing == nil || len(b.Items) > 10 || len(b.Listings) > 0 || b.Offer != nil || b.Auction != nil || len(b.Bids) > 0 || len(b.SelectedPayments) > 0 || len(b.SelectedReceives) > 0 || b.SelectedPaymentUnit != "" || b.AssetUnit != "" || b.Target != nil || order.Kind != "ask" || order.Profile.Migration != "atomic" || !order.Profile.Allows("migrate") || order.Profile.Language == "PlutusV1" {
		return nil, nil, nil, errors.New("explicit migration requires one atomic owner source and one to ten Aggro NFT targets")
	}
	owner, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err != nil {
		return nil, nil, nil, err
	}
	controls := false
	for _, address := range append([]string{c.r.Wallet.ChangeAddress}, c.r.Wallet.Addresses...) {
		if order.Wayup != nil {
			if _, e := cardano.WayupCancellationAuthority(order.Wayup, address); e == nil {
				controls = true
			}
		} else if key, e := paymentKey(address, c.s.Network); e == nil && key == order.Owner {
			controls = true
		}
	}
	if !controls {
		return nil, nil, nil, errors.New("connected wallet cannot authorize the complete migration source")
	}
	plan := &foreignPlan{UTxO: u, Order: order, NFTDeposit: new(big.Int), Refund: new(big.Int), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: "0", Escrow: u.Lovelace, NFTDeposit: "0"}}
	items := append([]Item{}, b.Items...)
	seen := map[string]bool{}
	selected := []cardano.Asset{}
	allocations := []cardano.MarketOrderSourceAllocation{}
	shown := []Payout{}
	deposits := new(big.Int)
	for i, item := range items {
		if !cardano.Unit.MatchString(item.Unit) || seen[item.Unit] || item.Quantity != "1" || u.Quantity(item.Unit).String() != "1" || c.s.isFeeReceiptPolicy(item.Unit[:56]) || item.SourceUTxO != nil && *item.SourceUTxO != u.Ref || strings.HasPrefix(item.Unit[56:], "000643b0") || strings.HasPrefix(item.Unit[56:], "0014df10") || strings.HasPrefix(item.Unit[56:], "001bc280") {
			return nil, nil, nil, errors.New("migration targets must be distinct eligible source NFTs, never fungible quantities or protocol/reference tokens")
		}
		seen[item.Unit] = true
		live, e := c.s.Provider.ByUnit(ctx, item.Unit)
		if e != nil || len(live) != 1 || live[0].Ref != u.Ref || live[0].Address != u.Address || live[0].Quantity(item.Unit).String() != "1" {
			return nil, nil, nil, errors.New("migration target is not a fresh unique live NFT source")
		}
		price, e := positive(item.Price)
		if e != nil || !price.IsUint64() {
			return nil, nil, nil, errors.New("new Aggro ask needs a positive ledger price")
		}
		record, e := c.liveRegistry(ctx, item.Unit[:56])
		if e != nil {
			return nil, nil, nil, e
		}
		ceiling := strconv.FormatInt(record.RoyaltyBPS, 10)
		if reviewed && item.MaxRoyaltyBPS != ceiling {
			return nil, nil, nil, errors.New("migration royalty ceiling changed; refresh the target review")
		}
		item.MaxRoyaltyBPS = ceiling
		items[i] = item
		next := *order
		next.Owner, next.Seller, next.Policy, next.Name = owner, c.r.Wallet.ChangeAddress, item.Unit[:56], item.Unit[56:]
		next.Wayup = nil
		datum := migrationDatum(&next, price, record, c.r.Wallet, c.s.Network)
		value := map[string]*big.Int{item.Unit: big.NewInt(1)}
		coins, e := outputMinimum(c.s.Release.Scripts["ask"].Address, twoADA, value, datum, c.protocol.CoinsPerUtxoByte)
		if e != nil {
			return nil, nil, nil, e
		}
		if e = c.fillable(price, record, c.r.Wallet.ChangeAddress, coins, 0); e != nil {
			return nil, nil, nil, e
		}
		plan.Outputs = append(plan.Outputs, foreignOutput{Address: c.s.Release.Scripts["ask"].Address, Coins: coins, Assets: value, Datum: datum, Label: "New Aggro listing"})
		deposits.Add(deposits, coins)
		selected = append(selected, cardano.Asset{Unit: item.Unit, Quantity: "1"})
		allocations = append(allocations, cardano.MarketOrderSourceAllocation{Role: cardano.MarketOrderTaker, Address: c.s.Release.Scripts["ask"].Address, Value: cardano.MarketOrderValue{Lovelace: "0", Assets: []cardano.Asset{{Unit: item.Unit, Quantity: "1"}}}})
		shown = append(shown, Payout{Address: c.s.Release.Scripts["ask"].Address, Lovelace: price.String(), Assets: []cardano.Asset{{Unit: item.Unit, Quantity: "1"}}, Label: "Ask", Side: "info"})
	}
	residual := map[string]*big.Int{}
	residualAssets := []cardano.Asset{}
	for _, a := range u.Assets {
		if !seen[a.Unit] {
			residual[a.Unit] = u.Quantity(a.Unit)
			residualAssets = append(residualAssets, a)
		}
	}
	refund, e := outputMinimum(c.r.Wallet.ChangeAddress, mustAmount(u.Lovelace), residual, nil, c.protocol.CoinsPerUtxoByte)
	if e != nil {
		return nil, nil, nil, e
	}
	plan.Outputs = append(plan.Outputs, foreignOutput{Address: c.r.Wallet.ChangeAddress, Coins: refund, Assets: residual, Label: "Returned to you"})
	plan.Refund.Set(refund)
	allocations = append(allocations, cardano.MarketOrderSourceAllocation{Role: cardano.MarketOrderMaker, Address: c.r.Wallet.ChangeAddress, Value: cardano.MarketOrderValue{Lovelace: u.Lovelace, Assets: residualAssets}})
	manifest, e := cardano.NewMarketOrderManifest(u, cardano.MarketOrderManifest{Network: c.s.Network, Profile: order.Profile.ID, MakerAuthority: order.Owner, RefundAddress: c.r.Wallet.ChangeAddress, Offered: selected, Obligations: []cardano.MarketOrderObligation{}, SourceAllocations: allocations})
	if e != nil {
		return nil, nil, nil, e
	}
	plan.MarketOrder = &manifest
	for _, out := range plan.Outputs {
		plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: out.Address, Lovelace: out.Coins.String(), Assets: payoutAssetRows(out.Assets), Label: out.Label})
	}
	plan.Terms.Deposit = new(big.Int).Add(deposits, refund).String()
	shown = append(shown, Payout{Address: c.s.Release.Scripts["ask"].Address, Lovelace: deposits.String(), Label: "ADA locked in new Aggro listings", Side: "debit"}, Payout{Address: c.r.Wallet.ChangeAddress, Lovelace: refund.String(), Assets: residualAssets, Label: "Returned to you", Side: "info"})
	if extra := new(big.Int).Sub(refund, mustAmount(u.Lovelace)); extra.Sign() > 0 {
		shown = append(shown, Payout{Address: c.r.Wallet.ChangeAddress, Lovelace: extra.String(), Label: "Additional output funding", Side: "debit"})
	}
	return plan, items, shown, nil
}

func (s Service) prepareBundleMigration(ctx context.Context, r PrepareRequest, protocol provider.Protocol) (Intent, error) {
	intent := r.Intent
	b := *intent.Build
	l := *b.Listing
	b.Listing = &l
	intent.Build = &b
	u, order, err := resolveForeign(ctx, s, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, "migrate")
	if err != nil {
		return intent, err
	}
	if err = checkForeignListing(l, u, order); err != nil {
		return intent, err
	}
	c := &check{s: s, r: Request{Intent: intent, Wallet: r.Wallet}, protocol: protocol}
	plan, items, shown, err := c.bundleMigrationPlan(ctx, u, order, false)
	if err != nil {
		return intent, err
	}
	b.Items, b.MigrationOrder = items, plan.MarketOrder
	l.MarketTerms = plan.Terms
	l.MarketOwnerKey = order.Owner
	intent.AggroService = true
	intent.Payouts = append(shown, Payout{Address: s.Release.ServiceAddress, Lovelace: serviceFee(len(items)).String(), Label: "Aggro service fee", Side: "debit"})
	intent.Notes = []string{"Each selected NFT becomes a separately priced Aggro listing. Every unselected source unit and the complete source ADA return to your wallet.", "The creation fee counts the new Aggro listings. This transaction cannot create an order on the original venue."}
	return intent, nil
}

func (c *check) settleBundleMigration(ctx context.Context) error {
	b := c.r.Intent.Build
	l := b.Listing
	if l == nil {
		return errors.New("migration source missing")
	}
	u, order, err := c.foreignInput(ctx, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, "migrate")
	if err != nil {
		return err
	}
	if err = checkForeignListing(*l, u, order); err != nil {
		return err
	}
	if err = c.requireForeignOwner(order); err != nil {
		return err
	}
	key, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err != nil {
		return err
	}
	if err = c.requireSigner(key); err != nil {
		return err
	}
	for _, in := range c.inputs {
		if in.Ref == u.Ref {
			continue
		}
		k, e := paymentKey(in.Address, c.s.Network)
		if e != nil || !c.walletKeys[k] || in.DatumType == "inline" || in.DatumHash != "" || in.Datum != nil && in.Datum != "" || in.ReferenceScript != nil {
			return errors.New("migration funding must be ordinary connected-wallet inputs")
		}
	}
	if c.tx.Ledger.AssetMint() != nil {
		return errors.New("migration cannot mint assets")
	}
	plan, _, shown, err := c.bundleMigrationPlan(ctx, u, order, true)
	if err != nil {
		return err
	}
	if !sameMarketOrder(b.MigrationOrder, plan.MarketOrder) || !reflect.DeepEqual(l.MarketTerms, plan.Terms) {
		return errors.New("migration source allocation, targets or output minima changed")
	}
	for _, out := range plan.Outputs {
		if _, err = c.matchForeignOutput(out); err != nil {
			return err
		}
	}
	if err = c.foreignRedeemer(u, order, "migrate", 0); err != nil {
		return err
	}
	c.summary.Ask.SetInt64(0)
	for _, item := range b.Items {
		c.summary.Ask.Add(c.summary.Ask, mustAmount(item.Price))
	}
	c.summary.EscrowContribution.Set(mustAmount(u.Lovelace))
	if err = c.foreignConfirmation(shown, true); err != nil {
		return err
	}
	return c.transactionService(serviceFee(len(b.Items)))
}
