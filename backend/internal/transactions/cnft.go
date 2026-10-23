package transactions

import (
	"context"
	"encoding/hex"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"reflect"
	"sort"
)

type cnftHashedDatum struct {
	CBOR, Hash string
	Data       any
}
type cnftSettlementContext struct {
	Sources []cardano.UTxO
	Source  cardano.Ref
	Plan    *cardano.CNFTPlan
	Counter *cardano.UTxO
}

func cnftAssets(v cardano.CNFTValue) map[string]*big.Int {
	_, assets := cardano.CNFTValueAssets(v)
	m := map[string]*big.Int{}
	for _, a := range assets {
		m[a.Unit] = mustAmount(a.Quantity)
	}
	return m
}
func cnftPayoutAssets(value map[string]*big.Int) []cardano.Asset {
	out := []cardano.Asset{}
	for u, q := range value {
		if q.Sign() > 0 {
			out = append(out, cardano.Asset{Unit: u, Quantity: q.String()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
	if len(out) == 0 {
		return nil
	}
	return out
}
func bindCNFTOrder(ctx context.Context, s Service, order *cardano.ForeignOrder, tx *cardano.Transaction, sources ...cardano.UTxO) error {
	if order.CNFT == nil {
		return nil
	}
	if len(sources) > 0 && (order.CNFT.Legacy != nil || order.CNFT.Direct != nil) {
		keys := []string{}
		if s.Release != nil && s.Release.ServiceFeeVersion == "holder-v1" {
			keys = append(keys, s.Release.FeeAuthorizationKeyHash)
		}
		if e := cardano.QualifyCNFTValueOrder(sources[0], order.CNFT, keys...); e != nil {
			return e
		}
		order.Policy, order.Name = order.CNFT.Policy, order.CNFT.Name
		order.RecoveryOnly = order.CNFT.RecoveryOnly
		order.Price = new(big.Int).Set(order.CNFT.Price)
	}
	if tx == nil {
		v, e := tokenRiotPreparationValidity(ctx, s)
		if e != nil {
			return e
		}
		order.CNFT.ValidFrom, order.CNFT.ValidTo = v.From, v.Until
	} else {
		v, e := tokenRiotBodyValidity(tx.Ledger.ValidityIntervalStart(), tx.Ledger.TTL())
		if e != nil {
			return e
		}
		order.CNFT.ValidFrom, order.CNFT.ValidTo = v.From, v.Until
	}
	if d := order.CNFT.Direct; d != nil && d.Close != nil && d.Close.Timeout != nil && tx == nil && order.CNFT.ValidTo.Cmp(d.Close.Timeout) > 0 {
		order.CNFT.ValidTo = new(big.Int).Mul(new(big.Int).Quo(d.Close.Timeout, big.NewInt(1000)), big.NewInt(1000))
	}
	if order.CNFT.Exchanger != nil {
		candidates, e := s.Provider.ByUnit(ctx, cardano.CNFTCounterUnit)
		if e != nil {
			return e
		}
		if len(candidates) != 1 || candidates[0].Quantity(cardano.CNFTCounterUnit).Cmp(big.NewInt(1)) != 0 {
			return errors.New("CNFT counter singleton is absent or ambiguous")
		}
		rows, e := s.Provider.Resolve(ctx, []cardano.Ref{candidates[0].Ref})
		if e != nil {
			return e
		}
		if len(rows) != 1 || rows[0].Ref != candidates[0].Ref {
			return errors.New("CNFT counter is spent")
		}
		counter := rows[0]
		if counter.Datum == nil && counter.DatumHash != "" {
			counter.Datum, e = s.Provider.Datum(ctx, counter.DatumHash)
			if e != nil {
				return e
			}
		}
		if _, e = cardano.AuthenticateCNFTSource(counter, "cnft-v3-exchanger", s.Network); e != nil {
			return e
		}
		order.CNFT.Counter = &counter
	}
	return nil
}
func cnftProtocolPlan(u cardano.UTxO, order *cardano.ForeignOrder, action, unit, wallet string, closeActions ...string) (*cardano.CNFTPlan, error) {
	d := order.CNFT
	if order.RecoveryOnly && action != "unlist" && action != "cancel-offer" {
		return nil, errors.New("CNFT source permits full-value owner recovery only")
	}
	if d == nil {
		return nil, errors.New("CNFT source is missing")
	}
	cancel := action == "unlist" || action == "cancel-offer"
	if cancel && order.RecoveryAddress != "" {
		wallet = order.RecoveryAddress
	}
	if unit == "" {
		unit = order.Policy + order.Name
	}
	if d.Legacy != nil {
		a := "buy"
		if cancel {
			a = "cancel"
		}
		if d.SelectedReceives != nil && !cancel {
			return cardano.PlanCNFTLegacySpend(u, d.Profile, "mainnet", wallet, a, unit, d.SelectedReceives)
		}
		return cardano.PlanCNFTLegacySpend(u, d.Profile, "mainnet", wallet, a, unit)
	}
	if d.Direct != nil {
		a := "buy"
		if action == "accept-offer" {
			a = "accept"
		}
		if cancel {
			a = "cancel"
			if len(closeActions) > 0 {
				a = closeActions[0]
			}
		}
		if d.SelectedReceives != nil && !cancel {
			return cardano.PlanCNFTDirectSpend(u, "mainnet", wallet, a, unit, d.ValidFrom, d.ValidTo, d.SelectedReceives)
		}
		return cardano.PlanCNFTDirectSpend(u, "mainnet", wallet, a, unit, d.ValidFrom, d.ValidTo)
	}
	if d.Escrow != nil {
		if !cancel {
			return nil, errors.New("CNFT auction bid acceptance requires its bound auction input")
		}
		return cardano.PlanCNFTEscrowCancel(u, "mainnet", wallet)
	}
	if d.Exchanger != nil && cancel && d.Counter != nil {
		return cardano.PlanCNFTExchange(*d.Counter, []cardano.UTxO{u}, "mainnet", wallet)
	}
	return nil, errors.New("unsupported CNFT operation")
}
func planForeignCNFT(u cardano.UTxO, order *cardano.ForeignOrder, action, unit, wallet string, p provider.Protocol, closeActions ...string) (*foreignPlan, error) {
	source, e := cnftProtocolPlan(u, order, action, unit, wallet, closeActions...)
	if e != nil {
		return nil, e
	}
	order.CNFT.Plan = source
	var manifest *cardano.MarketOrderManifest
	if order.CNFT.Legacy != nil || order.CNFT.Direct != nil {
		refund := wallet
		if source.Action == "close" || source.Action == "emergency-close" {
			refund = order.Seller
		}
		m, err := cardano.CNFTValueManifest(u, order.CNFT, source, refund)
		if err != nil {
			return nil, err
		}
		manifest = &m
	}
	plan := &foreignPlan{MarketOrder: manifest, PriceAssets: append([]cardano.Asset(nil), order.CNFT.PriceAssets...), UTxO: u, Order: order, Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: u.Lovelace, Escrow: u.Lovelace, NFTDeposit: "0"}, NFTDeposit: new(big.Int), Refund: new(big.Int)}
	actor, _ := cardano.FromKeys(source.Actor, "", "mainnet")
	target := order.Policy + order.Name
	for j, out := range source.Outputs {
		if (action == "unlist" || action == "cancel-offer") && out.DatumCBOR == "" {
			refund := order.RecoveryAddress
			if refund == "" {
				refund = wallet
			}
			if cardano.Enterprise(refund) == out.Address {
				out.Address = refund
			}
		}
		coins := new(big.Int)
		if out.Value[""] != nil {
			coins.Set(out.Value[""])
		}
		assets := cnftAssets(out.Value)
		targetQty := assets[target]
		if (action == "buy" && out.Address == actor && len(assets) > 0 || action == "accept-offer" && targetQty != nil && targetQty.Sign() > 0) && j >= source.ExactPayoutCount && coins.Cmp(big.NewInt(2_000_000)) < 0 {
			coins.SetInt64(2_000_000)
		}
		var datum any
		if out.DatumCBOR != "" {
			datum = cnftHashedDatum{CBOR: out.DatumCBOR, Hash: out.DatumHash, Data: out.Datum}
		}
		normal, e := outputMinimum(out.Address, coins, assets, datum, p.CoinsPerUtxoByte)
		if e != nil {
			return nil, e
		}
		if j < source.ExactPayoutCount && normal.Cmp(coins) != 0 {
			return nil, errors.New("CNFT exact positional payout is below ledger minimum ADA")
		}
		label := out.Label
		switch {
		case action == "buy" && out.Address == actor && len(assets) > 0:
			label = "ADA with your NFT"
			plan.NFTDeposit.Set(normal)
		case action == "accept-offer" && assets[target] != nil:
			label = "ADA with the offeror's NFT"
			plan.NFTDeposit.Set(normal)
		case action == "unlist" || action == "cancel-offer":
			if out.DatumCBOR == "" {
				label = "Returned to you"
				if source.Action == "close" || source.Action == "emergency-close" {
					label = "Returned to original owner"
				}
				plan.Refund.Add(plan.Refund, normal)
			}
		case label == "Exact seller payout":
			label = "Seller"
		case label == "Exact venue fee":
			label = "Venue fee"
		case label == "Exact collection royalties":
			label = "Collection royalties"
		}
		fo := foreignOutput{Address: out.Address, Coins: normal, Assets: assets, Datum: datum, Label: label}
		plan.Outputs = append(plan.Outputs, fo)
		if label != "ADA with your NFT" {
			plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: out.Address, Lovelace: normal.String(), Assets: cnftPayoutAssets(assets), Label: label})
		}
	}
	if action == "buy" {
		ordered := []foreignOutput{}
		for _, o := range plan.Outputs {
			if o.Label != "ADA with your NFT" {
				ordered = append(ordered, o)
			}
		}
		for _, o := range plan.Outputs {
			if o.Label == "ADA with your NFT" {
				ordered = append(ordered, o)
			}
		}
		plan.Outputs = ordered
	}
	seller, royalty, fee := new(big.Int), new(big.Int), new(big.Int)
	if d := order.CNFT.Legacy; d != nil {
		for _, o := range plan.Outputs {
			switch o.Label {
			case "Seller":
				seller.Set(o.Coins)
				if d.RefundInputAda {
					seller.Sub(seller, mustAmount(u.Lovelace))
				}
			case "Venue fee":
				fee.Add(fee, o.Coins)
			case "Collection royalties":
				royalty.Add(royalty, o.Coins)
			}
		}
	} else if action == "buy" {
		for _, pay := range order.CNFT.Direct.Payouts {
			q := pay.Value[""]
			if q == nil {
				continue
			}
			if pay.Key == order.Owner {
				seller.Add(seller, q)
			} else if pay.Key == cardano.CNFTFeeKey {
				fee.Add(fee, q)
			} else {
				royalty.Add(royalty, q)
			}
		}
	} else if action == "accept-offer" {
		seller.Set(order.Price)
	}
	plan.Terms.Seller, plan.Terms.Royalty, plan.Terms.VenueFee = seller.String(), royalty.String(), fee.String()
	plan.Terms.NFTDeposit = plan.NFTDeposit.String()
	if action == "unlist" || action == "cancel-offer" {
		plan.Terms.Deposit = plan.Refund.String()
	}
	return plan, nil
}

// Confirmation records economic consideration separately from ledger outputs.
// A merged owner payout may also contain refunded source ADA and native assets;
// those source funds must never inflate the seller's proceeds or a wallet debit.
func cnftPresentation(action, wallet string, plan *foreignPlan) []Payout {
	rows := []Payout{}
	d := plan.Order.CNFT
	cancel := action == "unlist" || action == "cancel-offer"
	add := func(address, label, side string, coins *big.Int, assets []cardano.Asset) {
		if coins.Sign() > 0 || len(assets) > 0 {
			if len(assets) == 0 {
				assets = nil
			}
			rows = append(rows, Payout{Address: address, Lovelace: coins.String(), Assets: assets, Label: label, Side: side})
		}
	}
	if !cancel {
		if d.Legacy != nil {
			owner, _ := cardano.FromKeys(d.Owner, "", "mainnet")
			fee, _ := cardano.FromKeys(cardano.CNFTFeeKey, "", "mainnet")
			royalty, _ := cardano.FromKeys(d.Legacy.RoyaltyKey, "", "mainnet")
			add(owner, "Seller", "debit", mustAmount(plan.Terms.Seller), nil)
			add(royalty, "Collection royalties", "debit", mustAmount(plan.Terms.Royalty), nil)
			add(fee, "Venue fee", "debit", mustAmount(plan.Terms.VenueFee), nil)
		} else if action == "buy" {
			for _, pay := range d.Direct.Payouts {
				label := "Collection royalties"
				if pay.Key == d.Owner {
					label = "Seller"
				} else if pay.Key == cardano.CNFTFeeKey {
					label = "Venue fee"
				}
				address, _ := cardano.FromKeys(pay.Key, "", "mainnet")
				coins, assets := cardano.CNFTValueAssets(pay.Value)
				add(address, label, "debit", coins, assets)
			}
		} else {
			actor, _ := cardano.FromKeys(d.Plan.Actor, "", "mainnet")
			native := []cardano.Asset{}
			for _, p := range d.Plan.SourceTransfers {
				if p.Key == d.Plan.Actor && p.Label == "Source consideration delivered to taker" {
					_, native = cardano.CNFTValueAssets(p.Value)
					break
				}
			}
			add(actor, "Seller", "credit", mustAmount(plan.Terms.Seller), native)
		}
	}
	total := new(big.Int)
	for _, out := range plan.Outputs {
		total.Add(total, out.Coins)
		label, side := "Ledger output: "+out.Label, "info"
		if cancel && (out.Label == "Returned to you" || out.Label == "Returned to original owner") {
			label = out.Label
		} else if out.Label == "ADA with your NFT" || out.Label == "ADA with the offeror's NFT" {
			label = out.Label
			if action == "buy" {
				side = "debit"
			}
		}
		add(out.Address, label, side, out.Coins, cnftPayoutAssets(out.Assets))
	}
	sourceAda, sourceAssets := cardano.CNFTValueAssets(d.Plan.SourceValue)
	add(plan.UTxO.Address, "Source escrow applied", "info", sourceAda, sourceAssets)
	additional := new(big.Int).Sub(total, sourceAda)
	if action == "buy" {
		additional.Sub(additional, plan.Order.Price)
		additional.Sub(additional, plan.NFTDeposit)
	}
	if additional.Sign() > 0 {
		add(wallet, "Additional output funding", "debit", additional, nil)
	}
	return rows
}

func (c *check) bindCNFTSettlement(ctx context.Context) error {
	if jpgOwnerCancelBatchBuild(c.r.Intent.Build) {
		return nil
	}
	if handled, err := c.bindCNFTExchange(ctx); handled {
		return err
	}
	if handled, err := c.bindCNFTDirectClose(ctx); handled {
		return err
	}
	if handled, err := c.bindCNFTEscrowBatch(ctx); handled {
		return err
	}
	b := c.r.Intent.Build
	if b == nil {
		return nil
	}
	var id cardano.Ref
	var profile, venue, address string
	switch b.Action {
	case "buy", "unlist":
		if len(b.Listings) != 1 {
			return nil
		}
		l := b.Listings[0]
		id, profile, venue, address = l.UTxO, l.MarketProfile, l.Venue, l.MarketAddress
	case "accept-offer", "cancel-offer":
		if b.Offer == nil || b.Listing != nil {
			return nil
		}
		o := b.Offer
		id, profile, venue, address = o.UTxO, o.MarketProfile, o.Venue, o.MarketAddress
	default:
		return nil
	}
	if !cardano.CNFTProfile(profile) {
		return nil
	}
	u, ok := c.inputs[id.String()]
	if !ok {
		return errors.New("CNFT source input is missing")
	}
	p, e := cardano.MarketProfileForAddress(u.Address, c.s.Network)
	if e != nil || p.ID != profile || p.Venue != venue || u.Address != address || !p.Allows(foreignAction(b.Action)) {
		return errors.New("CNFT operation deployment/action mismatch")
	}
	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, e = c.s.Provider.Datum(ctx, u.DatumHash)
		if e != nil {
			return e
		}
	}
	order, e := cardano.DecodeForeignOrder(u, c.s.Network)
	if e != nil {
		return e
	}
	if e = bindCNFTOrder(ctx, c.s, order, c.tx, u); e != nil {
		return e
	}
	if e = bindCNFTSelection(order, b); e != nil {
		return e
	}
	actor := c.r.Wallet.ChangeAddress
	if b.Action == "unlist" || b.Action == "cancel-offer" {
		actor, e = foreignPaymentOwnerAddress(order, c.r.Wallet, c.s.Network)
		if e != nil {
			return e
		}
		order.RecoveryAddress = actor
	} else if b.Action == "accept-offer" && b.SelectedReceives == nil {
		nft, e := c.walletNFT(order.Policy + order.Name)
		if e != nil {
			return e
		}
		actor = nft.Address
	}
	plan, e := cnftProtocolPlan(u, order, b.Action, b.AssetUnit, actor)
	if e != nil {
		return e
	}
	if counter := order.CNFT.Counter; counter != nil {
		supplied, ok := c.inputs[counter.Ref.String()]
		if !ok || supplied.Address != counter.Address || supplied.Lovelace != counter.Lovelace || supplied.DatumHash != counter.DatumHash || !reflect.DeepEqual(supplied.Assets, counter.Assets) {
			return errors.New("CNFT counter was not consumed with its unchanged Value")
		}
		c.inputs[counter.Ref.String()] = *counter
	}
	c.cnftSettlement = &cnftSettlementContext{Source: id, Plan: plan, Counter: order.CNFT.Counter}
	c.inputs[id.String()] = u
	return c.cnftContext(u, order)
}
func (c *check) cnftContext(source cardano.UTxO, order *cardano.ForeignOrder) error {
	bound := c.cnftSettlement
	if bound == nil || bound.Source != source.Ref {
		return errors.New("CNFT context was not authenticated")
	}
	p := bound.Plan
	if len(c.tx.Ledger.ReferenceInputs()) != 0 || len(c.tx.Ledger.RequiredSigners()) != 1 || c.tx.Ledger.RequiredSigners()[0].String() != p.RequiredSigner {
		return errors.New("CNFT requires its one actor signer and no reference inputs")
	}
	ownerInput := false
	for _, in := range c.inputs {
		batchSource := false
		for _, original := range bound.Sources {
			if in.Ref == original.Ref {
				if !reflect.DeepEqual(in, original) {
					return errors.New("CNFT batch source changed")
				}
				c.scriptInputs[in.Ref.String()] = true
				batchSource = true
				break
			}
		}
		if batchSource {
			continue
		}
		if in.Ref == source.Ref {
			continue
		}
		if bound.Counter != nil && in.Ref == bound.Counter.Ref {
			if !reflect.DeepEqual(in, *bound.Counter) {
				return errors.New("CNFT counter source changed")
			}
			c.scriptInputs[in.Ref.String()] = true
			continue
		}
		k, e := paymentKey(in.Address, c.s.Network)
		if e != nil || in.DatumType == "inline" || in.DatumHash != "" || (in.Datum != nil && in.Datum != "") || in.ReferenceScript != nil {
			return errors.New("CNFT funding must be ordinary wallet inputs")
		}
		ownerInput = ownerInput || k == p.Owner
	}
	if p.RequiresOwnerInput && !ownerInput {
		return errors.New("CNFT cancellation requires an ordinary owner input")
	}
	for _, out := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		if out.Datum() != nil || out.ScriptRef() != nil {
			return errors.New("CNFT V1 forbids inline datums and reference scripts")
		}
		for _, policy := range p.ForbiddenOutputPolicies {
			for unit := range assets(out) {
				if len(unit) >= 56 && unit[:56] == policy {
					return errors.New("CNFT witness policy remains in an output")
				}
			}
		}
	}
	return nil
}
func (c *check) validateCNFTMints(receipt *cardano.LegacyFeeReceipt) error {
	if c.cnftAuction != nil {
		return cardano.ValidateCNFTMintRequirements(c.tx, c.cnftAuction.Plan.Mint, nil)
	}
	if c.cnftSettlement == nil {
		return nil
	}
	return cardano.ValidateCNFTMintRequirements(c.tx, c.cnftSettlement.Plan.Mint, receipt)
}
func (c *check) matchCNFTHashDatum(out common.TransactionOutput, want cnftHashedDatum) bool {
	if out.Datum() != nil || out.DatumHash() == nil || out.DatumHash().String() != want.Hash {
		return false
	}
	for _, d := range c.tx.Ledger.Witnesses().PlutusData() {
		raw, e := d.MarshalCBOR()
		if e != nil {
			continue
		}
		h := blake2b.Sum256(raw)
		if hex.EncodeToString(h[:]) == want.Hash && hex.EncodeToString(raw) == want.CBOR {
			return true
		}
	}
	return false
}

