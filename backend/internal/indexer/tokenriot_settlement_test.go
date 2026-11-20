package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

// Provider rows without retained historical reference evidence cannot use a
// current configuration to manufacture historical sales.
func TestTokenRiotHistoricalBuyReconcilesWithoutUnprovenSale(t *testing.T) {
	raw, err := os.ReadFile("../cardano/testdata/tokenriot-mainnet.json")
	if err != nil {
		t.Fatal(err)
	}
	type wire struct {
		cardano.Ref
		Address, Lovelace, DatumType, DatumCbor, DatumHash string
		Assets                                             []cardano.Asset
	}
	var fixture struct {
		Witnesses []struct {
			TxHash, RedeemerCbor string
			Input                wire
			Outputs              []wire
		}
	}
	if err = json.Unmarshal(raw, &fixture); err != nil || len(fixture.Witnesses) == 0 {
		t.Fatal(err)
	}
	witness := fixture.Witnesses[0]
	match := func(value wire) provider.Match {
		row := provider.Match{TxHash: value.TxHash, Index: value.Index, Address: value.Address, DatumType: value.DatumType, DatumHash: value.DatumHash}
		if value.DatumCbor != "" {
			row.Datum = value.DatumCbor
		}
		row.Value.Coins = json.Number(value.Lovelace)
		row.Value.Assets = map[string]json.Number{}
		for _, asset := range value.Assets {
			row.Value.Assets[asset.Unit] = json.Number(asset.Quantity)
		}
		return row
	}
	source := match(witness.Input)
	source.Spent = &provider.MatchSpend{Point: provider.Point{Slot: 106613707, Hash: strings.Repeat("a", 64)}, TxHash: witness.TxHash, Redeemer: witness.RedeemerCbor}
	outputs := make([]provider.Match, 0, len(witness.Outputs))
	for _, output := range witness.Outputs {
		outputs = append(outputs, match(output))
	}
	order, err := cardano.DecodeForeignOrder(source.UTxO(), "mainnet")
	if err != nil || order.TokenRiot == nil {
		t.Fatal("historical order must remain understood", err)
	}
	proof, err := legacyJPGEngine().spendEvidence(context.Background(), source, "tokenriot", outputs)
	if err != nil || proof.Action != "" {
		t.Fatal("historical configuration gap created an unproven sale", proof, err)
	}
}

type tokenRiotIndexerWire struct {
	cardano.Ref
	Address, Lovelace, DatumType, DatumCBOR, DatumHash string
	Assets                                             []cardano.Asset
}

type tokenRiotIndexerWitness struct {
	TxHash, Kind, BodyCBOR, RedeemerCBOR string
	ValidContract                        bool
	Input                                tokenRiotIndexerWire
	Outputs, ReferenceInputs             []tokenRiotIndexerWire
}

type tokenRiotIndexerData struct {
	Configuration tokenRiotIndexerWire
	Witnesses     []tokenRiotIndexerWitness
}

func tokenRiotIndexerFixture(t *testing.T) tokenRiotIndexerData {
	t.Helper()
	raw, err := os.ReadFile("../cardano/testdata/tokenriot-mainnet.json")
	if err != nil {
		t.Fatal(err)
	}
	var result tokenRiotIndexerData
	if err = json.Unmarshal(raw, &result); err != nil || len(result.Witnesses) != 4 {
		t.Fatal("invalid mainnet wire fixture", err)
	}
	return result
}

func tokenRiotRawOutput(value tokenRiotIndexerWire) store.Document {
	output := historyRawOutput(value.Address, value.Lovelace, "", "", value.DatumCBOR)
	if value.DatumHash != "" {
		output["datumHash"] = value.DatumHash
	}
	assets := mapOf(output["value"])
	for _, asset := range value.Assets {
		policy := mapOf(assets[asset.Unit[:56]])
		if policy == nil {
			policy = store.Document{}
			assets[asset.Unit[:56]] = policy
		}
		policy[asset.Unit[56:]] = json.Number(asset.Quantity)
	}
	return output
}

