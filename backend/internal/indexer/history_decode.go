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
	"golang.org/x/crypto/blake2b"
)

type historyTransaction struct {
	PolicyScripts            map[string]string
	ID                       string
	Inputs                   []cardano.Ref
	References               []cardano.Ref
	RequiredExtraSignatories []string
	Fee                      *string
	Successful               bool
	Outputs                  []provider.Match
	Mints                    map[string]*big.Int
	Metadata                 store.Document
	MetadataUnsupported      bool
	Datums                   map[string]string
	Redeemers                map[int]string
	MintingRedeemers         map[int]string
	ValidityInterval         *historyValidityInterval
}

// Ogmios returns ledger-applied transactions, including phase-2 failures.
// A failed transaction consumes collateral only: ordinary outputs, mint and
// redeemers must never be applied. Collateral return keeps the ledger index
// len(ordinary outputs), rather than being renumbered to zero.
func decodeHistoryTransaction(raw store.Document, b Block, network string) (historyTransaction, error) {
	t := historyTransaction{ID: strings.ToLower(store.String(raw, "id")), References: []cardano.Ref{}, Outputs: []provider.Match{}, Mints: map[string]*big.Int{}, Metadata: store.Document{}, Datums: map[string]string{}, Redeemers: map[int]string{}}
	if !cardano.Hash.MatchString(t.ID) {
		return t, errors.New("invalid history transaction id")
	}
	spends := store.String(raw, "spends")
	if spends != "inputs" && spends != "collaterals" {
		return t, errors.New("missing ledger transaction outcome")
	}
	t.Successful = spends == "inputs"
	if t.Successful {
		t.PolicyScripts = map[string]string{}
		for hash, value := range mapOf(raw["scripts"]) {
			script := mapOf(value)
			if store.String(script, "language") == "native" {
				t.PolicyScripts[strings.ToLower(hash)] = store.String(script, "cbor")
			}
		}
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
	// Ogmios calls CIP-31 reference inputs `references`. Failed phase-2
	// transactions do not apply their ordinary input/reference evidence.
	if t.Successful {
		if rawFee, present := raw["fee"]; present {
			fee, valid := historyLedgerFee(rawFee)
			if !valid {
				return t, errors.New("invalid history ledger fee")
			}
			t.Fee = &fee
		}
		// This is the body required-signers field, not all vkey witnesses. Missing
		// historical evidence stays nil and cannot authenticate a fill actor.
		if value, present := raw["requiredExtraSignatories"]; present {
			keys, ok := value.([]any)
			if !ok || len(keys) > 65535 {
				return t, errors.New("invalid history required extra signatories")
			}
			t.RequiredExtraSignatories = make([]string, 0, len(keys))
			seenKeys := map[string]bool{}
			for _, value := range keys {
				key, ok := value.(string)
				if !ok || !cardano.Policy.MatchString(key) || key != strings.ToLower(key) || seenKeys[key] {
					return t, errors.New("invalid or duplicate history required extra signatory")
				}
				seenKeys[key] = true
				t.RequiredExtraSignatories = append(t.RequiredExtraSignatories, key)
			}
		}
		if value, present := raw["references"]; present {
			references, ok := value.([]any)
			if !ok || len(references) > 65535 {
				return t, errors.New("invalid history reference inputs")
			}
			// A reference may also be a spent input: the ledger allows that at PV7-8
			// and PV11+, and only PV9-10 enforce disjointness. History comes from
			// node-served chain blocks the ledger already applied, so overlap is
			// accepted in every era.
			seenReferences := map[string]bool{}
			for _, value := range references {
				d := mapOf(value)
				n, valid := strictInteger(d["index"])
				ref := cardano.Ref{TxHash: strings.ToLower(store.String(mapOf(d["transaction"]), "id")), Index: uint32(n)}
				if !valid || n < 0 || n > 65535 || !cardano.Hash.MatchString(ref.TxHash) || seenReferences[ref.String()] || ref.TxHash == t.ID {
					return t, errors.New("invalid or duplicate history reference input")
				}
				seenReferences[ref.String()] = true
				t.References = append(t.References, ref)
			}
		}
	}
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
		if datum, ok := m.Datum.(string); ok && m.DatumType == "inline" {
			// CIP-32 publishes the same preimage as a witness datum. Reuse it
			// for retained hash-only outputs through the existing atomic wake.
			t.Datums[m.DatumHash] = datum
		}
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
	t.MintingRedeemers, t.ValidityInterval, err = decodeHistoryValueEvidence(raw, t.Mints)
	if err != nil {
		return t, err
	}
	labels := mapOf(mapOf(raw["metadata"])["labels"])
	for _, key := range []string{"721", "0"} {
		label := mapOf(labels[key])
		if label == nil {
			continue
		}
		value, supported, err := historyLabelMetadata(label)
		if err != nil {
			return t, err
		}
		if !supported {
			t.MetadataUnsupported = true
			continue
		}
		if value != nil {
			t.Metadata[key] = value
		}
	}
	historySpaceBudzDatums(&t, labels, network)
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
		bytes, err := cardano.Bytes(datum)
		if err != nil {
			return m, err
		}
		// Hash the exact ledger encoding, including non-canonical encodings;
		// application datum interpretation limits must not reject history.
		sum := blake2b.Sum256(bytes)
		hash := hex.EncodeToString(sum[:])
		if m.DatumHash != "" && !strings.EqualFold(m.DatumHash, hash) {
			return m, errors.New("inline datum hash mismatch")
		}
		m.DatumHash = hash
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
