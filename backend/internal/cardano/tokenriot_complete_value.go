package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// TokenRiotValueOrder describes the complete original Swappable/Offering Value.
// A representative native unit carries no NFT-supply or price authority.
type TokenRiotValueOrder struct {
	Manifest MarketOrderManifest
	Datum    *TokenRiotDatum
}
type TokenRiotCompletePlan struct {
	*TokenRiotPlan
	Manifest       MarketOrderManifest
	TargetManifest *MarketOrderManifest
	PriceAssets    []Asset
}

// AuthenticateTokenRiotCompleteOrder separates typed source authentication from
// the commercial price range. C0/C8/C7 do not read pAmt; its original signed
// integer remains in the retained datum and cannot authorize a C6 purchase.
func AuthenticateTokenRiotCompleteOrder(source UTxO, network string) (*TokenRiotAuthenticatedOrder, error) {
	v, raw, hash, err := tokenRiotAuthenticateInput(source, TokenRiotMarketHash, network)
	if err != nil {
		return nil, err
	}
	d, err := ParseTokenRiotDatum(v, network)
	if err == nil {
		return &TokenRiotAuthenticatedOrder{Input: source, Datum: d, DatumCBOR: raw, DatumHash: hash}, nil
	}
	f, ok := tokenRiotFields(v, 0, 4)
	if !ok {
		offering, e := tokenRiotTypedOffering(v)
		if e != nil {
			return nil, err
		}
		return &TokenRiotAuthenticatedOrder{Input: source, Datum: offering, DatumCBOR: raw, DatumHash: hash}, nil
	}
	owner, ownerOK := tokenRiotPayTo(f[0])
	payment, paymentOK := tokenRiotFields(f[1], 0, 4)
	time, timeOK := tokenRiotTime(f[2])
	royalty, royaltyOK := tokenRiotFields(f[3], 0, 2)
	if !ownerOK || !paymentOK || !timeOK || !royaltyOK {
		return nil, err
	}
	// The ignored records remain typed and bounded, not ledger-domain prices or
	// payout addresses. Their exact original bytes are retained above.
	typedBytes := func(v any) ([]byte, bool) { b, ok := v.([]byte); return b, ok && len(b) <= 4096 }
	typedInteger := func(v any) *big.Int {
		n := integer(v)
		if n == nil || n.BitLen() > 256 {
			return nil
		}
		return n
	}
	policy, policyOK := typedBytes(payment[0])
	name, nameOK := typedBytes(payment[1])
	amount, anyToken := typedInteger(payment[2]), typedInteger(payment[3])
	if !policyOK || !nameOK || amount == nil || anyToken == nil {
		return nil, err
	}
	recipients, recipientsOK := royalty[0].([]any)
	amounts, amountsOK := royalty[1].([]any)
	if !recipientsOK || !amountsOK || len(recipients) > 32 || len(amounts) > 32 {
		return nil, err
	}
	for _, rawRecipient := range recipients {
		recipient, valid := tokenRiotFields(rawRecipient, 0, 2)
		if !valid {
			return nil, err
		}
		if _, valid = typedBytes(recipient[0]); !valid {
			return nil, err
		}
		if _, valid = typedBytes(recipient[1]); !valid {
			return nil, err
		}
	}
	for _, coins := range amounts {
		if typedInteger(coins) == nil {
			return nil, err
		}
	}
	d = &TokenRiotDatum{RecoveryTerms: true, Kind: "ask", Owner: owner, Payment: TokenRiotPayment{PolicyID: hex.EncodeToString(policy), AssetName: hex.EncodeToString(name), Amount: amount, AnyToken: anyToken}, Time: time}
	return &TokenRiotAuthenticatedOrder{Input: source, Datum: d, DatumCBOR: raw, DatumHash: hash}, nil
}

func tokenRiotCommercialPrice(d *TokenRiotDatum) bool {
	return d != nil && !d.RecoveryTerms && d.Kind == "ask" && d.Payment.Amount != nil && d.Payment.Amount.IsUint64() && d.Payment.Amount.Sign() > 0 && (d.Payment.PolicyID != "" || d.Payment.AssetName == "" && d.Payment.AnyToken.Sign() == 0)
}

