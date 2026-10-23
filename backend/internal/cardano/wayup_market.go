package cardano

// Exact deployed PlutusV2 program and trace: packages/tx/test-fixtures/
// wayup-deployment.json. These normal buy/cancel rules were independently
// derived from that bytecode, not inferred from a similar marketplace ABI.
// Profile enablement and final transaction evaluation are separate gates.

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

const WayupScriptHash = "a76f0fb801a29f591e9871576508d85b0b5f3c38774f65032f58fdad"
const WayupFeeAddress = "addr1q90s3fj0tq89s9e4qu8pk8fvu2dwd9p2k3wvladpw37j9qeg79la6tvt3a2e44s73x0rr6hfpw0zp897mv0w32xxclgs3zy35v"
const WayupMaxOrders = 10

type WayupDatum struct {
	Owner   string
	Payouts []ForeignPayout
}
type WayupOwnerAuthority struct{ Kind, KeyHash string }
type WayupSettlementPlan struct {
	Owner, SellerAddress, PolicyID, AssetName string
	Price, InputLovelace, VenueFeeLovelace    *big.Int
	Payouts                                   []ForeignPayout // Service followed by distinct ordered payouts.
}
type WayupOutput struct {
	Address   string
	Lovelace  *big.Int
	Assets    []Asset
	DatumType string
	Datum     any
}

func wayupConstr(index uint64, fields ...any) cbor.Tag {
	if fields == nil {
		fields = []any{}
	}
	return cbor.Tag{Number: 121 + index, Content: fields}
}

func wayupAddress(raw string) (common.Address, error) {
	a, err := Address(raw, "mainnet", false)
	if err != nil {
		return a, err
	}
	b, err := a.Bytes()
	if err != nil || len(b) == 0 {
		return a, errors.New("invalid Wayup address")
	}
	typ := b[0] >> 4
	if (typ > 3 && typ != 6 && typ != 7) || (typ < 4 && len(b) != 57) || (typ >= 4 && len(b) != 29) {
		return a, errors.New("unsupported Wayup address shape")
	}
	return a, nil
}

// The deployed cancel branch compares owner bytes directly to signatories.
// It does not assume a payment key: observed owners use their stake key.
func WayupCancellationAuthority(d *WayupDatum, walletAddress string) (*WayupOwnerAuthority, error) {
	if d == nil || !Policy.MatchString(d.Owner) || d.Owner != strings.ToLower(d.Owner) {
		return nil, errors.New("invalid Wayup owner")
	}
	a, err := wayupAddress(walletAddress)
	if err != nil {
		return nil, err
	}
	p, ok := a.PayloadPayload().(common.AddressPayloadKeyHash)
	if !ok {
		return nil, errors.New("Wayup recovery requires a key wallet")
	}
	if p.Hash.String() == d.Owner {
		return &WayupOwnerAuthority{Kind: "payment", KeyHash: d.Owner}, nil
	}
	if a.Type() == common.AddressTypeKeyKey && a.StakeKeyHash().String() == d.Owner {
		return &WayupOwnerAuthority{Kind: "stake", KeyHash: d.Owner}, nil
	}
	return nil, errors.New("wallet does not control the Wayup owner key")
}

func wayupPayoutTotal(d *WayupDatum) (*big.Int, error) {
	if d == nil || !Policy.MatchString(d.Owner) || d.Owner != strings.ToLower(d.Owner) || len(d.Payouts) == 0 || len(d.Payouts) > 32 {
		return nil, errors.New("invalid Wayup owner or payouts")
	}
	total := new(big.Int)
	for _, payout := range d.Payouts {
		if _, err := wayupAddress(payout.Address); err != nil || payout.Lovelace == nil || payout.Lovelace.Sign() <= 0 || !payout.Lovelace.IsUint64() {
			return nil, errors.New("invalid Wayup payout fields")
		}
		total.Add(total, payout.Lovelace)
		if !total.IsUint64() {
			return nil, errors.New("Wayup payout sum is too large")
		}
	}
	return total, nil
}

