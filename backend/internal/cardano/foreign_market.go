package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

const JPGV2ScriptHash = "9068a7a3f008803edac87af1619860f2cdcde40c26987325ace138ad"
const JPGV3ScriptHash = "c727443d77df6cff95dca383994f4c3024d03ff56b02ecc22b0f3f65"
const JPGMarketplaceAddress = "addr1xxzvcf02fs5e282qk3pmjkau2emtcsj5wrukxak3np90n2evjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8eksg6pw3p"
const JPGMarketplaceScriptHash = "84cc25ea4c29951d40b443b95bbc5676bc425470f96376d1984af9ab"

// ExpectedPolicy is JPG v2's (wildcard quantity, exact token quantities), not a
// ledger Value. Exact requests consume value before a wildcard can use it.
type ExpectedPolicy struct {
	Wildcard *big.Int
	Tokens   map[string]*big.Int
}
type ExpectedValue map[string]ExpectedPolicy
type ForeignPayout struct {
	Address  string
	Lovelace *big.Int
	Label    string
	Expected ExpectedValue
}
type ForeignOrder struct {
	LegacyNamedValue                  *MarketOrderManifest
	LegacyJPGValue                    *LegacyJPGValueOrder
	JPGValueOffer                     *JPGValueOffer
	VenueValue                        *VenueValueOrder
	JPGV3Basket                       *JPGV3Basket
	JPGGeneralValue                   *JPGGeneralValue
	JPGValueAsk                       *JPGValueAsk
	FliprNative                       *FliprNativeDatum
	RecoveryOnly                      bool
	RecoveryAddress                   string
	CNFT                              *CNFTOrder
	TokenRiot                         *TokenRiotDatum
	TokenRiotValue                    *TokenRiotValueOrder
	TokenRiotPlan                     *TokenRiotPlan
	Wayup                             *WayupDatum
	Legacy                            *LegacyMarketDatum
	JabBuy                            *JabInstantBuyDatum
	JabOffer                          *JabOfferDatum
	JabPlan                           *JabSettlementPlan
	Profile                           registry.MarketProfile
	Owner, Seller, Kind, Policy, Name string
	Price, Deposit, Escrow            *big.Int
	Payouts                           []ForeignPayout
}

func MarketProfileForAddress(address, network string) (registry.MarketProfile, error) {
	a, err := Address(address, network, false)
	if err != nil {
		return registry.MarketProfile{}, err
	}
	p, ok := a.PayloadPayload().(common.AddressPayloadScriptHash)
	if !ok {
		return registry.MarketProfile{}, errors.New("market address requires a script payment credential")
	}
	profile, ok := registry.MarketProfileByHash(network, p.Hash.String())
	if !ok {
		return profile, errors.New("unrecognized market script deployment")
	}
	return profile, nil
}

// AuthenticatedDatum retains the original CBOR. Re-encoding ledger data before
// checking its hash could authenticate different wire bytes.
func AuthenticatedDatum(u UTxO) (any, error) {
	if u.Datum == nil {
		return nil, errors.New("market datum is unavailable")
	}
	if u.DatumType == "hash" || u.DatumHash != "" {
		raw, ok := u.Datum.(string)
		if !ok {
			return nil, errors.New("hashed market datum requires raw CBOR")
		}
		bytes, err := Bytes(raw)
		if err != nil {
			return nil, err
		}
		sum := blake2b.Sum256(bytes)
		if !Hash.MatchString(u.DatumHash) || !strings.EqualFold(hex.EncodeToString(sum[:]), u.DatumHash) {
			return nil, errors.New("market datum hash mismatch")
		}
	}
	return Datum(u.Datum)
}

func credential(v any) ([]byte, bool, error) {
	i, f, ok := Constr(v)
	if !ok || i > 1 || len(f) != 1 {
		return nil, false, errors.New("invalid Plutus credential")
	}
	key, ok := f[0].([]byte)
	if !ok || len(key) != 28 {
		return nil, false, errors.New("invalid Plutus credential hash")
	}
	return key, i == 1, nil
}
func pointerNumber(n uint64) []byte {
	bytes := []byte{byte(n & 127)}
	for n >>= 7; n > 0; n >>= 7 {
		bytes = append([]byte{byte(n&127) | 128}, bytes...)
	}
	return bytes
}

