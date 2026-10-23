package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"sort"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

// JPGValueAsk is the exact-unit native/mixed consideration subset of V2 Accept.
// Wildcard consideration and multi-asset sources require separate adapters.
type JPGValueAsk struct {
	Source                     Ref
	Owner, RefundAddress, Unit string
	SourceLovelace, Price      *big.Int
	PriceAssets                []Asset
	NativePrice                *NativePrice
	Payouts                    []JPGValuePayout
}

func ForeignJPGValueAsk(u UTxO, network string) (*ForeignOrder, error) {
	ask, err := ParseJPGValueAsk(u, network)
	if err != nil {
		return nil, err
	}
	p, err := MarketProfileForAddress(u.Address, network)
	if err != nil {
		return nil, err
	}
	return &ForeignOrder{JPGValueAsk: ask, Profile: p, Owner: ask.Owner, Seller: ask.RefundAddress, Kind: "ask", Policy: ask.Unit[:56], Name: ask.Unit[56:], Price: new(big.Int).Set(ask.Price), Deposit: new(big.Int).Set(ask.SourceLovelace), Escrow: new(big.Int).Set(ask.SourceLovelace)}, nil
}

func JPGValueAskTerms(ask *JPGValueAsk) store.Document {
	payouts := []store.Document{}
	seller, fee := new(big.Int), new(big.Int)
	for _, p := range ask.Payouts {
		row := store.Document{"address": p.Address, "lovelace": p.Lovelace.String(), "label": p.Label}
		if len(p.Assets) > 0 {
			row["assets"] = p.Assets
		}
		payouts = append(payouts, row)
		if p.Label == "Seller" {
			seller.Add(seller, p.Lovelace)
		}
		if p.Label == "Venue fee" {
			fee.Add(fee, p.Lovelace)
		}
	}
	return store.Document{"payouts": payouts, "sellerLovelace": seller.String(), "royaltyLovelace": "0", "venueFeeLovelace": fee.String(), "depositLovelace": ask.SourceLovelace.String(), "escrowLovelace": ask.SourceLovelace.String(), "nftDepositLovelace": "0"}
}

type JPGValuePayout struct {
	Address, Label string
	Lovelace       *big.Int
	Assets         []Asset
}
type JPGValueAskPlan struct {
	Ask                                                         *JPGValueAsk
	BuyerAddress, RequiredSigner                                string
	Outputs                                                     []JPGValuePayout
	FundingLovelace, MinimumFundingLovelace, NFTDepositLovelace *big.Int
}

// Browser and private validation preserve exact base, enterprise and bounded
// pointer payment addresses through the pinned SDK address transport.
func jpgValueAddressSupported(raw, network string) bool {
	a, err := Address(raw, network, false)
	if err != nil || common.CheckAddressPointerInRange(a) != nil || common.CheckAddressFullyConsumed(a) != nil {
		return false
	}
	switch a.Type() {
	case common.AddressTypeKeyKey, common.AddressTypeScriptKey,
		common.AddressTypeKeyScript, common.AddressTypeScriptScript,
		common.AddressTypeKeyNone, common.AddressTypeScriptNone,
		common.AddressTypeKeyPointer, common.AddressTypeScriptPointer:
		return true
	}
	return false
}

// Payout pointer components must fit the current ledger before address
// construction; the general historical decoder may normalize wider pointers.
func jpgValuePayoutPointerInRange(raw any) bool {
	_, address, ok := Constr(raw)
	if !ok || len(address) != 2 {
		return false
	}
	option, some, ok := Constr(address[1])
	if !ok || option != 0 || len(some) != 1 {
		return true
	}
	form, fields, ok := Constr(some[0])
	if !ok || form != 1 {
		return true
	}
	if len(fields) != 3 {
		return false
	}
	for i, field := range fields {
		n := integer(field)
		maximum := uint64(0xffff)
		if i == 0 {
			maximum = 0xffffffff
		}
		if n == nil || !n.IsUint64() || n.Uint64() > maximum {
			return false
		}
	}
	return true
}

