package cardano

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"golang.org/x/crypto/blake2b"
)

const MarketOrderManifestVersion = 1

const (
	marketOrderMaxAssets = 256
	marketOrderMaxRows   = 80
	marketOrderMaxChunks = 256
)

var marketOrderProfileID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
var marketOrderWord64 = new(big.Int).SetUint64(^uint64(0))
var marketOrderMaxAggregate = new(big.Int).Mul(new(big.Int).Set(marketOrderWord64), big.NewInt(marketOrderMaxChunks))

// MarketOrderValue preserves raw units without an NFT classification. Source
// Values use Word64 quantities. Payout native quantities may be sums across
// recipient outputs; SplitMarketOrderPayment applies physical output bounds.
type MarketOrderValue struct {
	Lovelace string  `json:"lovelace"`
	Assets   []Asset `json:"assets,omitempty"`
}

type MarketOrderSource struct {
	Ref       Ref              `json:"ref"`
	Address   string           `json:"address"`
	DatumHash string           `json:"datumHash"`
	Value     MarketOrderValue `json:"value"`
}

type MarketOrderWildcard struct {
	PolicyID string `json:"policyId"`
	Quantity string `json:"quantity"`
}

// PayoutIndex preserves the authenticated protocol's payout order. Wildcards
// are additional quantities after the exact named quantities, including when
// a selected wildcard unit is also named in Exact.
type MarketOrderObligation struct {
	PayoutIndex uint32                `json:"payoutIndex"`
	Address     string                `json:"address"`
	Exact       MarketOrderValue      `json:"exact"`
	Wildcards   []MarketOrderWildcard `json:"wildcards,omitempty"`
}

type MarketOrderAllocationRole string

const (
	MarketOrderTaker        MarketOrderAllocationRole = "taker"
	MarketOrderMaker        MarketOrderAllocationRole = "maker"
	MarketOrderProtocol     MarketOrderAllocationRole = "protocol"
	MarketOrderContinuation MarketOrderAllocationRole = "continuation"
	MarketOrderBurn         MarketOrderAllocationRole = "burn"
)

// Source allocations partition only the original source Value. They exclude
// added wallet funding and newly minted assets, and do not authorize a burn,
// continuation, recipient, or operation without independent protocol checks.
type MarketOrderSourceAllocation struct {
	Role    MarketOrderAllocationRole `json:"role"`
	Address string                    `json:"address,omitempty"`
	Value   MarketOrderValue          `json:"value"`
}

// MarketOrderManifest preserves one order identity and its complete raw asset
// quantities. Offered can describe an advertised source basket. Once prepared
// source allocations are present, Offered must equal all taker asset transfers.
// Validation here checks structure and arithmetic, not live ledger authority.
type MarketOrderWalletFunding struct {
	Address string           `json:"address"`
	Value   MarketOrderValue `json:"value"`
}

type MarketOrderManifest struct {
	WalletFunding     []MarketOrderWalletFunding    `json:"walletFunding,omitempty"`
	Version           int                           `json:"version"`
	OrderID           string                        `json:"orderId"`
	Network           string                        `json:"network"`
	Profile           string                        `json:"profile"`
	Source            MarketOrderSource             `json:"source"`
	MakerAuthority    string                        `json:"makerAuthority"`
	RefundAddress     string                        `json:"refundAddress"`
	Offered           []Asset                       `json:"offered"`
	Obligations       []MarketOrderObligation       `json:"obligations"`
	SourceAllocations []MarketOrderSourceAllocation `json:"sourceAllocations,omitempty"`
}

type MarketOrderPaymentSelection struct {
	PayoutIndex uint32  `json:"payoutIndex"`
	PolicyID    string  `json:"policyId"`
	Assets      []Asset `json:"assets"`
}

type MarketOrderPayment struct {
	PayoutIndex uint32           `json:"payoutIndex"`
	Address     string           `json:"address"`
	Value       MarketOrderValue `json:"value"`
}

func CanonicalMarketOrderID(profile string, source Ref) (string, error) {
	if !marketOrderProfileID.MatchString(profile) || !Hash.MatchString(source.TxHash) || source.TxHash != strings.ToLower(source.TxHash) || source.Index > 65535 {
		return "", errors.New("invalid canonical market order identity")
	}
	return profile + ":" + source.String(), nil
}

