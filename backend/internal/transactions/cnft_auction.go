package transactions

import (
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
)

type cnftAuctionContext struct {
	Plan    *cardano.CNFTAuctionPlan
	Outputs []foreignOutput
	Payouts []Payout
}

func cnftAuctionAdmission(network string) error {
	p, ok := registry.MarketProfileByHash(network, cardano.CNFTAuctionHash)
	if !ok || p.ID != "cnft-v3-auction" || p.Venue != "cnftio" || p.Language != "PlutusV1" || p.ABI != "cnft-v3-auction" || !p.Allows("settleAuction") {
		return errors.New("CNFT auction settlement has not been admitted by its exact deployment catalog")
	}
	return nil
}

func cnftAuctionBuild(b *Build) error {
	if b == nil || b.Action != "settle-auction" || b.Auction == nil || b.Auction.Venue != "cnftio" || b.Auction.MarketProfile != "cnft-v3-auction" || b.MigrationOrder != nil || b.Listing != nil || b.Offer != nil || len(b.Listings) != 0 || len(b.Items) != 0 || len(b.SelectedPayments) != 0 || len(b.SelectedReceives) != 0 || b.SelectedPaymentUnit != "" || b.AssetUnit != "" || b.Target != nil || b.NewPrice != "" || b.Amount != "" || b.Offeror != "" {
		return errors.New("CNFT auction requires only its bound existing operation sources")
	}
	if b.AuctionAction != "collect-bids" && b.AuctionAction != "close" && b.AuctionAction != "emergency-close" {
		return errors.New("unknown CNFT auction action")
	}
	if b.AuctionAction == "collect-bids" && (len(b.Bids) < 1 || len(b.Bids) > 16) || b.AuctionAction != "collect-bids" && len(b.Bids) != 0 {
		return errors.New("CNFT collect/close source shape differs")
	}
	return nil
}
func cnftAuctionMetadata(b *Build, p *cardano.CNFTAuctionPlan) error {
	l := b.Auction
	u := p.Spends[0].Source
	d := p.Auction
	if l == nil || l.UTxO != u.Ref || l.MarketAddress != u.Address || l.MarketOwnerKey != d.Seller || l.Seller != cardano.Enterprise(l.Seller) {
		return errors.New("CNFT auction source or authority changed")
	}
	seller, e := paymentKey(l.Seller, "mainnet")
	if e != nil || seller != d.Seller {
		return errors.New("CNFT auction seller differs from datum")
	}
	price := d.Minimum
	if d.Highest != nil {
		price = d.Highest.Amount
	}
	if l.Price != price.String() {
		return errors.New("CNFT auction reserve/high bid changed")
	}
	if l.Asset.Unit == "" || l.Asset.PolicyID+l.Asset.Name != l.Asset.Unit || l.PolicyID != l.Asset.PolicyID || d.Value[l.Asset.Unit] == nil || d.Value[l.Asset.Unit].Sign() <= 0 || l.Asset.Quantity != d.Value[l.Asset.Unit].String() {
		return errors.New("CNFT auction representative asset differs from its complete advertised Value")
	}
	if l.NativePrice != nil || len(l.PriceAssets) != 0 || l.RecoveryOnly {
		return errors.New("CNFT auction cannot impersonate a simple buy or recovery listing")
	}
	for _, bid := range b.Bids {
		var source *cardano.UTxO
		for i := 1; i < len(p.Spends); i++ {
			if p.Spends[i].Source.Ref == bid.UTxO {
				source = &p.Spends[i].Source
				break
			}
		}
		if source == nil || bid.Venue != "cnftio" || bid.MarketProfile != "cnft-v3-escrow" || bid.MarketAddress != source.Address || bid.RecoveryOnly || len(bid.AmountAssets) != 0 {
			return errors.New("CNFT bid source metadata changed")
		}
		raw, e := cardano.AuthenticatedDatum(*source)
		if e != nil {
			return e
		}
		esc, e := cardano.ParseCNFTEscrowDatum(raw)
		if e != nil {
			return e
		}
		owner, e := paymentKey(bid.Offeror, "mainnet")
		if e != nil || owner != esc.Owner {
			return errors.New("CNFT bid owner differs")
		}
		_, f, ok := cardano.Constr(esc.Data)
		if !ok || len(f) != 4 {
			return errors.New("CNFT bid data changed")
		}
		encoded, e := cardano.Encode(f[0])
		if e != nil {
			return e
		}
		n, e := cardano.Datum(hex.EncodeToString(encoded))
		if e != nil {
			return e
		}
		rawAmount := new(big.Int)
		switch q := n.(type) {
		case uint64:
			rawAmount.SetUint64(q)
		case int64:
			rawAmount.SetInt64(q)
		default:
			return errors.New("CNFT bid amount invalid")
		}
		if bid.Amount != rawAmount.String() {
			return errors.New("CNFT bid amount changed")
		}
		wanted, e := cardano.ParseCNFTValue(f[1])
		if e != nil {
			return e
		}
		target := bid.PolicyID + bid.Name
		if bid.Kind != "asset" || bid.TargetListing != nil || !cardano.Unit.MatchString(target) || wanted[target] == nil || wanted[target].Sign() <= 0 {
			return errors.New("CNFT bid representative target differs from its complete authenticated Value")
		}
	}
	return nil
}
func cnftAuctionOutputPlan(p *cardano.CNFTAuctionPlan, protocol provider.Protocol, wallet string) (*cnftAuctionContext, error) {
	out := &cnftAuctionContext{Plan: p}
	total := new(big.Int)
	for _, o := range p.Outputs {
		coins := new(big.Int)
		if o.Value[""] != nil {
			coins.Set(o.Value[""])
		}
		value := cnftAssets(o.Value)
		var datum any
		if o.DatumCBOR != "" {
			datum = cnftHashedDatum{CBOR: o.DatumCBOR, Hash: o.DatumHash, Data: o.Datum}
		}
		normal, e := outputMinimum(o.Address, coins, value, datum, protocol.CoinsPerUtxoByte)
		if e != nil {
			return nil, e
		}
		row := foreignOutput{Address: o.Address, Coins: normal, Assets: value, Datum: datum, Label: o.Label}
		out.Outputs = append(out.Outputs, row)
		total.Add(total, normal)
		out.Payouts = append(out.Payouts, Payout{Address: o.Address, Lovelace: normal.String(), Assets: cnftPayoutAssets(value), Label: "Ledger output: " + o.Label, Side: "info"})
	}
	if p.EconomicPrice.Sign() > 0 {
		out.Payouts = append(out.Payouts, Payout{Address: p.Spends[0].Source.Address, Lovelace: p.EconomicPrice.String(), Label: "Final winning bid (auction total)", Side: "info"})
	}
	if extra := new(big.Int).Sub(total, p.SourceValue[""]); extra.Sign() > 0 {
		out.Payouts = append(out.Payouts, Payout{Address: wallet, Lovelace: extra.String(), Label: "Additional output funding", Side: "debit"})
	}
	return out, nil
}
func (s Service) prepareCNFTAuction(ctx context.Context, r PrepareRequest, protocol provider.Protocol) (Intent, error) {
	intent := r.Intent
	if e := cnftAuctionAdmission(s.Network); e != nil {
		return intent, e
	}
	b := intent.Build
	if e := cnftAuctionBuild(b); e != nil {
		return intent, e
	}
	refs := []cardano.Ref{b.Auction.UTxO}
	for _, bid := range b.Bids {
		refs = append(refs, bid.UTxO)
	}
	rows, e := s.Provider.Resolve(ctx, refs)
	if e != nil || len(rows) != len(refs) {
		return intent, errors.New("CNFT auction sources are spent or unavailable")
	}
	lookup := map[cardano.Ref]cardano.UTxO{}
	for _, u := range rows {
		if _, ok := lookup[u.Ref]; ok {
			return intent, errors.New("duplicate CNFT auction source resolution")
		}
		if u.Datum == nil && u.DatumHash != "" {
			u.Datum, e = s.Provider.Datum(ctx, u.DatumHash)
			if e != nil {
				return intent, e
			}
		}
		lookup[u.Ref] = u
	}
	u, ok := lookup[b.Auction.UTxO]
	if !ok {
		return intent, errors.New("CNFT auction source missing")
	}
	bids := []cardano.UTxO{}
	for _, bid := range b.Bids {
		row, ok := lookup[bid.UTxO]
		if !ok {
			return intent, errors.New("CNFT bound bid source missing")
		}
		bids = append(bids, row)
	}
	v, e := tokenRiotPreparationValidity(ctx, s)
	if e != nil {
		return intent, e
	}
	p, e := cardano.PlanCNFTAuction(u, bids, s.Network, r.Wallet.ChangeAddress, b.AuctionAction, v.From, v.Until)
	if e != nil {
		return intent, e
	}
	if e = cnftAuctionMetadata(b, p); e != nil {
		return intent, e
	}
	if e = bindCNFTAuctionReview(b, p, r.Wallet.ChangeAddress, true); e != nil {
		return intent, e
	}
	for unit, q := range p.Auction.Value {
		if unit != "" && q.Sign() > 0 && s.isFeeReceiptPolicy(unit[:56]) {
			return intent, errors.New("CNFT auction cannot trade fee authorization receipt assets")
		}
	}
	plan, e := cnftAuctionOutputPlan(p, protocol, r.Wallet.ChangeAddress)
	if e != nil {
		return intent, e
	}
	intent.AggroService = false
	intent.Payouts = plan.Payouts
	intent.Notes = []string{"Existing CNFT auction progression; collection keeps assets locked until a separate close.", "All auction, bid, refund, burn and protocol outputs are source-bound; new orders use Aggro."}
	return intent, nil
}
func (c *check) bindCNFTAuction(ctx context.Context) error {
	b := c.r.Intent.Build
	if b == nil || b.Action != "settle-auction" {
		return nil
	}
	if e := cnftAuctionAdmission(c.s.Network); e != nil {
		return e
	}
	if e := cnftAuctionBuild(b); e != nil {
		return e
	}
	source, ok := c.inputs[b.Auction.UTxO.String()]
	if !ok {
		return errors.New("CNFT auction input is missing")
	}
	refs := []cardano.Ref{source.Ref}
	for _, bid := range b.Bids {
		refs = append(refs, bid.UTxO)
	}
	sources := map[cardano.Ref]cardano.UTxO{}
	for _, ref := range refs {
		u, ok := c.inputs[ref.String()]
		if !ok {
			return errors.New("CNFT auction/bid source is not consumed")
		}
		if u.Datum == nil && u.DatumHash != "" {
			var e error
			u.Datum, e = c.s.Provider.Datum(ctx, u.DatumHash)
			if e != nil {
				return e
			}
		}
		sources[ref] = u
		c.inputs[ref.String()] = u
	}
	bids := []cardano.UTxO{}
	for _, bid := range b.Bids {
		bids = append(bids, sources[bid.UTxO])
	}
	v, e := tokenRiotBodyValidity(c.tx.Ledger.ValidityIntervalStart(), c.tx.Ledger.TTL())
	if e != nil {
		return e
	}
	p, e := cardano.PlanCNFTAuction(sources[source.Ref], bids, c.s.Network, c.r.Wallet.ChangeAddress, b.AuctionAction, v.From, v.Until)
	if e != nil {
		return e
	}
	if e = cnftAuctionMetadata(b, p); e != nil {
		return e
	}
	if e = bindCNFTAuctionReview(b, p, c.r.Wallet.ChangeAddress, false); e != nil {
		return e
	}
	plan, e := cnftAuctionOutputPlan(p, c.protocol, c.r.Wallet.ChangeAddress)
	if e != nil {
		return e
	}
	c.cnftAuction = plan
	for unit, q := range p.Auction.Value {
		if unit != "" && q.Sign() > 0 && c.s.isFeeReceiptPolicy(unit[:56]) {
			return errors.New("CNFT auction cannot trade fee authorization receipt assets")
		}
	}
	t := c.tx.Ledger
	if len(t.ReferenceInputs()) != 0 || len(t.RequiredSigners()) != 1 || t.RequiredSigners()[0].String() != p.Actor {
		return errors.New("CNFT auction requires one ordinary actor signer and no reference inputs")
	}
	if e = c.requireSigner(p.Actor); e != nil {
		return e
	}
	for _, u := range c.inputs {
		if _, ok := sources[u.Ref]; ok {
			c.scriptInputs[u.Ref.String()] = true
			continue
		}
		k, e := paymentKey(u.Address, c.s.Network)
		if e != nil || !c.walletKeys[k] || u.DatumType == "inline" || u.DatumHash != "" || u.Datum != nil && u.Datum != "" || u.ReferenceScript != nil {
			return errors.New("CNFT auction funding requires ordinary connected-wallet inputs")
		}
	}
	for _, ref := range t.Collateral() {
		if _, ok := sources[cardano.Ref{TxHash: ref.Id().String(), Index: ref.Index()}]; ok {
			return errors.New("CNFT auction/bid source cannot be collateral")
		}
	}
	for _, out := range common.TransactionOutputsAndCollateralReturn(t) {
		if out.Datum() != nil || out.ScriptRef() != nil {
			return errors.New("CNFT V1 auction forbids inline datums and reference scripts")
		}
	}
	return c.cnftAuctionWitnesses()
}

