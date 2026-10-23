package transactions

import (
	"context"
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func jpgGeneralBatchBuild(b *Build) bool {
	if b == nil || b.Action != "buy" && b.Action != "unlist" || len(b.Listings) != 2 {
		return false
	}
	for _, l := range b.Listings {
		if l.Venue != "jpg-v2" || l.MarketProfile != "jpg-v2-swap" {
			return false
		}
	}
	return b.Listings[0].MarketOrder != nil || b.Listings[1].MarketOrder != nil
}

func jpgGeneralBatchOrder(u cardano.UTxO, network, action string) (*cardano.ForeignOrder, error) {
	var g *cardano.JPGGeneralValue
	var err error
	if action == "unlist" {
		g, err = cardano.ParseJPGPairedSource(u, network)
	} else {
		g, err = cardano.ParseJPGGeneralValue(u, network)
	}
	if err != nil {
		return nil, err
	}
	p, err := cardano.MarketProfileForAddress(u.Address, network)
	if err != nil {
		return nil, err
	}
	unit := g.Manifest.Offered[0].Unit
	return &cardano.ForeignOrder{Profile: p, JPGGeneralValue: g, Owner: g.Manifest.MakerAuthority, Seller: g.Manifest.RefundAddress, Kind: "ask", Policy: unit[:56], Name: unit[56:], Price: new(big.Int).Set(g.Price), Deposit: u.Quantity("lovelace"), Escrow: u.Quantity("lovelace")}, nil
}

func jpgGeneralBatchCancelPlan(s Service, u cardano.UTxO, order *cardano.ForeignOrder, wallet string, protocol provider.Protocol) (*foreignPlan, error) {
	manifest, err := cardano.NewMarketOrderManifest(u, cardano.MarketOrderManifest{Network: s.Network, Profile: "jpg-v2-swap", MakerAuthority: order.Owner, RefundAddress: wallet, Offered: []cardano.Asset{}, Obligations: []cardano.MarketOrderObligation{}, SourceAllocations: []cardano.MarketOrderSourceAllocation{{Role: cardano.MarketOrderMaker, Address: wallet, Value: cardano.MarketOrderValue{Lovelace: u.Lovelace, Assets: append([]cardano.Asset{}, u.Assets...)}}}})
	if err != nil {
		return nil, err
	}
	coins, err := outputMinimum(wallet, u.Quantity("lovelace"), inputAssets(u), nil, protocol.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	return &foreignPlan{UTxO: u, Order: order, MarketOrder: &manifest, NFTDeposit: new(big.Int), Refund: coins, MinimumFunding: new(big.Int).Sub(coins, u.Quantity("lovelace")), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: coins.String(), Escrow: u.Lovelace, NFTDeposit: "0"}, Outputs: []foreignOutput{{Address: wallet, Coins: coins, Assets: inputAssets(u), Label: "Returned to you"}}}, nil
}

func jpgGeneralBatchMetadata(l Listing, u cardano.UTxO, order *cardano.ForeignOrder, plan *foreignPlan, prepared bool) error {
	if err := validateForeignMetadata(order, l.Venue, l.MarketProfile, l.MarketAddress); err != nil {
		return err
	}
	if l.Chain != "" && l.Chain != "cardano" || l.MarketOwnerKey != order.Owner || l.Seller != order.Seller || l.Asset.Unit != l.Asset.PolicyID+l.Asset.Name || l.PolicyID != l.Asset.PolicyID || u.Quantity(l.Asset.Unit).String() != l.Asset.Quantity || u.Quantity(l.Asset.Unit).Sign() <= 0 {
		return errors.New("JPG batch focused source or maker metadata changed")
	}
	if l.MarketOrder == nil {
		return errors.New("JPG batch requires every complete original source manifest")
	}
	want := &order.JPGGeneralValue.Manifest
	if prepared || l.MarketOrder.SourceAllocations != nil {
		want = plan.MarketOrder
	}
	if !sameMarketOrder(l.MarketOrder, want) {
		return errors.New("JPG batch source, original datum or allocation changed")
	}
	if prepared && (l.NativePrice != nil || l.Price != order.Price.String() || !reflect.DeepEqual(l.PriceAssets, plan.PriceAssets) || !reflect.DeepEqual(l.MarketTerms, plan.Terms)) {
		return errors.New("JPG batch prepared price, payments or minimum funding changed")
	}
	return nil
}

func jpgGeneralBatchPresentation(action, wallet string, plan *foreignPlan) []Payout {
	if action == "buy" {
		return jpgGeneralPresentation(wallet, plan)
	}
	rows := []Payout{{Address: wallet, Lovelace: plan.Refund.String(), Assets: append([]cardano.Asset{}, plan.UTxO.Assets...), Label: "Returned to you", Side: "info"}}
	rows = append(rows, Payout{Address: "", Lovelace: plan.Order.Price.String(), Label: "Ask", Side: "info"})
	if plan.MinimumFunding.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: plan.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
	}
	return rows
}