// ParseWayupDatum decodes exactly C0[list<C0[full Address, positive ADA]>, owner].
// AuthenticatedDatum must separately authenticate hashed order data at entry.
func ParseWayupDatum(raw any, network string) (*WayupDatum, error) {
	if network != "mainnet" {
		return nil, errors.New("Wayup deployment is verified only for mainnet")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 2 {
		return nil, errors.New("invalid Wayup datum shape")
	}
	owner := hexField(f[1], 28)
	rows, ok := f[0].([]any)
	if owner == "" || !ok || len(rows) == 0 || len(rows) > 32 {
		return nil, errors.New("invalid Wayup owner or payout list")
	}
	d := &WayupDatum{Owner: owner}
	for _, row := range rows {
		i, fields, ok := Constr(row)
		if !ok || i != 0 || len(fields) != 2 {
			return nil, errors.New("invalid Wayup payout shape")
		}
		address, err := DecodePlutusMarketAddress(fields[0], network)
		n := integer(fields[1])
		if err != nil || n == nil || n.Sign() <= 0 || !n.IsUint64() {
			return nil, errors.New("invalid Wayup payout fields")
		}
		label := "Collection royalties"
		if _, err := WayupCancellationAuthority(d, address); err == nil {
			label = "Seller"
		}
		d.Payouts = append(d.Payouts, ForeignPayout{Address: address, Lovelace: n, Label: label})
	}
	if _, err := wayupPayoutTotal(d); err != nil {
		return nil, err
	}
	return d, nil
}

// Normal buy branch: integer gross-up, 1 ADA minimum and 10 ADA cap.
func WayupMarketplaceFee(d *WayupDatum) (*big.Int, error) {
	total, err := wayupPayoutTotal(d)
	if err != nil {
		return nil, err
	}
	if total.Cmp(big.NewInt(490000000)) >= 0 {
		return big.NewInt(10000000), nil
	}
	fee := new(big.Int).Mul(total, big.NewInt(1000))
	fee.Quo(fee, big.NewInt(980))
	fee.Mul(fee, big.NewInt(20))
	fee.Quo(fee, big.NewInt(1000))
	if fee.Cmp(big.NewInt(1000000)) < 0 {
		fee.SetInt64(1000000)
	}
	return fee, nil
}

// One NFT and ADA only. New foreign listings/offers and operator fee bypasses
// are not exposed. Source ADA refund, delivery, minUTxO and budgets are separate.
func WayupPlanBuy(d *WayupDatum, inputLovelace *big.Int, assets []Asset, network string) (*WayupSettlementPlan, error) {
	if network != "mainnet" || inputLovelace == nil || inputLovelace.Sign() < 0 || !inputLovelace.IsUint64() || len(assets) != 1 || assets[0].Quantity != "1" || !Unit.MatchString(assets[0].Unit) || assets[0].Unit != strings.ToLower(assets[0].Unit) {
		return nil, errors.New("Wayup buy requires one mainnet NFT and bounded ADA")
	}
	fee, err := WayupMarketplaceFee(d)
	if err != nil {
		return nil, err
	}
	total, _ := wayupPayoutTotal(d)
	price := new(big.Int).Add(total, fee)
	if !price.IsUint64() {
		return nil, errors.New("Wayup price is too large")
	}
	plan := &WayupSettlementPlan{Owner: d.Owner, PolicyID: assets[0].Unit[:56], AssetName: assets[0].Unit[56:], Price: price, InputLovelace: new(big.Int).Set(inputLovelace), VenueFeeLovelace: fee, Payouts: []ForeignPayout{{Address: WayupFeeAddress, Lovelace: new(big.Int).Set(fee), Label: "Venue fee"}}}
	for _, payout := range d.Payouts {
		label := "Collection royalties"
		if _, err := WayupCancellationAuthority(d, payout.Address); err == nil {
			label = "Seller"
			if plan.SellerAddress == "" {
				plan.SellerAddress = payout.Address
			}
		}
		plan.Payouts = append(plan.Payouts, ForeignPayout{Address: payout.Address, Lovelace: new(big.Int).Set(payout.Lovelace), Label: label})
	}
	if plan.SellerAddress == "" {
		return nil, errors.New("Wayup ask has no owner payout address")
	}
	return plan, nil
}

func WayupOrderAddressMatches(raw, network string) bool {
	if network != "mainnet" {
		return false
	}
	a, err := wayupAddress(raw)
	if err != nil {
		return false
	}
	p, ok := a.PayloadPayload().(common.AddressPayloadScriptHash)
	return ok && p.Hash.String() == WayupScriptHash
}

func WayupBuyRedeemer(offset int) (any, error) {
	if offset < 0 || offset > 65535 {
		return nil, errors.New("invalid Wayup payout offset")
	}
	return wayupConstr(0, uint64(offset)), nil
}
func WayupCancelRedeemer() any { return wayupConstr(1) }

// BLAKE2b-256(serialiseData(own OutputReference)), used as an inline bytes datum.
func WayupPayoutTag(txHash string, index uint32) ([]byte, error) {
	if !Hash.MatchString(txHash) || index > 65535 {
		return nil, errors.New("invalid Wayup spent output reference")
	}
	hash, _ := hex.DecodeString(txHash)
	raw, err := PlutusDataCBOR(wayupConstr(0, wayupConstr(0, hash), uint64(index)))
	if err != nil {
		return nil, err
	}
	sum := blake2b.Sum256(raw)
	return sum[:], nil
}

// Pure normal-branch check; minUTxO, conservation, delivery and budgets are separate.
func WayupBuyOutputsSatisfied(d *WayupDatum, txHash string, index uint32, offset int, outputs []WayupOutput) bool {
	fee, err := WayupMarketplaceFee(d)
	if err != nil || offset < 0 || offset > 65535 || offset > len(outputs) || len(d.Payouts)+1 > len(outputs)-offset {
		return false
	}
	marker, err := WayupPayoutTag(txHash, index)
	if err != nil {
		return false
	}
	expected := append([]ForeignPayout{{Address: WayupFeeAddress, Lovelace: fee}}, d.Payouts...)
	for i, payout := range expected {
		out := outputs[offset+i]
		if out.Address != payout.Address || out.Lovelace == nil || out.Lovelace.Cmp(payout.Lovelace) < 0 || len(out.Assets) != 0 {
			return false
		}
		if i == 0 {
			value, ok := out.Datum.([]byte)
			if out.DatumType != "inline" || !ok || !bytes.Equal(value, marker) {
				return false
			}
		} else if (out.DatumType != "" && out.DatumType != "none") || out.Datum != nil {
			return false
		}
	}
	return true
}
