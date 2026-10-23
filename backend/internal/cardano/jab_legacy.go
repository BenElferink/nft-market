package cardano

import (
	"errors"
	"math/big"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

const JabLegacyHash = "821b4bf7aaf48d3e641cd70355f86de9ff6bf1ef97950a8b1c97729c"
const JabLegacyTreasuryPayment = "a36eeaa996c81d85cdc324e4927bedd9c294e5d16d72c17ed82f2498"
const JabLegacyTreasuryStake = "ba83870041f1d0bf5dc4edae5c5da088fde62f97b538cfb779f8b4d5"

// The exact old V1 UPLC is distinct from JOB's newer V2 protocol. These pure
// helpers do not enable a catalog action or approve a finished transaction.
type JabLegacyDatum struct {
	LegacyMarketDatum
	SellerAddress, RoyaltyAddress string
}
type JabLegacyBuyPlan struct {
	*LegacyBuyPlan
	Order                                                               *JabLegacyDatum
	IncidentalAssets                                                    []Asset
	SellerPayoutLovelace                                                *big.Int
	CombinesSellerAndEscrow, RequiresUniquePayoutAddresses              bool
	ForbidsPubkeyOutputDatums, RequiresSourceNFT, RequiresBuyerDelivery bool
	ProgramAllowsAdditionalSigners                                      bool
}
type JabLegacyRecoveryPlan struct {
	*LegacyRecoveryPlan
	ForbidsPubkeyOutputDatums bool
}

func JabLegacyTreasuryAddress() string {
	a, _ := FromKeys(JabLegacyTreasuryPayment, JabLegacyTreasuryStake, "mainnet")
	return a
}
func jabLegacyTypedCredential(v any) bool {
	i, f, ok := Constr(v)
	if !ok || i > 1 || len(f) != 1 {
		return false
	}
	_, ok = f[0].([]byte)
	return ok
}
func jabLegacyTypedAddress(v any) bool {
	f, ok := legacyFields(v, 0, 2)
	if !ok || !jabLegacyTypedCredential(f[0]) {
		return false
	}
	if _, ok := legacyFields(f[1], 1, 0); ok {
		return true
	}
	some, ok := legacyFields(f[1], 0, 1)
	if !ok {
		return false
	}
	if h, ok := legacyFields(some[0], 0, 1); ok {
		return jabLegacyTypedCredential(h[0])
	}
	ptr, ok := legacyFields(some[0], 1, 3)
	if !ok {
		return false
	}
	for _, n := range ptr {
		if integer(n) == nil {
			return false
		}
	}
	return true
}

// Purchase-only subset with exact complete mainnet key payout addresses.
func ParseJabLegacyDatum(raw any, network string) (*JabLegacyDatum, error) {
	if network != "mainnet" {
		return nil, errors.New("JOB legacy is proven only on mainnet")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	f, ok := legacyFields(v, 0, 4)
	if !ok {
		return nil, errors.New("invalid JOB legacy datum arity")
	}
	seller, ok := jabParseAddress(f[0], true)
	asset, assetOK := legacyFields(f[2], 0, 2)
	price := legacyNumber(f[1], false)
	if !ok || !assetOK || price == nil {
		return nil, errors.New("unsupported JOB legacy purchase terms")
	}
	name, nameOK := legacyName(asset[1])
	policy := hexField(asset[0], 28)
	if !nameOK || policy == "" {
		return nil, errors.New("invalid JOB legacy datum asset")
	}
	sellerAddress, err := JabAddressBech32(seller, network)
	if err != nil {
		return nil, err
	}
	d := &JabLegacyDatum{LegacyMarketDatum: LegacyMarketDatum{Profile: "jab-legacy", Owner: seller.Payment.Hash, Sale: &LegacySale{Policy: policy, Name: name, Price: price, FeeKey: JabLegacyTreasuryPayment, FeeParameter: big.NewInt(200), RoyaltyParameter: new(big.Int)}}, SellerAddress: sellerAddress}
	if _, none := legacyFields(f[3], 1, 0); !none {
		some, ok := legacyFields(f[3], 0, 1)
		if !ok {
			return nil, errors.New("invalid JOB legacy royalty option")
		}
		r, ok := legacyFields(some[0], 0, 2)
		if !ok {
			return nil, errors.New("invalid JOB legacy royalty")
		}
		bps := legacyNumber(r[0], true)
		address, ok := jabParseAddress(r[1], true)
		if bps == nil || bps.Cmp(big.NewInt(10000)) > 0 || !ok {
			return nil, errors.New("unsupported JOB legacy royalty")
		}
		d.RoyaltyAddress, err = JabAddressBech32(address, network)
		if err != nil {
			return nil, err
		}
		d.Sale.RoyaltyKey, d.Sale.RoyaltyParameter = address.Payment.Hash, bps
	}
	return d, nil
}

// Cancellation ignores economic terms but still type-decodes their exact ABI.
// Ownership comes only from the authenticated datum seller payment key; actual
// source Value must be independently refunded, including nonstandard bundles.
func ParseJabLegacyRecoveryDatum(raw any, network string) (*LegacyMarketDatum, error) {
	if network != "mainnet" {
		return nil, errors.New("JOB legacy is proven only on mainnet")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	f, ok := legacyFields(v, 0, 4)
	if !ok || !jabLegacyTypedAddress(f[0]) || integer(f[1]) == nil {
		return nil, errors.New("invalid typed JOB legacy recovery datum")
	}
	address, _ := legacyFields(f[0], 0, 2)
	payment, ok := legacyFields(address[0], 0, 1)
	if !ok || hexField(payment[0], 28) == "" {
		return nil, errors.New("JOB legacy cancellation requires a seller payment key")
	}
	asset, ok := legacyFields(f[2], 0, 2)
	if !ok {
		return nil, errors.New("invalid JOB legacy asset class")
	}
	for _, part := range asset {
		if _, ok := part.([]byte); !ok {
			return nil, errors.New("invalid typed JOB legacy asset class")
		}
	}
	if _, none := legacyFields(f[3], 1, 0); !none {
		some, ok := legacyFields(f[3], 0, 1)
		if !ok {
			return nil, errors.New("invalid JOB legacy royalty option")
		}
		royalty, ok := legacyFields(some[0], 0, 2)
		if !ok || integer(royalty[0]) == nil || !jabLegacyTypedAddress(royalty[1]) {
			return nil, errors.New("invalid typed JOB legacy royalty")
		}
	}
	return &LegacyMarketDatum{Profile: "jab-legacy", Owner: hexField(payment[0], 28)}, nil
}
func JabLegacyRedeemer(action string) (any, error) {
	switch action {
	case "buy":
		return cbor.Tag{Number: 121, Content: []any{}}, nil
	case "cancel":
		return cbor.Tag{Number: 122, Content: []any{}}, nil
	default:
		return nil, errors.New("JOB legacy has no native offer branch")
	}
}
func jabLegacyOrdinaryAddress(raw string) (JabAddress, error) {
	a, err := JabAddressFromBech32(raw)
	if err != nil || a.Payment.Kind != "key" {
		return a, errors.New("JOB legacy requires a complete mainnet key payout address")
	}
	encoded, err := JabAddressBech32(a, "mainnet")
	if err != nil || encoded != raw {
		return a, errors.New("noncanonical JOB legacy payout address")
	}
	return a, nil
}
func jabLegacyCheckDatum(d *JabLegacyDatum) error {
	if d == nil || d.Sale == nil || d.Profile != "jab-legacy" {
		return errors.New("invalid JOB legacy purchase datum")
	}
	s := d.Sale
	validNumber := func(n *big.Int, zero bool) bool { return n != nil && n.IsUint64() && (zero || n.Sign() > 0) }
	if !validNumber(s.Price, false) || !validNumber(s.RoyaltyParameter, true) || s.RoyaltyParameter.Cmp(big.NewInt(10000)) > 0 || s.FeeKey != JabLegacyTreasuryPayment || s.FeeParameter == nil || s.FeeParameter.Cmp(big.NewInt(200)) != 0 || !Policy.MatchString(s.Policy) || s.Policy != strings.ToLower(s.Policy) || !Unit.MatchString(s.Policy+s.Name) || s.Name != strings.ToLower(s.Name) {
		return errors.New("invalid JOB legacy purchase parameters")
	}
	seller, err := jabLegacyOrdinaryAddress(d.SellerAddress)
	if err != nil || seller.Payment.Hash != d.Owner {
		return errors.New("JOB legacy seller address/owner mismatch")
	}
	if d.RoyaltyAddress == "" {
		if s.RoyaltyKey != "" || s.RoyaltyParameter.Sign() != 0 {
			return errors.New("JOB legacy royalty metadata mismatch")
		}
	} else {
		royalty, err := jabLegacyOrdinaryAddress(d.RoyaltyAddress)
		if err != nil || royalty.Payment.Hash != s.RoyaltyKey {
			return errors.New("JOB legacy full royalty address mismatch")
		}
	}
	return nil
}
func jabLegacyThreshold(n *big.Int) *big.Int {
	if n.Cmp(big.NewInt(1_000_000)) < 0 {
		return new(big.Int)
	}
	return n
}

func PlanJabLegacyBuy(d *JabLegacyDatum, u UTxO) (*JabLegacyBuyPlan, error) {
	if err := jabLegacyCheckDatum(d); err != nil {
		return nil, err
	}
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	s := d.Sale
	incidental := []Asset{}
	found := false
	for _, asset := range assets {
		if asset.Unit == s.Policy+s.Name {
			found = IsNFT(asset.Unit, asset.Quantity)
		} else {
			incidental = append(incidental, asset)
		}
	}
	if !found {
		return nil, errors.New("JOB legacy buy requires exactly its datum NFT")
	}
	programFee := jabLegacyThreshold(new(big.Int).Quo(new(big.Int).Mul(s.Price, big.NewInt(200)), big.NewInt(10000)))
	royalty := new(big.Int)
	if d.RoyaltyAddress != "" && d.RoyaltyAddress != d.SellerAddress {
		royalty = jabLegacyThreshold(new(big.Int).Quo(new(big.Int).Mul(s.Price, s.RoyaltyParameter), big.NewInt(10000)))
	}
	fee := new(big.Int).Set(programFee)
	if d.SellerAddress == JabLegacyTreasuryAddress() {
		fee = new(big.Int)
	}
	seller := new(big.Int).Sub(new(big.Int).Sub(s.Price, fee), royalty)
	sellerOutput := new(big.Int).Add(seller, coins)
	if seller.Sign() <= 0 || !sellerOutput.IsUint64() || !fee.IsUint64() || !royalty.IsUint64() {
		return nil, errors.New("JOB legacy proceeds must be supported positive ADA")
	}
	payouts := []ForeignPayout{{Address: d.SellerAddress, Lovelace: sellerOutput, Label: "Seller"}}
	pay := func(address string, amount *big.Int, label string) error {
		if amount.Sign() == 0 {
			return nil
		}
		for i := range payouts {
			if payouts[i].Address == address {
				payouts[i].Lovelace = new(big.Int).Add(payouts[i].Lovelace, amount)
				if !payouts[i].Lovelace.IsUint64() {
					return errors.New("JOB legacy payout overflow")
				}
				return nil
			}
		}
		payouts = append(payouts, ForeignPayout{Address: address, Lovelace: new(big.Int).Set(amount), Label: label})
		return nil
	}
	if err = pay(JabLegacyTreasuryAddress(), fee, "Venue fee"); err != nil {
		return nil, err
	}
	if d.RoyaltyAddress != "" {
		if err = pay(d.RoyaltyAddress, royalty, "Collection royalties"); err != nil {
			return nil, err
		}
	}
	redeemer, _ := JabLegacyRedeemer("buy")
	plan := &LegacyBuyPlan{Datum: &d.LegacyMarketDatum, NominalPrice: new(big.Int).Set(s.Price), Price: new(big.Int).Set(s.Price), ValidatorSellerMinimum: new(big.Int).Sub(new(big.Int).Sub(s.Price, programFee), royalty), SellerLovelace: seller, RoyaltyLovelace: royalty, VenueFeeLovelace: fee, DepositLovelace: coins, Payouts: payouts, Redeemer: redeemer, RequiresSingleSigner: true, AggroFeeSignerCompatible: false, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true}
	return &JabLegacyBuyPlan{LegacyBuyPlan: plan, Order: d, IncidentalAssets: incidental, SellerPayoutLovelace: new(big.Int).Set(sellerOutput), CombinesSellerAndEscrow: true, RequiresUniquePayoutAddresses: true, ForbidsPubkeyOutputDatums: true, RequiresSourceNFT: true, RequiresBuyerDelivery: true, ProgramAllowsAdditionalSigners: true}, nil
}
func jabLegacyAuthenticatedSource(u UTxO, network string) (any, error) {
	if network != "mainnet" || u.DatumType != "hash" || !Hash.MatchString(u.DatumHash) {
		return nil, errors.New("JOB legacy requires its exact mainnet hash-datum deployment")
	}
	a, err := Address(u.Address, network, false)
	if err != nil {
		return nil, err
	}
	hash, ok := a.PayloadPayload().(common.AddressPayloadScriptHash)
	if !ok || hash.Hash.String() != JabLegacyHash || a.String() != u.Address {
		return nil, errors.New("JOB legacy source payment script differs")
	}
	return AuthenticatedDatum(u)
}
func PlanJabLegacyPurchase(u UTxO, network string) (*JabLegacyBuyPlan, error) {
	value, err := jabLegacyAuthenticatedSource(u, network)
	if err != nil {
		return nil, err
	}
	d, err := ParseJabLegacyDatum(value, network)
	if err != nil {
		return nil, err
	}
	return PlanJabLegacyBuy(d, u)
}
func PlanJabLegacyRecovery(u UTxO, network, ownerAddress string) (*JabLegacyRecoveryPlan, error) {
	value, err := jabLegacyAuthenticatedSource(u, network)
	if err != nil {
		return nil, err
	}
	d, err := ParseJabLegacyRecoveryDatum(value, network)
	if err != nil {
		return nil, err
	}
	owner, err := Address(ownerAddress, network, true)
	if err != nil || owner.PaymentKeyHash().String() != d.Owner || owner.String() != ownerAddress {
		return nil, errors.New("wallet does not control JOB legacy seller payment key")
	}
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	redeemer, _ := JabLegacyRedeemer("cancel")
	return &JabLegacyRecoveryPlan{LegacyRecoveryPlan: &LegacyRecoveryPlan{Datum: d, RefundAddress: ownerAddress, InputLovelace: coins, InputAssets: assets, Redeemer: redeemer, RequiresOwnerInput: false, RequiresSingleSigner: true, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true, Migration: "two-step"}, ForbidsPubkeyOutputDatums: true}, nil
}