func (s Service) prepareJPGGeneralBatch(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	if !jpgGeneralBatchBuild(intent.Build) {
		return intent, false, nil
	}
	bad := func(err error) (Intent, bool, error) { return intent, true, err }
	b := *intent.Build
	b.Listings = append([]Listing{}, b.Listings...)
	if b.SourceOrder != nil || b.Offer != nil || b.Listing != nil || b.Target != nil || b.Auction != nil || len(b.Bids) > 0 || len(b.Items) > 0 || b.SelectedReceives != nil || b.SelectedPaymentUnit != "" || b.AssetUnit != "" || b.Action == "unlist" && len(b.SelectedPayments) > 0 {
		return bad(errors.New("JPG batch has unrelated operands or ambiguous source selections"))
	}
	if err := listingComposition(b.Listings, b.Action); err != nil {
		return bad(err)
	}
	sources := make([]cardano.UTxO, 2)
	orders := make([]*cardano.ForeignOrder, 2)
	manifests := make([]cardano.MarketOrderManifest, 2)
	for i, l := range b.Listings {
		u, _, err := resolveForeign(ctx, s, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, b.Action)
		if err != nil {
			return bad(err)
		}
		o, err := jpgGeneralBatchOrder(u, s.Network, b.Action)
		if err != nil {
			return bad(err)
		}
		sources[i], orders[i], manifests[i] = u, o, o.JPGGeneralValue.Manifest
	}
	if sources[0].Ref == sources[1].Ref {
		return bad(errors.New("JPG batch repeats a source"))
	}
	choices := make([][]cardano.MarketOrderPaymentSelection, 2)
	if b.Action == "buy" {
		var err error
		choices, err = cardano.JPGGeneralBatchPaymentSelections(manifests, b.SelectedPayments)
		if err != nil {
			return bad(err)
		}
	} else if orders[0].Owner != orders[1].Owner {
		return bad(errors.New("JPG cancellation batch requires one source owner"))
	}
	keys := map[string]bool{}
	for _, address := range append([]string{r.Wallet.ChangeAddress}, r.Wallet.Addresses...) {
		key, err := paymentKey(address, s.Network)
		if err != nil {
			return bad(err)
		}
		keys[key] = true
	}
	var err error
	view := []Payout{}
	physical := 0
	for i, l := range b.Listings {
		o, u := orders[i], sources[i]
		var plan *foreignPlan
		if b.Action == "unlist" {
			if !keys[o.Owner] {
				return bad(errors.New("wallet does not control the JPG batch owner"))
			}
			plan, err = jpgGeneralBatchCancelPlan(s, u, o, r.Wallet.ChangeAddress, protocol)
		} else {
			if keys[o.Owner] {
				return bad(errors.New("owner cannot buy their own JPG batch source"))
			}
			plan, err = planForeignJPGGeneral(s, u, o, b.Action, r.Wallet.ChangeAddress, protocol, choices[i])
		}
		if err != nil {
			return bad(err)
		}
		if err = jpgGeneralBatchMetadata(l, u, o, plan, false); err != nil {
			return bad(err)
		}
		physical += len(plan.Outputs)
		if physical+1 > 256 {
			return bad(errors.New("JPG batch exceeds its complete physical output bound"))
		}
		l.MarketOrder, l.MarketTerms, l.NativePrice, l.PriceAssets, l.Price = plan.MarketOrder, plan.Terms, nil, plan.PriceAssets, o.Price.String()
		b.Listings[i] = l
		view = append(view, jpgGeneralBatchPresentation(b.Action, r.Wallet.ChangeAddress, plan)...)
	}
	if b.Action == "buy" {
		view = append(view, Payout{Address: s.Release.ServiceAddress, Lovelace: serviceFee(2).String(), Label: "Aggro service fee", Side: "debit"})
	}
	intent.Build, intent.Payouts, intent.AggroService = &b, view, b.Action == "buy"
	return intent, true, nil
}

