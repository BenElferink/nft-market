package indexer

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/fxamacker/cbor/v2"
)

type fliprNativeBrowserClock struct{}

func (fliprNativeBrowserClock) SlotToTime(slot uint64) (time.Time, error) {
	return time.Unix(1596059091+int64(slot)-4492800, 0), nil
}
func (fliprNativeBrowserClock) TimeToSlot(t time.Time) (uint64, error) {
	return uint64(t.Unix() - 1596059091 + 4492800), nil
}

func fliprNativeBrowserLedgerInput(t *testing.T, input cardano.UTxO) common.Utxo {
	t.Helper()
	address, err := cardano.Address(input.Address, "mainnet", false)
	if err != nil {
		t.Fatal(err)
	}
	addressBytes, err := address.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw string) []byte {
		value, err := hex.DecodeString(raw)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	coins, ok := new(big.Int).SetString(input.Lovelace, 10)
	if !ok || !coins.IsUint64() {
		t.Fatal("invalid browser input ADA")
	}
	assets := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
	for _, asset := range input.Assets {
		policy, name := cbor.ByteString(decode(asset.Unit[:56])), cbor.ByteString(decode(asset.Unit[56:]))
		if assets[policy] == nil {
			assets[policy] = map[cbor.ByteString]*big.Int{}
		}
		quantity, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !ok || quantity.Sign() <= 0 || !quantity.IsUint64() {
			t.Fatal("invalid browser input native quantity")
		}
		assets[policy][name] = quantity
	}
	output := map[uint64]any{0: addressBytes, 1: []any{coins.Uint64(), assets}}
	if input.DatumType == "hash" {
		output[2] = []any{uint64(0), decode(input.DatumHash)}
	}
	raw, err := cardano.Encode(output)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := babbage.NewBabbageTransactionOutputFromCbor(raw)
	if err != nil {
		t.Fatal(err)
	}
	return common.Utxo{Id: shelley.NewShelleyTransactionInput(input.TxHash, int(input.Index)), Output: decoded}
}

// A local VM bridge for the actual SDK-balanced bytes. This compiles only the
// independent indexer/cardano dependency graph. It is not private preparation,
// fee authorization, signature validation, or on-chain submission evidence.
func TestFliprNativeBrowserEvaluationFixture(t *testing.T) {
	path := os.Getenv("NFT_MARKET_FLIPR_NATIVE_BROWSER_FIXTURE")
	if path == "" {
		t.Skip("invoked by native Flipr browser proof")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		CBOR     string
		Rows     []cardano.UTxO
		Protocol struct{ CostModels map[string]map[string]int64 }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	tx, err := cardano.ParseTransaction(fixture.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	byRef := map[string]common.Utxo{}
	for _, row := range fixture.Rows {
		byRef[row.Ref.String()] = fliprNativeBrowserLedgerInput(t, row)
	}
	inputs := script.SortInputs(tx.Ledger.Inputs())
	resolved := make([]common.Utxo, len(inputs))
	for i, ref := range inputs {
		value, ok := byRef[ref.String()]
		if !ok {
			t.Fatal("browser source/funding input unresolved", ref.String())
		}
		resolved[i] = value
	}
	info, err := script.NewTxInfoV1FromTransaction(fliprNativeBrowserClock{}, tx.Ledger, resolved, script.StrictValidityUpperBoundForTransaction(tx.Ledger), 11)
	if err != nil {
		t.Fatal(err)
	}
	model := fixture.Protocol.CostModels["PlutusV1"]
	if len(model) == 0 {
		t.Fatal("pinned V1 cost model unavailable")
	}
	parameters := make([]int64, len(model))
	for i := range parameters {
		parameters[i] = model[strconv.Itoa(i)]
	}
	evaluation, err := common.PooledEvalContext(lang.LanguageVersionV1, 11, parameters)
	if err != nil {
		t.Fatal(err)
	}
	programs := script.AvailablePlutusScripts(tx.Ledger, resolved)
	datums := map[common.Blake2b256]data.PlutusData{}
	for _, datum := range tx.Ledger.Witnesses().PlutusData() {
		datums[datum.Hash()] = datum.Data
	}
	results := []struct {
		Tag    string `json:"tag"`
		Index  uint32 `json:"index"`
		Memory string `json:"memory"`
		CPU    string `json:"cpu"`
	}{}
	for key, redeemer := range tx.Ledger.Witnesses().Redeemers().Iter() {
		if key.Tag != common.RedeemerTagSpend || int(key.Index) >= len(inputs) {
			t.Fatal("native Flipr requires one spending redeemer and native receipt mint")
		}
		source := byRef[inputs[key.Index].String()]
		if source.Output.DatumHash() == nil {
			t.Fatal("native Flipr original hash datum missing")
		}
		datum := datums[*source.Output.DatumHash()]
		if datum == nil {
			t.Fatal("native Flipr original preimage missing")
		}
		purpose := script.ScriptPurposeSpending{Input: source, Datum: datum}
		if purpose.ScriptHash().String() != cardano.LegacyFliprV2Hash {
			t.Fatal("native Flipr exact deployment changed")
		}
		program, ok := programs[purpose.ScriptHash()].(common.PlutusV1Script)
		if !ok || program.Hash().String() != cardano.LegacyFliprV2Hash {
			t.Fatal("native Flipr exact attached program missing")
		}
		context := script.NewScriptContextV1V2(info, purpose).ToPlutusData()
		units, err := program.Evaluate(datum, data.Normalize(redeemer.Data.Data), context, common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, evaluation)
		if err != nil {
			t.Fatal("actual browser-balanced native Flipr program failed", err)
		}
		results = append(results, struct {
			Tag    string `json:"tag"`
			Index  uint32 `json:"index"`
			Memory string `json:"memory"`
			CPU    string `json:"cpu"`
		}{"spend", key.Index, new(big.Int).SetUint64(uint64(units.Memory)).String(), new(big.Int).SetUint64(uint64(units.Steps)).String()})
	}
	if len(results) != 1 {
		t.Fatal("native Flipr expected exactly one evaluated spending program")
	}
	encoded, err := json.Marshal(results)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("FLIPR_NATIVE_EVALUATION:" + string(encoded))
}