func ParseJPGValueAsk(u UTxO, network string) (*JPGValueAsk, error) {
	bad := errors.New("unsupported exact-value JPG V2 native ask")
	profile, err := MarketProfileForAddress(u.Address, network)
	if err != nil || !jpgValueAddressSupported(u.Address, network) || network != "mainnet" || profile.ID != "jpg-v2-swap" || profile.PaymentHash != JPGV2ScriptHash || profile.Language != "PlutusV2" || !Hash.MatchString(u.TxHash) || u.TxHash != strings.ToLower(u.TxHash) || u.Index > 65535 || u.ReferenceScript != nil || u.DatumType != "hash" && u.DatumType != "inline" {
		return nil, bad
	}
	coins, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !ok || !coins.IsUint64() || coins.Sign() <= 0 || coins.String() != u.Lovelace || len(u.Assets) != 1 || !IsNFT(u.Assets[0].Unit, u.Assets[0].Quantity) || u.Assets[0].Unit != strings.ToLower(u.Assets[0].Unit) {
		return nil, bad
	}
	raw, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	i, fields, ok := Constr(raw)
	if !ok || i != 0 || len(fields) != 2 {
		return nil, bad
	}
	owner := hexField(fields[0], 28)
	rows, ok := fields[1].([]any)
	if owner == "" || !ok || len(rows) == 0 || len(rows) > 20 {
		return nil, bad
	}
	ask := &JPGValueAsk{Source: u.Ref, Owner: owner, Unit: u.Assets[0].Unit, SourceLovelace: coins, Price: new(big.Int)}
	totals := map[string]*big.Int{}
	for _, row := range rows {
		index, f, valid := Constr(row)
		if !valid || index != 0 || len(f) != 2 {
			return nil, bad
		}
		address, err := DecodePlutusMarketAddress(f[0], network)
		if err != nil || !jpgValuePayoutPointerInRange(f[0]) || !jpgValueAddressSupported(address, network) {
			return nil, errors.New("JPG native payout address is invalid or outside the ledger pointer bounds")
		}
		expected, err := DecodeJPGExpectedValue(f[1])
		if err != nil || len(expected) > 64 {
			return nil, bad
		}
		payout := JPGValuePayout{Address: address, Label: "Recipient payout", Lovelace: new(big.Int)}
		if a, err := Address(address, network, true); err == nil && a.PaymentKeyHash().String() == owner {
			if ask.RefundAddress == "" {
				ask.RefundAddress = address
			}
			payout.Label = "Seller"
		} else if address == JPGMarketplaceAddress {
			payout.Label = "Venue fee"
		}
		for policy, value := range expected {
			if value.Wildcard.Sign() != 0 || len(value.Tokens) > 64 {
				return nil, bad
			}
			for name, quantity := range value.Tokens {
				if policy == "" {
					payout.Lovelace.Set(quantity)
					continue
				}
				unit := policy + name
				if unit == ask.Unit {
					return nil, errors.New("JPG ask cannot request its source NFT as consideration")
				}
				payout.Assets = append(payout.Assets, Asset{Unit: unit, Quantity: quantity.String()})
				if totals[unit] == nil {
					totals[unit] = new(big.Int)
				}
				totals[unit].Add(totals[unit], quantity)
				if !totals[unit].IsUint64() {
					return nil, bad
				}
			}
		}
		sort.Slice(payout.Assets, func(i, j int) bool { return payout.Assets[i].Unit < payout.Assets[j].Unit })
		ask.Price.Add(ask.Price, payout.Lovelace)
		if !ask.Price.IsUint64() {
			return nil, bad
		}
		ask.Payouts = append(ask.Payouts, payout)
	}
	if ask.RefundAddress == "" || len(totals) == 0 {
		return nil, bad
	}
	for unit, quantity := range totals {
		ask.PriceAssets = append(ask.PriceAssets, Asset{Unit: unit, Quantity: quantity.String()})
	}
	sort.Slice(ask.PriceAssets, func(i, j int) bool { return ask.PriceAssets[i].Unit < ask.PriceAssets[j].Unit })
	if ask.Price.Sign() == 0 && len(ask.PriceAssets) == 1 {
		a := ask.PriceAssets[0]
		ask.NativePrice = &NativePrice{PolicyID: a.Unit[:56], Name: a.Unit[56:], Quantity: a.Quantity}
	}
	return ask, nil
}