func tokenRiotHistoryFixture(t *testing.T) map[string]Block {
	t.Helper()
	raw, err := os.ReadFile("testdata/tokenriot-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct{ Blocks []Block }
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err = decoder.Decode(&fixture); err != nil || len(fixture.Blocks) != 9 {
		t.Fatal("invalid historical block excerpts", err)
	}
	result := map[string]Block{}
	for _, block := range fixture.Blocks {
		result[store.String(block.Transactions[0], "id")] = block
	}
	return result
}

func TestTokenRiotHistoryFixturePreservesOriginalWireIdentity(t *testing.T) {
	f, blocks := tokenRiotIndexerFixture(t), tokenRiotHistoryFixture(t)
	for _, witness := range f.Witnesses {
		t.Run(witness.TxHash, func(t *testing.T) {
			body, err := hex.DecodeString(witness.BodyCBOR)
			if err != nil {
				t.Fatal(err)
			}
			hash := blake2b.Sum256(body)
			if hex.EncodeToString(hash[:]) != witness.TxHash || !witness.ValidContract {
				t.Fatal("unconfirmed original transaction body")
			}
			block := blocks[witness.TxHash]
			decoded, err := decodeHistoryTransaction(block.Transactions[0], block, "mainnet")
			if err != nil || !decoded.Successful || len(decoded.References) != len(witness.ReferenceInputs) || len(decoded.Outputs) != len(witness.Outputs) {
				t.Fatal("wire history projection changed", decoded, err)
			}
			var encoded map[uint64]cbor.RawMessage
			if err = cbor.Unmarshal(body, &encoded); err != nil {
				t.Fatal(err)
			}
			var references [][]any
			if err = cbor.Unmarshal(encoded[18], &references); err != nil || len(references) != len(decoded.References) {
				t.Fatal("original body reference set changed", references, err)
			}
			refs := map[string]bool{}
			for _, ref := range decoded.References {
				refs[ref.String()] = true
			}
			for _, ref := range references {
				hash, okHash := ref[0].([]byte)
				index, okIndex := ref[1].(uint64)
				if !okHash || !okIndex || !refs[cardano.Ref{TxHash: hex.EncodeToString(hash), Index: uint32(index)}.String()] {
					t.Fatal("reference identity differs from original body", ref)
				}
			}
			for _, original := range witness.Outputs {
				actual := decoded.Outputs[original.Index].UTxO()
				if actual.TxHash != witness.TxHash || actual.Address != original.Address || actual.Lovelace != original.Lovelace || len(actual.Assets) != len(original.Assets) {
					t.Fatal("original settlement output changed", actual)
				}
				for _, asset := range original.Assets {
					if actual.Quantity(asset.Unit).String() != asset.Quantity {
						t.Fatal("original output asset changed", actual, asset)
					}
				}
			}
		})
	}
}

func tokenRiotSeedHistory(t *testing.T, e *Engine, index int) (tokenRiotIndexerWitness, provider.Match, []provider.Match) {
	t.Helper()
	f, blocks := tokenRiotIndexerFixture(t), tokenRiotHistoryFixture(t)
	witness := f.Witnesses[index]
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Venues = []Venue{{"tokenriot", witness.Input.Address}}
	for _, hash := range []string{f.Configuration.TxHash, witness.Input.TxHash, witness.TxHash} {
		persistHistoryFixture(t, e, blocks[hash])
	}
	var source provider.Match
	if err := e.DB.Pool.QueryRow(context.Background(), `SELECT body FROM chain_history_outputs WHERE outref=$1`, witness.Input.Ref.String()).Scan(&source); err != nil {
		t.Fatal(err)
	}
	outputs, err := e.historyMatches(context.Background(), "*@"+witness.TxHash, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	return witness, source, outputs
}

func tokenRiotHistoryOnlyUpstream(t *testing.T, e *Engine, slot int64) {
	t.Helper()
	seedHistoryCursor(t, e, slot)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(req *http.Request) (*http.Response, error) {
		// The websocket fixture permits only exact canonical-point proof.
		// No RPC, live UTxO, configuration or datum lookup is necessary.
		t.Fatalf("historical Token Riot settlement queried live evidence: %s", req.URL)
		return nil, fmt.Errorf("unexpected live history lookup")
	}), slot)}
}

