package indexer

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"golang.org/x/crypto/blake2b"
)

// DecodeOriginalBlock validates original, unwrapped block CBOR with the pinned
// codec (including its body hash checks), then produces the same projection
// consumed by the Ogmios history path. No transaction envelope is reconstructed.
func DecodeOriginalBlock(original provider.OriginalBlock, network string) (Block, error) {
	p := original.Original
	if err := p.Verify(); err != nil {
		return Block{}, err
	}
	if p.Key.Network != network || p.Key.Kind != evidence.Block || p.Key.Hash != original.Point.Hash {
		return Block{}, errors.New("native block evidence identity mismatch")
	}
	if original.BlockType > ledger.BlockTypeConway {
		return Block{}, errors.New("unsupported authoritative block era")
	}
	var fields []cbor.RawMessage
	if consumed, err := cbor.Decode(p.CBOR, &fields); err != nil || consumed != len(p.CBOR) {
		return Block{}, errors.New("original block is not one complete CBOR item")
	}
	native, err := ledger.NewBlockFromCbor(original.BlockType, p.CBOR)
	if err != nil {
		return Block{}, fmt.Errorf("invalid original block: %w", err)
	}
	if native.BlockNumber() > math.MaxInt64 || native.SlotNumber() > math.MaxInt64 || native.Hash().String() != original.Point.Hash || int64(native.BlockNumber()) != original.Height || native.PrevHash().String() != original.Ancestor || !bytes.Equal(native.Cbor(), p.CBOR) {
		return Block{}, errors.New("native block header mismatch")
	}
	b := Block{Height: original.Height, Slot: int64(native.SlotNumber()), Hash: native.Hash().String(), Ancestor: native.PrevHash().String(), OriginalEvidence: map[string][]evidence.Payload{}}
	if original.BlockType == ledger.BlockTypeByronEbb {
		b.EpochBoundary, b.Slot = true, -1
		return b, nil
	}
	if b.Slot != original.Point.Slot {
		return Block{}, errors.New("native block slot mismatch")
	}
	var bodies [][]byte
	var componentOffsets *ledger.BlockTransactionOffsets
	if original.BlockType >= ledger.BlockTypeShelley {
		offsets, err := ledger.ExtractTransactionOffsets(p.CBOR)
		if err != nil || len(offsets.Transactions) != len(native.Transactions()) {
			return Block{}, errors.New("native transaction component offsets unavailable")
		}
		componentOffsets = offsets
		for _, loc := range offsets.Transactions {
			if uint64(loc.Body.Offset)+uint64(loc.Body.Length) > uint64(len(p.CBOR)) || loc.Body.Length == 0 {
				return Block{}, errors.New("native transaction body offset outside block")
			}
			bodies = append(bodies, p.CBOR[loc.Body.Offset:loc.Body.Offset+loc.Body.Length])
		}
	}
	for i, tx := range native.Transactions() {
		var body []byte
		if bodies != nil {
			body = bodies[i]
			sum := blake2b.Sum256(body)
			if hex.EncodeToString(sum[:]) != tx.Hash().String() {
				return Block{}, errors.New("native original body hash mismatch")
			}
		}
		// Name the transaction and block so a poison block is identifiable from logs.
		d, err := nativeHistoryTransaction(tx, body)
		if err != nil {
			return Block{}, fmt.Errorf("invalid native history transaction %s in block %d/%s: %w", tx.Hash().String(), b.Slot, b.Hash, err)
		}
		if _, err := decodeHistoryTransaction(d, b, network); err != nil {
			return Block{}, fmt.Errorf("invalid native history transaction %s in block %d/%s: %w", tx.Hash().String(), b.Slot, b.Hash, err)
		}
		b.Transactions = append(b.Transactions, d)
		if componentOffsets != nil {
			loc := componentOffsets.Transactions[i]
			index := uint32(i)
			for _, part := range []struct {
				kind           evidence.Kind
				offset, length uint32
			}{
				{evidence.TransactionBody, loc.Body.Offset, loc.Body.Length},
				{evidence.WitnessSet, loc.Witness.Offset, loc.Witness.Length},
				{evidence.AuxiliaryData, loc.Metadata.Offset, loc.Metadata.Length},
			} {
				if part.length == 0 {
					continue
				}
				if uint64(part.offset)+uint64(part.length) > uint64(len(p.CBOR)) {
					return Block{}, errors.New("original component outside block")
				}
				payload, err := evidence.Capture(evidence.Key{Network: network, Kind: part.kind, Hash: tx.Hash().String()}, p.CBOR[part.offset:part.offset+part.length], evidence.Provenance{Source: p.Provenance.Source, BlockHash: b.Hash, TransactionIndex: &index})
				if err != nil {
					return Block{}, err
				}
				b.OriginalEvidence[tx.Hash().String()] = append(b.OriginalEvidence[tx.Hash().String()], payload)
			}
		}
	}
	return b, nil
}

