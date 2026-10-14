package indexer

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

type historyTransaction struct {
	ID                  string
	Inputs              []cardano.Ref
	Outputs             []provider.Match
	Mints               map[string]*big.Int
	Metadata            store.Document
	MetadataUnsupported bool
	Datums              map[string]string
	Redeemers           map[int]string
}

// Ogmios returns ledger-applied transactions, including phase-2 failures.
// A failed transaction consumes collateral only: ordinary outputs, mint and
// redeemers must never be applied. Collateral return keeps the ledger index
// len(ordinary outputs), rather than being renumbered to zero.
func decodeHistoryTransaction(raw store.Document, b Block, network string) (historyTransaction, error) {
	t := historyTransaction{ID: strings.ToLower(store.String(raw, "id")), Outputs: []provider.Match{}, Mints: map[string]*big.Int{}, Metadata: store.Document{}, Datums: map[string]string{}, Redeemers: map[int]string{}}
	if !cardano.Hash.MatchString(t.ID) {
		return t, errors.New("invalid history transaction id")
	}
	spends := store.String(raw, "spends")
	if spends != "inputs" && spends != "collaterals" {
		return t, errors.New("missing ledger transaction outcome")
	}
	inputKey := "inputs"
	if spends == "collaterals" {
		inputKey = "collaterals"
	}
	inputs, ok := raw[inputKey].([]any)
	if !ok {
		return t, errors.New("missing history inputs")
	}
	seen := map[string]bool{}
	for _, v := range inputs {
		d := mapOf(v)
		n, valid := strictInteger(d["index"])
		ref := cardano.Ref{TxHash: strings.ToLower(store.String(mapOf(d["transaction"]), "id")), Index: uint32(n)}
		if !valid || n < 0 || n > 65535 || !cardano.Hash.MatchString(ref.TxHash) || seen[ref.String()] {
			return t, errors.New("invalid history input")
		}
		seen[ref.String()] = true
		t.Inputs = append(t.Inputs, ref)
	}
	// Redeemer indices refer to canonical ledger input ordering, not wire order.
	sort.Slice(t.Inputs, func(i, j int) bool {
		a, c := t.Inputs[i], t.Inputs[j]
		if a.TxHash == c.TxHash {
			return a.Index < c.Index
		}
		return a.TxHash < c.TxHash
	})
	// Ogmios 7 omits this key for an empty ledger output list. A present
	// malformed value still rejects the block rather than losing evidence.
	value, present := raw["outputs"]
	outputs, ok := value.([]any)
	if (present && !ok) || len(outputs) > 65535 {
		return t, errors.New("invalid history outputs")
	}
	offset := 0
	if spends == "collaterals" {
		offset = len(outputs)
		outputs = nil
		if v := raw["collateralReturn"]; v != nil {
			outputs = []any{v}
		}
	}
	for i, v := range outputs {
		m, err := historyOutput(mapOf(v), t.ID, uint32(offset+i), b, network)
		if err != nil {
			return t, err
		}
		t.Outputs = append(t.Outputs, m)
	}
	if spends == "collaterals" {
		return t, nil
	}
	var err error
	t.Mints, err = MintUnits(Block{Transactions: []store.Document{raw}})
	if err != nil {
		return t, err
	}
	if d := raw["datums"]; d != nil {
		values := mapOf(d)
		if values == nil {
			return t, errors.New("invalid witness datums")
		}
		for hash, v := range values {
			datum, ok := v.(string)
			if !ok || !cardano.Hash.MatchString(hash) {
				return t, errors.New("invalid witness datum")
			}
			bytes, err := cardano.Bytes(datum)
			if err != nil {
				return t, err
			}
			sum := blake2b.Sum256(bytes)
			if hex.EncodeToString(sum[:]) != hash {
				return t, errors.New("witness datum hash mismatch")
			}
			t.Datums[hash] = datum
		}
	}
	if raw["redeemers"] != nil {
		values, ok := raw["redeemers"].([]any)
		if !ok {
			return t, errors.New("invalid history redeemers")
		}
		for _, v := range values {
			d := mapOf(v)
			validator := mapOf(d["validator"])
			if store.String(validator, "purpose") != "spend" {
				continue
			}
			n, valid := strictInteger(validator["index"])
			datum := store.String(d, "redeemer")
			if !valid || n < 0 || n >= int64(len(t.Inputs)) || t.Redeemers[int(n)] != "" {
				return t, errors.New("invalid spending redeemer index")
			}
			if _, err := cardano.Bytes(datum); err != nil {
				return t, err
			}
			t.Redeemers[int(n)] = datum
		}
	}
	labels := mapOf(mapOf(raw["metadata"])["labels"])
	for _, key := range []string{"721", "0"} {
		label := mapOf(labels[key])
		if label == nil {
			continue
		}
		if v, ok := label["json"]; ok {
			if historyMetadataShape(v, 0) {
				t.Metadata[key] = v
			} else {
				t.MetadataUnsupported = true
			}
			continue
		}
		if cbor := store.String(label, "cbor"); cbor != "" {
			// Retain byte limits independently from application interpretation.
			// Unsupported display metadata cannot reject an authenticated block.
			bytes, e := cardano.Bytes(cbor)
			if e != nil {
				return t, e
			}
			var value any
			if e = cardano.Decode(bytes, &value); e != nil {
				t.MetadataUnsupported = true
				continue
			}
			t.Metadata[key] = historyMetadataCBOR(value)
		}
	}
	return t, nil
}

