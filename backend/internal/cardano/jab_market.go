package cardano

// Independent implementation of JOB V2 protocol facts: JamOnBread/contract
// 9b67ca4b103bfded5417a89bd0f148fb1efc7f3d common/types, common/method and
// validators; mainnet parameters from JamOnBread/contract-lib
// a1ad5cb1e9174e7bc68a4d1e939229e9f8290a47/src/data_mainnet.ts.
// Profile enablement requires separate deployed-program evaluation evidence.

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

const JabInstantBuyHash = "ceb5d9e9b6a10ecea85712a32cd1ecc21245b24af76416855f130c68"
const JabOfferHash = "f93ccc5c684e2d936d6a5b21fb54fa14de86c62adccf916f31d0bf95"
const JabTreasuryHash = "2ebc898f717d90206abe59b91c5e54fbae8744e16d4abe5a521f8588"
const JabTreasuryPolicy = "5d87ebacd1b26282675a61a1cde3e8c64282677739abb58124138e9c"

var jabStakeHashes = [...]string{
	"1e3ef6f3295e88c97a5871b06a5d28ccb588ab150aa7cb86b8db9194",
	"3a3fd4ba4ccfeab2baf6138b8f058fc755ea60d6e45955694b1080e7",
	"5671059290d40700a0e9fc57062d233c7fee6f34a6deeef6146a62d0",
	"fe71e984dff3b560194f7996797ed99004d8cadc35f2a9e6465a3da8",
	"a0cc2a5387f159b3abd8039280234735379c396b44c97d12f1953e33",
	"ec6abc758d5afa264584ec41c18c806c72f23ed63ce7242e9c00a876",
	"1602fdafa14ab4a5b9ce11f2764e67daa0051afa064cc9682bc4803a",
	"b7270c51bfbd729e9ad455fba0895d81c6be9e694b7e9a6ab86363b1",
	"de83e4278c5667080451998e7d5ac2de4e607591b021eec7752cd4d7",
	"cedc368fa1e902bc41cfdac0031f7763cad0e35cf614240ee2a5807a",
}

type JabCredential struct{ Kind, Hash string }
type JabAddress struct {
	Payment JabCredential
	Stake   *JabCredential
	Pointer *JabPointer
}
type JabWithdrawal struct {
	Kind     string
	Address  *JabAddress
	PolicyID string
	Count    *big.Int
}
type JabRoyalty struct {
	BPS        *big.Int
	Withdrawal JabWithdrawal
}
type JabInstantBuyDatum struct {
	Seller           JabAddress
	ListingMarket    JabWithdrawal
	ListingAffiliate *JabWithdrawal
	Price            *big.Int
	Royalty          *JabRoyalty
}
type JabWantedAsset struct{ Kind, PolicyID, AssetName string }
type JabOfferDatum struct {
	Offeror          JabAddress
	ListingMarket    JabWithdrawal
	ListingAffiliate *JabWithdrawal
	Price            *big.Int
	Royalty          *JabRoyalty
	Wanted           JabWantedAsset
}
type JabTreasuryPayment struct {
	Withdrawal         JabWithdrawal
	DatumCBOR, Address string
	Lovelace           *big.Int // Required increase before a new output's minUTxO.
	VenueFeeLovelace   *big.Int
	RoyaltyLovelace    *big.Int
}
type JabSettlementPlan struct {
	Kind                 string
	Price, InputLovelace *big.Int
	PolicyID, AssetName  string
	SellerAddress        string
	SellerLovelace       *big.Int
	OfferorAddress       string
	OfferorLovelace      *big.Int
	ProvisionBase        *big.Int
	RoyaltyLovelace      *big.Int
	TreasuryLovelace     *big.Int
	Provisions           []JabTreasuryPayment
	BuyerPaymentLovelace *big.Int // Buy before topups and network fee.
}

