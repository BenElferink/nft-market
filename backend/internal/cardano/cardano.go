// Package cardano is the only ledger/CBOR boundary in the backend.
package cardano

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

var Hex = regexp.MustCompile(`^(?:[a-fA-F0-9]{2})+$`)
var Policy = regexp.MustCompile(`^[a-fA-F0-9]{56}$`)
var Unit = regexp.MustCompile(`^[a-fA-F0-9]{56}(?:[a-fA-F0-9]{2}){0,32}$`)
var Hash = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
var Decimal = regexp.MustCompile(`^[0-9]+$`)
var decode, _ = cbor.DecOptions{DupMapKey: cbor.DupMapKeyEnforcedAPF, MaxNestedLevels: 32, MaxArrayElements: 4096, MaxMapPairs: 4096, IntDec: cbor.IntDecConvertNone}.DecMode()
var encode, _ = cbor.CanonicalEncOptions().EncMode()

// Witness maps contain original signed/hash-authenticated Plutus CBOR, which
// may use indefinite lists. Rewrap the map without normalizing those bytes.
var witnessEncode, _ = cbor.EncOptions{Sort: cbor.SortCanonical, IndefLength: cbor.IndefLengthAllowed}.EncMode()

func Decode(data []byte, out any) error {
	if len(data) == 0 || len(data) > 100000 {
		return errors.New("CBOR exceeds limit")
	}
	return decode.Unmarshal(data, out)
}
func Encode(v any) ([]byte, error) { return encode.Marshal(v) }
func Bytes(raw string) ([]byte, error) {
	if !Hex.MatchString(raw) || len(raw) > 200000 {
		return nil, errors.New("invalid CBOR hex")
	}
	return hex.DecodeString(raw)
}
func KeyHash(data []byte) string {
	h, _ := blake2b.New(28, nil)
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}
func NetworkID(network string) uint8 {
	if network == "mainnet" {
		return 1
	}
	return 0
}
func Address(raw, network string, wallet bool) (common.Address, error) {
	a, e := common.NewAddress(raw)
	if e != nil {
		return a, errors.New("invalid Cardano address")
	}
	if a.NetworkId() != uint(NetworkID(network)) {
		return a, errors.New("wallet network does not match the deployment")
	}
	if wallet {
		if _, ok := a.PayloadPayload().(common.AddressPayloadKeyHash); !ok {
			return a, errors.New("a payment-key wallet address is required")
		}
	}
	return a, nil
}
func FromKeys(payment, stake, network string) (string, error) {
	p, e := hex.DecodeString(payment)
	if e != nil || len(p) != 28 {
		return "", errors.New("invalid payment key")
	}
	var s []byte
	t := uint8(common.AddressTypeKeyNone)
	if stake != "" {
		s, e = hex.DecodeString(stake)
		if e != nil || len(s) != 28 {
			return "", errors.New("invalid stake key")
		}
		t = common.AddressTypeKeyKey
	}
	a, e := common.NewAddressFromParts(t, NetworkID(network), p, s)
	return a.String(), e
}
func Stake(raw string) string {
	a, e := common.NewAddress(raw)
	if e != nil {
		return ""
	}
	s := a.StakeAddress()
	if s == nil {
		return ""
	}
	return s.String()
}
func Enterprise(raw string) string {
	a, e := common.NewAddress(raw)
	if e != nil {
		return ""
	}
	p, ok := a.PayloadPayload().(common.AddressPayloadKeyHash)
	if !ok {
		return ""
	}
	v, e := common.NewAddressFromParts(common.AddressTypeKeyNone, uint8(a.NetworkId()), p.Hash[:], nil)
	if e != nil {
		return ""
	}
	return v.String()
}
func VerifyRelease(r *config.Release) error {
	if r == nil {
		return nil
	}
	for _, name := range []string{"registry", "ask", "bid"} {
		s := r.Scripts[name]
		b, e := Bytes(s.CBOR)
		if e != nil {
			return e
		}
		hash := common.PlutusV3Script(b).Hash()
		if hash.String() != s.Hash {
			return fmt.Errorf("%s script hash does not match its bytes", name)
		}
		a, e := common.NewAddressFromParts(common.AddressTypeScriptNone, NetworkID(r.Network), hash[:], nil)
		if e != nil || a.String() != s.Address {
			return fmt.Errorf("%s script address mismatch", name)
		}
	}
	a, e := Address(r.ServiceAddress, r.Network, true)
	if e != nil {
		return e
	}
	if r.ServiceFeeVersion != "" && r.ServiceFeeVersion != "holder-v1" {
		return errors.New("unsupported service fee release version")
	}
	if r.ServiceFeeVersion == "holder-v1" {
		if !Policy.MatchString(r.FeeAuthorizationKeyHash) || a.Type() != common.AddressTypeKeyNone || r.FeeAuthorizationKeyHash == a.PaymentKeyHash().String() {
			return errors.New("holder release requires separate pinned authorization key and enterprise treasury address")
		}
	} else if r.FeeAuthorizationKeyHash != "" {
		return errors.New("legacy release cannot introduce an authorization key")
	}
	return nil
}
func VerifyScript(s *Script, hash string) error {
	actual, e := ScriptHash(s)
	if e != nil {
		return e
	}
	if actual != hash {
		return errors.New("script bytes do not match their hash")
	}
	return nil
}