func (c *check) settleJPGGeneralBatch(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if !jpgGeneralBatchBuild(b) {
		return false, nil
	}
	bad := func(err error) (bool, error) { return true, err }
	if b.SourceOrder != nil || b.Offer != nil || b.Listing != nil || b.Target != nil || b.Auction != nil || len(b.Bids) > 0 || len(b.Items) > 0 || b.SelectedReceives != nil || b.SelectedPaymentUnit != "" || b.AssetUnit != "" || b.Action == "unlist" && len(b.SelectedPayments) > 0 || c.legacySettlement != nil || c.cnftSettlement != nil || c.tx.Ledger.AssetMint() != nil {
		return bad(errors.New("JPG batch final context or source selections changed"))
	}
	if err := listingComposition(b.Listings, b.Action); err != nil {
		return bad(err)
	}
	if b.Action == "buy" && (c.s.Release == nil || c.s.Loyalty == nil || c.r.FeeQuoteID == "" || c.serviceAmount == nil) {
		return bad(errors.New("JPG batch buy requires its authoritative two-source quote"))
	}
	sources := make([]cardano.UTxO, 2)
	orders := make([]*cardano.ForeignOrder, 2)
	manifests := make([]cardano.MarketOrderManifest, 2)
	declared := map[cardano.Ref]bool{}
	for i, l := range b.Listings {
		if declared[l.UTxO] {
			return bad(errors.New("JPG batch repeats a source"))
		}
		declared[l.UTxO] = true
		u, _, err := c.foreignInput(ctx, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, b.Action)
		if err != nil {
			return bad(err)
		}
		o, err := jpgGeneralBatchOrder(u, c.s.Network, b.Action)
		if err != nil {
			return bad(err)
		}
		sources[i], orders[i], manifests[i] = u, o, o.JPGGeneralValue.Manifest
	}
	for _, in := range c.inputs {
		if declared[in.Ref] {
			continue
		}
		key, err := paymentKey(in.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || in.DatumType == "inline" || in.DatumHash != "" || in.Datum != nil && in.Datum != "" || in.ReferenceScript != nil {
			return bad(errors.New("JPG batch funding must be ordinary connected-wallet Value"))
		}
	}
	for _, in := range c.tx.Ledger.Collateral() {
		if declared[ref(in)] {
			return bad(errors.New("JPG batch source cannot be collateral"))
		}
	}
	for _, out := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		if out.ScriptRef() != nil {
			return bad(errors.New("JPG batch cannot introduce reference scripts"))
		}
	}
	choices := make([][]cardano.MarketOrderPaymentSelection, 2)
	if b.Action == "buy" {
		var err error
		choices, err = cardano.JPGGeneralBatchPaymentSelections(manifests, b.SelectedPayments)
		if err != nil {
			return bad(err)
		}
	} else if orders[0].Owner != orders[1].Owner {
		return bad(errors.New("JPG cancellation batch requires one source owner"))
	}
	view := []Payout{}
	for i, l := range b.Listings {
		o, u := orders[i], sources[i]
		var plan *foreignPlan
		var err error
		if b.Action == "unlist" {
			if err = c.requireForeignOwner(o); err != nil {
				return bad(err)
			}
			plan, err = jpgGeneralBatchCancelPlan(c.s, u, o, c.r.Wallet.ChangeAddress, c.protocol)
		} else {
			if c.walletControlsForeignOwner(o) {
				return bad(errors.New("owner cannot buy their own JPG batch source"))
			}
			key, _ := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
			if err = c.requireSigner(key); err != nil {
				return bad(err)
			}
			for _, p := range o.JPGGeneralValue.Manifest.Obligations {
				if k, e := paymentKey(p.Address, c.s.Network); e == nil && (c.walletKeys[k] || k == c.s.Release.FeeAuthorizationKeyHash) {
					return bad(errors.New("JPG batch recipient aliases wallet or private authority"))
				}
			}
			plan, err = planForeignJPGGeneral(c.s, u, o, b.Action, c.r.Wallet.ChangeAddress, c.protocol, choices[i])
		}
		if err != nil {
			return bad(err)
		}
		if err = jpgGeneralBatchMetadata(l, u, o, plan, true); err != nil {
			return bad(err)
		}
		for _, out := range plan.Outputs {
			if _, err = c.matchForeignOutput(out); err != nil {
				return bad(err)
			}
		}
		if err = c.foreignRedeemer(u, o, b.Action, 0); err != nil {
			return bad(err)
		}
		view = append(view, jpgGeneralBatchPresentation(b.Action, c.r.Wallet.ChangeAddress, plan)...)
		c.summary.Ask.Add(c.summary.Ask, o.Price)
		if b.Action == "buy" {
			c.summary.Seller.Add(c.summary.Seller, mustAmount(plan.Terms.Seller))
			c.summary.VenueFee.Add(c.summary.VenueFee, mustAmount(plan.Terms.VenueFee))
			c.summary.NFTDeposit.Add(c.summary.NFTDeposit, plan.NFTDeposit)
			c.summary.EscrowContribution.Add(c.summary.EscrowContribution, u.Quantity("lovelace"))
		}
	}
	if err := c.foreignConfirmation(view, b.Action == "buy"); err != nil {
		return bad(err)
	}
	fee := new(big.Int)
	if b.Action == "buy" {
		fee = serviceFee(2)
	}
	return true, c.transactionService(fee)
}