// DecodePlutusMarketAddress preserves payment and staking credential kinds,
// including pointer addresses. Payout recipients are full ledger addresses.
func DecodePlutusMarketAddress(v any, network string) (string, error) {
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 2 {
		return "", errors.New("invalid Plutus payout address")
	}
	payment, script, err := credential(f[0])
	if err != nil {
		return "", err
	}
	kind := uint8(common.AddressTypeKeyNone)
	if script {
		kind = common.AddressTypeScriptNone
	}
	option, stakeFields, ok := Constr(f[1])
	if !ok {
		return "", errors.New("invalid Plutus stake option")
	}
	var stake []byte
	if option == 0 && len(stakeFields) == 1 {
		form, fields, ok := Constr(stakeFields[0])
		if !ok {
			return "", errors.New("invalid Plutus staking credential")
		}
		if form == 0 && len(fields) == 1 {
			var stakeScript bool
			stake, stakeScript, err = credential(fields[0])
			if err != nil {
				return "", err
			}
			kind = common.AddressTypeKeyKey
			if script {
				kind = common.AddressTypeScriptKey
			}
			if stakeScript {
				kind += 2
			}
		} else if form == 1 && len(fields) == 3 {
			kind = common.AddressTypeKeyPointer
			if script {
				kind = common.AddressTypeScriptPointer
			}
			for _, field := range fields {
				n := integer(field)
				if n == nil || !n.IsUint64() {
					return "", errors.New("invalid Plutus stake pointer")
				}
				stake = append(stake, pointerNumber(n.Uint64())...)
			}
		} else {
			return "", errors.New("invalid Plutus staking form")
		}
	} else if option != 1 || len(stakeFields) != 0 {
		return "", errors.New("invalid Plutus stake option")
	}
	address, err := common.NewAddressFromParts(kind, NetworkID(network), payment, stake)
	return address.String(), err
}

func dataMap(v any) (map[any]any, bool) { m, ok := v.(map[any]any); return m, ok }
func bytesKey(v any) ([]byte, bool) {
	switch key := v.(type) {
	case []byte:
		return key, true
	case cbor.ByteString:
		return []byte(key), true
	}
	return nil, false
}
func DecodeJPGExpectedValue(v any) (ExpectedValue, error) {
	return decodeJPGExpectedValue(v, new(big.Int).SetUint64(^uint64(0)))
}

func decodeJPGExpectedValue(v any, maximum *big.Int) (ExpectedValue, error) {
	m, ok := dataMap(v)
	if !ok || len(m) == 0 {
		return nil, errors.New("invalid JPG expected value")
	}
	result := ExpectedValue{}
	for policyRaw, tuple := range m {
		policy, ok := bytesKey(policyRaw)
		if !ok || (len(policy) != 0 && len(policy) != 28) {
			return nil, errors.New("invalid JPG expected policy")
		}
		i, f, ok := Constr(tuple)
		if !ok || i != 0 || len(f) != 2 {
			return nil, errors.New("invalid JPG expected policy tuple")
		}
		wildcard := integer(f[0])
		tokens, ok := dataMap(f[1])
		if wildcard == nil || wildcard.Sign() < 0 || wildcard.Cmp(maximum) > 0 || !ok {
			return nil, errors.New("invalid JPG wildcard or token map")
		}
		expected := ExpectedPolicy{Wildcard: wildcard, Tokens: map[string]*big.Int{}}
		for nameRaw, quantity := range tokens {
			name, ok := bytesKey(nameRaw)
			n := integer(quantity)
			if !ok || len(name) > 32 || n == nil || n.Sign() <= 0 || n.Cmp(maximum) > 0 || (len(policy) == 0 && len(name) != 0) {
				return nil, errors.New("invalid JPG exact quantity")
			}
			expected.Tokens[hex.EncodeToString(name)] = n
		}
		if len(policy) == 0 && (wildcard.Sign() != 0 || len(expected.Tokens) != 1) {
			return nil, errors.New("ADA cannot be a JPG wildcard")
		}
		if len(expected.Tokens) == 0 && wildcard.Sign() == 0 {
			return nil, errors.New("empty JPG expected policy")
		}
		result[hex.EncodeToString(policy)] = expected
	}
	return result, nil
}