func ScriptHash(s *Script) (string, error) {
	b, e := Bytes(s.CBOR)
	if e != nil {
		return "", e
	}
	var actual string
	switch s.Language {
	case "PlutusV1":
		actual = common.PlutusV1Script(b).Hash().String()
	case "PlutusV2":
		actual = common.PlutusV2Script(b).Hash().String()
	case "PlutusV3":
		actual = common.PlutusV3Script(b).Hash().String()
	case "Native":
		var native common.NativeScript
		if e = Decode(b, &native); e != nil {
			return "", e
		}
		actual = native.Hash().String()
	default:
		return "", errors.New("unsupported script language")
	}
	return actual, nil
}

type Ref struct {
	TxHash string `json:"txHash"`
	Index  uint32 `json:"index"`
}

func (r Ref) String() string { return fmt.Sprintf("%s#%d", r.TxHash, r.Index) }

type Asset struct {
	Unit     string `json:"unit"`
	Quantity string `json:"quantity"`
}
type Script struct {
	CBOR     string `json:"cbor"`
	Language string `json:"language"`
}
type UTxO struct {
	Ref
	Address         string  `json:"address"`
	Lovelace        string  `json:"lovelace"`
	Assets          []Asset `json:"assets"`
	Datum           any     `json:"datum,omitempty"`
	DatumHash       string  `json:"datumHash,omitempty"`
	DatumType       string  `json:"datumType,omitempty"`
	ReferenceScript *Script `json:"referenceScript,omitempty"`
	CreatedSlot     int64   `json:"createdSlot,omitempty"`
	SpentSlot       int64   `json:"spentSlot,omitempty"`
	SpentTx         string  `json:"spentTx,omitempty"`
}

func (u UTxO) Quantity(unit string) *big.Int {
	if unit == "lovelace" {
		n, _ := new(big.Int).SetString(u.Lovelace, 10)
		if n != nil {
			return n
		}
	}
	for _, a := range u.Assets {
		if a.Unit == unit {
			n, _ := new(big.Int).SetString(a.Quantity, 10)
			if n != nil {
				return n
			}
		}
	}
	return new(big.Int)
}
func IsNFT(unit, quantity string) bool {
	if !Unit.MatchString(unit) || quantity != "1" {
		return false
	}
	name := strings.ToLower(unit[56:])
	return !strings.HasPrefix(name, "000643b0") && !strings.HasPrefix(name, "0014df10") && !strings.HasPrefix(name, "001bc280")
}
func DisplayName(name, fallback string) string {
	payload := strings.ToLower(strings.TrimSpace(name))
	if len(payload) >= 8 {
		for _, label := range []string{"000643b0", "000de140", "0014df10", "001bc280"} {
			if strings.HasPrefix(payload, label) {
				payload = payload[8:]
				break
			}
		}
	}
	if payload == "" {
		if fallback != "" {
			return fallback
		}
		return name
	}
	b, e := hex.DecodeString(payload)
	if e != nil || !utf8.Valid(b) {
		return payload
	}
	text := string(b)
	for _, r := range text {
		if (r < 9) || (r == 11) || (r == 12) || (r >= 14 && r <= 31) || r == 0xfffd {
			return payload
		}
	}
	return text
}

