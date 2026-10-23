package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"golang.org/x/crypto/blake2b"
)

// A deliberately synthetic ledger projection exercises the existing PR51 SQL
// producer/consumer contract. It does not claim original block/transaction CBOR.
func TestPR51EvidenceProjectionRoundTrip(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	address := historyAddress(t, "1")
	e.Venues = []Venue{{Venue: "jpg-v3", Address: address}}
	a, b, c, d := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	policy := strings.Repeat("e", 56)
	signer := strings.Repeat("1", 56)
	datum := "d8799f1801ff"
	db, _ := hex.DecodeString(datum)
	sum := blake2b.Sum256(db)
	dh := hex.EncodeToString(sum[:])
	source := historyRawOutput(address, "9007199254740993", policy+"41", "9007199254740993", "")
	source["datum"], source["datumHash"] = datum, dh
	config := tokenRiotIndexerFixture(t).Configuration
	createConfig := historyRawTx(config.TxHash, []any{}, []any{tokenRiotRawOutput(config)}, nil)
	create := historyRawTx(a, []any{}, []any{source}, store.Document{policy: store.Document{"41": "9007199254740993", "42": "2"}})
	use := historyRawTx(b, []any{historyBatchInput(d), historyBatchInput(a)}, []any{historyRawOutput(address, "2000000", "", "", "")}, store.Document{policy: store.Document{"42": "-1", "43": "7"}})
	// Retain the supplied reference list; spending pointers use sorted ledger refs.
	use["references"] = []any{historyBatchInput(config.TxHash), historyBatchInput(c)}
	use["requiredExtraSignatories"] = []any{signer}
	use["redeemers"] = []any{historyBatchRedeemer(0, "d87a80"), store.Document{"validator": store.Document{"purpose": "mint", "index": 0}, "redeemer": "d87980"}}
	use["validityInterval"] = store.Document{"invalidBefore": json.Number("9007199254740993"), "invalidAfter": json.Number("9007199254740995")}
	use["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number("18446744073709551615")}}
	block := Block{Height: 99, Slot: 100, Hash: strings.Repeat("f", 64), Transactions: []store.Document{createConfig, create, use}}
	persistHistoryFixture(t, e, block)
	var row provider.Match
	var created, spent int32
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body,created_tx_index,spent_tx_index FROM chain_history_outputs WHERE outref=$1`, a+"#0").Scan(&row, &created, &spent); err != nil {
		t.Fatal(err)
	}
	if row.Datum != datum || row.DatumHash != dh || row.Value.Coins != "9007199254740993" || row.Value.Assets[policy+"41"] != "9007199254740993" || created != 1 || spent != 2 || row.Spent == nil || row.Spent.InputIndex == nil || *row.Spent.InputIndex != 0 || row.Spent.Redeemer != "d87a80" {
		t.Fatal("source bytes, Value, position or input binding changed", row, created, spent)
	}
	var refs, inputs, signers, spend, mint, mintRedeemers, validity json.RawMessage
	var fee *string
	var ordinal int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT reference_inputs,spending_inputs,required_extra_signatories,spending_redeemers,transaction_mint,minting_redeemers,validity_interval,transaction_fee,transaction_index FROM chain_history_transactions WHERE transaction_id=$1`, b).Scan(&refs, &inputs, &signers, &spend, &mint, &mintRedeemers, &validity, &fee, &ordinal); err != nil {
		t.Fatal(err)
	}
	var in, reference []cardano.Ref
	var keys []string
	var sm, mm map[int]string
	var quantities map[string]string
	json.Unmarshal(inputs, &in)
	json.Unmarshal(refs, &reference)
	json.Unmarshal(signers, &keys)
	json.Unmarshal(spend, &sm)
	json.Unmarshal(mintRedeemers, &mm)
	json.Unmarshal(mint, &quantities)
	bounds, known := cnftHistoricalInterval(validity)
	if len(in) != 2 || in[0].TxHash != a || in[1].TxHash != d || len(reference) != 2 || reference[0].TxHash != config.TxHash || reference[1].TxHash != c || len(keys) != 1 || keys[0] != signer || sm[0] != "d87a80" || mm[0] != "d87980" || quantities[policy+"42"] != "-1" || quantities[policy+"43"] != "7" || !known || bounds.InvalidBefore == nil || *bounds.InvalidBefore != 9007199254740993 || fee == nil || *fee != "18446744073709551615" || ordinal != 2 {
		t.Fatal("transaction evidence changed", string(inputs), string(refs), string(validity), fee)
	}
	var configuration provider.Match
	var configOrdinal int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body,created_tx_index FROM chain_history_outputs WHERE outref=$1`, config.TxHash+"#0").Scan(&configuration, &configOrdinal); err != nil || configuration.Datum != config.DatumCBOR || configOrdinal != 0 {
		t.Fatal("configuration creation bytes/position lost", err)
	}
	// A fresh canonical empty body differs from older SQL NULL evidence. Clearing
	// evidence here simulates old rows; production must use reviewed replay only.
	var empty, unknown bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT spending_inputs='[]'::jsonb AND transaction_mint='{}'::jsonb AND validity_interval='{}'::jsonb,required_extra_signatories IS NULL AND transaction_fee IS NULL FROM chain_history_transactions WHERE transaction_id=$1`, config.TxHash).Scan(&empty, &unknown); err != nil || !empty || !unknown {
		t.Fatal("known empty/unknown collapsed", empty, unknown, err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_inputs=NULL,reference_inputs=NULL,spending_redeemers=NULL,transaction_mint=NULL,minting_redeemers=NULL,validity_interval=NULL WHERE transaction_id=$1`, b); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT spending_inputs IS NULL AND reference_inputs IS NULL AND transaction_mint IS NULL AND validity_interval IS NULL FROM chain_history_transactions WHERE transaction_id=$1`, b).Scan(&unknown); err != nil || !unknown {
		t.Fatal("older unknown evidence became empty", err)
	}
}