func ParseTokenRiotValueOrder(source UTxO, target *UTxO, network string) (*TokenRiotValueOrder, error) {
	if source.ReferenceScript != nil {
		return nil, errors.New("Token Riot complete source must not carry a reference script")
	}
	auth, err := AuthenticateTokenRiotCompleteOrder(source, network)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	owner, err := TokenRiotPayToAddress(d.Owner, network)
	if err != nil {
		return nil, err
	}
	m := MarketOrderManifest{Network: network, Profile: "tokenriot-market", MakerAuthority: d.Owner.Payment, RefundAddress: owner, Offered: append([]Asset{}, source.Assets...), Obligations: []MarketOrderObligation{}}
	sort.Slice(m.Offered, func(i, j int) bool { return m.Offered[i].Unit < m.Offered[j].Unit })
	if d.Kind == "ask" {

		if tokenRiotCommercialPrice(d) {
			row := MarketOrderObligation{Address: owner, Exact: MarketOrderValue{Lovelace: "0"}}
			if d.Payment.PolicyID == "" {
				if err := tokenRiotOrdinaryADA(d.Payment, true); err != nil {
					return nil, err
				}
				row.Exact.Lovelace = d.Payment.Amount.String()
			} else if d.Payment.AnyToken.Sign() == 0 {
				row.Exact.Assets = []Asset{{Unit: d.Payment.PolicyID + d.Payment.AssetName, Quantity: d.Payment.Amount.String()}}
			} else {
				row.Wildcards = []MarketOrderWildcard{{PolicyID: d.Payment.PolicyID, Quantity: d.Payment.Amount.String()}}
			}
			m.Obligations = append(m.Obligations, row)
		}

		for _, royalty := range d.Royalties {
			address, err := TokenRiotPayToAddress(royalty.Recipient, network)
			if err != nil {
				return nil, err
			}
			m.Obligations = append(m.Obligations, MarketOrderObligation{PayoutIndex: uint32(len(m.Obligations)), Address: address, Exact: MarketOrderValue{Lovelace: royalty.Lovelace.String()}})
		}
	} else if d.Kind == "offer" {
		if target != nil {
			ask, err := AuthenticateTokenRiotCompleteOrder(*target, network)
			if err != nil || ask.Datum.Kind != "ask" || d.Target == nil || target.Ref != *d.Target || source.Address != target.Address {
				return nil, errors.New("Token Riot Value offer requires its exact authenticated Swappable target")
			}
			m.Obligations = []MarketOrderObligation{{Address: owner, Exact: MarketOrderValue{Lovelace: target.Lovelace, Assets: append([]Asset{}, target.Assets...)}}}
			sort.Slice(m.Obligations[0].Exact.Assets, func(i, j int) bool {
				return m.Obligations[0].Exact.Assets[i].Unit < m.Obligations[0].Exact.Assets[j].Unit
			})
		}
	} else {
		return nil, errors.New("Token Riot Value source has no admitted branch")
	}
	m, err = NewMarketOrderManifest(source, m)
	if err != nil {
		return nil, err
	}
	// Optional empty asset lists are omitted on the JSON wire. Retain that
	// canonical shape so independently reconstructed private plans also survive
	// the browser round trip without changing any source Value or obligations.
	if len(m.Source.Value.Assets) == 0 {
		m.Source.Value.Assets = nil
	}
	for i := range m.Obligations {
		if len(m.Obligations[i].Exact.Assets) == 0 {
			m.Obligations[i].Exact.Assets = nil
		}
	}
	return &TokenRiotValueOrder{Manifest: m, Datum: d}, nil
}