func Constr(v any) (uint64, []any, bool) {
	tag, ok := v.(cbor.Tag)
	if !ok {
		return 0, nil, false
	}
	fields, ok := tag.Content.([]any)
	if !ok {
		return 0, nil, false
	}
	if tag.Number >= 121 && tag.Number <= 127 {
		return tag.Number - 121, fields, true
	}
	if tag.Number >= 1280 && tag.Number <= 1400 {
		return tag.Number - 1280 + 7, fields, true
	}
	// General Plutus constructors carry [uint64 alternative, fields]. This is
	// a semantic view only: retain authenticated original CBOR for hashing,
	// script integrity, evaluation and signing, including nonminimal lengths.
	if tag.Number == 102 && len(fields) == 2 {
		index := integer(fields[0])
		arguments, valid := fields[1].([]any)
		if index != nil && index.IsUint64() && valid {
			return index.Uint64(), arguments, true
		}
	}
	return 0, nil, false
}
func Datum(raw any) (any, error) {
	s, ok := raw.(string)
	if !ok {
		return raw, nil
	}
	b, e := Bytes(s)
	if e != nil {
		return nil, e
	}
	var d any
	e = Decode(b, &d)
	return d, e
}
func integer(v any) *big.Int {
	switch n := v.(type) {
	case uint64:
		return new(big.Int).SetUint64(n)
	case int64:
		return big.NewInt(n)
	case big.Int:
		return new(big.Int).Set(&n)
	case *big.Int:
		return new(big.Int).Set(n)
	}
	return nil
}
func hexField(v any, size int) string {
	b, ok := v.([]byte)
	if !ok || (size >= 0 && len(b) != size) {
		return ""
	}
	return hex.EncodeToString(b)
}
func option(v any) (string, bool) {
	i, f, ok := Constr(v)
	if !ok {
		return "", false
	}
	if i == 1 && len(f) == 0 {
		return "", true
	}
	if i == 0 && len(f) == 1 {
		s := hexField(f[0], 28)
		return s, s != ""
	}
	return "", false
}

type Ask struct {
	Seller, Stake, Policy, Name string
	Price                       *big.Int
	MaxRoyaltyBPS               *big.Int
	Continuation                *Ref
}

type PayTag struct {
	Ref  Ref
	Role int64
}

func DecodePayTag(raw any) (*PayTag, error) {
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 2 {
		return nil, errors.New("invalid payment tag")
	}
	reference, parts, ok := Constr(f[0])
	if !ok || reference != 0 || len(parts) != 2 {
		return nil, errors.New("invalid payment reference")
	}
	hash := hexField(parts[0], 32)
	index := integer(parts[1])
	role, fields, ok := Constr(f[1])
	if hash == "" || index == nil || !index.IsUint64() || index.Uint64() > 65535 || !ok || len(fields) != 0 || role > 5 {
		return nil, errors.New("invalid payment tag fields")
	}
	return &PayTag{Ref: Ref{hash, uint32(index.Uint64())}, Role: int64(role)}, nil
}