func TestTokenRiotHistoricalSettlementPersistsIdempotentReadModels(t *testing.T) {
	for index := range 4 {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			witness, source, outputs := tokenRiotSeedHistory(t, e, index)
			proof, err := e.spendEvidence(ctx, source, "tokenriot", outputs)
			wantSales := 0
			wantVolume := "0"
			if witness.Kind == "buy" {
				wantSales = 1
				order, err := cardano.AuthenticateTokenRiotOrder(source.UTxO(), "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				wantVolume = order.Datum.Payment.Amount.String()
				if proof.Action != "buy" || proof.PriceLovelace != wantVolume {
					t.Fatal("confirmed C6 settlement absent", proof, err)
				}
			} else if proof.Action != "" {
				t.Fatal("confirmed removal fabricated a sale", proof)
			}
			if err != nil {
				t.Fatal(err)
			}
			tokenRiotHistoryOnlyUpstream(t, e, source.Spent.Slot+1)
			work := Work{Kind: "spend-tx", Venue: "tokenriot", Address: source.Address, TxHash: witness.TxHash, Match: &source}
			unit := witness.Input.Assets[0].Unit
			check := func() {
				t.Helper()
				var sales, events, listings int
				var volume string
				err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales WHERE unit=$1),(SELECT count(*) FROM activity WHERE unit=$1 AND kind='sale'),(SELECT count(*) FROM listings WHERE unit=$1),COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=$2),'0')`, unit, unit[:56]).Scan(&sales, &events, &listings, &volume)
				if err != nil || sales != wantSales || events != wantSales || listings != 0 || volume != wantVolume {
					t.Fatal("SQL sale/event/volume diverged", sales, events, listings, volume, err)
				}
				page, err := e.DB.AssetPage(ctx, unit)
				if err != nil {
					t.Fatal(err)
				}
				readSales, _ := mapOf(page["catalog"])["sales"].([]store.Document)
				if len(readSales) != wantSales || (wantSales > 0 && (readSales[0]["venue"] != "tokenriot" || readSales[0]["priceLovelace"] != wantVolume || mapOf(page["resolved"])["listed"] != false)) {
					t.Fatal("asset API read model lost settlement", page)
				}
				activity, err := e.DB.Activity(ctx, unit[:56], unit)
				if err != nil {
					t.Fatal(err)
				}
				found := 0
				for _, event := range activity {
					if event["kind"] == "sale" {
						found++
						if event["txHash"] != witness.TxHash || event["venue"] != "tokenriot" || event["amountLovelace"] != wantVolume {
							t.Fatal("activity API lost settlement identity", event)
						}
					}
				}
				if found != wantSales {
					t.Fatal("activity API duplicated or lost sale", activity)
				}
			}
			for range 2 {
				if err := e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
				check()
			}
		})
	}
}

func TestTokenRiotHistoricalSettlementRejectsIncompleteOrChangedEvidence(t *testing.T) {
	for _, scenario := range []string{"missing-config", "unreferenced-current-config", "wrong-reference", "duplicate-reference", "wrong-config-address", "wrong-config-nft", "wrong-config-quantity", "wrong-config-hash", "wrong-config-cbor", "spent-config", "spent-same-transaction", "spent-by-same-transaction-ordinal", "source-also-reference-input", "created-after", "created-same-transaction", "missing-created-ordinal", "missing-spend-ordinal", "missing-source-ordinal", "failed-phase2", "ambiguous-config", "underpaid-seller", "overpaid-seller", "underpaid-venue", "underpaid-royalty", "missing-nft", "wrong-nft-buyer", "duplicate-nft", "owner-transfer", "owner-buy", "wrong-output-transaction", "duplicate-output-index"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			witness, source, outputs := tokenRiotSeedHistory(t, e, 1) // Real royalty-bearing C6 buy.
			configuration := tokenRiotIndexerFixture(t).Configuration
			var configRow provider.Match
			var references []cardano.Ref
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, configuration.Ref.String()).Scan(&configRow); err != nil {
				t.Fatal(err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT reference_inputs FROM chain_history_transactions WHERE transaction_id=$1`, witness.TxHash).Scan(&references); err != nil {
				t.Fatal(err)
			}
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := e.DB.Pool.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			setRefs := func() {
				exec(`UPDATE chain_history_transactions SET reference_inputs=$2::jsonb WHERE transaction_id=$1`, witness.TxHash, store.JSON(references))
			}
			switch scenario {
			case "missing-config":
				exec(`DELETE FROM chain_history_outputs WHERE outref=$1`, configuration.Ref.String())
			case "unreferenced-current-config":
				references = references[:2]
				setRefs()
			case "wrong-reference":
				references[2].Index++
				setRefs()
			case "duplicate-reference":
				references = append(references, references[2])
				setRefs()
			case "wrong-config-address":
				configRow.Address = historyAddress(t, "1")
			case "wrong-config-nft":
				configRow.Value.Assets = map[string]json.Number{strings.Repeat("a", 56) + "00": "1"}
			case "wrong-config-quantity":
				configRow.Value.Assets[cardano.TokenRiotConfigUnit] = "2"
			case "wrong-config-hash":
				configRow.DatumHash = strings.Repeat("a", 64)
			case "wrong-config-cbor":
				configRow.Datum = "d87980"
			case "spent-config":
				exec(`UPDATE chain_history_outputs SET spent_slot=$2,spent_tx_index=0 WHERE outref=$1`, configuration.Ref.String(), source.Spent.Slot-1)
			case "spent-same-transaction":
				exec(`UPDATE chain_history_outputs SET spent_slot=$2,spent_tx_index=0 WHERE outref=$1`, configuration.Ref.String(), source.Spent.Slot)
			case "spent-by-same-transaction-ordinal":
				// The configuration UTxO is consumed by the settling transaction itself,
				// not strictly after it: (slot, ordinal) equals the settlement position.
				exec(`UPDATE chain_history_outputs SET spent_slot=$2,spent_tx_index=(SELECT transaction_index FROM chain_history_transactions WHERE transaction_id=$3),spend_tx=$3 WHERE outref=$1`, configuration.Ref.String(), source.Spent.Slot, witness.TxHash)
			case "source-also-reference-input":
				// The listing being settled is also a reference input of its own spend.
				references = append(references, source.UTxO().Ref)
				setRefs()
			case "created-after":
				configRow.Created.Slot = source.Spent.Slot + 1
				exec(`UPDATE chain_history_outputs SET created_slot=$2 WHERE outref=$1`, configuration.Ref.String(), configRow.Created.Slot)
			case "created-same-transaction":
				configRow.Created.Slot = source.Spent.Slot
				exec(`UPDATE chain_history_outputs SET created_slot=$2,created_tx_index=0 WHERE outref=$1`, configuration.Ref.String(), configRow.Created.Slot)
			case "missing-created-ordinal":
				exec(`UPDATE chain_history_outputs SET created_tx_index=NULL WHERE outref=$1`, configuration.Ref.String())
			case "missing-spend-ordinal":
				exec(`UPDATE chain_history_transactions SET transaction_index=NULL WHERE transaction_id=$1`, witness.TxHash)
			case "missing-source-ordinal":
				exec(`UPDATE chain_history_outputs SET created_tx_index=NULL WHERE outref=$1`, witness.Input.Ref.String())
			case "failed-phase2":
				exec(`UPDATE chain_history_transactions SET spends_inputs=false WHERE transaction_id=$1`, witness.TxHash)
			case "ambiguous-config":
				extra := configRow
				extra.TxHash = strings.Repeat("a", 64)
				exec(`INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,created_tx_index,units,body) VALUES($1,$2,0,$3,$4,0,$5,$6::jsonb)`, extra.UTxO().Ref.String(), extra.TxHash, extra.Address, extra.Created.Slot, []string{cardano.TokenRiotConfigUnit}, store.JSON(extra))
				references = append(references, extra.UTxO().Ref)
				setRefs()
			case "owner-buy":
				order, err := cardano.AuthenticateTokenRiotOrder(source.UTxO(), "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				redeemer, err := cardano.TokenRiotBuyRedeemer(order.Datum.Owner, "")
				if err != nil {
					t.Fatal(err)
				}
				source.Spent.Redeemer = cborHex(t, redeemer)
				exec(`UPDATE chain_history_outputs SET body=$2::jsonb WHERE outref=$1`, witness.Input.Ref.String(), store.JSON(source))
			default:
				order, err := cardano.AuthenticateTokenRiotOrder(source.UTxO(), "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				seller, _ := cardano.TokenRiotPayToAddress(order.Datum.Owner, "mainnet")
				for i := range outputs {
					switch scenario {
					case "underpaid-seller", "overpaid-seller":
						if outputs[i].Address == seller {
							amount := new(big.Int).Set(order.Datum.Payment.Amount)
							if scenario == "underpaid-seller" {
								amount.Sub(amount, big.NewInt(1))
							} else {
								amount.Add(amount, big.NewInt(1))
							}
							outputs[i].Value.Coins = json.Number(amount.String())
						}
					case "underpaid-venue":
						cfg, _ := cardano.AuthenticateTokenRiotConfig(configRow.UTxO(), "mainnet")
						cashier, _ := cardano.TokenRiotPayToAddress(cfg.Config.Cashier, "mainnet")
						if outputs[i].Address == cashier {
							outputs[i].Value.Coins = "999999"
						}
					case "underpaid-royalty":
						royalty, _ := cardano.TokenRiotPayToAddress(order.Datum.Royalties[0].Recipient, "mainnet")
						if outputs[i].Address == royalty {
							outputs[i].Value.Coins = "1"
						}
					case "missing-nft", "wrong-nft-buyer", "owner-transfer", "duplicate-nft":
						unit := witness.Input.Assets[0].Unit
						if _, has := outputs[i].Value.Assets[unit]; has {
							if scenario == "missing-nft" {
								delete(outputs[i].Value.Assets, unit)
							} else if scenario == "wrong-nft-buyer" {
								outputs[i].Address = historyAddress(t, "1")
							} else if scenario == "owner-transfer" {
								outputs[i].Address = seller
							} else {
								copy := outputs[i]
								copy.Index = 99
								outputs = append(outputs, copy)
							}
						}
					case "wrong-output-transaction":
						outputs[i].TxHash = strings.Repeat("f", 64)
					case "duplicate-output-index":
						outputs[i].Index = 0
					}
				}
			}
			if strings.HasPrefix(scenario, "wrong-config-") || strings.HasPrefix(scenario, "created-") {
				exec(`UPDATE chain_history_outputs SET body=$2::jsonb WHERE outref=$1`, configuration.Ref.String(), store.JSON(configRow))
			}
			proof, err := e.spendEvidence(ctx, source, "tokenriot", outputs)
			if err != nil || proof.Action != "" {
				t.Fatal("changed historical evidence fabricated a sale", proof, err)
			}
		})
	}
}