func ForeignTokenRiotValueOrder(source UTxO, target *UTxO, network string) (*ForeignOrder, error) {
	v, err := ParseTokenRiotValueOrder(source, target, network)
	if err != nil {
		return nil, err
	}
	profile, err := MarketProfileForAddress(source.Address, network)
	if err != nil {
		return nil, err
	}
	d := v.Datum
	price := new(big.Int)
	kind := "ask"
	members := v.Manifest.Offered
	if d.Kind == "offer" {
		kind = "asset"
		price.Set(source.Quantity("lovelace"))
		if target != nil {
			members = target.Assets
			if len(members) == 0 && len(source.Assets) > 0 {
				members = source.Assets
			}
		}
	} else if tokenRiotCommercialPrice(d) && d.Payment.PolicyID == "" {
		price.Set(d.Payment.Amount)
	}
	o := &ForeignOrder{RecoveryOnly: d.Kind == "ask" && !tokenRiotCommercialPrice(d), TokenRiotValue: v, TokenRiot: d, Profile: profile, Owner: d.Owner.Payment, Seller: v.Manifest.RefundAddress, Kind: kind, Price: price, Deposit: source.Quantity("lovelace"), Escrow: source.Quantity("lovelace"), Payouts: []ForeignPayout{}}
	if len(members) > 0 {
		a := append([]Asset{}, members...)
		sort.Slice(a, func(i, j int) bool { return a[i].Unit < a[j].Unit })
		o.Policy, o.Name = a[0].Unit[:56], a[0].Unit[56:]
	}
	if kind == "ask" {
		o.Payouts = append(o.Payouts, ForeignPayout{Address: o.Seller, Lovelace: new(big.Int).Set(price), Label: "Seller"})
		for _, r := range d.Royalties {
			address, _ := TokenRiotPayToAddress(r.Recipient, network)
			o.Payouts = append(o.Payouts, ForeignPayout{Address: address, Lovelace: new(big.Int).Set(r.Lovelace), Label: "Collection royalties"})
		}
	}
	return o, nil
}

// A raw Value source is partitioned without moving its original ADA into price.
func tokenRiotCompleteAllocation(v *TokenRiotValueOrder, address string, role MarketOrderAllocationRole) (MarketOrderManifest, error) {
	m := v.Manifest
	if role == MarketOrderMaker {
		m.Offered = []Asset{}
	}
	m.SourceAllocations = []MarketOrderSourceAllocation{{Role: role, Address: address, Value: MarketOrderValue{Lovelace: m.Source.Value.Lovelace, Assets: append([]Asset(nil), m.Source.Value.Assets...)}}}
	return m, ValidateMarketOrderManifest(m)
}

func PlanTokenRiotCompleteBuy(source, configuration UTxO, buyerAddress, selectedUnit string, validity *TokenRiotValidity, network string) (*TokenRiotCompletePlan, error) {
	v, err := ParseTokenRiotValueOrder(source, nil, network)
	if err != nil {
		return nil, err
	}
	cfg, err := AuthenticateTokenRiotConfig(configuration, network)
	if err != nil {
		return nil, err
	}
	d := v.Datum
	buyer, err := TokenRiotPayToFromAddress(buyerAddress)
	if err != nil || buyer.Payment == d.Owner.Payment || !tokenRiotCommercialPrice(d) {
		return nil, errors.New("Token Riot Value buy requires a distinct buyer")
	}
	if validity != nil {
		if err = tokenRiotOutside(d, *validity); err != nil {
			return nil, err
		}
	}
	escrow := source.Quantity("lovelace")
	price := new(big.Int)
	fee := new(big.Int).Set(cfg.Config.ServiceFee)
	royalty := new(big.Int)
	assets := []Asset{}
	token := ""
	if d.Payment.PolicyID == "" {
		if selectedUnit != "" {
			return nil, errors.New("ADA price selects no native token")
		}
		price.Set(d.Payment.Amount)
		fee = tokenRiotService(cfg.Config, price)
	} else {
		unit := d.Payment.PolicyID + d.Payment.AssetName
		if d.Payment.AnyToken.Sign() != 0 {
			unit = selectedUnit
		}
		if !Unit.MatchString(unit) || unit[:56] != d.Payment.PolicyID || d.Payment.AnyToken.Sign() == 0 && selectedUnit != "" && selectedUnit != unit {
			return nil, errors.New("select one complete Token Riot payment unit")
		}
		if _, err = tokenRiotBytesMustLower(unit); err != nil {
			return nil, err
		}
		token = unit[56:]
		assets = []Asset{{Unit: unit, Quantity: d.Payment.Amount.String()}}
	}
	outputs := []TokenRiotOutput{tokenRiotOutput(d.Owner, price, assets, "Seller", d.Payment.PolicyID == ""), tokenRiotOutput(buyer, escrow, append([]Asset{}, source.Assets...), "NFT delivery", false), tokenRiotOutput(cfg.Config.Cashier, fee, nil, "Venue fee", false)}
	for _, r := range d.Royalties {
		royalty.Add(royalty, r.Lovelace)
		outputs = append(outputs, tokenRiotOutput(r.Recipient, r.Lovelace, nil, "Collection royalties", false))
	}
	// Totals may span several physical Word64 outputs; each individual output is
	// validated independently. A summed economic amount is not a ledger Value.
	for _, out := range outputs {
		if !out.Lovelace.IsUint64() {
			return nil, errors.New("Token Riot output ADA exceeds its physical ledger bound")
		}
	}
	redeemer, err := TokenRiotBuyRedeemer(buyer, token)
	if err != nil {
		return nil, err
	}
	manifest, err := tokenRiotCompleteAllocation(v, tokenRiotAddress(buyer), MarketOrderTaker)
	if err != nil {
		return nil, err
	}
	plan := &TokenRiotPlan{Kind: "buy", RequiredSigner: buyer.Payment, Outputs: outputs, Spends: []TokenRiotSpend{{Ref: source.Ref, Redeemer: redeemer}}, ConfigurationRef: &configuration.Ref, Price: price, RoyaltyLovelace: royalty, VenueFeeLovelace: fee, EscrowLovelace: escrow}
	return &TokenRiotCompletePlan{TokenRiotPlan: plan, Manifest: manifest, PriceAssets: assets}, nil
}
func tokenRiotAddress(p TokenRiotPayTo) string { a, _ := TokenRiotPayToAddress(p, "mainnet"); return a }

