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

func jpgOwnerCancelBatchBuild(b *Build) bool {
	return b != nil && b.Action == "cancel-offer" && b.Offer != nil && b.Offer.Venue == "jpg-v2" && b.Offer.MarketProfile == "jpg-v2-swap" && (len(b.Offers) > 0 || b.JPGCancelSource != nil)
}

type jpgOwnerCancelPrivateBatch struct {
	Sources    []cardano.UTxO
	Orders     []*cardano.ForeignOrder
	Plans      []*foreignPlan
	Rows       []Payout
	OfferCount int
}

func jpgOwnerCancelOfferRows(b *Build) ([]Offer, error) {
	if !jpgOwnerCancelBatchBuild(b) || b.Listing != nil || len(b.Listings) > 0 || b.SourceOrder != nil || b.CNFTAction != "" || b.SelectedReceives != nil || len(b.SelectedPayments) > 0 || b.SelectedPaymentUnit != "" || len(b.Items) > 0 || b.AssetUnit != "" || b.Target != nil || b.Auction != nil || len(b.Bids) > 0 {
		return nil, errors.New("JPG C0 batch has unrelated source or trade operands")
	}
	if b.JPGCancelSource != nil {
		if len(b.Offers) > 0 {
			return nil, errors.New("JPG C0 mixed group requires one offer and one native source")
		}
		return []Offer{*b.Offer}, nil
	}
	if len(b.Offers) != 2 || !reflect.DeepEqual(*b.Offer, b.Offers[0]) {
		return nil, errors.New("JPG C0 offer group must bind exactly two original offers and its first source")
	}
	return b.Offers, nil
}
func (s Service) jpgOwnerCancelBatchPlan(ctx context.Context, b *Build, wallet Wallet, protocol provider.Protocol, live map[string]cardano.UTxO, prepared bool) (*jpgOwnerCancelPrivateBatch, error) {
	offers, err := jpgOwnerCancelOfferRows(b)
	if err != nil {
		return nil, err
	}
	result := &jpgOwnerCancelPrivateBatch{OfferCount: len(offers)}
	manifests := make([]*cardano.MarketOrderManifest, 0, 2)
	for _, o := range offers {
		manifests = append(manifests, o.MarketOrder)
	}
	if b.JPGCancelSource != nil {
		manifests = append(manifests, b.JPGCancelSource)
	}
	if len(manifests) != 2 {
		return nil, errors.New("JPG C0 requires exactly two distinct sources")
	}
	identities := []registry.MarketOrderIdentity{{Venue: "jpg-v2", Profile: "jpg-v2-swap"}, {Venue: "jpg-v2", Profile: "jpg-v2-swap"}}
	if err = registry.MarketComposition(identities, "cancelOffer"); err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, a := range append([]string{wallet.ChangeAddress}, wallet.Addresses...) {
		k, e := paymentKey(a, s.Network)
		if e != nil {
			return nil, e
		}
		keys[k] = true
	}
	seen := map[cardano.Ref]bool{}
	owner := ""
	for i, m := range manifests {
		if m == nil || m.Profile != "jpg-v2-swap" || m.Network != s.Network || seen[m.Source.Ref] {
			return nil, errors.New("JPG C0 requires every original distinct complete source manifest")
		}
		seen[m.Source.Ref] = true
		var source cardano.UTxO
		if live == nil {
			var rows []cardano.UTxO
			rows, err = s.Provider.Resolve(ctx, []cardano.Ref{m.Source.Ref})
			if err == nil {
				if len(rows) != 1 || rows[0].Ref != m.Source.Ref || rows[0].Address != m.Source.Address {
					return nil, errors.New("JPG C0 exact source is missing or changed")
				}
				source = rows[0]
			}
		} else {
			var ok bool
			source, ok = live[m.Source.Ref.String()]
			if !ok || source.Address != m.Source.Address {
				return nil, errors.New("JPG C0 exact source is missing")
			}
		}
		if err == nil && source.Datum == nil && source.DatumHash != "" {
			source.Datum, err = s.Provider.Datum(ctx, source.DatumHash)
		}
		if err != nil {
			return nil, err
		}
		g, e := cardano.ParseJPGOwnerCancelSource(source, s.Network)
		if e != nil {
			return nil, e
		}
		p, e := cardano.MarketProfileForAddress(source.Address, s.Network)
		if e != nil {
			return nil, e
		}
		if !p.Allows("cancelOffer") {
			return nil, errors.New("JPG C0 deployment cancellation is disabled")
		}
		if owner == "" {
			owner = g.Manifest.MakerAuthority
		}
		if owner != g.Manifest.MakerAuthority || !keys[owner] {
			return nil, errors.New("JPG C0 group requires the same controlled owner")
		}
		order := &cardano.ForeignOrder{Profile: p, JPGGeneralValue: g, Owner: owner, Seller: g.Manifest.RefundAddress, Price: new(big.Int).Set(g.Price), Deposit: source.Quantity("lovelace"), Escrow: source.Quantity("lovelace")}
		if i < len(offers) {
			o := offers[i]
			v, e := cardano.ParseJPGValueOffer(source, s.Network)
			if e != nil {
				return nil, e
			}
			if o.Venue != "jpg-v2" || o.MarketProfile != p.ID || o.MarketAddress != source.Address || o.UTxO != source.Ref || o.Kind != v.Kind || o.PolicyID != v.Policy || o.Name != v.Name || o.Offeror != v.Manifest.RefundAddress || o.Amount != v.Price.String() || len(o.AmountAssets) > 0 || o.Chain != "" && o.Chain != "cardano" {
				return nil, errors.New("JPG original ADA offer identity or complete escrow changed")
			}
		} else if len(source.Assets) == 0 {
			return nil, errors.New("JPG mixed cancellation peer must be an original native source, not a phantom listing")
		}
		plan, e := jpgGeneralBatchCancelPlan(s, source, order, wallet.ChangeAddress, protocol)
		if e != nil {
			return nil, e
		}
		want := &g.Manifest
		if prepared || m.SourceAllocations != nil {
			want = plan.MarketOrder
		}
		if !sameMarketOrder(m, want) {
			return nil, errors.New("JPG C0 original datum, full Value or return allocation changed")
		}
		if prepared && i < len(offers) && !reflect.DeepEqual(offers[i].MarketTerms, plan.Terms) {
			return nil, errors.New("JPG C0 offer return minimums changed")
		}
		result.Sources = append(result.Sources, source)
		result.Orders = append(result.Orders, order)
		result.Plans = append(result.Plans, plan)
		result.Rows = append(result.Rows, foreignPresentation("cancel-offer", wallet.ChangeAddress, plan)...)
	}
	return result, nil
}
func (s Service) prepareJPGOwnerCancelBatch(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	if !jpgOwnerCancelBatchBuild(intent.Build) {
		return intent, false, nil
	}
	b := *intent.Build
	rows, err := jpgOwnerCancelOfferRows(&b)
	if err != nil {
		return intent, true, err
	}
	rows = append([]Offer{}, rows...)
	batch, err := s.jpgOwnerCancelBatchPlan(ctx, &b, r.Wallet, protocol, nil, false)
	if err != nil {
		return intent, true, err
	}
	for i := range rows {
		rows[i].MarketOrder = batch.Plans[i].MarketOrder
		rows[i].MarketTerms = batch.Plans[i].Terms
	}
	if len(rows) == 2 {
		b.Offers = rows
	}
	first := rows[0]
	b.Offer = &first
	if b.JPGCancelSource != nil {
		b.JPGCancelSource = batch.Plans[1].MarketOrder
	}
	intent.Build = &b
	intent.Payouts = batch.Rows
	intent.AggroService = false
	return intent, true, nil
}
func (c *check) settleJPGOwnerCancelBatch(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if !jpgOwnerCancelBatchBuild(b) {
		return false, nil
	}
	bad := func(err error) (bool, error) { return true, err }
	if c.r.Intent.AggroService || c.r.Intent.Kind != "cancel-offer" || c.r.FeeQuoteID != "" || c.tx.Ledger.AssetMint() != nil || c.cnftSettlement != nil || c.legacySettlement != nil {
		return bad(errors.New("JPG C0 owner return is service-free and mint-free"))
	}
	rows, err := jpgOwnerCancelOfferRows(b)
	if err != nil {
		return bad(err)
	}
	refs := []*cardano.MarketOrderManifest{}
	for _, o := range rows {
		refs = append(refs, o.MarketOrder)
	}
	if b.JPGCancelSource != nil {
		refs = append(refs, b.JPGCancelSource)
	}
	for _, m := range refs {
		if m == nil {
			return bad(errors.New("JPG C0 source review missing"))
		}
		u, err := c.input(m.Source.Ref, m.Source.Address)
		if err != nil {
			return bad(err)
		}
		c.inputs[u.Ref.String()] = u
	}
	batch, err := c.s.jpgOwnerCancelBatchPlan(ctx, b, c.r.Wallet, c.protocol, c.inputs, true)
	if err != nil {
		return bad(err)
	}
	declared := map[cardano.Ref]bool{}
	for i, u := range batch.Sources {
		declared[u.Ref] = true
		if err = c.requireForeignOwner(batch.Orders[i]); err != nil {
			return bad(err)
		}
		for _, p := range batch.Plans[i].Outputs {
			if _, err = c.matchForeignOutput(p); err != nil {
				return bad(err)
			}
		}
		if err = c.foreignRedeemer(u, batch.Orders[i], "cancel-offer", 0); err != nil {
			return bad(err)
		}
		c.summary.Bid.Add(c.summary.Bid, batch.Plans[i].Refund)
	}
	for _, u := range c.inputs {
		if declared[u.Ref] {
			continue
		}
		k, e := paymentKey(u.Address, c.s.Network)
		if e != nil || !c.walletKeys[k] || u.DatumType == "inline" || u.DatumHash != "" || u.Datum != nil && u.Datum != "" || u.ReferenceScript != nil {
			return bad(errors.New("JPG C0 funding must be ordinary connected-wallet Value"))
		}
	}
	return true, c.foreignConfirmation(batch.Rows, false)
}