func TestTokenRiotHistoricalProjectionRollbackAndReplayGate(t *testing.T) {
	for _, scenario := range []string{"rollback", "old-coverage", "canonical-rollback"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			witness, source, _ := tokenRiotSeedHistory(t, e, 0)
			tokenRiotHistoryOnlyUpstream(t, e, source.Spent.Slot+1)
			if scenario == "old-coverage" {
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET watch_hash='before-historical-references'`); err != nil {
					t.Fatal(err)
				}
			} else if scenario == "canonical-rollback" {
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET block_hash=$1`, strings.Repeat("f", 64)); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.nft176_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced sale rollback'; END $$; CREATE TRIGGER nft176_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.nft176_fail_sale()`); err != nil {
					t.Fatal(err)
				}
			}
			work := Work{Kind: "spend-tx", Venue: "tokenriot", Address: source.Address, TxHash: witness.TxHash, Match: &source}
			job := claimWork(t, e, work)
			if err := e.Process(ctx, job); err == nil {
				t.Fatal("incomplete or rolled-back evidence projected a sale")
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("failed projection leaked sale/event/volume writes", count, err)
			}
			if scenario == "rollback" {
				if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER nft176_fail_sale ON sales; DROP FUNCTION application.nft176_fail_sale()`); err != nil {
					t.Fatal(err)
				}
				if err := e.Process(ctx, job); err != nil {
					t.Fatal("durable retry after rollback failed", err)
				}
				if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM sales`).Scan(&count); err != nil || count != 1 {
					t.Fatal("retry did not project exactly one sale", count, err)
				}
			}
		})
	}
}