func PlanTokenRiotCompleteRemove(source UTxO, configuration *UTxO, wallet string, validity TokenRiotValidity, network string) (*TokenRiotCompletePlan, error) {
	v, err := ParseTokenRiotValueOrder(source, nil, network)
	if err != nil {
		return nil, err
	}
	actor, err := TokenRiotPayToFromAddress(wallet)
	if err != nil || actor.Payment != v.Datum.Owner.Payment {
		return nil, errors.New("Token Riot Value removal requires its owner")
	}
	d := v.Datum
	kind := "cancelOffer"
	redeemer := TokenRiotRemoveRedeemer()
	fee := new(big.Int)
	outputs := []TokenRiotOutput{tokenRiotOutput(d.Owner, source.Quantity("lovelace"), append([]Asset{}, source.Assets...), "Order returned", false)}
	var configRef *Ref
	if d.Kind == "ask" {
		kind = "unlist"
		outside, err := TokenRiotOutsideTimeLock(*d.Time, validity)
		if err != nil {
			return nil, err
		}
		if !outside {
			if configuration == nil {
				return nil, errors.New("locked Token Riot Value exit requires its current configuration")
			}
			cfg, err := AuthenticateTokenRiotConfig(*configuration, network)
			if err != nil {
				return nil, err
			}
			fee.Set(cfg.Config.CancellationFee)
			outputs = append(outputs, tokenRiotOutput(cfg.Config.Cashier, fee, nil, "Venue fee", false))
			redeemer = TokenRiotCancelTimeLockRedeemer()
			configRef = &configuration.Ref
		}
	}
	manifest, err := tokenRiotCompleteAllocation(v, v.Manifest.RefundAddress, MarketOrderMaker)
	if err != nil {
		return nil, err
	}
	return &TokenRiotCompletePlan{TokenRiotPlan: &TokenRiotPlan{Kind: kind, RequiredSigner: actor.Payment, Outputs: outputs, Spends: []TokenRiotSpend{{Ref: source.Ref, Redeemer: redeemer}}, ConfigurationRef: configRef, Price: new(big.Int), RoyaltyLovelace: new(big.Int), VenueFeeLovelace: fee, EscrowLovelace: source.Quantity("lovelace")}, Manifest: manifest}, nil
}