func (value ExpectedValue) Covers(coins *big.Int, assets []Asset) bool {
	actual := map[string]map[string]*big.Int{"": {"": new(big.Int).Set(coins)}}
	for _, asset := range assets {
		if !Unit.MatchString(asset.Unit) || !Decimal.MatchString(asset.Quantity) {
			return false
		}
		q, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !ok || q.Sign() <= 0 {
			return false
		}
		p, n := asset.Unit[:56], asset.Unit[56:]
		if actual[p] == nil {
			actual[p] = map[string]*big.Int{}
		}
		if actual[p][n] != nil {
			return false
		}
		actual[p][n] = q
	}
	for policy, expected := range value {
		remaining := map[string]*big.Int{}
		for name, n := range actual[policy] {
			remaining[name] = new(big.Int).Set(n)
		}
		for name, needed := range expected.Tokens {
			n := remaining[name]
			if n == nil || n.Cmp(needed) < 0 {
				return false
			}
			n.Sub(n, needed)
		}
		sum := new(big.Int)
		for _, n := range remaining {
			sum.Add(sum, n)
		}
		if sum.Cmp(expected.Wildcard) < 0 {
			return false
		}
	}
	return true
}
func expectedADA(v ExpectedValue) *big.Int {
	if p, ok := v[""]; ok && p.Tokens[""] != nil {
		return new(big.Int).Set(p.Tokens[""])
	}
	return new(big.Int)
}
func payoutLabel(address, owner, network string) string {
	if address == JPGMarketplaceAddress {
		return "Venue fee"
	}
	a, err := Address(address, network, false)
	if err == nil {
		if p, ok := a.PayloadPayload().(common.AddressPayloadKeyHash); ok && p.Hash.String() == owner {
			return "Seller"
		}
	}
	return "Collection royalties"
}

