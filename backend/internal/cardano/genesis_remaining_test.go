package cardano

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"github.com/blinklabs-io/plutigo/syn"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func TestGenesisRemainingExactProgramsAndV4StructuralProof(t *testing.T) {
	var fixture struct {
		Profiles []struct {
			ID, PaymentHash, CBOR, ComparisonProgramCbor string
			OnlyTraceDifference                          struct{ Published, Mainnet string }
		}
	}
	legacyFixture(t, "genesis-remaining-deployments.json", &fixture)
	hashes := map[string]string{"genesis-v1": LegacyGenesisV1Hash, "genesis-v4": LegacyGenesisV4Hash}
	if len(fixture.Profiles) != 2 {
		t.Fatal("missing exact versions")
	}
	for _, row := range fixture.Profiles {
		program := common.PlutusV1Script(legacyPurchaseHex(t, row.CBOR))
		if program.Hash().String() != row.PaymentHash || hashes[row.ID] != row.PaymentHash {
			t.Fatal("mainnet byte identity differs", row.ID)
		}
		if row.ID != "genesis-v4" {
			continue
		}
		pretty := func(encoded string) string {
			var flat []byte
			if err := Decode(legacyPurchaseHex(t, encoded), &flat); err != nil {
				t.Fatal(err)
			}
			p, err := syn.DecodeDeBruijn(flat)
			if err != nil {
				t.Fatal(err)
			}
			return syn.Pretty(p)
		}
		mainnet, published := pretty(row.CBOR), pretty(row.ComparisonProgramCbor)
		original, replacement := "(con string \""+row.OnlyTraceDifference.Mainnet+"\")", "(con string \""+row.OnlyTraceDifference.Published+"\")"
		if row.OnlyTraceDifference.Mainnet != "expected one buyer to be the signer.." || row.OnlyTraceDifference.Published != "expected one buyer to be the signer" || strings.Count(mainnet, original) != 1 || strings.Count(published, replacement) != 1 || strings.Replace(mainnet, original, replacement, 1) != published {
			t.Fatal("V4 has a semantic AST difference from published V3")
		}
		if common.PlutusV1Script(legacyPurchaseHex(t, row.ComparisonProgramCbor)).Hash().String() != LegacyGenesisV3Hash {
			t.Fatal("comparison is not the independently pinned V3 program")
		}
	}
}

func TestGenesisRemainingExactProgramBoundaryVectors(t *testing.T) {
	var deployments struct {
		Profiles []struct{ ID, PaymentHash, CBOR string }
	}
	legacyFixture(t, "genesis-remaining-deployments.json", &deployments)
	programs := map[string]common.PlutusV1Script{}
	for _, row := range deployments.Profiles {
		programs[row.PaymentHash] = common.PlutusV1Script(legacyPurchaseHex(t, row.CBOR))
	}
	var fixture struct {
		ProtocolMajor uint
		Vectors       []struct {
			Name, Hash, DatumCbor, RedeemerCbor, ContextCbor string
			Expected                                         bool
		}
	}
	legacyFixture(t, "genesis-remaining-program-vectors.json", &fixture)
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	params := make([]int64, len(model))
	for i := range params {
		var ok bool
		params[i], ok = model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V1 cost parameter")
		}
	}
	ctx, err := common.PooledEvalContext(lang.LanguageVersionV1, fixture.ProtocolMajor, params)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]map[bool]int{}
	for _, vector := range fixture.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			program, ok := programs[vector.Hash]
			if !ok || program.Hash().String() != vector.Hash {
				t.Fatal("missing exact deployed program")
			}
			decoded := func(raw string) data.PlutusData {
				v, err := data.Decode(legacyPurchaseHex(t, raw))
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			_, err := program.Evaluate(decoded(vector.DatumCbor), decoded(vector.RedeemerCbor), decoded(vector.ContextCbor), common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ctx)
			if (err == nil) != vector.Expected {
				t.Fatal("independent program outcome differs", err)
			}
			if seen[vector.Hash] == nil {
				seen[vector.Hash] = map[bool]int{}
			}
			seen[vector.Hash][vector.Expected]++
		})
	}
	for _, hash := range []string{LegacyGenesisV1Hash, LegacyGenesisV4Hash} {
		if seen[hash][true] == 0 || seen[hash][false] == 0 {
			t.Fatal("missing positive or rejection evidence", hash)
		}
	}
}

