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

type cnftExchangePrivate struct {
	Sources   []cardano.UTxO
	Orders    []*cardano.ForeignOrder
	Counter   cardano.UTxO
	State     *cardano.CNFTExchangeCounter
	Plan      *cardano.CNFTPlan
	Manifests []cardano.MarketOrderManifest
	Outputs   []foreignOutput
	Rows      []Payout
}

func cnftExchangeBuild(b *Build) error {
	if b == nil || b.Action != "redeem-activity" || len(b.Escrows) < 1 || len(b.Escrows) > 32 || len(b.Offers) > 0 || b.CNFTAction != "" || b.Listing != nil || b.Offer != nil || len(b.Listings) > 0 || len(b.Items) > 0 || b.MigrationOrder != nil || b.Auction != nil || b.AuctionAction != "" || len(b.Bids) > 0 || b.SelectedReceives != nil || len(b.SelectedPayments) > 0 || b.SelectedPaymentUnit != "" || b.AssetUnit != "" || b.Target != nil || b.NewPrice != "" || b.Amount != "" || b.Offeror != "" {
		return errors.New("CNFT Activity redemption requires only one to 32 existing escrows and their counter")
	}
	return nil
}
func sameCNFTExchangeCounter(a, b *cardano.CNFTExchangeCounter, original bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	if original {
		x.BurnQuantity, x.NextCount, x.ContinuationValue, x.Rewards = "", "", cardano.MarketOrderValue{}, nil
		y.BurnQuantity, y.NextCount, y.ContinuationValue, y.Rewards = "", "", cardano.MarketOrderValue{}, nil
	}
	u, e := json.Marshal(x)
	v, f := json.Marshal(y)
	return e == nil && f == nil && string(u) == string(v)
}
func (s Service) cnftExchangePlan(ctx context.Context, b *Build, w Wallet, protocol provider.Protocol, live map[string]cardano.UTxO, prepare bool) (*cnftExchangePrivate, error) {
	if e := cnftExchangeBuild(b); e != nil {
		return nil, e
	}
	if s.Network != "mainnet" {
		return nil, errors.New("CNFT Activity redemption requires mainnet")
	}
	result := &cnftExchangePrivate{}
	seen := map[cardano.Ref]bool{}
	original := func(id cardano.Ref) (cardano.UTxO, error) {
		var u cardano.UTxO
		if live != nil {
			var ok bool
			u, ok = live[id.String()]
			if !ok {
				return u, errors.New("CNFT Activity original source is not consumed")
			}
		} else {
			rows, e := s.Provider.Resolve(ctx, []cardano.Ref{id})
			if e != nil {
				return u, e
			}
			if len(rows) != 1 || rows[0].Ref != id {
				return u, errors.New("CNFT Activity original source is spent")
			}
			u = rows[0]
		}
		if u.Datum == nil && u.DatumHash != "" {
			raw, e := s.Provider.Datum(ctx, u.DatumHash)
			if e != nil {
				return u, e
			}
			u.Datum = raw
		}
		return u, nil
	}
	singleton, e := s.Provider.ByUnit(ctx, cardano.CNFTCounterUnit)
	if e != nil {
		return nil, e
	}
	if len(singleton) != 1 || singleton[0].Quantity(cardano.CNFTCounterUnit).Cmp(big.NewInt(1)) != 0 {
		return nil, errors.New("CNFT Activity counter singleton is absent or ambiguous")
	}
	result.Counter, e = original(singleton[0].Ref)
	if e != nil {
		return nil, e
	}
	seen[result.Counter.Ref] = true
	for _, offer := range b.Escrows {
		if offer.Venue != "cnftio" || offer.MarketProfile != "cnft-v3-exchanger" || seen[offer.UTxO] || offer.TargetListing != nil {
			return nil, errors.New("CNFT Activity escrow sources must be distinct original Exchanger escrows")
		}
		seen[offer.UTxO] = true
		u, e := original(offer.UTxO)
		if e != nil {
			return nil, e
		}
		o, e := cardano.DecodeForeignOrder(u, s.Network)
		if e != nil {
			return nil, e
		}
		if o.Profile.ID != "cnft-v3-exchanger" || o.CNFT == nil || o.CNFT.Exchanger == nil || o.CNFT.Exchanger.Kind != "escrow" || !o.Profile.Allows("cancelOffer") {
			return nil, errors.New("CNFT Activity escrow deployment is not admitted")
		}
		if e = checkForeignOffer(offer, u, o); e != nil {
			return nil, e
		}
		result.Sources = append(result.Sources, u)
		result.Orders = append(result.Orders, o)
	}
	result.State, e = cardano.CNFTExchangeCounterState(result.Counter, result.Sources)
	if e != nil {
		return nil, e
	}
	if b.ExchangeCounter != nil && !sameCNFTExchangeCounter(b.ExchangeCounter, result.State, prepare) || !prepare && b.ExchangeCounter == nil {
		return nil, errors.New("CNFT Activity original counter or selected redemption terms changed")
	}
	result.Plan, e = cardano.PlanCNFTExchange(result.Counter, result.Sources, s.Network, w.ChangeAddress)
	if e != nil {
		return nil, e
	}
	for i, u := range result.Sources {
		m, e := cardano.CNFTExchangeEscrowManifest(u, true, result.State.ActivityUnit)
		if e != nil {
			return nil, e
		}
		actual := b.Escrows[i].MarketOrder
		if prepare {
			base, e := cardano.CNFTExchangeEscrowManifest(u, false, "")
			if e != nil {
				return nil, e
			}
			if actual == nil {
				return nil, errors.New("CNFT Activity complete original source review is missing")
			}
			a := *actual
			a.SourceAllocations = nil
			if !sameMarketOrder(&a, &base) {
				return nil, errors.New("CNFT Activity original source or owner changed")
			}
		} else if !sameMarketOrder(actual, &m) {
			return nil, errors.New("CNFT Activity complete original source partition changed")
		}
		if b.Escrows[i].ID != m.OrderID {
			return nil, errors.New("CNFT Activity canonical order identity differs")
		}
		result.Manifests = append(result.Manifests, m)
	}
	for _, out := range result.Plan.Outputs {
		var datum any
		if out.DatumCBOR != "" {
			datum = cnftHashedDatum{CBOR: out.DatumCBOR, Hash: out.DatumHash, Data: out.Datum}
		}
		coins, assets := cardano.CNFTValueAssets(out.Value)
		native := cnftAssets(out.Value)
		normal, e := outputMinimum(out.Address, coins, native, datum, protocol.CoinsPerUtxoByte)
		if e != nil {
			return nil, e
		}
		label := "Owner source remainder and Activity reward"
		if out.DatumCBOR != "" {
			label = "Updated Activity counter"
		}
		result.Outputs = append(result.Outputs, foreignOutput{Address: out.Address, Coins: normal, Assets: native, Datum: datum, Label: label})
		result.Rows = append(result.Rows, Payout{Address: out.Address, Lovelace: normal.String(), Assets: assets, Label: label, Side: "info"})
	}
	return result, nil
}
func (s Service) prepareCNFTExchange(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	if intent.Build == nil || intent.Build.Action != "redeem-activity" {
		return intent, false, nil
	}
	if intent.Venue != "cnftio" || intent.AggroService || intent.FeeQuote != nil {
		return intent, true, errors.New("CNFT Activity redemption has no fee authority")
	}
	b := *intent.Build
	b.Escrows = append([]Offer{}, b.Escrows...)
	p, e := s.cnftExchangePlan(ctx, &b, r.Wallet, protocol, nil, true)
	if e != nil {
		return intent, true, e
	}
	for i := range b.Escrows {
		b.Escrows[i].MarketOrder = &p.Manifests[i]
	}
	b.ExchangeCounter = p.State
	intent.Build = &b
	intent.Payouts = p.Rows
	return intent, true, nil
}
func (c *check) bindCNFTExchange(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if b == nil || b.Action != "redeem-activity" {
		return false, nil
	}
	if c.r.Intent.Kind != b.Action || c.r.Intent.Venue != "cnftio" || c.r.Intent.AggroService || c.r.Intent.FeeQuote != nil || c.r.FeeQuoteID != "" {
		return true, errors.New("CNFT Activity redemption cannot acquire service fee authority")
	}
	p, e := c.s.cnftExchangePlan(ctx, b, c.r.Wallet, c.protocol, c.inputs, false)
	if e != nil {
		return true, e
	}
	sources := append(append([]cardano.UTxO{}, p.Sources...), p.Counter)
	for _, u := range sources {
		c.inputs[u.Ref.String()] = u
	}
	c.cnftSettlement = &cnftSettlementContext{Source: p.Sources[0].Ref, Plan: p.Plan, Sources: sources}
	return true, c.cnftContext(p.Sources[0], p.Orders[0])
}
func (c *check) settleCNFTExchange(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if b == nil || b.Action != "redeem-activity" {
		return false, nil
	}
	p, e := c.s.cnftExchangePlan(ctx, b, c.r.Wallet, c.protocol, c.inputs, false)
	if e != nil {
		return true, e
	}
	if e = c.transactionService(big.NewInt(0)); e != nil {
		return true, e
	}
	if e = c.requireSigner(p.Plan.Actor); e != nil {
		return true, e
	}
	for i, out := range p.Outputs {
		j, e := c.matchForeignOutput(out)
		if e != nil || j != i {
			return true, errors.New("CNFT Activity exact owner payouts or continuing counter changed")
		}
	}
	for i, out := range c.tx.Ledger.Outputs() {
		if c.usedOutputs[i] {
			continue
		}
		address, e := cardano.OutputAddress(out)
		if e != nil || address != c.r.Wallet.ChangeAddress || out.Datum() != nil || out.DatumHash() != nil || out.ScriptRef() != nil {
			return true, errors.New("CNFT Activity surplus must return to active ordinary wallet change")
		}
	}
	if e = c.cnftRedeemers(); e != nil {
		return true, e
	}
	if !reflect.DeepEqual(c.r.Intent.Build.ExchangeCounter, p.State) {
		return true, errors.New("CNFT Activity counter review changed")
	}
	return true, c.foreignConfirmation(p.Rows, false)
}
