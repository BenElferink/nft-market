package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

// A ledger transaction can carry data outside the NFT application's shape
// limits. Preserve its exact bounded bytes without authenticating an NFT view.
func historyDeepData() string { return strings.Repeat("81", 33) + "00" }
func TestHistoryOpaqueDataDoesNotRejectLedgerTransaction(t *testing.T) {
	for _, field := range []string{"inline", "witness", "redeemer", "metadata", "wide-array", "collateral"} {
		t.Run(field, func(t *testing.T) {
			raw := historyRawTx(strings.Repeat("a", 64), []any{store.Document{"transaction": store.Document{"id": strings.Repeat("b", 64)}, "index": 0}}, []any{}, nil)
			data := historyDeepData()
			if _, err := cardano.Datum(data); err == nil {
				t.Fatal("control must exceed application limits")
			}
			switch field {
			case "inline", "wide-array", "collateral":
				if field == "wide-array" {
					data = "991001" + strings.Repeat("00", 4097)
				}
				output := historyRawOutput(historyAddress(t, "1"), "2000000", "", "", data)
				raw["outputs"] = []any{output}
				if field == "collateral" {
					raw["spends"] = "collaterals"
					raw["collaterals"] = []any{}
					raw["collateralReturn"] = output
				}
			case "witness":
				b, _ := hex.DecodeString(data)
				hash := blake2b.Sum256(b)
				raw["datums"] = store.Document{hex.EncodeToString(hash[:]): data}
			case "redeemer":
				raw["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": data}}
			case "metadata":
				raw["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"cbor": data}}}
			}
			decoded, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if len(decoded.Outputs) > 0 && decoded.Outputs[0].Datum != data {
				t.Fatal("ledger evidence changed")
			}
			if field == "redeemer" && decoded.Redeemers[0] != data {
				t.Fatal("redeemer evidence changed")
			}
			if field == "witness" {
				for _, got := range decoded.Datums {
					if got != data {
						t.Fatal("witness evidence changed")
					}
				}
			}
		})
	}
}
func TestHistoryNULDisplayMetadataCannotPoisonAtomicCursor(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "00"
	display := store.Document{"Name": "a\x00b", "Description": []any{"c", "\x00", "d"}, "image": "ipfs://bad\x00cid", "files": []any{store.Document{"src": "https://example.com/a", "name": "e\x00f", "mediaType": "g\x00h"}}, "attributes": store.Document{"i\x00j": "k\x00l"}}
	raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, store.Document{p: store.Document{"00": json.Number("1")}})
	raw["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": store.Document{p: store.Document{"\x00": display}}}}}
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := e.persistHistoryBlock(ctx, tx, Block{Slot: 100, Hash: strings.Repeat("c", 64), Transactions: []store.Document{raw}}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,100,$1,$2,100,0)`, strings.Repeat("c", 64), e.historyWatchHash())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var slot int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT slot FROM chain_history_cursor`).Scan(&slot); err != nil || slot != 100 {
		t.Fatal(slot, err)
	}
	a, err := e.DB.Asset(ctx, unit)
	if err != nil || store.String(a, "unit") != unit || store.String(a, "quantity") != "1" {
		t.Fatal(a, err)
	}
	if bytes.Contains(store.JSON(a), []byte(`\u0000`)) {
		t.Fatal("unsafe text retained", a)
	}
	if store.String(a, "name") != "a�b" || store.String(a, "description") != "c�d" || store.String(a, "image") != "https://example.com/a" {
		t.Fatal(a)
	}
}