func TestGenesisRemainingOriginalMainnetBuyAndCancelWitnesses(t *testing.T) {
	var fixture struct {
		Transactions []struct {
			Profile, TxHash, CBOR, ScriptHash, DatumHash, DatumCbor, RedeemerCbor string
			ValidContract                                                         bool
			RequiredSigners                                                       []string
			Source                                                                UTxO
		}
	}
	legacyFixture(t, "genesis-remaining-mainnet.json", &fixture)
	if len(fixture.Transactions) != 4 {
		t.Fatal("missing version-specific original buy/cancel pairs")
	}
	seen := map[string]map[uint64]bool{}
	for _, record := range fixture.Transactions {
		t.Run(record.Profile+record.TxHash, func(t *testing.T) {
			var tx []cbor.RawMessage
			if err := Decode(legacyPurchaseHex(t, record.CBOR), &tx); err != nil || len(tx) != 4 || !record.ValidContract {
				t.Fatal("invalid original transaction", err)
			}
			hash := blake2b.Sum256(tx[0])
			if hex.EncodeToString(hash[:]) != record.TxHash {
				t.Fatal("original body hash differs")
			}
			var body, witness map[uint64]cbor.RawMessage
			if err := Decode(tx[0], &body); err != nil {
				t.Fatal(err)
			}
			if err := Decode(tx[1], &witness); err != nil {
				t.Fatal(err)
			}
			var programs [][]byte
			if err := Decode(witness[3], &programs); err != nil || len(programs) != 1 || common.PlutusV1Script(programs[0]).Hash().String() != record.ScriptHash {
				t.Fatal("original deployed script differs", err)
			}
			expected := LegacyGenesisV1Hash
			if record.Profile == "genesis-v4" {
				expected = LegacyGenesisV4Hash
			}
			if record.ScriptHash != expected {
				t.Fatal("wrong deployment version")
			}
			address, err := Address(record.Source.Address, "mainnet", false)
			if err != nil {
				t.Fatal(err)
			}
			credential, ok := address.PayloadPayload().(common.AddressPayloadScriptHash)
			if !ok || credential.Hash.String() != expected {
				t.Fatal("source credential differs")
			}
			var datums []cbor.RawMessage
			if err := Decode(witness[4], &datums); err != nil || len(datums) != 1 {
				t.Fatal("original datum missing", err)
			}
			dh := blake2b.Sum256(datums[0])
			if hex.EncodeToString(dh[:]) != record.DatumHash || !bytes.Equal(datums[0], legacyPurchaseHex(t, record.DatumCbor)) {
				t.Fatal("original datum/hash was normalized")
			}
			var signers [][]byte
			if err := Decode(body[14], &signers); err != nil || len(signers) != 1 || len(record.RequiredSigners) != 1 || hex.EncodeToString(signers[0]) != record.RequiredSigners[0] {
				t.Fatal("original signer differs", err)
			}
			var inputs [][]cbor.RawMessage
			if err := Decode(body[0], &inputs); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, input := range inputs {
				var h []byte
				var index uint64
				if err := Decode(input[0], &h); err != nil {
					t.Fatal(err)
				}
				if err := Decode(input[1], &index); err != nil {
					t.Fatal(err)
				}
				found = found || (hex.EncodeToString(h) == record.Source.TxHash && index == uint64(record.Source.Index))
			}
			if !found {
				t.Fatal("recorded source absent from original body")
			}
			d, err := ParseGenesisRemainingDatum(record.DatumCbor, record.Profile, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			plan, err := PlanGenesisRemainingBuy(d, record.Source)
			if err != nil || plan.DepositLovelace.String() != record.Source.Lovelace {
				t.Fatal("incorrect source-value accounting", err)
			}
			rawAction, err := Datum(record.RedeemerCbor)
			if err != nil {
				t.Fatal(err)
			}
			action, ok := LegacyMarketRedeemerIndex(rawAction)
			if !ok {
				t.Fatal("original action lost")
			}
			if seen[record.Profile] == nil {
				seen[record.Profile] = map[uint64]bool{}
			}
			seen[record.Profile][action] = true
		})
	}
	for _, profile := range []string{"genesis-v1", "genesis-v4"} {
		if !seen[profile][0] || !seen[profile][1] {
			t.Fatal("missing exact historical buy/cancel pair", profile)
		}
	}
}

func genesisRemainingFixture(t *testing.T, profile string, price int64) (*LegacyMarketDatum, UTxO) {
	t.Helper()
	fields := []any{bytes.Repeat([]byte{0xaa}, 28), []byte{0x41}, price, bytes.Repeat([]byte{0x11}, 28), uint64(400), bytes.Repeat([]byte{0x22}, 28)}
	if profile == "genesis-v4" {
		fields = append(fields, uint64(200), bytes.Repeat([]byte{0x33}, 28))
	}
	d, err := ParseGenesisRemainingDatum(cbor.Tag{Number: 121, Content: fields}, profile, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return d, UTxO{Lovelace: "1814813", Assets: []Asset{{Unit: strings.Repeat("aa", 28) + "41", Quantity: "1"}}}
}

func TestGenesisRemainingPlansEnforceFloorsRefundAndStrictABI(t *testing.T) {
	for _, profile := range []string{"genesis-v1", "genesis-v4"} {
		t.Run(profile, func(t *testing.T) {
			d, u := genesisRemainingFixture(t, profile, 100_000_001)
			plan, err := PlanGenesisRemainingBuy(d, u)
			if err != nil || plan.Price.String() != "100000001" || plan.VenueFeeLovelace.String() != "2500000" || plan.DepositLovelace.String() != u.Lovelace || !plan.RequiresSingleSigner || !plan.RequiresSingleScriptInput || !plan.ForbidsInlineDatums || !plan.ForbidsReferenceInputs || plan.AggroFeeSignerCompatible {
				t.Fatal("incorrect purchase plan", plan, err)
			}
			expectedSeller := "97500001"
			if profile == "genesis-v4" {
				expectedSeller = "92500001"
				if plan.RoyaltyLovelace.String() != "5000000" {
					t.Fatal("royalty floor differs")
				}
			}
			if plan.SellerLovelace.String() != expectedSeller {
				t.Fatal("seller amount differs")
			}
			refund := plan.Payouts[len(plan.Payouts)-1]
			if refund.Label != "Source escrow returned to owner" || refund.Lovelace.String() != u.Lovelace {
				t.Fatal("source escrow was netted into price")
			}
			d.Sale.Price.SetInt64(1)
			d.Sale.FeeKey = d.Owner
			d.Sale.RoyaltyParameter.SetInt64(0)
			plan, err = PlanGenesisRemainingBuy(d, u)
			minimum := "2000000"
			if profile == "genesis-v4" {
				minimum = "1000000"
			}
			if err != nil || plan.Price.String() != minimum || plan.SellerLovelace.String() != minimum || plan.VenueFeeLovelace.Sign() != 0 {
				t.Fatal("version-specific shared recipient floor differs", plan, err)
			}
			d.Sale.Price.SetInt64(100_000_001)
			d.Sale.FeeParameter.SetInt64(1)
			plan, err = PlanGenesisRemainingBuy(d, u)
			if err != nil || plan.SellerLovelace.String() != "1000000010" {
				t.Fatal("extreme alias fee threshold lost", err)
			}
			for _, action := range []string{"fill", "accept", "reject", "update"} {
				if _, err := GenesisRemainingRedeemer(profile, action); err == nil {
					t.Fatal("invented action branch", action)
				}
			}
			for _, change := range []func(*LegacyMarketDatum, *UTxO){func(d *LegacyMarketDatum, u *UTxO) { u.Lovelace = "0" }, func(d *LegacyMarketDatum, u *UTxO) { u.Assets[0].Quantity = "2" }, func(d *LegacyMarketDatum, u *UTxO) { u.Assets[0].Unit = strings.Repeat("aa", 28) + "42" }, func(d *LegacyMarketDatum, u *UTxO) { d.Sale.FeeParameter = new(big.Int) }, func(d *LegacyMarketDatum, u *UTxO) {
				d.Sale.Price = new(big.Int).SetUint64(^uint64(0))
				d.Sale.FeeParameter = big.NewInt(1)
			}, func(d *LegacyMarketDatum, u *UTxO) {
				d.Sale.Name = "0014df1041"
				u.Assets[0].Unit = d.Sale.Policy + d.Sale.Name
			}} {
				bad, input := genesisRemainingFixture(t, profile, 100_000_001)
				change(bad, &input)
				if _, err := PlanGenesisRemainingBuy(bad, input); err == nil {
					t.Fatal("invalid buy accepted")
				}
			}
			var historical struct {
				Transactions []struct{ Profile, DatumCbor string }
			}
			legacyFixture(t, "genesis-remaining-mainnet.json", &historical)
			for _, record := range historical.Transactions {
				if record.Profile != profile {
					continue
				}
				raw, err := Datum(record.DatumCbor)
				if err != nil {
					t.Fatal(err)
				}
				count := 6
				if profile == "genesis-v4" {
					count = 8
				}
				fields, _ := legacyFields(raw, 0, count)
				for _, invalid := range [][]any{fields[:len(fields)-1], append(append([]any{}, fields...), uint64(0))} {
					if _, err := ParseGenesisRemainingDatum(cbor.Tag{Number: 121, Content: invalid}, profile, "mainnet"); err == nil {
						t.Fatal("wrong version arity accepted")
					}
				}
				for _, invalid := range []any{int64(0), int64(-1), "400", new(big.Int).Lsh(big.NewInt(1), 64)} {
					changed := append([]any{}, fields...)
					changed[4] = invalid
					if _, err := ParseGenesisRemainingDatum(cbor.Tag{Number: 121, Content: changed}, profile, "mainnet"); err == nil {
						t.Fatal("invalid inverse parameter")
					}
				}
				if _, err := ParseGenesisRemainingDatum(raw, profile, "preview"); err == nil {
					t.Fatal("cross-network datum accepted")
				}
			}
		})
	}
}