func TestTokenRiotHistoricalReferenceExactSameBlockLifetime(t *testing.T) {
	for _, scenario := range []struct {
		name                        string
		created, spending, consumed int
		wantSale                    bool
	}{
		{"created-before", 0, 1, 2, true},
		{"consumed-later", -1, 0, 1, true},
		{"created-later", 2, 1, 3, false},
		{"consumed-earlier", -1, 1, 0, false},
		{"consumed-current", -1, 1, 1, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			witness, source, outputs := tokenRiotSeedHistory(t, e, 0)
			configuration := tokenRiotIndexerFixture(t).Configuration
			var configRow provider.Match
			if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, configuration.Ref.String()).Scan(&configRow); err != nil {
				t.Fatal(err)
			}
			if scenario.created >= 0 {
				configRow.Created.Slot = source.Spent.Slot
			}
			configRow.Spent = &provider.MatchSpend{Point: *source.Created, TxHash: strings.Repeat("f", 64)}
			configRow.Spent.Slot = source.Spent.Slot
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_outputs SET created_slot=$2,created_tx_index=$3,spent_slot=$4,spent_tx_index=$5,body=$6::jsonb WHERE outref=$1`, configuration.Ref.String(), configRow.Created.Slot, max(0, scenario.created), source.Spent.Slot, scenario.consumed, store.JSON(configRow)); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_index=$2 WHERE transaction_id=$1`, witness.TxHash, scenario.spending); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_outputs SET spent_tx_index=$2 WHERE outref=$1`, witness.Input.Ref.String(), scenario.spending); err != nil {
				t.Fatal(err)
			}
			proof, err := e.spendEvidence(ctx, source, "tokenriot", outputs)
			if err != nil || (proof.Action == "buy") != scenario.wantSale {
				t.Fatal("historical reference lifetime changed at same slot", proof, err)
			}
		})
	}
}