func DecodeAsk(raw any) (*Ask, error) {
	v, e := Datum(raw)
	if e != nil {
		return nil, e
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 7 {
		return nil, errors.New("invalid Ask datum")
	}
	a := &Ask{Seller: hexField(f[0], 28), Policy: hexField(f[1], 28), Name: hexField(f[2], -1), Price: integer(f[3])}
	a.MaxRoyaltyBPS = integer(f[6])
	if a.MaxRoyaltyBPS == nil || a.MaxRoyaltyBPS.Sign() < 0 || a.MaxRoyaltyBPS.Cmp(big.NewInt(2500)) > 0 {
		return nil, errors.New("invalid seller royalty ceiling")
	}
	a.Stake, ok = option(f[4])
	nameBytes, validName := f[2].([]byte)
	if !ok || !validName || len(nameBytes) > 32 || a.Seller == "" || a.Policy == "" || a.Price == nil || a.Price.Sign() <= 0 {
		return nil, errors.New("invalid Ask fields")
	}
	i, f, ok = Constr(f[5])
	if !ok {
		return nil, errors.New("invalid continuation")
	}
	if i == 1 && len(f) == 0 {
		return a, nil
	}
	if i != 0 || len(f) != 1 {
		return nil, errors.New("invalid continuation")
	}
	i, f, ok = Constr(f[0])
	if !ok || i != 0 || len(f) != 2 {
		return nil, errors.New("invalid continuation reference")
	}
	index := integer(f[1])
	hash := hexField(f[0], 32)
	if hash == "" || index == nil || !index.IsUint64() || index.Uint64() > 65535 {
		return nil, errors.New("invalid continuation reference")
	}
	a.Continuation = &Ref{hash, uint32(index.Uint64())}
	return a, nil
}

type Bid struct {
	Offeror, Stake, Policy, Name, Kind string
	Amount                             *big.Int
}

func DecodeBid(raw any) (*Bid, error) {
	v, e := Datum(raw)
	if e != nil {
		return nil, e
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 4 {
		return nil, errors.New("invalid Bid datum")
	}
	b := &Bid{Offeror: hexField(f[0], 28), Amount: integer(f[1])}
	b.Stake, ok = option(f[3])
	if !ok || b.Offeror == "" || b.Amount == nil || b.Amount.Sign() <= 0 {
		return nil, errors.New("invalid Bid fields")
	}
	i, f, ok = Constr(f[2])
	if !ok || len(f) < 1 {
		return nil, errors.New("invalid Bid target")
	}
	b.Policy = hexField(f[0], 28)
	if b.Policy == "" {
		return nil, errors.New("invalid Bid policy")
	}
	if i == 1 && len(f) == 1 {
		b.Kind = "collection"
		return b, nil
	}
	if i != 0 || len(f) != 2 {
		return nil, errors.New("invalid Bid target")
	}
	b.Name = hexField(f[1], -1)
	nameBytes, validName := f[1].([]byte)
	if !validName || len(nameBytes) > 32 {
		return nil, errors.New("invalid Bid asset")
	}
	b.Kind = "asset"
	return b, nil
}

type Registry struct {
	Policy, Owner, Stake, Next, MetadataHash string
	RoyaltyBPS                               int64
}

func ValidRegistryThread(raw any) bool {
	v, err := Datum(raw)
	if err != nil {
		return false
	}
	index, fields, ok := Constr(v)
	if !ok || index != 0 || len(fields) != 1 {
		return false
	}
	_, valid := option(fields[0])
	return valid
}

func DecodeRegistry(raw any) (*Registry, error) {
	v, e := Datum(raw)
	if e != nil {
		return nil, e
	}
	i, f, ok := Constr(v)
	if !ok || i != 0 || len(f) != 6 {
		return nil, errors.New("invalid Registry datum")
	}
	r := &Registry{Policy: hexField(f[0], 28), Owner: hexField(f[1], 28), MetadataHash: hexField(f[3], 32)}
	n := integer(f[2])
	if n == nil || !n.IsInt64() || n.Sign() < 0 || n.Int64() > 2500 || r.Policy == "" || r.Owner == "" || r.MetadataHash == "" {
		return nil, errors.New("invalid Registry fields")
	}
	r.RoyaltyBPS = n.Int64()
	r.Stake, ok = option(f[4])
	if !ok {
		return nil, errors.New("invalid Registry stake")
	}
	r.Next, ok = option(f[5])
	if !ok {
		return nil, errors.New("invalid Registry next")
	}
	return r, nil
}
func DecodeMarket(venue string, u UTxO, network string, release *config.Release) (store.Document, store.Document, error) {
	if venue == "tokenriot" {
		return TokenRiotMarketDocuments(u, nil, network)
	}
	if venue == "spacebudz" {
		return SpaceBudzMarketDocuments(u, network)
	}
	var seller, policy, name string
	var price *big.Int
	if venue == "aggro" {
		if release == nil || release.Network != network {
			return nil, nil, errors.New("Aggro market output requires the configured release")
		}
		if a, e := DecodeAsk(u.Datum); e == nil {
			if u.Address == "" || u.Address != release.Scripts["ask"].Address {
				return nil, nil, errors.New("Ask datum is not at the configured Ask script")
			}
			seller, _ = FromKeys(a.Seller, a.Stake, network)
			policy = a.Policy
			name = a.Name
			price = a.Price
		} else if b, e := DecodeBid(u.Datum); e == nil {
			// Anyone can create a script output without executing its validator.
			// Advertise only escrow that the supported acceptance flow can spend.
			locked, ok := new(big.Int).SetString(u.Lovelace, 10)
			if u.Address == "" || u.Address != release.Scripts["bid"].Address || u.DatumType != "inline" || !Decimal.MatchString(u.Lovelace) || !ok || locked.Cmp(b.Amount) != 0 || len(u.Assets) != 0 {
				return nil, nil, errors.New("Bid output does not match supported escrow")
			}
			address, _ := FromKeys(b.Offeror, b.Stake, network)
			d := store.Document{"id": "aggro-offer:" + u.Ref.String(), "venue": "aggro", "chain": "cardano", "utxo": u.Ref, "kind": b.Kind, "policyId": b.Policy, "amountLovelace": b.Amount.String(), "offeror": address}
			if b.Kind == "asset" {
				d["assetName"] = b.Name
			}
			return nil, d, nil
		} else {
			return nil, nil, errors.New("unrecognized Aggro datum")
		}
	} else {
		if venue == "cnftio" {
			if listing, offer, handled, err := CNFTAuctionDocuments(u, network); handled {
				return listing, offer, err
			}
		}
		order, err := DecodeForeignOrder(u, network)
		if err != nil {
			return nil, nil, err
		}
		if order.Profile.Venue != venue {
			return nil, nil, errors.New("venue label differs from exact script profile")
		}
		if order.FliprNative != nil {
			return FliprNativeListingDocument(u, order), nil, nil
		}
		if order.CNFT != nil && (order.CNFT.Legacy != nil || order.CNFT.Direct != nil) {
			keys := []string{}
			if release != nil && release.ServiceFeeVersion == "holder-v1" {
				keys = append(keys, release.FeeAuthorizationKeyHash)
			}
			if err = QualifyCNFTValueOrder(u, order.CNFT, keys...); err != nil {
				return nil, nil, err
			}
			order.Policy, order.Name = order.CNFT.Policy, order.CNFT.Name
			order.RecoveryOnly = order.CNFT.RecoveryOnly
			order.Price = new(big.Int).Set(order.CNFT.Price)
		}
		if order.CNFT != nil && order.Kind == "ask" {
			return CNFTListingDocument(u, order), nil, nil
		}
		if order.Kind != "ask" {
			offer := store.Document{"id": venue + "-offer:" + u.Ref.String(), "venue": venue, "chain": "cardano", "utxo": u.Ref, "kind": order.Kind, "policyId": order.Policy, "amountLovelace": order.Price.String(), "offeror": order.Seller, "marketProfile": order.Profile.ID, "marketAddress": u.Address, "marketTerms": order.Terms()}
			if order.RecoveryOnly {
				offer["recoveryOnly"] = true
			}
			if order.CNFT != nil {
				for key, value := range CNFTOfferFields(order) {
					offer[key] = value
				}
			}
			if order.JPGValueOffer != nil {
				offer["marketOrder"] = order.JPGValueOffer.Manifest
			} else if order.Profile.ID == "jpg-v2-swap" {
				// The strict single-target decoder preserves its public identity;
				// the manifest additionally authenticates the complete existing offer.
				if full, e := ParseJPGValueOffer(u, network); e == nil {
					offer["marketOrder"] = full.Manifest
				}
			}
			if order.VenueValue != nil {
				offer["marketOrder"] = order.VenueValue.Manifest
			}
			if order.LegacyJPGValue != nil {
				offer["marketOrder"] = order.LegacyJPGValue.Manifest
			}
			if order.Kind == "asset" {
				offer["assetName"] = order.Name
			}
			return nil, offer, nil
		}
		unit := order.Policy + order.Name
		listing := store.Document{"id": venue + ":" + u.Ref.String(), "venue": venue, "chain": "cardano", "utxo": u.Ref, "asset": store.Document{"policyId": order.Policy, "assetName": order.Name, "unit": unit, "quantity": u.Quantity(unit).String()}, "name": DisplayName(order.Name, unit[len(unit)-16:]), "image": "", "priceLovelace": order.Price.String(), "seller": order.Seller, "collectionPolicyId": order.Policy, "marketOwnerKey": order.Owner, "marketProfile": order.Profile.ID, "marketAddress": u.Address, "marketTerms": order.Terms()}
		if order.VenueValue != nil {
			listing["marketOrder"] = order.VenueValue.Manifest
		}
		if order.LegacyNamedValue != nil {
			listing["marketOrder"] = *order.LegacyNamedValue
		}
		if order.JPGV3Basket != nil {
			listing["marketOrder"] = order.JPGV3Basket.Manifest
		}
		if order.LegacyJPGValue != nil {
			listing["marketOrder"] = order.LegacyJPGValue.Manifest
			if len(order.LegacyJPGValue.PriceAssets) > 0 {
				listing["priceAssets"] = order.LegacyJPGValue.PriceAssets
			}
		}
		if order.JPGGeneralValue != nil {
			listing["marketOrder"] = order.JPGGeneralValue.Manifest
			if len(order.JPGGeneralValue.PriceAssets) > 0 {
				listing["priceAssets"] = order.JPGGeneralValue.PriceAssets
			}
		}
		if order.Profile.ID == "jpg-v2-swap" && order.JPGGeneralValue == nil {
			if full, e := ParseJPGPairedSource(u, network); e == nil {
				listing["marketOrder"] = full.Manifest
			}
		}
		if order.JPGValueAsk != nil {
			listing["priceAssets"] = order.JPGValueAsk.PriceAssets
			if order.JPGValueAsk.NativePrice != nil {
				listing["nativePrice"] = order.JPGValueAsk.NativePrice
			}
		}
		if order.RecoveryOnly {
			listing["recoveryOnly"] = true
		}
		return listing, nil, nil
	}
	if price == nil || price.Sign() <= 0 {
		return nil, nil, errors.New("missing listing price")
	}
	candidates := []Asset{}
	for _, a := range u.Assets {
		n, _ := new(big.Int).SetString(a.Quantity, 10)
		if n != nil && n.Sign() > 0 && Unit.MatchString(a.Unit) && (policy == "" || a.Unit == policy+name) {
			candidates = append(candidates, a)
		}
	}
	if len(candidates) == 0 {
		return nil, nil, nil
	}
	picked := candidates[0]
	for _, a := range candidates {
		if a.Quantity == "1" {
			picked = a
			break
		}
	}
	policy = picked.Unit[:56]
	name = picked.Unit[56:]
	listing := store.Document{"id": venue + ":" + u.Ref.String(), "venue": venue, "chain": "cardano", "utxo": u.Ref, "asset": store.Document{"policyId": policy, "assetName": name, "unit": picked.Unit, "quantity": picked.Quantity}, "name": DisplayName(name, picked.Unit[len(picked.Unit)-16:]), "image": "", "priceLovelace": price.String(), "seller": seller, "collectionPolicyId": policy}
	return listing, nil, nil
}

type Transaction struct {
	Ledger                   common.Transaction
	Body, Witness, Auxiliary []byte
	Hash                     string
}

func ParseTransaction(raw string) (*Transaction, error) {
	b, e := Bytes(raw)
	if e != nil {
		return nil, e
	}
	var parts []cbor.RawMessage
	if e = Decode(b, &parts); e != nil || len(parts) != 4 {
		return nil, errors.New("invalid transaction envelope")
	}
	var valid bool
	if e = Decode(parts[2], &valid); e != nil || !valid {
		return nil, errors.New("collateral-only transactions are unsupported")
	}
	var body map[uint64]cbor.RawMessage
	if e = Decode(parts[0], &body); e != nil {
		return nil, e
	}
	var witness map[uint64]cbor.RawMessage
	if e = Decode(parts[1], &witness); e != nil {
		return nil, e
	}
	if _, ok := body[3]; !ok {
		return nil, errors.New("finite transaction validity is required")
	}
	tx, e := ledger.NewTransactionFromCbor(ledger.TxTypeConway, b)
	if e != nil {
		return nil, errors.New("invalid ledger transaction")
	}
	if tx.TTL() == 0 || tx.TTL() <= tx.ValidityIntervalStart() {
		return nil, errors.New("invalid transaction validity interval")
	}
	h := blake2b.Sum256(parts[0])
	return &Transaction{tx, parts[0], parts[1], parts[3], hex.EncodeToString(h[:])}, nil
}
func setElements(raw []byte) ([]cbor.RawMessage, error) {
	var tag cbor.RawTag
	if e := Decode(raw, &tag); e == nil {
		if tag.Number != 258 {
			return nil, errors.New("unsupported CBOR set tag")
		}
		raw = tag.Content
	}
	var rows []cbor.RawMessage
	e := Decode(raw, &rows)
	return rows, e
}
func MergeWitnesses(unsigned, witness string) (string, *Transaction, error) {
	return mergeWitnesses(unsigned, witness, "")
}

// MergeWitnessesBeforeAuthorization accepts exactly the release-pinned authorizer
// as a missing required signer. Every supplied signature is still verified.
func MergeWitnessesBeforeAuthorization(unsigned, witness, authorizationKey string) (string, *Transaction, error) {
	if !Policy.MatchString(authorizationKey) {
		return "", nil, errors.New("invalid authorization key")
	}
	return mergeWitnesses(unsigned, witness, authorizationKey)
}
func mergeWitnesses(unsigned, witness, missingKey string) (string, *Transaction, error) {
	tx, e := ParseTransaction(unsigned)
	if e != nil {
		return "", nil, e
	}
	b, e := Bytes(witness)
	if e != nil {
		return "", nil, e
	}
	var extra, original map[uint64]cbor.RawMessage
	if e = Decode(b, &extra); e != nil {
		return "", nil, e
	}
	if len(extra) != 1 || extra[0] == nil {
		return "", nil, errors.New("wallet witness may contain only key signatures")
	}
	if e = Decode(tx.Witness, &original); e != nil {
		return "", nil, e
	}
	byKey := map[string][]cbor.RawMessage{}
	for _, raw := range [][]byte{original[0], extra[0]} {
		if len(raw) == 0 {
			continue
		}
		rows, e := setElements(raw)
		if e != nil {
			return "", nil, e
		}
		for _, row := range rows {
			var pair [][]byte
			if e = Decode(row, &pair); e != nil || len(pair) != 2 || len(pair[0]) != 32 || len(pair[1]) != 64 {
				return "", nil, errors.New("invalid key witness")
			}
			k := hex.EncodeToString(pair[0])
			if old := byKey[k]; old != nil {
				var previous [][]byte
				Decode(old[0], &previous)
				if !slices.Equal(previous[1], pair[1]) {
					return "", nil, errors.New("conflicting key witnesses")
				}
			}
			byKey[k] = []cbor.RawMessage{row}
		}
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	rows := []cbor.RawMessage{}
	for _, k := range keys {
		rows = append(rows, byKey[k][0])
	}
	encoded, e := witnessEncode.Marshal(cbor.Tag{Number: 258, Content: rows})
	if e != nil {
		return "", nil, e
	}
	original[0] = encoded
	merged, e := witnessEncode.Marshal(original)
	if e != nil {
		return "", nil, e
	}
	signed := common.ReassembleTransactionCbor(tx.Body, merged, true, tx.Auxiliary)
	parsed, e := ParseTransaction(hex.EncodeToString(signed))
	if e != nil {
		return "", nil, e
	}
	if len(parsed.Ledger.Witnesses().Vkey()) == 0 || len(parsed.Ledger.Witnesses().Bootstrap()) > 0 {
		return "", nil, errors.New("wallet key signatures are required")
	}
	if e = common.ValidateVKeyWitnesses(parsed.Ledger); e != nil {
		return "", nil, errors.New("wallet witness does not sign this transaction body")
	}
	if missingKey == "" {
		if e = common.ValidateRequiredVKeyWitnesses(parsed.Ledger); e != nil {
			return "", nil, errors.New("required signer is missing")
		}
	} else {
		present := map[string]bool{}
		for _, w := range parsed.Ledger.Witnesses().Vkey() {
			present[KeyHash(w.Vkey)] = true
		}
		for _, required := range parsed.Ledger.RequiredSigners() {
			if !present[required.String()] && required.String() != missingKey {
				return "", nil, errors.New("required wallet signer is missing")
			}
		}
	}
	return hex.EncodeToString(signed), parsed, nil
}
func VerifyCOSE(message, signatureHex, keyHex, ownerStake string) bool {
	signature, e := Bytes(signatureHex)
	if e != nil {
		return false
	}
	key, e := Bytes(keyHex)
	if e != nil {
		return false
	}
	var parts []cbor.RawMessage
	if e = Decode(signature, &parts); e != nil || len(parts) != 4 {
		return false
	}
	var protected, payload, sig []byte
	if Decode(parts[0], &protected) != nil || Decode(parts[2], &payload) != nil || Decode(parts[3], &sig) != nil || !slices.Equal(payload, []byte(message)) || len(sig) != 64 {
		return false
	}
	var km map[int64]any
	if Decode(key, &km) != nil {
		return false
	}
	pub, ok := km[-2].([]byte)
	if !ok || len(pub) != 32 || integer(km[1]) == nil || integer(km[1]).Int64() != 1 {
		return false
	}
	var headers map[any]any
	if Decode(protected, &headers) != nil {
		return false
	}
	if n := integer(headers[int64(1)]); n == nil {
		if n = integer(headers[uint64(1)]); n == nil || n.Int64() != -8 {
			return false
		}
	} else if n.Int64() != -8 {
		return false
	}
	addressBytes, ok := headers["address"].([]byte)
	if !ok {
		return false
	}
	address, e := common.NewAddressFromBytes(addressBytes)
	if e != nil {
		return false
	}
	owner, e := common.NewAddress(ownerStake)
	if e != nil {
		return false
	}
	expected := ""
	credential, err := owner.RewardAccountCredential()
	if err == nil && credential.CredType == common.CredentialTypeAddrKeyHash {
		expected = hex.EncodeToString(credential.Credential[:])
		if address.String() != ownerStake && Stake(address.String()) != ownerStake {
			return false
		}
	} else {
		if _, ok := owner.PayloadPayload().(common.AddressPayloadKeyHash); !ok {
			return false
		}
		expected = owner.PaymentKeyHash().String()
		if Enterprise(address.String()) != Enterprise(owner.String()) {
			return false
		}
	}
	if expected != KeyHash(pub) {
		return false
	}
	structure, e := Encode([]any{"Signature1", protected, []byte{}, payload})
	return e == nil && ed25519.Verify(pub, structure, sig)
}