func oneMarketNFT(u UTxO) (Asset, error) {
	if len(u.Assets) != 1 || !IsNFT(u.Assets[0].Unit, u.Assets[0].Quantity) {
		return Asset{}, errors.New("market order requires exactly one NFT; bundles and token swaps are unavailable")
	}
	return u.Assets[0], nil
}
func parseJPGV3(u UTxO, network string) (*ForeignOrder, error) {
	v, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 2 {
		return nil, errors.New("invalid JPG v3 ask datum")
	}
	owner := hexField(f[1], 28)
	rows, ok := f[0].([]any)
	if owner == "" || !ok || len(rows) < 1 || len(rows) > 20 {
		return nil, errors.New("invalid JPG v3 owner or payouts")
	}
	asset, err := oneMarketNFT(u)
	if err != nil {
		return nil, err
	}
	order := &ForeignOrder{Owner: owner, Kind: "ask", Policy: asset.Unit[:56], Name: asset.Unit[56:], Price: new(big.Int), Deposit: u.Quantity("lovelace")}
	order.Seller, _ = FromKeys(owner, "", network)
	for _, row := range rows {
		i, fields, ok := Constr(row)
		if !ok || i != 0 || len(fields) != 2 {
			return nil, errors.New("invalid JPG v3 payout")
		}
		address, err := DecodePlutusMarketAddress(fields[0], network)
		n := integer(fields[1])
		if err != nil || n == nil || n.Sign() <= 0 || !n.IsUint64() {
			return nil, errors.New("invalid JPG v3 payout fields")
		}
		label := payoutLabel(address, owner, network)
		order.Payouts = append(order.Payouts, ForeignPayout{Address: address, Lovelace: n, Label: label})
		order.Price.Add(order.Price, n)
		if label == "Seller" {
			order.Seller = address
		}
	}
	hasOwnerPayout := false
	for _, p := range order.Payouts {
		if p.Label == "Seller" {
			hasOwnerPayout = true
		}
	}
	if !hasOwnerPayout {
		return nil, errors.New("foreign ask has no exact owner payout address")
	}
	fee := new(big.Int).Mul(order.Price, big.NewInt(50))
	fee.Quo(fee, big.NewInt(49))
	fee.Quo(fee, big.NewInt(50))
	order.Price.Add(order.Price, fee)
	order.Payouts = append([]ForeignPayout{{Address: JPGMarketplaceAddress, Lovelace: fee, Label: "Venue fee"}}, order.Payouts...)
	return order, nil
}
func parseJPGV2(u UTxO, network string) (*ForeignOrder, error) {
	v, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 2 {
		return nil, errors.New("invalid JPG v2 swap datum")
	}
	owner := hexField(f[0], 28)
	rows, ok := f[1].([]any)
	if owner == "" || !ok || len(rows) < 1 || len(rows) > 20 {
		return nil, errors.New("invalid JPG v2 owner or payouts")
	}
	order := &ForeignOrder{Owner: owner, Price: new(big.Int), Deposit: u.Quantity("lovelace")}
	order.Seller, _ = FromKeys(owner, "", network)
	type target struct{ policy, name, kind string }
	var targets []target
	for _, row := range rows {
		i, fields, ok := Constr(row)
		if !ok || i != 0 || len(fields) != 2 {
			return nil, errors.New("invalid JPG v2 payout")
		}
		address, err := DecodePlutusMarketAddress(fields[0], network)
		if err != nil {
			return nil, err
		}
		expected, err := DecodeJPGExpectedValue(fields[1])
		if err != nil {
			return nil, err
		}
		n := expectedADA(expected)
		label := payoutLabel(address, owner, network)
		for policy, p := range expected {
			if policy == "" {
				continue
			}
			if label != "Seller" {
				return nil, errors.New("foreign offer target is not paid to its owner")
			}
			if p.Wildcard.Sign() > 0 {
				if p.Wildcard.Cmp(big.NewInt(1)) != 0 || len(p.Tokens) != 0 {
					return nil, errors.New("unsupported offer wildcard or bundle")
				}
				targets = append(targets, target{policy, "", "collection"})
			}
			for name, quantity := range p.Tokens {
				if p.Wildcard.Sign() != 0 || quantity.Cmp(big.NewInt(1)) != 0 || !IsNFT(policy+name, "1") {
					return nil, errors.New("unsupported offer asset request")
				}
				targets = append(targets, target{policy, name, "asset"})
			}
		}
		order.Payouts = append(order.Payouts, ForeignPayout{Address: address, Lovelace: n, Label: label, Expected: expected})
		order.Price.Add(order.Price, n)
		if label == "Seller" {
			order.Seller = address
		}
	}
	if len(targets) == 0 {
		hasOwnerPayout := false
		for _, p := range order.Payouts {
			if p.Label == "Seller" {
				hasOwnerPayout = true
			}
		}
		if !hasOwnerPayout {
			return nil, errors.New("foreign ask has no exact owner payout address")
		}
		asset, err := oneMarketNFT(u)
		if err != nil {
			return nil, err
		}
		if order.Price.Sign() <= 0 {
			return nil, errors.New("foreign ask has no ADA price")
		}
		order.Kind = "ask"
		order.Policy = asset.Unit[:56]
		order.Name = asset.Unit[56:]
	} else {
		if len(targets) != 1 || len(u.Assets) != 0 {
			return nil, errors.New("foreign offer is a bundle or token swap")
		}
		if !Decimal.MatchString(u.Lovelace) || u.Quantity("lovelace").Cmp(order.Price) <= 0 {
			return nil, errors.New("foreign offer has no seller proceeds")
		}
		order.Kind = targets[0].kind
		order.Policy = targets[0].policy
		order.Name = targets[0].name
		order.Price = u.Quantity("lovelace")
		order.Deposit = new(big.Int)
	}
	return order, nil
}

