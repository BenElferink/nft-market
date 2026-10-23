package transactions

import (
	"context"
	"errors"
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

type legacySettlementContext struct {
	Source  cardano.Ref
	Signer  string
	Receipt *cardano.LegacyFeeReceipt
}

// Receipt assets remain ordinary wallet value, but cannot become trade targets.
// Only keys pinned in approved release history can identify a receipt policy.
func (s Service) isFeeReceiptPolicy(policy string) bool {
	keys := registry.FeeAuthorizationKeys(s.Network)
	if s.Release != nil && s.Release.ServiceFeeVersion == "holder-v1" {
		keys = append(keys, s.Release.FeeAuthorizationKeyHash)
	}
	for _, key := range keys {
		p, err := cardano.LegacyFeeReceiptPolicy(key)
		if err == nil && p == strings.ToLower(policy) {
			return true
		}
	}
	return false
}

// Admission is derived from the resolved source and its authenticated datum.
// Client profile fields cannot select the signing or mint exception.
func (c *check) bindLegacySettlement(ctx context.Context) error {
	if escrowBatchOperands(c.r.Intent.Build) {
		return nil
	}
	if handled, err := c.bindLegacyJPGValue(ctx); handled {
		return err
	}
	if handled, err := c.bindJabLegacySettlement(ctx); handled {
		return err
	}
	b := c.r.Intent.Build
	if b == nil || (b.Action != "buy" && b.Action != "accept-offer") {
		return nil
	}
	var id cardano.Ref
	var venue, profile, address string
	if b.Action == "buy" {
		if len(b.Listings) != 1 {
			return nil
		}
		l := b.Listings[0]
		id, venue, profile, address = l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress
	} else {
		if b.Offer == nil || b.Listing != nil {
			return nil
		}
		o := b.Offer
		id, venue, profile, address = o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress
	}
	u, found := c.inputs[id.String()]
	if !found {
		return nil
	}
	p, err := cardano.MarketProfileForAddress(u.Address, c.s.Network)
	if err != nil || p.Language != "PlutusV1" {
		return nil
	}
	if p.ID != profile || p.Venue != venue || u.Address != address || !p.Allows(foreignAction(b.Action)) {
		return errors.New("legacy signing requires its verified live deployment and action")
	}
	if u.Datum == nil && u.DatumHash != "" {
		u.Datum, err = c.s.Provider.Datum(ctx, u.DatumHash)
		if err != nil {
			return err
		}
	}
	order, err := cardano.DecodeForeignOrder(u, c.s.Network)
	if err != nil || order.Legacy == nil {
		return errors.New("legacy signing requires its authenticated V1 order")
	}
	if b.Action == "buy" {
		if !cardano.CNFTProfile(p.ID) && p.ID != "jpg-legacy-buysell" && p.ID != "genesis-v1" && p.ID != "genesis-v2" && p.ID != "genesis-v3" && p.ID != "genesis-v4" && p.ID != "jpg-legacy-offers" && p.ID != "flipr-v1" && p.ID != "flipr-v2" {
			return errors.New("unverified legacy purchase")
		}
		if order.Kind != "ask" || c.s.Release.ServiceFeeVersion != "holder-v1" || c.s.Loyalty == nil {
			return errors.New("legacy purchases require private fee authorization and a verified ask")
		}
		key, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
		if err != nil {
			return err
		}
		receipt, err := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, u.Ref)
		if err != nil {
			return err
		}
		var companions []cardano.CNFTMint
		if c.cnftSettlement != nil {
			companions = c.cnftSettlement.Plan.Mint
		}
		if err = cardano.ValidateLegacyFeeReceiptWithMints(c.tx, receipt, companions); err != nil {
			return err
		}
		c.legacySettlement = &legacySettlementContext{Source: u.Ref, Signer: key, Receipt: receipt}
	} else {
		if (p.ID != "jpg-legacy-offers" && p.ID != "cnft-v3-direct") || order.Kind == "ask" {
			return errors.New("unverified legacy offer fill")
		}
		unit := b.AssetUnit
		if order.Kind == "asset" {
			unit = order.Policy + order.Name
		}
		key, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
		if order.CNFT == nil || b.SelectedReceives == nil {
			nft, err := c.walletNFT(unit)
			if err != nil {
				return err
			}
			key, err = paymentKey(nft.Address, c.s.Network)
			if err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
		c.legacySettlement = &legacySettlementContext{Source: u.Ref, Signer: key}
	}
	c.inputs[id.String()] = u
	return c.legacyContext(u, order)
}

// Full live plans bind the receipt to the buyer's NFT output. No new source
// value or service payment is hidden in the protocol token.
func planForeignForService(s Service, u cardano.UTxO, order *cardano.ForeignOrder, action, unit, wallet string, p provider.Protocol, selections ...[]cardano.MarketOrderPaymentSelection) (*foreignPlan, error) {
	if order.LegacyJPGValue != nil {
		return nil, errors.New("complete a55f Value requires its source-bound planner")
	}
	if order.VenueValue != nil && order.Profile.ID == "wayup-ask" && (action == "buy" || action == "unlist") {
		plan, err := makeVenueValuePlan(s, u, order, action, wallet, unit, p)
		if err != nil {
			return nil, err
		}
		return plan.plan, nil
	}
	if order.JPGV3Basket != nil {
		return planForeignJPGV3Basket(s, u, order, action, wallet, p)
	}
	if order.JPGGeneralValue != nil {
		var selected []cardano.MarketOrderPaymentSelection
		if len(selections) > 0 {
			selected = selections[0]
		}
		return planForeignJPGGeneral(s, u, order, action, wallet, p, selected)
	}
	if order.JPGValueAsk != nil {
		return planForeignJPGValueAsk(s, u, order, action, wallet, p)
	}
	if isFliprNativeOrder(order) {
		return planForeignFliprNativeForService(s, u, order, action, wallet, p)
	}
	plan, err := planForeign(u, order, action, unit, wallet, p)
	if err == nil && order.CNFT != nil && (action == "buy" || action == "accept-offer") {
		for _, pay := range order.CNFT.Plan.SourceTransfers {
			if pay.Key == order.CNFT.Plan.Actor && strings.Contains(pay.Label, "delivered to taker") {
				for u, q := range pay.Value {
					if len(u) >= 56 && q.Sign() > 0 && s.isFeeReceiptPolicy(u[:56]) {
						return nil, errors.New("CNFT cannot trade fee authorization receipt assets")
					}
				}
			}
		}
		if order.CNFT.Direct != nil {
			for _, pay := range order.CNFT.Direct.Payouts {
				for u, q := range pay.Value {
					if len(u) >= 56 && q.Sign() > 0 && s.isFeeReceiptPolicy(u[:56]) {
						return nil, errors.New("CNFT cannot price an order in fee authorization receipt assets")
					}
				}
			}
		}
	}
	if err != nil || order.Legacy == nil || action != "buy" {
		return plan, err
	}
	if s.Release.ServiceFeeVersion != "holder-v1" {
		return nil, errors.New("legacy purchases require the pinned private fee authorization release")
	}
	receipt, err := cardano.NewLegacyFeeReceipt(s.Release.FeeAuthorizationKeyHash, u.Ref)
	if err != nil {
		return nil, err
	}
	found := false
	for i := range plan.Outputs {
		out := &plan.Outputs[i]
		if out.Label != "ADA with your NFT" {
			continue
		}
		if found || out.Assets[receipt.Unit] != nil {
			return nil, errors.New("legacy receipt cannot reuse a delivered asset")
		}
		found = true
		out.Assets[receipt.Unit] = big.NewInt(1)
		out.Coins, err = outputMinimum(out.Address, out.Coins, out.Assets, nil, p.CoinsPerUtxoByte)
		if err != nil {
			return nil, err
		}
		plan.NFTDeposit.Set(out.Coins)
		plan.Terms.NFTDeposit = out.Coins.String()
	}
	if !found {
		return nil, errors.New("legacy purchase NFT and authorization receipt delivery is missing")
	}
	return plan, nil
}

func (c *check) serviceTag(out common.TransactionOutput) (string, int64, bool) {
	if c.jabLegacyServiceTag(out) {
		return "transaction-service", 5, true
	}
	if c.legacySettlement != nil && c.legacySettlement.Receipt != nil && out.Datum() == nil && out.DatumHash() != nil && out.DatumHash().String() == cardano.LegacyServiceTagHash() {
		return "transaction-service", 5, true
	}
	return tag(out)
}

func legacyBuyOutputs(u cardano.UTxO, order *cardano.ForeignOrder) ([]cardano.ForeignPayout, error) {
	if order.Legacy == nil || order.Legacy.Profile == "jpg-legacy-offers" {
		return order.Payouts, nil
	}
	p, err := cardano.PlanLegacyBuy(order.Legacy, u)
	if err != nil {
		return nil, err
	}
	return p.Payouts, nil
}