func jabConstr(index uint64, fields ...any) cbor.Tag {
	if fields == nil {
		fields = []any{}
	}
	return cbor.Tag{Number: 121 + index, Content: fields}
}
func jabFields(v any, index uint64, length int) ([]any, bool) {
	i, fields, ok := Constr(v)
	return fields, ok && i == index && len(fields) == length
}
func jabCredential(v any) (JabCredential, bool) {
	i, f, ok := Constr(v)
	if !ok || i > 1 || len(f) != 1 {
		return JabCredential{}, false
	}
	hash := hexField(f[0], 28)
	if hash == "" {
		return JabCredential{}, false
	}
	kind := "key"
	if i == 1 {
		kind = "script"
	}
	return JabCredential{Kind: kind, Hash: hash}, true
}
func jabParseAddress(v any, keyPayment bool) (JabAddress, bool) {
	f, ok := jabFields(v, 0, 2)
	if !ok {
		return JabAddress{}, false
	}
	payment, ok := jabCredential(f[0])
	if !ok || (keyPayment && payment.Kind != "key") {
		return JabAddress{}, false
	}
	address := JabAddress{Payment: payment}
	if _, ok := jabFields(f[1], 1, 0); ok {
		return address, true
	}
	some, ok := jabFields(f[1], 0, 1)
	if !ok {
		return JabAddress{}, false
	}
	if pointer, valid := jabParsePointer(some[0]); valid {
		address.Pointer = pointer
		return address, true
	}
	inline, ok := jabFields(some[0], 0, 1)
	if !ok {
		return JabAddress{}, false
	}
	stake, ok := jabCredential(inline[0])
	if !ok {
		return JabAddress{}, false
	}
	address.Stake = &stake
	return address, true
}
func jabParseWithdrawal(v any) (JabWithdrawal, bool) {
	if f, ok := jabFields(v, 0, 1); ok {
		address, ok := jabParseAddress(f[0], true)
		return JabWithdrawal{Kind: "address", Address: &address}, ok
	}
	f, ok := jabFields(v, 1, 1)
	if !ok {
		return JabWithdrawal{}, false
	}
	token, ok := jabFields(f[0], 0, 2)
	if !ok {
		return JabWithdrawal{}, false
	}
	policy, count := hexField(token[0], 28), integer(token[1])
	if policy == "" || count == nil || count.Sign() <= 0 || !count.IsUint64() {
		return JabWithdrawal{}, false
	}
	return JabWithdrawal{Kind: "token", PolicyID: policy, Count: count}, true
}
func jabOptionalWithdrawal(v any) (*JabWithdrawal, bool) {
	if _, ok := jabFields(v, 1, 0); ok {
		return nil, true
	}
	f, ok := jabFields(v, 0, 1)
	if !ok {
		return nil, false
	}
	w, ok := jabParseWithdrawal(f[0])
	return &w, ok
}
func jabOptionalRoyalty(v any) (*JabRoyalty, bool) {
	if _, ok := jabFields(v, 1, 0); ok {
		return nil, true
	}
	f, ok := jabFields(v, 0, 1)
	if !ok {
		return nil, false
	}
	r, ok := jabFields(f[0], 0, 2)
	if !ok {
		return nil, false
	}
	bps, withdrawal := integer(r[0]), JabWithdrawal{}
	withdrawal, ok = jabParseWithdrawal(r[1])
	if !ok || bps == nil || bps.Sign() <= 0 || bps.Cmp(big.NewInt(10000)) > 0 {
		return nil, false
	}
	return &JabRoyalty{BPS: bps, Withdrawal: withdrawal}, true
}
func jabParseInstantBuy(v any) (*JabInstantBuyDatum, error) {
	f, ok := jabFields(v, 0, 5)
	if !ok {
		return nil, errors.New("invalid JOB InstantBuy datum shape")
	}
	seller, ownerOK := jabParseAddress(f[0], true)
	market, marketOK := jabParseWithdrawal(f[1])
	affiliate, affiliateOK := jabOptionalWithdrawal(f[2])
	price := integer(f[3])
	royalty, royaltyOK := jabOptionalRoyalty(f[4])
	if !ownerOK || !marketOK || !affiliateOK || price == nil || price.Sign() <= 0 || !price.IsUint64() || !royaltyOK {
		return nil, errors.New("unsupported JOB InstantBuy datum fields")
	}
	return &JabInstantBuyDatum{Seller: seller, ListingMarket: market, ListingAffiliate: affiliate, Price: price, Royalty: royalty}, nil
}
func ParseJabInstantBuy(raw any, network string) (*JabInstantBuyDatum, error) {
	if network != "mainnet" {
		return nil, errors.New("JOB V2 deployment is verified only for mainnet")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	return jabParseInstantBuy(v)
}
func ParseJabOffer(raw any, network string) (*JabOfferDatum, error) {
	if network != "mainnet" {
		return nil, errors.New("JOB V2 deployment is verified only for mainnet")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	f, ok := jabFields(v, 0, 6)
	if !ok {
		return nil, errors.New("invalid JOB Offer datum shape")
	}
	d, err := jabParseInstantBuy(jabConstr(0, f[0], f[1], f[2], f[3], f[5]))
	if err != nil {
		return nil, err
	}
	wanted := JabWantedAsset{}
	if any, ok := jabFields(f[4], 1, 1); ok {
		wanted.Kind, wanted.PolicyID = "collection", hexField(any[0], 28)
	} else if specific, ok := jabFields(f[4], 0, 1); ok {
		if asset, ok := jabFields(specific[0], 0, 2); ok {
			name, validName := asset[1].([]byte)
			if !validName || len(name) > 32 {
				return nil, errors.New("invalid JOB wanted asset name")
			}
			wanted.Kind, wanted.PolicyID, wanted.AssetName = "asset", hexField(asset[0], 28), hex.EncodeToString(name)
		}
	}
	if wanted.PolicyID == "" {
		return nil, errors.New("invalid JOB wanted asset")
	}
	return &JabOfferDatum{Offeror: d.Seller, ListingMarket: d.ListingMarket, ListingAffiliate: d.ListingAffiliate, Price: d.Price, Royalty: d.Royalty, Wanted: wanted}, nil
}

func jabCredentialData(value JabCredential) (any, error) {
	if !Policy.MatchString(value.Hash) || value.Hash != strings.ToLower(value.Hash) || (value.Kind != "key" && value.Kind != "script") {
		return nil, errors.New("invalid JOB credential")
	}
	b, _ := hex.DecodeString(value.Hash)
	i := uint64(0)
	if value.Kind == "script" {
		i = 1
	}
	return jabConstr(i, b), nil
}
func JabAddressData(value JabAddress) (any, error) {
	payment, err := jabCredentialData(value.Payment)
	if err != nil {
		return nil, err
	}
	stake := any(jabConstr(1))
	if value.Pointer != nil {
		if value.Stake != nil {
			return nil, errors.New("JOB address cannot have both pointer and stake credential")
		}
		pointer, err := jabPointerData(value.Pointer)
		if err != nil {
			return nil, err
		}
		stake = jabConstr(0, pointer)
	}
	if value.Stake != nil {
		credential, err := jabCredentialData(*value.Stake)
		if err != nil {
			return nil, err
		}
		stake = jabConstr(0, jabConstr(0, credential))
	}
	return jabConstr(0, payment, stake), nil
}
func JabAddressBech32(value JabAddress, network string) (string, error) {
	if network != "mainnet" {
		return "", errors.New("JOB V2 deployment is verified only for mainnet")
	}
	if _, err := JabAddressData(value); err != nil {
		return "", err
	}
	if value.Pointer != nil {
		data, _ := JabAddressData(value)
		return DecodePlutusMarketAddress(data, network)
	}
	payment, _ := hex.DecodeString(value.Payment.Hash)
	typ := uint8(common.AddressTypeKeyNone)
	var stake []byte
	if value.Stake != nil {
		typ = common.AddressTypeKeyKey
		stake, _ = hex.DecodeString(value.Stake.Hash)
		if value.Payment.Kind == "script" {
			typ++
		}
		if value.Stake.Kind == "script" {
			typ += 2
		}
	} else if value.Payment.Kind == "script" {
		typ = common.AddressTypeScriptNone
	}
	address, err := common.NewAddressFromParts(typ, 1, payment, stake)
	if err != nil {
		return "", err
	}
	return address.String(), nil
}
func JabAddressFromBech32(raw string) (JabAddress, error) {
	_, err := Address(raw, "mainnet", false)
	if err != nil {
		return JabAddress{}, err
	}
	b, err := PaymentAddressBytes(raw)
	if err != nil {
		return JabAddress{}, err
	}
	if len(b) == 0 {
		return JabAddress{}, errors.New("invalid JOB address")
	}
	typ := b[0] >> 4
	if (typ == 4 || typ == 5) && len(b) > 29 {
		pointer, err := jabPointerFromBytes(b[29:])
		if err != nil {
			return JabAddress{}, err
		}
		kind := "key"
		if typ == 5 {
			kind = "script"
		}
		return JabAddress{Payment: JabCredential{Kind: kind, Hash: hex.EncodeToString(b[1:29])}, Pointer: pointer}, nil
	}
	if (typ > 3 && typ != 6 && typ != 7) || (typ < 4 && len(b) != 57) || (typ >= 4 && len(b) != 29) {
		return JabAddress{}, errors.New("unsupported JOB address shape")
	}
	result := JabAddress{Payment: JabCredential{Kind: "key", Hash: hex.EncodeToString(b[1:29])}}
	if typ == 1 || typ == 3 || typ == 7 {
		result.Payment.Kind = "script"
	}
	if typ < 4 {
		result.Stake = &JabCredential{Kind: "key", Hash: hex.EncodeToString(b[29:])}
		if typ >= 2 {
			result.Stake.Kind = "script"
		}
	}
	return result, nil
}
func JabWithdrawalData(value JabWithdrawal) (any, error) {
	if value.Kind == "address" && value.Address != nil {
		address, err := JabAddressData(*value.Address)
		if err != nil {
			return nil, err
		}
		return jabConstr(0, address), nil
	}
	if value.Kind != "token" || !Policy.MatchString(value.PolicyID) || value.PolicyID != strings.ToLower(value.PolicyID) || value.Count == nil || value.Count.Sign() <= 0 || !value.Count.IsUint64() {
		return nil, errors.New("invalid JOB withdrawal method")
	}
	policy, _ := hex.DecodeString(value.PolicyID)
	return jabConstr(1, jabConstr(0, policy, value.Count)), nil
}
func JabWithdrawalDatumCBOR(value JabWithdrawal) (string, error) {
	data, err := JabWithdrawalData(value)
	if err != nil {
		return "", err
	}
	b, err := Encode(data)
	return hex.EncodeToString(b), err
}
func JabAcceptRedeemer() any { return jabConstr(0, []any{}) }
func JabCancelRedeemer() any { return jabConstr(1) }
func JabOrderAddressMatches(raw, kind string) bool {
	address, err := JabAddressFromBech32(raw)
	if err != nil || address.Payment.Kind != "script" {
		return false
	}
	return (kind == "buy" && address.Payment.Hash == JabInstantBuyHash) || (kind == "offer" && address.Payment.Hash == JabOfferHash)
}
func JabTreasuryAddressIsValid(raw string) bool {
	a, err := JabAddressFromBech32(raw)
	if err != nil || a.Payment.Kind != "script" || a.Payment.Hash != JabTreasuryHash || a.Stake == nil || a.Stake.Kind != "script" {
		return false
	}
	for _, hash := range jabStakeHashes {
		if a.Stake.Hash == hash {
			return true
		}
	}
	return false
}

func jabValidateDatum(d *JabInstantBuyDatum) error {
	if d == nil || d.Price == nil {
		return errors.New("missing JOB datum")
	}
	owner, err := JabAddressData(d.Seller)
	if err != nil {
		return err
	}
	market, err := JabWithdrawalData(d.ListingMarket)
	if err != nil {
		return err
	}
	affiliate, royalty := any(jabConstr(1)), any(jabConstr(1))
	if d.ListingAffiliate != nil {
		w, err := JabWithdrawalData(*d.ListingAffiliate)
		if err != nil {
			return err
		}
		affiliate = jabConstr(0, w)
	}
	if d.Royalty != nil {
		w, err := JabWithdrawalData(d.Royalty.Withdrawal)
		if err != nil {
			return err
		}
		royalty = jabConstr(0, jabConstr(0, d.Royalty.BPS, w))
	}
	_, err = jabParseInstantBuy(jabConstr(0, owner, market, affiliate, d.Price, royalty))
	return err
}
func jabFloorBPS(amount *big.Int, bps int64) *big.Int {
	return new(big.Int).Quo(new(big.Int).Mul(amount, big.NewInt(bps)), big.NewInt(10000))
}
func jabBasePlan(d *JabInstantBuyDatum, network string) (*JabSettlementPlan, error) {
	if err := jabValidateDatum(d); err != nil {
		return nil, err
	}
	if d.Price.Cmp(big.NewInt(1000000)) <= 0 {
		return nil, errors.New("JOB price must exceed 1 ADA")
	}
	plan := &JabSettlementPlan{Price: new(big.Int).Set(d.Price), ProvisionBase: jabFloorBPS(d.Price, 250), TreasuryLovelace: new(big.Int), RoyaltyLovelace: new(big.Int), OfferorLovelace: new(big.Int), BuyerPaymentLovelace: new(big.Int)}
	address, err := JabAddressBech32(JabAddress{Payment: JabCredential{Kind: "script", Hash: JabTreasuryHash}, Stake: &JabCredential{Kind: "script", Hash: jabStakeHashes[0]}}, network)
	if err != nil {
		return nil, err
	}
	add := func(w JabWithdrawal, amount *big.Int, royalty bool) error {
		if amount.Sign() <= 0 {
			return errors.New("JOB provision must be positive")
		}
		datum, err := JabWithdrawalDatumCBOR(w)
		if err != nil {
			return err
		}
		for i := range plan.Provisions {
			if plan.Provisions[i].DatumCBOR == datum {
				plan.Provisions[i].Lovelace.Add(plan.Provisions[i].Lovelace, amount)
				if royalty {
					plan.Provisions[i].RoyaltyLovelace.Add(plan.Provisions[i].RoyaltyLovelace, amount)
				} else {
					plan.Provisions[i].VenueFeeLovelace.Add(plan.Provisions[i].VenueFeeLovelace, amount)
				}
				return nil
			}
		}
		payment := JabTreasuryPayment{Withdrawal: w, DatumCBOR: datum, Address: address, Lovelace: new(big.Int).Set(amount), VenueFeeLovelace: new(big.Int), RoyaltyLovelace: new(big.Int)}
		if royalty {
			payment.RoyaltyLovelace.Set(amount)
		} else {
			payment.VenueFeeLovelace.Set(amount)
		}
		plan.Provisions = append(plan.Provisions, payment)
		return nil
	}
	job := jabFloorBPS(plan.ProvisionBase, 1000)
	if job.Cmp(big.NewInt(100000)) < 0 {
		job.SetInt64(100000)
	}
	if err := add(JabWithdrawal{Kind: "token", PolicyID: JabTreasuryPolicy, Count: big.NewInt(5)}, job, false); err != nil {
		return nil, err
	}
	marketFee := jabFloorBPS(plan.ProvisionBase, 2000)
	if err := add(d.ListingMarket, marketFee, false); err != nil {
		return nil, err
	}
	if d.ListingAffiliate != nil {
		if err := add(*d.ListingAffiliate, marketFee, false); err != nil {
			return nil, err
		}
	}
	if d.Royalty != nil {
		royalty := new(big.Int).Quo(new(big.Int).Mul(d.Price, d.Royalty.BPS), big.NewInt(10000))
		if royalty.Sign() <= 0 || d.Price.Cmp(new(big.Int).Add(royalty, plan.ProvisionBase)) < 0 {
			return nil, errors.New("JOB royalty exceeds the available price")
		}
		w := d.Royalty.Withdrawal
		if w.Kind != "address" || w.Address == nil || w.Address.Payment != d.Seller.Payment {
			plan.RoyaltyLovelace.Set(royalty)
			if err := add(w, royalty, true); err != nil {
				return nil, err
			}
		}
	}
	for _, payment := range plan.Provisions {
		plan.TreasuryLovelace.Add(plan.TreasuryLovelace, payment.Lovelace)
	}
	return plan, nil
}
func jabValidateLovelace(amount *big.Int) error {
	if amount == nil || amount.Sign() < 0 || !amount.IsUint64() {
		return errors.New("invalid JOB input lovelace")
	}
	return nil
}
func JabPlanBuy(d *JabInstantBuyDatum, locked *big.Int, assets []Asset, network string) (*JabSettlementPlan, error) {
	if err := jabValidateLovelace(locked); err != nil {
		return nil, err
	}
	if len(assets) != 1 || !Unit.MatchString(assets[0].Unit) || assets[0].Unit != strings.ToLower(assets[0].Unit) || assets[0].Quantity != "1" {
		return nil, errors.New("JOB buy requires exactly one live NFT and does not support bundles")
	}
	plan, err := jabBasePlan(d, network)
	if err != nil {
		return nil, err
	}
	plan.SellerAddress, err = JabAddressBech32(d.Seller, network)
	if err != nil {
		return nil, err
	}
	plan.Kind, plan.PolicyID, plan.AssetName = "buy", assets[0].Unit[:56], assets[0].Unit[56:]
	plan.InputLovelace = new(big.Int).Set(locked)
	plan.SellerLovelace = new(big.Int).Sub(new(big.Int).Sub(new(big.Int).Set(d.Price), plan.ProvisionBase), plan.RoyaltyLovelace)
	plan.SellerLovelace.Add(plan.SellerLovelace, locked)
	if !plan.SellerLovelace.IsUint64() {
		return nil, errors.New("JOB seller output exceeds the ledger coin range")
	}
	plan.BuyerPaymentLovelace.Sub(new(big.Int).Add(plan.SellerLovelace, plan.TreasuryLovelace), locked)
	return plan, nil
}
func JabPlanAcceptOffer(d *JabOfferDatum, locked *big.Int, assets []Asset, selectedUnit, sellerAddress, network string) (*JabSettlementPlan, error) {
	if err := jabValidateLovelace(locked); err != nil {
		return nil, err
	}
	if d == nil || d.Price == nil || locked.Cmp(d.Price) < 0 || len(assets) != 0 {
		return nil, errors.New("JOB offer must contain its offered price and no native assets")
	}
	if !Unit.MatchString(selectedUnit) || selectedUnit != strings.ToLower(selectedUnit) || selectedUnit[:56] != d.Wanted.PolicyID || (d.Wanted.Kind != "asset" && d.Wanted.Kind != "collection") || (d.Wanted.Kind == "asset" && selectedUnit[56:] != d.Wanted.AssetName) {
		return nil, errors.New("NFT does not satisfy this JOB offer")
	}
	seller, err := JabAddressFromBech32(sellerAddress)
	if err != nil || seller.Payment.Kind != "key" {
		return nil, errors.New("JOB offer fulfillment requires a payment-key wallet NFT")
	}
	// The deployed Offer uses the offeror for the self-royalty comparison.
	plan, err := jabBasePlan(&JabInstantBuyDatum{Seller: d.Offeror, ListingMarket: d.ListingMarket, ListingAffiliate: d.ListingAffiliate, Price: d.Price, Royalty: d.Royalty}, network)
	if err != nil {
		return nil, err
	}
	plan.SellerAddress, err = JabAddressBech32(seller, network)
	if err != nil {
		return nil, err
	}
	plan.OfferorAddress, err = JabAddressBech32(d.Offeror, network)
	if err != nil {
		return nil, err
	}
	plan.Kind, plan.PolicyID, plan.AssetName = "acceptOffer", selectedUnit[:56], selectedUnit[56:]
	plan.InputLovelace = new(big.Int).Set(locked)
	plan.OfferorLovelace.Sub(locked, d.Price)
	plan.SellerLovelace = new(big.Int).Sub(d.Price, plan.TreasuryLovelace)
	if plan.SellerLovelace.Sign() <= 0 {
		return nil, errors.New("JOB offer fees exceed the offered price")
	}
	return plan, nil
}