func mustHex(raw string) []byte { b, _ := hex.DecodeString(raw); return b }
func (c *check) cnftRedeemers() error {
	if c.cnftSettlement == nil {
		return errors.New("CNFT source context missing")
	}
	bound := c.cnftSettlement
	inputs := script.SortInputs(c.tx.Ledger.Inputs())
	expected := map[uint32]bool{}
	for j, in := range inputs {
		batchSource := false
		for _, source := range bound.Sources {
			batchSource = batchSource || ref(in) == source.Ref
		}
		if batchSource || ref(in) == bound.Source || (bound.Counter != nil && ref(in) == bound.Counter.Ref) {
			expected[uint32(j)] = true
		}
	}
	if len(bound.Sources) > 0 && len(expected) != len(bound.Sources) || len(bound.Sources) == 0 && (len(expected) != 1 && bound.Counter == nil || bound.Counter != nil && len(expected) != 2) {
		return errors.New("CNFT source/counter input missing")
	}
	want, e := cardano.Encode(bound.Plan.Redeemer)
	if e != nil {
		return e
	}
	found := map[uint32]bool{}
	for k, r := range c.tx.Ledger.Witnesses().Redeemers().Iter() {
		if k.Tag != common.RedeemerTagSpend {
			continue
		}
		if !expected[k.Index] {
			return errors.New("unrelated CNFT spending redeemer")
		}
		raw, e := r.Data.MarshalCBOR()
		if e != nil {
			return e
		}
		v, e := cardano.Datum(hex.EncodeToString(raw))
		if e != nil {
			return e
		}
		encoded, e := cardano.Encode(v)
		if e != nil || string(encoded) != string(want) {
			return errors.New("CNFT spend redeemer differs from complete protocol plan")
		}
		found[k.Index] = true
	}
	if len(found) != len(expected) {
		return errors.New("CNFT spending redeemer is missing")
	}
	return nil
}