// NewMarketOrderManifest replaces source identity fields with authenticated
// original source bytes and canonicalizes set-like lists without reordering
// payouts or allocations. An inline datum also requires its original CBOR;
// decoded semantic data must never be reserialized to invent its hash.
func NewMarketOrderManifest(source UTxO, draft MarketOrderManifest) (MarketOrderManifest, error) {
	if source.DatumType != "hash" && source.DatumType != "inline" {
		return MarketOrderManifest{}, errors.New("market order requires its original datum form")
	}
	raw, ok := source.Datum.(string)
	if !ok {
		return MarketOrderManifest{}, errors.New("market order requires original datum CBOR")
	}
	bytes, err := Bytes(raw)
	if err != nil {
		return MarketOrderManifest{}, err
	}
	if _, err = AuthenticatedDatum(source); err != nil {
		return MarketOrderManifest{}, err
	}
	hash := blake2b.Sum256(bytes)
	id, err := CanonicalMarketOrderID(draft.Profile, source.Ref)
	if err != nil {
		return MarketOrderManifest{}, err
	}
	m := draft
	m.Version, m.OrderID = MarketOrderManifestVersion, id
	m.Source = MarketOrderSource{Ref: source.Ref, Address: source.Address, DatumHash: hex.EncodeToString(hash[:]), Value: marketOrderCopyValue(MarketOrderValue{Lovelace: source.Lovelace, Assets: source.Assets})}
	m.Offered = marketOrderCopyAssets(draft.Offered)
	m.Obligations = make([]MarketOrderObligation, len(draft.Obligations))
	for i, row := range draft.Obligations {
		row.Exact = marketOrderCopyValue(row.Exact)
		row.Wildcards = append([]MarketOrderWildcard(nil), row.Wildcards...)
		sort.Slice(row.Wildcards, func(i, j int) bool { return row.Wildcards[i].PolicyID < row.Wildcards[j].PolicyID })
		m.Obligations[i] = row
	}
	if draft.WalletFunding != nil {
		m.WalletFunding = make([]MarketOrderWalletFunding, len(draft.WalletFunding))
		for i, row := range draft.WalletFunding {
			row.Value = marketOrderCopyValue(row.Value)
			m.WalletFunding[i] = row
		}
	}
	if draft.SourceAllocations != nil {
		m.SourceAllocations = make([]MarketOrderSourceAllocation, len(draft.SourceAllocations))
		for i, row := range draft.SourceAllocations {
			row.Value = marketOrderCopyValue(row.Value)
			m.SourceAllocations[i] = row
		}
	}
	if err = ValidateMarketOrderManifest(m); err != nil {
		return MarketOrderManifest{}, err
	}
	return m, nil
}

func marketOrderCopyAssets(assets []Asset) []Asset {
	out := append([]Asset{}, assets...)
	sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
	return out
}

func marketOrderCopyValue(value MarketOrderValue) MarketOrderValue {
	return MarketOrderValue{Lovelace: value.Lovelace, Assets: marketOrderCopyAssets(value.Assets)}
}

func marketOrderQuantity(raw string, positive bool) (*big.Int, error) {
	return marketOrderBoundedQuantity(raw, positive, false)
}

func marketOrderBoundedQuantity(raw string, positive, aggregate bool) (*big.Int, error) {
	digits := 20
	if aggregate {
		digits = 24
	}
	if raw == "" || len(raw) > digits || len(raw) > 1 && raw[0] == '0' || !Decimal.MatchString(raw) {
		return nil, errors.New("market quantity must be a bounded canonical decimal")
	}
	n, ok := new(big.Int).SetString(raw, 10)
	if !ok || positive && n.Sign() == 0 || aggregate && n.Cmp(marketOrderMaxAggregate) > 0 || !aggregate && !n.IsUint64() {
		return nil, errors.New("market quantity is outside its bound")
	}
	return n, nil
}

func marketOrderAssets(assets []Asset) (map[string]*big.Int, error) {
	return marketOrderBoundedAssets(assets, false)
}

func marketOrderBoundedAssets(assets []Asset, aggregate bool) (map[string]*big.Int, error) {
	if len(assets) > marketOrderMaxAssets {
		return nil, errors.New("market asset list exceeds its bound")
	}
	out := make(map[string]*big.Int, len(assets))
	for i, asset := range assets {
		if !Unit.MatchString(asset.Unit) || asset.Unit != strings.ToLower(asset.Unit) || i > 0 && assets[i-1].Unit >= asset.Unit {
			return nil, errors.New("market units must be canonical, unique and sorted")
		}
		quantity, err := marketOrderBoundedQuantity(asset.Quantity, true, aggregate)
		if err != nil {
			return nil, err
		}
		out[asset.Unit] = quantity
	}
	return out, nil
}