// DecodeForeignOrder is independent of action activation. A recognized datum
// may be indexed while every spend capability remains disabled by its profile.
func DecodeForeignOrder(u UTxO, network string) (*ForeignOrder, error) {
	coins, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !Decimal.MatchString(u.Lovelace) || !ok || coins.Sign() <= 0 || !coins.IsUint64() {
		return nil, errors.New("foreign order has an invalid ledger lovelace quantity")
	}
	profile, err := MarketProfileForAddress(u.Address, network)
	if err != nil {
		return nil, err
	}
	var order *ForeignOrder
	switch profile.ABI {
	case "jpg-v3-ask":
		order, err = parseJPGV3(u, network)
		if err != nil {
			order, err = ForeignJPGV3Basket(u, network)
		}
	case "jpg-v2-swap":
		order, err = parseJPGV2(u, network)
		if err != nil {
			order, err = ForeignJPGValueAsk(u, network)
		}
		if err != nil {
			order, err = ForeignJPGGeneralValue(u, network)
		}
		if err != nil {
			order, err = ForeignJPGValueOffer(u, network)
		}
	case "jab-v1":
		order, err = ParseJabLegacyOrder(u, network)
	case "jab-v2-ib":
		order, err = parseForeignJab(u, network, false)
		if err != nil {
			order, err = ForeignVenueValueOrder(u, network)
		}
	case "jab-v2-offer":
		order, err = parseForeignJab(u, network, true)
		if err != nil {
			order, err = ForeignVenueValueOrder(u, network)
		}
	case "tokenriot-v2":
		order, err = parseForeignTokenRiot(u, network)
	case "wayup-v2":
		order, err = parseForeignWayup(u, network)
		if err != nil {
			order, err = ForeignVenueValueOrder(u, network)
		}
	case "cnft-v1", "cnft-v2", "cnft-v3-direct", "cnft-v3-escrow", "cnft-v3-exchanger":
		order, err = ParseForeignCNFT(u, profile.ID, network)
	case "flipr-v2":
		order, err = ParseForeignFliprNative(u, network)
		if err != nil {
			order, err = parseForeignLegacy(u, network)
		}
	case "jpg-v1-sale", "jpg-v1-offer", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "flipr-v1":
		order, err = parseForeignLegacy(u, network)
		if err != nil && profile.ID == "jpg-legacy-offers" {
			order, err = ForeignLegacyJPGValue(u, network)
		}
	default:
		return nil, errors.New("market deployment has no verified datum decoder")
	}
	if err != nil {
		if recovery, recoveryErr := DecodeForeignRecovery(u, network); recoveryErr == nil {
			return recovery, nil
		}
		return nil, err
	}
	order.Profile = profile
	order.Escrow = u.Quantity("lovelace")
	return order, nil
}

func (o *ForeignOrder) Terms() store.Document {
	if o.LegacyJPGValue != nil {
		return LegacyJPGValueTerms(o.LegacyJPGValue)
	}
	if o.JPGValueOffer != nil {
		return JPGValueOfferTerms(o.JPGValueOffer)
	}
	if o.VenueValue != nil {
		return VenueValueTerms(o.VenueValue)
	}
	if o.JPGGeneralValue != nil {
		return JPGGeneralValueTerms(o.JPGGeneralValue)
	}
	if o.JPGValueAsk != nil {
		return JPGValueAskTerms(o.JPGValueAsk)
	}
	if o.FliprNative != nil {
		return FliprNativeOrderTerms(o)
	}
	if o.Profile.ID == "jab-legacy" {
		return JabLegacyOrderTerms(o)
	}
	if o.JabPlan != nil {
		return o.jabTerms()
	}
	payouts := []store.Document{}
	seller, royalty, fee := new(big.Int), new(big.Int), new(big.Int)
	for _, p := range o.Payouts {
		payouts = append(payouts, store.Document{"address": p.Address, "lovelace": p.Lovelace.String(), "label": p.Label})
		switch p.Label {
		case "Seller":
			seller.Add(seller, p.Lovelace)
		case "Venue fee":
			fee.Add(fee, p.Lovelace)
		default:
			royalty.Add(royalty, p.Lovelace)
		}
	}
	if o.Kind != "ask" {
		seller.Sub(o.Price, new(big.Int).Add(fee, royalty))
		for _, p := range o.Payouts {
			if p.Label == "Seller" {
				seller.Sub(seller, p.Lovelace)
			}
		}
	}
	return store.Document{"payouts": payouts, "sellerLovelace": seller.String(), "royaltyLovelace": royalty.String(), "venueFeeLovelace": fee.String(), "depositLovelace": o.Deposit.String(), "escrowLovelace": o.Escrow.String(), "nftDepositLovelace": "0"}
}

