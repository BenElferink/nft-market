package cardano

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/plutigo/data"
	"math/big"
	"os"
	"sort"
	"testing"
	"time"
)

type cnftBrowserClock struct{}

func (cnftBrowserClock) SlotToTime(slot uint64) (time.Time, error) {
	if slot < 4492800 {
		return time.Unix(1506203091+int64(slot)*20, 0), nil
	}
	return time.Unix(1596059091+int64(slot)-4492800, 0), nil
}
func (cnftBrowserClock) TimeToSlot(t time.Time) (uint64, error) {
	if t.Unix() < 1596059091 {
		return uint64((t.Unix() - 1506203091) / 20), nil
	}
	return uint64(t.Unix() - 1596059091 + 4492800), nil
}

// This test-only bridge executes every spending and minting program against the
// actual browser-balanced body. It has no HTTP endpoint or signing capability.
func TestCNFTBrowserEvaluationFixture(t *testing.T) {
	file := os.Getenv("NFT_MARKET_PRIVATE_CNFT_FIXTURE")
	if file == "" {
		t.Skip("invoked by CNFT browser proof")
	}
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		CBOR string `json:"cbor"`
		Rows []UTxO `json:"rows"`
	}
	if e = json.Unmarshal(raw, &f); e != nil {
		t.Fatal(e)
	}
	tx, e := ParseTransaction(f.CBOR)
	if e != nil {
		t.Fatal(e)
	}
	byRef := map[string]common.Utxo{}
	for _, row := range f.Rows {
		u := legacyPurchaseLedgerInput(t, row)
		byRef[row.Ref.String()] = u
	}
	resolved := []common.Utxo{}
	for _, ref := range tx.Ledger.Inputs() {
		u, ok := byRef[ref.String()]
		if !ok {
			t.Fatal("unresolved input", ref.String())
		}
		resolved = append(resolved, u)
	}
	info, e := script.NewTxInfoV1FromTransaction(cnftBrowserClock{}, tx.Ledger, resolved, script.StrictValidityUpperBoundForTransaction(tx.Ledger), 11)
	if e != nil {
		t.Fatal(e)
	}
	witness := map[common.Blake2b256]data.PlutusData{}
	for _, d := range tx.Ledger.Witnesses().PlutusData() {
		witness[d.Hash()] = d.Data
	}
	scripts := script.AvailablePlutusScripts(tx.Ledger, resolved)
	inputs := script.SortInputs(tx.Ledger.Inputs())
	results := []struct {
		Tag    string `json:"tag"`
		Index  uint32 `json:"index"`
		Memory string `json:"memory"`
		CPU    string `json:"cpu"`
	}{}
	for key, value := range tx.Ledger.Witnesses().Redeemers().Iter() {
		var hash string
		var datum data.PlutusData
		var source common.Utxo
		tag := "spend"
		switch key.Tag {
		case common.RedeemerTagSpend:
			if int(key.Index) >= len(inputs) {
				t.Fatal("bad spend index")
			}
			source = byRef[inputs[key.Index].String()]
			if source.Output.DatumHash() == nil {
				t.Fatal("CNFT requires hash datum")
			}
			datum = witness[*source.Output.DatumHash()]
			if datum == nil {
				t.Fatal("original datum witness missing")
			}
			p := script.ScriptPurposeSpending{Input: source, Datum: datum}
			hash = p.ScriptHash().String()
		case common.RedeemerTagMint:
			tag = "mint"
			if tx.Ledger.AssetMint() == nil {
				t.Fatal("mint missing")
			}
			policies := tx.Ledger.AssetMint().Policies()
			sort.Slice(policies, func(i, j int) bool { return bytes.Compare(policies[i].Bytes(), policies[j].Bytes()) < 0 })
			if int(key.Index) >= len(policies) {
				t.Fatal("bad mint index")
			}
			hash = policies[key.Index].String()
		default:
			t.Fatal("unexpected redeemer tag")
		}
		var h common.Blake2b224
		copy(h[:], cnftBytes(hash))
		if _, ok := scripts[h].(common.PlutusV1Script); !ok {
			t.Fatal("expected pinned V1 program")
		}
		units, e := cnftAuctionEvaluate(t, hash, datum, data.Normalize(value.Data.Data), info, source, nil, nil)
		if e != nil {
			t.Fatal(hash, e)
		}
		results = append(results, struct {
			Tag    string `json:"tag"`
			Index  uint32 `json:"index"`
			Memory string `json:"memory"`
			CPU    string `json:"cpu"`
		}{tag, key.Index, new(big.Int).SetUint64(uint64(units.Memory)).String(), new(big.Int).SetUint64(uint64(units.Steps)).String()})
	}
	encoded, e := json.Marshal(results)
	if e != nil {
		t.Fatal(e)
	}
	fmt.Println("CNFT_EVALUATION:" + string(encoded))
}