func marketOrderValue(value MarketOrderValue) (map[string]*big.Int, error) {
	return marketOrderBoundedValue(value, false)
}

func marketOrderBoundedValue(value MarketOrderValue, aggregate bool) (map[string]*big.Int, error) {
	coins, err := marketOrderQuantity(value.Lovelace, false)
	if err != nil {
		return nil, err
	}
	amounts, err := marketOrderBoundedAssets(value.Assets, aggregate)
	if err != nil {
		return nil, err
	}
	amounts[""] = coins
	return amounts, nil
}

func marketOrderAddress(address, network string) error {
	a, err := Address(address, network, false)
	// Parsing validates the original bech32 checksum, HRP and complete payload.
	// Address.String/Bytes normalize padded pointer varints, so comparing a
	// re-encoding would discard a valid original full address identity.
	if err != nil || a.Type() > common.AddressTypeScriptNone || address != strings.ToLower(address) || common.CheckAddressFullyConsumed(a) != nil || common.CheckAddressPointerInRange(a) != nil {
		return errors.New("market recipient must be a canonical ledger address on its network")
	}
	return nil
}

func marketOrderAdd(total, value map[string]*big.Int) {
	for unit, quantity := range value {
		if total[unit] == nil {
			total[unit] = new(big.Int)
		}
		total[unit].Add(total[unit], quantity)
	}
}

func marketOrderPositive(value map[string]*big.Int) bool {
	for _, quantity := range value {
		if quantity.Sign() > 0 {
			return true
		}
	}
	return false
}

func marketOrderEqual(left, right map[string]*big.Int, includeADA bool) bool {
	for _, pair := range [][2]map[string]*big.Int{{left, right}, {right, left}} {
		for unit, quantity := range pair[0] {
			if unit == "" && !includeADA {
				continue
			}
			other := pair[1][unit]
			if other == nil {
				if quantity.Sign() != 0 {
					return false
				}
			} else if quantity.Cmp(other) != 0 {
				return false
			}
		}
	}
	return true
}