// JPGV3PaymentTag uses Aiken serialise_data's canonical constructor encoding.
// This hashes the nested TransactionId constructor, not raw txHash || index.
func JPGV3PaymentTag(ref Ref) ([]byte, error) {
	hash, err := hex.DecodeString(ref.TxHash)
	if err != nil || len(hash) != 32 {
		return nil, errors.New("invalid market outref")
	}
	// Plutus serialise_data uses indefinite constructor field lists; this is
	// checked against the historical c727 purchase fixture.
	index, err := Encode(uint64(ref.Index))
	if err != nil {
		return nil, err
	}
	raw := append([]byte{0xd8, 0x79, 0x9f, 0xd8, 0x79, 0x9f, 0x58, 0x20}, hash...)
	raw = append(raw, 0xff)
	raw = append(raw, index...)
	raw = append(raw, 0xff)
	tag := blake2b.Sum256(raw)
	return tag[:], nil
}

func parseForeignJab(u UTxO, network string, offer bool) (*ForeignOrder, error) {
	raw, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	order := &ForeignOrder{Deposit: u.Quantity("lovelace")}
	if !Decimal.MatchString(u.Lovelace) || !order.Deposit.IsUint64() {
		return nil, errors.New("invalid JOB escrow")
	}
	if offer {
		datum, err := ParseJabOffer(raw, network)
		if err != nil {
			return nil, err
		}
		if !JabOrderAddressMatches(u.Address, "offer") || len(u.Assets) != 0 || order.Deposit.Cmp(datum.Price) < 0 {
			return nil, errors.New("JOB offer does not match its script or escrow")
		}
		order.JabOffer = datum
		order.Owner = datum.Offeror.Payment.Hash
		order.Seller, err = JabAddressBech32(datum.Offeror, network)
		if err != nil {
			return nil, err
		}
		order.Kind = datum.Wanted.Kind
		order.Policy = datum.Wanted.PolicyID
		order.Name = datum.Wanted.AssetName
		order.Price = new(big.Int).Set(datum.Price)
		unit := order.Policy + order.Name
		if order.Kind == "collection" {
			unit = order.Policy + "41"
		}
		placeholder, _ := FromKeys(strings.Repeat("0", 56), "", network)
		order.JabPlan, err = JabPlanAcceptOffer(datum, order.Deposit, u.Assets, unit, placeholder, network)
		if err != nil {
			return nil, err
		}
		order.Deposit = new(big.Int).Sub(order.Deposit, datum.Price)
	} else {
		if !JabOrderAddressMatches(u.Address, "buy") {
			return nil, errors.New("JOB ask is at another deployment")
		}
		asset, err := oneMarketNFT(u)
		if err != nil {
			return nil, err
		}
		datum, err := ParseJabInstantBuy(raw, network)
		if err != nil {
			return nil, err
		}
		plan, err := JabPlanBuy(datum, order.Deposit, u.Assets, network)
		if err != nil {
			return nil, err
		}
		order.JabBuy = datum
		order.JabPlan = plan
		order.Owner = datum.Seller.Payment.Hash
		order.Seller = plan.SellerAddress
		order.Kind = "ask"
		order.Policy = asset.Unit[:56]
		order.Name = asset.Unit[56:]
		order.Price = new(big.Int).Set(plan.BuyerPaymentLovelace)
	}
	return order, nil
}
func (o *ForeignOrder) jabTerms() store.Document {
	p := o.JabPlan
	payouts := []store.Document{}
	seller := new(big.Int).Set(p.SellerLovelace)
	if o.Kind == "ask" {
		seller.Sub(seller, p.InputLovelace)
		payouts = append(payouts, store.Document{"address": p.SellerAddress, "lovelace": p.SellerLovelace.String(), "label": "Seller"})
	}
	for _, payment := range p.Provisions {
		label := "Venue fee"
		if payment.VenueFeeLovelace.Sign() > 0 && payment.RoyaltyLovelace.Sign() > 0 {
			label = "Venue fee and royalties"
		} else if payment.RoyaltyLovelace.Sign() > 0 {
			label = "Collection royalties"
		}
		payouts = append(payouts, store.Document{"address": payment.Address, "lovelace": payment.Lovelace.String(), "label": label})
	}
	fee := new(big.Int).Sub(p.TreasuryLovelace, p.RoyaltyLovelace)
	return store.Document{"payouts": payouts, "sellerLovelace": seller.String(), "royaltyLovelace": p.RoyaltyLovelace.String(), "venueFeeLovelace": fee.String(), "depositLovelace": o.Deposit.String(), "escrowLovelace": o.Escrow.String(), "nftDepositLovelace": "0"}
}
