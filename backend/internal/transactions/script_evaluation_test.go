package transactions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/fxamacker/cbor/v2"
)

type evaluationClock struct{}

func (evaluationClock) SlotToTime(slot uint64) (time.Time, error) {
	if slot < 4492800 {
		return time.Unix(1506203091+int64(slot)*20, 0), nil
	}
	return time.Unix(1596059091+int64(slot)-4492800, 0), nil
}
func (evaluationClock) TimeToSlot(t time.Time) (uint64, error) {
	if t.Unix() < 1596059091 {
		return uint64((t.Unix() - 1506203091) / 20), nil
	}
	return uint64(t.Unix() - 1596059091 + 4492800), nil
}

// Test-only unsigned evaluation; no endpoint accepts synthetic chain inputs.
// Unlike a typed Aiken test, this executes the applied release against a ledger
// V3 context built from actual browser-produced CBOR and resolved UTxOs.
func TestBrowserScriptEvaluationFixture(t *testing.T) {
	file := os.Getenv("NFT_MARKET_PRIVATE_BROWSER_FIXTURE")
	if file == "" {
		t.Skip("invoked by the browser compiled-script integration test")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		CBOR     string            `json:"cbor"`
		Rows     []cardano.UTxO    `json:"rows"`
		Protocol provider.Protocol `json:"protocol"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	tx, err := cardano.ParseTransaction(f.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	var resolved []common.Utxo
	byRef := map[string]common.Utxo{}
	for _, row := range f.Rows {
		value := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
		for _, asset := range row.Assets {
			policy := cbor.ByteString(string(decodeHex(t, asset.Unit[:56])))
			name := cbor.ByteString(string(decodeHex(t, asset.Unit[56:])))
			if value[policy] == nil {
				value[policy] = map[cbor.ByteString]*big.Int{}
			}
			quantity, ok := new(big.Int).SetString(asset.Quantity, 10)
			if !ok {
				t.Fatal("invalid fixture quantity")
			}
			value[policy][name] = quantity
		}
		coins, err := strconv.ParseUint(row.Lovelace, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uint64]any{0: addressBytes(t, row.Address), 1: []any{coins, value}}
		if row.DatumType == "inline" {
			datum, ok := row.Datum.(string)
			if !ok {
				t.Fatal("fixture inline datum must be CBOR hex")
			}
			out[2] = []any{uint64(1), cbor.Tag{Number: 24, Content: decodeHex(t, datum)}}
		}
		output, err := babbage.NewBabbageTransactionOutputFromCbor(enc(t, out))
		if err != nil {
			t.Fatal(err)
		}
		u := common.Utxo{Id: shelley.NewShelleyTransactionInput(row.TxHash, int(row.Index)), Output: output}
		byRef[u.Id.String()] = u
	}
	for _, ref := range append(tx.Ledger.Inputs(), tx.Ledger.ReferenceInputs()...) {
		u, ok := byRef[ref.String()]
		if !ok {
			t.Fatalf("missing evaluation input %s", ref.String())
		}
		resolved = append(resolved, u)
	}
	info, err := script.NewTxInfoV3FromTransaction(evaluationClock{}, tx.Ledger, resolved, 11)
	if err != nil {
		t.Fatal(err)
	}
	models := f.Protocol.CostModels["PlutusV3"]
	params := make([]int64, len(models))
	for i := range params {
		v, ok := models[strconv.Itoa(i)]
		if !ok {
			t.Fatalf("missing cost model parameter %d", i)
		}
		params[i] = v
	}
	ctx, err := common.PooledEvalContext(lang.LanguageVersionV3, 11, params)
	if err != nil {
		t.Fatal(err)
	}
	scripts := script.AvailablePlutusScripts(tx.Ledger, resolved)
	inputs := script.SortInputs(tx.Ledger.Inputs())
	results := []provider.Evaluation{}
	for key, value := range tx.Ledger.Witnesses().Redeemers().Iter() {
		var purpose script.ScriptPurpose
		tag := "spend"
		switch key.Tag {
		case common.RedeemerTagSpend:
			if int(key.Index) >= len(inputs) {
				t.Fatal("spend index outside fixture inputs")
			}
			u := byRef[inputs[key.Index].String()]
			if u.Output == nil || u.Output.Datum() == nil {
				t.Fatal("fixture spending datum missing")
			}
			purpose = script.ScriptPurposeSpending{Input: u, Datum: u.Output.Datum().Data}
		case common.RedeemerTagMint:
			tag = "mint"
			if tx.Ledger.AssetMint() == nil {
				t.Fatal("fixture mint missing")
			}
			policies := tx.Ledger.AssetMint().Policies()
			sort.Slice(policies, func(i, j int) bool { return bytes.Compare(policies[i].Bytes(), policies[j].Bytes()) < 0 })
			if int(key.Index) >= len(policies) {
				t.Fatal("mint index outside fixture policies")
			}
			purpose = script.ScriptPurposeMinting{PolicyId: policies[key.Index]}
		default:
			t.Fatal("fixture evaluator supports spend and mint redeemers only")
		}
		redeemer := script.Redeemer{Tag: key.Tag, Index: key.Index, Data: data.Normalize(value.Data.Data), ExUnits: value.ExUnits}
		scriptCtx := script.NewScriptContextV3(info, redeemer, purpose)
		program, ok := scripts[purpose.ScriptHash()].(common.PlutusV3Script)
		if !ok {
			t.Fatal("missing applied V3 script")
		}
		units, err := program.Evaluate(scriptCtx.ToPlutusData(), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ctx)
		if err != nil {
			t.Fatalf("compiled %s %d rejected: %v", tag, key.Index, err)
		}
		results = append(results, provider.Evaluation{Tag: tag, Index: int64(key.Index), Memory: strconv.FormatInt(units.Memory, 10), CPU: strconv.FormatInt(units.Steps, 10)})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Tag != results[j].Tag {
			return results[i].Tag < results[j].Tag
		}
		return results[i].Index < results[j].Index
	})
	result, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("SCRIPT_EVALUATION:%s\n", result)
}