func nativeHistoryTransaction(tx common.Transaction, body []byte) (store.Document, error) {
	d := store.Document{"id": tx.Hash().String(), "spends": "inputs", "inputs": nativeHistoryRefs(tx.Inputs()), "references": nativeHistoryRefs(tx.ReferenceInputs()), "requiredExtraSignatories": []any{}, "outputs": []any{}, "datums": store.Document{}, "scripts": store.Document{}, "redeemers": []any{}, "mint": store.Document{}, "validityInterval": store.Document{}}
	// All body fields are available from the original block. An absent signer
	// set is provably empty, unlike an absent field in historical provider JSON.
	// Before Conway the ledger decodes this plain CBOR array into a Set, so wire
	// duplicates are legal and collapse. Normalize to that set here; the strict
	// shared validator still rejects duplicates in an already-normalized document.
	signers := make([]string, 0, len(tx.RequiredSigners()))
	for _, key := range tx.RequiredSigners() {
		signers = append(signers, key.String())
	}
	sort.Strings(signers)
	for i, key := range signers {
		if i > 0 && key == signers[i-1] {
			continue
		}
		d["requiredExtraSignatories"] = append(d["requiredExtraSignatories"].([]any), key)
	}
	if fee := tx.Fee(); fee != nil {
		d["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number(fee.String())}}
	}
	for _, out := range tx.Outputs() {
		v, err := nativeHistoryOutput(out)
		if err != nil {
			return nil, err
		}
		d["outputs"] = append(d["outputs"].([]any), v)
	}
	if !tx.IsValid() {
		d["spends"], d["collaterals"] = "collaterals", nativeHistoryRefs(tx.Collateral())
		if out := tx.CollateralReturn(); out != nil {
			v, err := nativeHistoryOutput(out)
			if err != nil {
				return nil, err
			}
			d["collateralReturn"] = v
		}
		return d, nil
	}
	if mint := tx.AssetMint(); mint != nil {
		for _, policy := range mint.Policies() {
			assets := store.Document{}
			for _, name := range mint.Assets(policy) {
				assets[hex.EncodeToString(name)] = json.Number(mint.Asset(policy, name).String())
			}
			d["mint"].(store.Document)[policy.String()] = assets
		}
	}
	if body != nil {
		var fields map[uint]cbor.RawMessage
		if _, err := cbor.DecodeLedgerMap(body, &fields); err != nil {
			return nil, err
		}
		for key, name := range map[uint]string{3: "invalidAfter", 8: "invalidBefore"} {
			if raw, ok := fields[key]; ok {
				var slot uint64
				if _, err := cbor.Decode(raw, &slot); err != nil {
					return nil, err
				}
				d["validityInterval"].(store.Document)[name] = slot
			}
		}
	}
	if w := tx.Witnesses(); w != nil {
		for _, script := range w.NativeScripts() {
			d["scripts"].(store.Document)[script.Hash().String()] = store.Document{"language": "native", "cbor": hex.EncodeToString(script.RawScriptBytes())}
		}
		for _, datum := range w.PlutusData() {
			if len(datum.Cbor()) == 0 {
				return nil, errors.New("original witness datum unavailable")
			}
			d["datums"].(store.Document)[datum.Hash().String()] = hex.EncodeToString(datum.Cbor())
		}
		if redeemers := w.Redeemers(); redeemers != nil {
			for key, value := range redeemers.Iter() {
				purpose, err := key.Tag.MarshalJSON()
				if err != nil || len(value.Data.Cbor()) == 0 {
					return nil, errors.New("original redeemer unavailable")
				}
				var name string
				if err = json.Unmarshal(purpose, &name); err != nil {
					return nil, err
				}
				d["redeemers"] = append(d["redeemers"].([]any), store.Document{"validator": store.Document{"purpose": name, "index": int64(key.Index)}, "redeemer": hex.EncodeToString(value.Data.Cbor())})
			}
		}
	}
	if md := tx.Metadata(); md != nil {
		labels := store.Document{}
		m, ok := md.(common.MetaMap)
		if !ok {
			return nil, errors.New("native transaction metadata labels unavailable")
		}
		for _, p := range m.Pairs {
			label, ok := p.Key.(common.MetaInt)
			if !ok || label.Value == nil || !label.Value.IsUint64() || len(p.Value.Cbor()) == 0 {
				return nil, errors.New("invalid original metadata label")
			}
			labels[strconv.FormatUint(label.Value.Uint64(), 10)] = store.Document{"cbor": hex.EncodeToString(p.Value.Cbor())}
		}
		d["metadata"] = store.Document{"labels": labels}
	}
	return d, nil
}

func nativeHistoryRefs(inputs []common.TransactionInput) []any {
	inputs = append([]common.TransactionInput{}, inputs...)
	sort.Slice(inputs, func(i, j int) bool {
		if inputs[i].Id() == inputs[j].Id() {
			return inputs[i].Index() < inputs[j].Index()
		}
		return inputs[i].Id().String() < inputs[j].Id().String()
	})
	out := make([]any, 0, len(inputs))
	for i, in := range inputs {
		// Inputs, reference inputs and collateral are ledger sets: collapse exact
		// duplicates (adjacent after the canonical sort).
		if i > 0 && in.Id() == inputs[i-1].Id() && in.Index() == inputs[i-1].Index() {
			continue
		}
		out = append(out, store.Document{"transaction": store.Document{"id": in.Id().String()}, "index": int64(in.Index())})
	}
	return out
}

func nativeHistoryOutput(out common.TransactionOutput) (store.Document, error) {
	amount := out.Amount()
	if amount == nil || amount.Sign() < 0 {
		return nil, errors.New("native output amount unavailable")
	}
	value := store.Document{"ada": store.Document{"lovelace": json.Number(amount.String())}}
	if assets := out.Assets(); assets != nil {
		for _, policy := range assets.Policies() {
			names := store.Document{}
			for _, name := range assets.Assets(policy) {
				q := assets.Asset(policy, name)
				if q == nil || q.Sign() < 0 || q.Cmp(new(big.Int).SetUint64(math.MaxUint64)) > 0 {
					return nil, errors.New("invalid native output asset amount")
				}
				names[hex.EncodeToString(name)] = json.Number(q.String())
			}
			value[policy.String()] = names
		}
	}
	d := store.Document{"address": out.Address().String(), "value": value}
	if h := out.DatumHash(); h != nil {
		d["datumHash"] = h.String()
	}
	if datum := out.Datum(); datum != nil {
		if len(datum.Cbor()) == 0 {
			return nil, errors.New("original inline datum unavailable")
		}
		d["datum"] = hex.EncodeToString(datum.Cbor())
	}
	return d, nil
}