func ValidateMarketOrderManifest(m MarketOrderManifest) error {
	if m.Version != MarketOrderManifestVersion || m.Network != "mainnet" && m.Network != "preprod" && m.Network != "preview" {
		return errors.New("invalid market manifest version or network")
	}
	id, err := CanonicalMarketOrderID(m.Profile, m.Source.Ref)
	if err != nil || m.OrderID != id || !Hash.MatchString(m.Source.DatumHash) || m.Source.DatumHash != strings.ToLower(m.Source.DatumHash) {
		return errors.New("market manifest source identity differs")
	}
	profile, err := MarketProfileForAddress(m.Source.Address, m.Network)
	if err != nil || profile.ID != m.Profile || marketOrderAddress(m.Source.Address, m.Network) != nil {
		return errors.New("market manifest source deployment differs")
	}
	if !Policy.MatchString(m.MakerAuthority) || m.MakerAuthority != strings.ToLower(m.MakerAuthority) || marketOrderAddress(m.RefundAddress, m.Network) != nil {
		return errors.New("invalid market maker authority or refund address")
	}
	source, err := marketOrderValue(m.Source.Value)
	if err != nil || source[""] == nil || source[""].Sign() <= 0 {
		return errors.New("invalid complete market source Value")
	}
	if m.Offered == nil || m.Obligations == nil || len(m.Obligations) > marketOrderMaxRows || len(m.SourceAllocations) > marketOrderMaxRows {
		return errors.New("invalid market manifest rows")
	}
	offered, err := marketOrderBoundedAssets(m.Offered, len(m.WalletFunding) > 0)
	if err != nil {
		return err
	}
	funding, fundingAddresses := map[string]*big.Int{}, map[string]bool{}
	if len(m.WalletFunding) > 80 || len(m.WalletFunding) > 0 && m.SourceAllocations == nil {
		return errors.New("wallet supplementation requires complete source allocations")
	}
	for _, row := range m.WalletFunding {
		value, err := marketOrderBoundedValue(row.Value, true)
		if err != nil || value[""] == nil || value[""].Sign() != 0 || !marketOrderPositive(value) || fundingAddresses[row.Address] {
			return errors.New("invalid explicit wallet native supplementation")
		}
		if _, err := Address(row.Address, m.Network, true); err != nil {
			return errors.New("wallet supplementation requires a key payment address")
		}
		fundingAddresses[row.Address] = true
		marketOrderAdd(funding, value)
	}
	available := map[string]*big.Int{}
	marketOrderAdd(available, source)
	marketOrderAdd(available, funding)
	for unit, quantity := range offered {
		if available[unit] == nil || available[unit].Cmp(quantity) < 0 {
			return errors.New("market offered quantity is absent from its source")
		}
	}
	for i, row := range m.Obligations {
		if row.PayoutIndex != uint32(i) || marketOrderAddress(row.Address, m.Network) != nil || len(row.Wildcards) > marketOrderMaxAssets {
			return errors.New("invalid indexed market payout")
		}
		exact, err := marketOrderBoundedValue(row.Exact, true)
		if err != nil {
			return err
		}
		if !marketOrderPositive(exact) && len(row.Wildcards) == 0 {
			return errors.New("market payout has no positive obligation")
		}
		for j, wildcard := range row.Wildcards {
			if !Policy.MatchString(wildcard.PolicyID) || wildcard.PolicyID != strings.ToLower(wildcard.PolicyID) || j > 0 && row.Wildcards[j-1].PolicyID >= wildcard.PolicyID {
				return errors.New("market wildcard policies must be canonical, unique and sorted")
			}
			if _, err = marketOrderBoundedQuantity(wildcard.Quantity, true, true); err != nil {
				return err
			}
		}
	}
	if m.SourceAllocations == nil {
		return nil
	}
	allocated, received := map[string]*big.Int{}, map[string]*big.Int{}
	for _, row := range m.SourceAllocations {
		value, err := marketOrderValue(row.Value)
		if err != nil || !marketOrderPositive(value) {
			return errors.New("invalid market source allocation Value")
		}
		switch row.Role {
		case MarketOrderBurn:
			if row.Address != "" || value[""].Sign() != 0 {
				return errors.New("market burns cannot name a recipient or burn ADA")
			}
		case MarketOrderTaker, MarketOrderMaker, MarketOrderProtocol, MarketOrderContinuation:
			if marketOrderAddress(row.Address, m.Network) != nil || row.Role == MarketOrderMaker && row.Address != m.RefundAddress {
				return errors.New("invalid market source allocation recipient")
			}
		default:
			return errors.New("unknown market source allocation role")
		}
		marketOrderAdd(allocated, value)
		if row.Role == MarketOrderTaker {
			marketOrderAdd(received, value)
		}
	}
	marketOrderAdd(received, funding)
	if !marketOrderEqual(source, allocated, true) || !marketOrderEqual(offered, received, false) {
		return errors.New("market source allocations must partition the complete source and offered assets")
	}
	return nil
}