func PlanJPGValueAsk(u UTxO, network, buyerAddress string) (*JPGValueAskPlan, error) {
	ask, err := ParseJPGValueAsk(u, network)
	if err != nil {
		return nil, err
	}
	buyer, err := Address(buyerAddress, network, true)
	if err != nil || !jpgValueAddressSupported(buyerAddress, network) || buyer.PaymentKeyHash().String() == ask.Owner {
		return nil, errors.New("JPG native ask requires a distinct ordinary buyer")
	}
	for _, payout := range ask.Payouts {
		if recipient, err := Address(payout.Address, network, true); err == nil && recipient.PaymentKeyHash().String() == buyer.PaymentKeyHash().String() {
			return nil, errors.New("JPG native buyer cannot be a payout recipient")
		}
	}
	plan := &JPGValueAskPlan{Ask: ask, BuyerAddress: buyerAddress, RequiredSigner: buyer.PaymentKeyHash().String(), FundingLovelace: new(big.Int), MinimumFundingLovelace: new(big.Int), NFTDepositLovelace: new(big.Int)}
	for _, payout := range ask.Payouts {
		plan.Outputs = append(plan.Outputs, JPGValuePayout{Address: payout.Address, Label: payout.Label, Lovelace: new(big.Int).Set(payout.Lovelace), Assets: append([]Asset(nil), payout.Assets...)})
	}
	plan.Outputs = append(plan.Outputs, JPGValuePayout{Address: ask.RefundAddress, Label: "Source escrow returned to owner", Lovelace: new(big.Int).Set(ask.SourceLovelace)}, JPGValuePayout{Address: buyerAddress, Label: "ADA with your NFT", Lovelace: big.NewInt(2_000_000), Assets: []Asset{{Unit: ask.Unit, Quantity: "1"}}})
	return plan, nil
}

func jpgValueAskMinimum(output JPGValuePayout, rate *big.Int) (*big.Int, error) {
	address, err := PaymentAddressBytes(output.Address)
	if err != nil {
		return nil, err
	}
	coins := new(big.Int).Set(output.Lovelace)
	for range 8 {
		if !coins.IsUint64() {
			return nil, errors.New("JPG output exceeds ledger ADA bounds")
		}
		var value any = coins.Uint64()
		if len(output.Assets) > 0 {
			multi := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
			for _, asset := range output.Assets {
				policy, _ := hex.DecodeString(asset.Unit[:56])
				name, _ := hex.DecodeString(asset.Unit[56:])
				if multi[cbor.ByteString(policy)] == nil {
					multi[cbor.ByteString(policy)] = map[cbor.ByteString]*big.Int{}
				}
				q, _ := new(big.Int).SetString(asset.Quantity, 10)
				multi[cbor.ByteString(policy)][cbor.ByteString(name)] = q
			}
			value = []any{coins.Uint64(), multi}
		}
		raw, err := Encode([]any{address, value})
		if err != nil {
			return nil, err
		}
		minimum := new(big.Int).Mul(rate, big.NewInt(int64(160+len(raw))))
		if coins.Cmp(minimum) >= 0 {
			return coins, nil
		}
		coins = minimum
	}
	return nil, errors.New("JPG output minimum did not converge")
}

// Economic consideration remains source-bound; only output funding changes.
func NormalizeJPGValueAsk(source *JPGValueAskPlan, coinsPerByte string) (*JPGValueAskPlan, error) {
	rate, ok := new(big.Int).SetString(coinsPerByte, 10)
	if source == nil || source.Ask == nil || !ok || rate.Sign() <= 0 || !rate.IsUint64() {
		return nil, errors.New("JPG current output cost is unavailable")
	}
	p := *source
	p.Outputs = nil
	p.FundingLovelace = new(big.Int)
	p.MinimumFundingLovelace = new(big.Int)
	p.NFTDepositLovelace = new(big.Int)
	for _, output := range source.Outputs {
		coins, err := jpgValueAskMinimum(output, rate)
		if err != nil {
			return nil, err
		}
		copy := output
		copy.Lovelace = coins
		copy.Assets = append([]Asset(nil), output.Assets...)
		p.Outputs = append(p.Outputs, copy)
		p.FundingLovelace.Add(p.FundingLovelace, coins)
		if copy.Label == "ADA with your NFT" {
			p.NFTDepositLovelace.Set(coins)
		}
	}
	p.FundingLovelace.Sub(p.FundingLovelace, source.Ask.SourceLovelace)
	p.MinimumFundingLovelace.Sub(p.FundingLovelace, new(big.Int).Add(source.Ask.Price, p.NFTDepositLovelace))
	return &p, nil
}
