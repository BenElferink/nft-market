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
	"github.com/blinklabs-io/plutigo/cek"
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
// language-appropriate context built from actual browser-produced CBOR and resolved UTxOs.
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
	if err := checkScriptDataIntegrity(tx, f.Protocol, f.Rows); err != nil {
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
		if row.DatumType == "hash" {
			if !cardano.Hash.MatchString(row.DatumHash) {
				t.Fatal("fixture hashed datum requires its hash")
			}
			out[2] = []any{uint64(0), decodeHex(t, row.DatumHash)}
		}
		if row.ReferenceScript != nil {
			var language uint64
			switch row.ReferenceScript.Language {
			case "PlutusV1":
				language = 1
			case "PlutusV2":
				language = 2
			case "PlutusV3":
				language = 3
			default:
				t.Fatal("unsupported fixture reference language")
			}
			out[3] = cbor.Tag{Number: 24, Content: enc(t, []any{language, decodeHex(t, row.ReferenceScript.CBOR)})}
		}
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
	scripts := script.AvailablePlutusScripts(tx.Ledger, resolved)
	inputs := script.SortInputs(tx.Ledger.Inputs())
	witnessDatums := map[common.Blake2b256]data.PlutusData{}
	for _, datum := range tx.Ledger.Witnesses().PlutusData() {
		witnessDatums[datum.Hash()] = datum.Data
	}
	contextFor := func(language string) *cek.EvalContext {
		models := f.Protocol.CostModels[language]
		params := make([]int64, len(models))
		for i := range params {
			value, ok := models[strconv.Itoa(i)]
			if !ok {
				t.Fatalf("missing %s cost model parameter %d", language, i)
			}
			params[i] = value
		}
		version := lang.LanguageVersionV3
		if language == "PlutusV1" {
			version = lang.LanguageVersionV1
		}
		if language == "PlutusV2" {
			version = lang.LanguageVersionV2
		}
		ctx, err := common.PooledEvalContext(version, 11, params)
		if err != nil {
			t.Fatal(err)
		}
		return ctx
	}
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
			if u.Output == nil {
				t.Fatal("fixture spending output missing")
			}
			var datum data.PlutusData
			if u.Output.Datum() != nil {
				datum = u.Output.Datum().Data
			} else if u.Output.DatumHash() != nil {
				datum = witnessDatums[*u.Output.DatumHash()]
			}
			if datum == nil {
				t.Fatal("fixture spending datum witness missing")
			}
			purpose = script.ScriptPurposeSpending{Input: u, Datum: datum}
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
		var units common.ExUnits
		budget := common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}
		var datum data.PlutusData
		if spend, ok := purpose.(script.ScriptPurposeSpending); ok {
			datum = spend.Datum
		}
		switch program := scripts[purpose.ScriptHash()].(type) {
		case common.PlutusV1Script:
			info, buildErr := script.NewTxInfoV1FromTransaction(evaluationClock{}, tx.Ledger, resolved, script.StrictValidityUpperBoundForTransaction(tx.Ledger), 11)
			if buildErr != nil {
				t.Fatal(buildErr)
			}
			ctx := script.NewScriptContextV1V2(info, purpose)
			units, err = program.Evaluate(datum, redeemer.Data, ctx.ToPlutusData(), budget, contextFor("PlutusV1"))
		case common.PlutusV2Script:
			info, buildErr := script.NewTxInfoV2FromTransaction(evaluationClock{}, tx.Ledger, resolved, script.StrictValidityUpperBoundForTransaction(tx.Ledger), 11)
			if buildErr != nil {
				t.Fatal(buildErr)
			}
			ctx := script.NewScriptContextV1V2(info, purpose)
			units, err = program.Evaluate(datum, redeemer.Data, ctx.ToPlutusData(), budget, contextFor("PlutusV2"))
		case common.PlutusV3Script:
			info, buildErr := script.NewTxInfoV3FromTransaction(evaluationClock{}, tx.Ledger, resolved, 11)
			if buildErr != nil {
				t.Fatal(buildErr)
			}
			ctx := script.NewScriptContextV3(info, redeemer, purpose)
			units, err = program.Evaluate(ctx.ToPlutusData(), budget, contextFor("PlutusV3"))
		default:
			t.Fatal("missing applied Plutus script")
		}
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