func TestMetadataDisplayBoundaryCoversNestedFieldsAndAliases(t *testing.T) {
	for _, raw := range []store.Document{
		{"name": "a\x00b", "description": []any{"a", "\x00", "b"}, "image": "ar://bad\x00id", "attributes": []any{store.Document{"trait_type": "c\x00d", "value": "e\x00f"}}},
		{"assetName": "a\x00b", "assetDescription": "c\x00d", "image": "ipfs://bad\x00id", "files": []any{store.Document{"src": "https://example.com/a", "name": "g\x00h", "mime": "i\x00j"}}, "traits": store.Document{"k\x00l": "m\x00n"}},
	} {
		got := Metadata(raw)
		if bytes.Contains(store.JSON(got), []byte(`\u0000`)) || store.String(got, "name") != "a�b" {
			t.Fatal(got)
		}
	}
	if JoinText("1\x000") != "1\x000" {
		t.Fatal("quantity helper changed")
	}
	for _, url := range []string{"ipfs://bad\x00id", "ar://bad\x00id", "https://example.com/bad\x00id"} {
		if MediaURL(url) != "" {
			t.Fatal("unsafe media URL", url)
		}
	}
}
func TestHistoryCIP68UnsupportedUpdateRemainsIncompleteAndCanRecover(t *testing.T) {
	for _, hashed := range []bool{false, true} {
		t.Run(map[bool]string{false: "inline", true: "witness"}[hashed], func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			ref, user := p+"000643b001", p+"000de14001"
			good, _ := cardano.Encode(store.Document{"name": "supported", "image": "https://example.com/a"})
			nul, _ := cardano.Encode(store.Document{"name": "a\x00b", "description": "c\x00d", "image": "https://example.com/a"})
			data := []string{hex.EncodeToString(good), historyDeepData(), hex.EncodeToString(nul)}
			previous := ""
			for i, datum := range data {
				hash := strings.Repeat(string(rune('b'+i)), 64)
				input := []any{}
				mint := store.Document(nil)
				if i == 0 {
					mint = store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}}
				} else {
					input = []any{store.Document{"transaction": store.Document{"id": previous}, "index": 0}}
				}
				output := historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", datum)
				raw := historyRawTx(hash, input, []any{output}, mint)
				if hashed {
					b, _ := hex.DecodeString(datum)
					sum := blake2b.Sum256(b)
					h := hex.EncodeToString(sum[:])
					delete(output, "datum")
					output["datumHash"] = h
					raw["datums"] = store.Document{h: datum}
				}
				persistHistoryFixture(t, e, Block{Slot: int64(100 + i), Transactions: []store.Document{raw}})
				for _, unit := range []string{ref, user} {
					a, err := e.DB.Asset(ctx, unit)
					if err != nil || a["complete"] != (i != 1) || store.String(a, "quantity") != "1" || store.String(a, "unit") != unit {
						t.Fatal(a, err)
					}
					if bytes.Contains(store.JSON(a), []byte(`\u0000`)) {
						t.Fatal(a)
					}
					if i == 2 && store.String(a, "name") != "a�b" {
						t.Fatal(a)
					}
				}
				previous = hash
			}
		})
	}
}
func TestHistoryUnsupportedCIP25MetadataKeepsCatalogIncomplete(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "01"
	supported, _ := cardano.Encode(store.Document{p: store.Document{"\x01": store.Document{"name": "replacement"}}})
	for i, label := range []string{historyDeepData(), "a0", hex.EncodeToString(supported)} {
		raw := historyRawTx(strings.Repeat(string(rune('b'+i)), 64), []any{}, []any{}, store.Document{p: store.Document{"01": "1"}})
		raw["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"cbor": label}}}
		persistHistoryFixture(t, e, Block{Slot: int64(100 + i), Transactions: []store.Document{raw}})
		a, err := e.DB.Asset(ctx, unit)
		if err != nil || a["complete"] != (i == 2) || store.String(a, "quantity") != map[int]string{0: "1", 1: "2", 2: "3"}[i] {
			t.Fatal(a, err)
		}
		if i == 2 && store.String(a, "name") != "replacement" {
			t.Fatal("supported metadata did not replace the incomplete display", a)
		}
	}
}
func TestHistoryOpaqueVenueEvidenceCannotFabricateBooksOrSales(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	address := historyAddress(t, "1")
	e.Venues = []Venue{{"jpg-v3", address}}
	hash, spend := strings.Repeat("b", 64), strings.Repeat("c", 64)
	raw := historyRawTx(hash, []any{}, []any{historyRawOutput(address, "2000000", strings.Repeat("a", 56)+"01", "1", historyDeepData())}, nil)
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
	raw = historyRawTx(spend, []any{store.Document{"transaction": store.Document{"id": hash}, "index": 0}}, []any{}, nil)
	raw["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": historyDeepData()}}
	persistHistoryFixture(t, e, Block{Slot: 200, Transactions: []store.Document{raw}})
	var m provider.Match
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE transaction_id=$1`, hash).Scan(&m); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "scan-output", Address: address, Venue: "jpg-v3", Match: &m})); err != nil {
		t.Fatal(err)
	}
	evidence, err := e.spendEvidence(ctx, m, "jpg-v3", nil)
	if err != nil || evidence.Action != "" {
		t.Fatal(evidence, err)
	}
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings)+(SELECT count(*) FROM offers)+(SELECT count(*) FROM sales)`).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}

func TestHistoryEquivalentMetadataWireFormsRemainIncomplete(t *testing.T) {
	for _, form := range []string{"json", "cbor", "both"} {
		t.Run(form, func(t *testing.T) {
			e := integrationEngine(t)
			p := strings.Repeat("a", 56)
			unit := p + "01"
			var deep any = "text"
			for i := 0; i < 33; i++ {
				deep = []any{deep}
			}
			value := store.Document{p: store.Document{"01": store.Document{"name": "candidate", "description": deep}}}
			encoded, err := cardano.Encode(value)
			if err != nil {
				t.Fatal(err)
			}
			label := store.Document{}
			if form != "cbor" {
				label["json"] = value
			}
			if form != "json" {
				label["cbor"] = hex.EncodeToString(encoded)
			}
			raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, store.Document{p: store.Document{"01": "1"}})
			raw["metadata"] = store.Document{"labels": store.Document{"721": label}}
			persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
			a, err := e.DB.Asset(context.Background(), unit)
			if err != nil || a["complete"] != false || store.String(a, "quantity") != "1" {
				t.Fatal(a, err)
			}
		})
	}
}