func PlanTokenRiotCompleteOffer(ask, offer, configuration UTxO, wallet string, validity *TokenRiotValidity, network string) (*TokenRiotCompletePlan, error) {
	a, err := ParseTokenRiotValueOrder(ask, nil, network)
	if err != nil {
		return nil, err
	}
	b, err := ParseTokenRiotValueOrder(offer, &ask, network)
	if err != nil {
		return nil, err
	}
	cfg, err := AuthenticateTokenRiotConfig(configuration, network)
	if err != nil {
		return nil, err
	}
	d, bid := a.Datum, b.Datum
	actor, err := TokenRiotPayToFromAddress(wallet)
	if err != nil || d.Kind != "ask" || bid.Kind != "offer" || bid.Flag.Sign() == 0 || ask.Ref == offer.Ref || actor.Payment != d.Owner.Payment || actor.Payment == bid.Owner.Payment {
		return nil, errors.New("Token Riot Value fill requires the distinct bound ask owner and wallet exit")
	}
	if validity != nil {
		if err = tokenRiotOutside(d, *validity); err != nil {
			return nil, err
		}
	}
	redeemer, err := TokenRiotAcceptOfferRedeemer(offer.Ref)
	if err != nil {
		return nil, err
	}
	offerManifest, err := tokenRiotCompleteAllocation(b, a.Manifest.RefundAddress, MarketOrderTaker)
	if err != nil {
		return nil, err
	}
	askManifest, err := tokenRiotCompleteAllocation(a, b.Manifest.RefundAddress, MarketOrderTaker)
	if err != nil {
		return nil, err
	}
	price, escrow := offer.Quantity("lovelace"), ask.Quantity("lovelace")
	fee := new(big.Int).Set(cfg.Config.ServiceFee)
	plan := &TokenRiotPlan{Kind: "acceptOffer", RequiredSigner: actor.Payment, Outputs: []TokenRiotOutput{tokenRiotOutput(d.Owner, price, append([]Asset{}, offer.Assets...), "Seller", false), tokenRiotOutput(bid.Owner, escrow, append([]Asset{}, ask.Assets...), "NFT delivery", false), tokenRiotOutput(cfg.Config.Cashier, fee, nil, "Venue fee", false)}, Spends: []TokenRiotSpend{{Ref: ask.Ref, Redeemer: redeemer}, {Ref: offer.Ref, Redeemer: TokenRiotCompleteOfferRedeemer()}}, ConfigurationRef: &configuration.Ref, Price: price, RoyaltyLovelace: new(big.Int), VenueFeeLovelace: fee, EscrowLovelace: new(big.Int).Add(escrow, price)}
	return &TokenRiotCompletePlan{TokenRiotPlan: plan, Manifest: offerManifest, TargetManifest: &askManifest, PriceAssets: append([]Asset{}, offerManifest.Offered...)}, nil
}

func TokenRiotValueMarketDocuments(source UTxO, target *UTxO, network string) (store.Document, store.Document, error) {
	o, err := ForeignTokenRiotValueOrder(source, target, network)
	if err != nil {
		return nil, nil, err
	}
	v, d := o.TokenRiotValue, o.TokenRiot
	common := store.Document{"venue": "tokenriot", "chain": "cardano", "utxo": source.Ref, "marketProfile": "tokenriot-market", "marketAddress": source.Address, "marketOwnerKey": o.Owner, "marketOrder": v.Manifest, "priceScope": "order", "marketTerms": o.Terms()}
	if d.Kind == "ask" {
		if len(v.Manifest.Offered) == 0 {
			return nil, nil, nil // Retained protocol peer; no fabricated merchandise listing.
		}
		common["recoveryOnly"] = o.RecoveryOnly
		unit := o.Policy + o.Name
		common["id"], common["seller"], common["priceLovelace"], common["collectionPolicyId"] = "tokenriot:"+source.Ref.String(), o.Seller, o.Price.String(), o.Policy
		common["asset"] = store.Document{"unit": unit, "policyId": o.Policy, "assetName": o.Name, "quantity": source.Quantity(unit).String()}
		common["name"], common["image"] = DisplayName(o.Name, unit[len(unit)-16:]), ""
		if native := TokenRiotNativePrice(d); native != nil {
			common["nativePrice"] = native
			if !native.AnyToken {
				common["priceAssets"] = []Asset{{Unit: native.PolicyID + native.Name, Quantity: native.Quantity}}
			}
		}
		return common, nil, nil
	}
	if target == nil || o.Policy == "" {
		return nil, nil, errors.New("Token Riot Value offer projection requires its authenticated original target")
	}
	common["id"], common["kind"], common["policyId"], common["assetName"], common["amountLovelace"], common["offeror"], common["targetListing"] = "tokenriot-offer:"+source.Ref.String(), "asset", o.Policy, o.Name, source.Lovelace, o.Seller, d.Target
	if len(source.Assets) > 0 {
		common["amountAssets"] = append([]Asset{}, source.Assets...)
	}
	common["recoveryOnly"] = d.Flag.Sign() == 0 || target.SpentSlot > 0
	if len(target.Assets) == 0 && len(source.Assets) > 0 {
		peer, err := ParseTokenRiotValueOrder(*target, nil, network)
		if err != nil {
			return nil, nil, err
		}
		common["targetSourceOrder"] = peer.Manifest
	}
	return nil, common, nil
}