// ResolveMarketOrderPayments materializes each ordered recipient aggregate.
// Exact quantities and explicit wildcard selections are additive. Source Value
// is never deducted: source allocations and independently funded payments have
// different roles, which the final transaction validator must prove separately.
// A payment may require several Word64 outputs; split it before constructing
// physical outputs, then apply minimum ADA and transaction-wide output limits.
func ResolveMarketOrderPayments(m MarketOrderManifest, selections []MarketOrderPaymentSelection) ([]MarketOrderPayment, error) {
	if err := ValidateMarketOrderManifest(m); err != nil {
		return nil, err
	}
	wanted := map[uint32]map[string]*big.Int{}
	for _, row := range m.Obligations {
		wanted[row.PayoutIndex] = map[string]*big.Int{}
		for _, wildcard := range row.Wildcards {
			wanted[row.PayoutIndex][wildcard.PolicyID], _ = marketOrderBoundedQuantity(wildcard.Quantity, true, true)
		}
	}
	if len(selections) > marketOrderMaxRows*marketOrderMaxAssets {
		return nil, errors.New("market payment selection exceeds its bound")
	}
	selected := map[uint32]map[string]map[string]*big.Int{}
	for _, selection := range selections {
		required := wanted[selection.PayoutIndex][selection.PolicyID]
		if required == nil || len(selection.Assets) == 0 {
			return nil, errors.New("market selection does not identify an authenticated wildcard")
		}
		if selected[selection.PayoutIndex] == nil {
			selected[selection.PayoutIndex] = map[string]map[string]*big.Int{}
		}
		if selected[selection.PayoutIndex][selection.PolicyID] != nil {
			return nil, errors.New("duplicate market wildcard selection")
		}
		value, err := marketOrderBoundedAssets(selection.Assets, true)
		if err != nil {
			return nil, err
		}
		total := new(big.Int)
		for unit, quantity := range value {
			if unit[:56] != selection.PolicyID {
				return nil, errors.New("market wildcard selection contains another policy")
			}
			total.Add(total, quantity)
		}
		if total.Cmp(required) != 0 {
			return nil, errors.New("market wildcard selection differs from its exact required quantity")
		}
		selected[selection.PayoutIndex][selection.PolicyID] = value
	}
	payments := make([]MarketOrderPayment, 0, len(m.Obligations))
	for _, row := range m.Obligations {
		value, _ := marketOrderBoundedValue(row.Exact, true)
		for _, wildcard := range row.Wildcards {
			choice := selected[row.PayoutIndex][wildcard.PolicyID]
			if choice == nil {
				return nil, errors.New("market wildcard requires an explicit payment selection")
			}
			marketOrderAdd(value, choice)
		}
		assets := []Asset{}
		for unit, quantity := range value {
			if quantity.Cmp(marketOrderMaxAggregate) > 0 {
				return nil, fmt.Errorf("market payout %d exceeds its recipient aggregate bound", row.PayoutIndex)
			}
			if unit != "" {
				assets = append(assets, Asset{Unit: unit, Quantity: quantity.String()})
			}
		}
		if len(assets) > marketOrderMaxAssets {
			return nil, errors.New("materialized market asset list exceeds its bound")
		}
		sort.Slice(assets, func(i, j int) bool { return assets[i].Unit < assets[j].Unit })
		payments = append(payments, MarketOrderPayment{PayoutIndex: row.PayoutIndex, Address: row.Address, Value: MarketOrderValue{Lovelace: value[""].String(), Assets: assets}})
	}
	return payments, nil
}

// SplitMarketOrderPayment splits an aggregate into at most 256 quantity chunks.
// Requested ADA appears only on the first chunk. Callers must fund each chunk's
// minimum ADA and enforce the transaction's total output/size limits separately.
// This helper does not authenticate a protocol or authorize source Value reuse.
func SplitMarketOrderPayment(payment MarketOrderPayment) ([]MarketOrderPayment, error) {
	a, err := common.NewAddress(payment.Address)
	if err != nil || a.NetworkId() > 1 || payment.PayoutIndex >= marketOrderMaxRows {
		return nil, errors.New("invalid indexed market payment")
	}
	network := "preprod"
	if a.NetworkId() == 1 {
		network = "mainnet"
	}
	if marketOrderAddress(payment.Address, network) != nil {
		return nil, errors.New("invalid market payment address")
	}
	value, err := marketOrderBoundedValue(payment.Value, true)
	if err != nil || !marketOrderPositive(value) {
		return nil, errors.New("invalid market payment Value")
	}
	count := 1
	for unit, quantity := range value {
		if unit == "" {
			continue
		}
		chunks := new(big.Int).Add(new(big.Int).Set(quantity), new(big.Int).Sub(new(big.Int).Set(marketOrderWord64), big.NewInt(1)))
		chunks.Quo(chunks, marketOrderWord64)
		if !chunks.IsUint64() || chunks.Uint64() > marketOrderMaxChunks {
			return nil, errors.New("market payment exceeds its physical output bound")
		}
		count = max(count, int(chunks.Uint64()))
	}
	payments := make([]MarketOrderPayment, count)
	for i := range count {
		coins := "0"
		if i == 0 {
			coins = payment.Value.Lovelace
		}
		assets := []Asset{}
		for _, asset := range payment.Value.Assets {
			remaining := value[asset.Unit]
			if remaining.Sign() == 0 {
				continue
			}
			chunk := new(big.Int).Set(remaining)
			if chunk.Cmp(marketOrderWord64) > 0 {
				chunk.Set(marketOrderWord64)
			}
			assets = append(assets, Asset{Unit: asset.Unit, Quantity: chunk.String()})
			remaining.Sub(remaining, chunk)
		}
		payments[i] = MarketOrderPayment{PayoutIndex: payment.PayoutIndex, Address: payment.Address, Value: MarketOrderValue{Lovelace: coins, Assets: assets}}
	}
	return payments, nil
}