func (c *check) cnftAuctionWitnesses() error {
	p := c.cnftAuction.Plan
	programs := map[string]bool{cardano.CNFTAuctionHash: true}
	if len(p.Spends) > 1 {
		programs[cardano.CNFTEscrowHash] = true
	}
	for _, m := range p.Mint {
		programs[m.Policy] = true
	}
	w := c.tx.Ledger.Witnesses()
	if len(w.NativeScripts()) != 0 || len(w.Bootstrap()) != 0 || len(w.PlutusV2Scripts()) != 0 || len(w.PlutusV3Scripts()) != 0 || len(common.PlutusV4ScriptsFromWitnessSet(w)) != 0 || len(w.PlutusV1Scripts()) != len(programs) {
		return errors.New("CNFT auction exact V1 program set changed")
	}
	seen := map[string]bool{}
	for _, program := range w.PlutusV1Scripts() {
		hash := program.Hash().String()
		if !programs[hash] || seen[hash] {
			return errors.New("CNFT auction includes an unrelated or duplicate program")
		}
		seen[hash] = true
	}
	datums := map[string]string{}
	for _, spend := range p.Spends {
		raw, ok := spend.Source.Datum.(string)
		if !ok {
			return errors.New("CNFT auction original datum bytes missing")
		}
		datums[spend.Source.DatumHash] = raw
	}
	for _, out := range p.Outputs {
		if out.DatumCBOR != "" {
			datums[out.DatumHash] = out.DatumCBOR
		}
	}
	if len(w.PlutusData()) != len(datums) {
		return errors.New("CNFT auction datum witness set changed")
	}
	seenDatums := map[string]bool{}
	for _, datum := range w.PlutusData() {
		raw, e := datum.MarshalCBOR()
		if e != nil {
			return e
		}
		hash := datum.Hash().String()
		if datums[hash] != hex.EncodeToString(raw) || seenDatums[hash] {
			return errors.New("CNFT auction original source or output datum witness changed")
		}
		seenDatums[hash] = true
	}
	return nil
}
func (c *check) settleCNFTAuction() error {
	bound := c.cnftAuction
	if bound == nil {
		return errors.New("CNFT auction context is missing")
	}
	if e := c.transactionService(big.NewInt(0)); e != nil {
		return e
	}
	for i, o := range bound.Outputs {
		index, e := c.matchForeignOutput(o)
		if e != nil {
			return e
		}
		if index != i {
			return errors.New("CNFT auction reviewed output order changed")
		}
	}
	expected := map[uint32]any{}
	inputs := script.SortInputs(c.tx.Ledger.Inputs())
	for i, in := range inputs {
		for _, spend := range bound.Plan.Spends {
			if ref(in) == spend.Source.Ref {
				expected[uint32(i)] = spend.Redeemer
			}
		}
	}
	if len(expected) != len(bound.Plan.Spends) {
		return errors.New("CNFT auction source set changed")
	}
	found := 0
	for key, r := range c.tx.Ledger.Witnesses().Redeemers().Iter() {
		if key.Tag != common.RedeemerTagSpend {
			continue
		}
		want, ok := expected[key.Index]
		if !ok {
			return errors.New("CNFT auction has an unrelated spending redeemer")
		}
		raw, e := r.Data.MarshalCBOR()
		if e != nil {
			return e
		}
		got, e := cardano.Datum(hex.EncodeToString(raw))
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(got, want) {
			wantRaw, _ := cardano.Encode(want)
			wantDecoded, _ := cardano.Datum(hex.EncodeToString(wantRaw))
			if !reflect.DeepEqual(got, wantDecoded) {
				return errors.New("CNFT auction source-specific redeemer differs")
			}
		}
		found++
	}
	if found != len(expected) {
		return errors.New("CNFT auction spending redeemers are missing")
	}
	return c.foreignConfirmation(bound.Payouts, false)
}