func historyOutput(d store.Document, hash string, index uint32, b Block, network string) (provider.Match, error) {
	m := provider.Match{TxHash: hash, Index: index, Address: store.String(d, "address"), Created: &provider.Point{Slot: b.Slot, Hash: b.Hash}, DatumHash: store.String(d, "datumHash")}
	if _, err := cardano.Address(m.Address, network, false); err != nil {
		a, parseErr := common.NewAddress(m.Address)
		// Bootstrap addresses have their own checked CBOR/base58 representation;
		// never accept a string solely because it resembles a Byron prefix.
		if parseErr != nil || a.Type() != common.AddressTypeByron {
			return m, errors.New("invalid history output address")
		}
	}
	value := mapOf(d["value"])
	coins := JoinText(mapOf(value["ada"])["lovelace"])
	if !cardano.Decimal.MatchString(coins) || len(coins) > 20 {
		return m, errors.New("invalid history lovelace")
	}
	m.Value.Coins = json.Number(coins)
	m.Value.Assets = map[string]json.Number{}
	for policy, v := range value {
		if policy == "ada" {
			continue
		}
		if !cardano.Policy.MatchString(policy) || mapOf(v) == nil {
			return m, errors.New("invalid history asset policy")
		}
		for name, q := range mapOf(v) {
			unit := strings.ToLower(policy + name)
			amount := JoinText(q)
			if !cardano.Unit.MatchString(unit) || !cardano.Decimal.MatchString(amount) || len(amount) > 20 {
				return m, errors.New("invalid history output asset")
			}
			if _, duplicate := m.Value.Assets[unit]; duplicate {
				return m, errors.New("duplicate history output asset")
			}
			m.Value.Assets[unit] = json.Number(amount)
		}
	}
	if datum := store.String(d, "datum"); datum != "" {
		if _, err := cardano.Bytes(datum); err != nil {
			return m, err
		}
		m.Datum = datum
		m.DatumType = "inline"
	} else if m.DatumHash != "" {
		if !cardano.Hash.MatchString(m.DatumHash) {
			return m, fmt.Errorf("invalid history datum hash")
		}
		m.DatumType = "hash"
	}
	return m, nil
}

// CIP-25 v2 policy/asset map keys may be CBOR byte strings. Keep their exact
// hex identity, while ordinary text metadata keys remain readable strings.
func historyMetadataCBOR(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := store.Document{}
		for key, value := range x {
			var name string
			switch k := key.(type) {
			case string:
				name = k
			case cbor.ByteString:
				name = hex.EncodeToString([]byte(k))
			default:
				name = fmt.Sprint(k)
			}
			out[name] = historyMetadataCBOR(value)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, value := range x {
			out[i] = historyMetadataCBOR(value)
		}
		return out
	default:
		return plutusJSON(v)
	}
}

// Ogmios can supply the same label as decoded JSON or CBOR. Keep NFT shape
// admission independent of that wire choice, without rejecting ledger history.
func historyMetadataShape(value any, depth int) bool {
	switch v := value.(type) {
	case map[string]any:
		if depth >= 32 || len(v) > 4096 {
			return false
		}
		for _, child := range v {
			if !historyMetadataShape(child, depth+1) {
				return false
			}
		}
	case []any:
		if depth >= 32 || len(v) > 4096 {
			return false
		}
		for _, child := range v {
			if !historyMetadataShape(child, depth+1) {
				return false
			}
		}
	}
	return true
}
