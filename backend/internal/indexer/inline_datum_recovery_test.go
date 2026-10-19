package indexer

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestHistoryInlineDatumHashesExactWireBytes(t *testing.T) {
	// The non-minimal integer encoding must not be canonicalized before hashing.
	for _, datum := range []string{"01", "1801", historyDeepData()} {
		output := historyRawOutput(historyAddress(t, "1"), "2000000", "", "", datum)
		raw := historyRawTx(strings.Repeat("a", 64), []any{}, []any{output}, nil)
		decoded, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		hash := testDatumHash(t, datum)
		if decoded.Outputs[0].DatumHash != hash || decoded.Outputs[0].DatumType != "inline" || decoded.Outputs[0].Datum != datum || decoded.Datums[hash] != datum {
			t.Fatalf("inline evidence not reusable by exact hash: %#v", decoded)
		}
		output["datumHash"] = strings.Repeat("f", 64)
		if _, err := decodeHistoryTransaction(raw, Block{}, "mainnet"); err == nil {
			t.Fatal("conflicting inline datum hash accepted")
		}
	}
}

func TestInlineDatumRetainsPreimageAndWakesHashRepair(t *testing.T) {
	for _, revealWatched := range []bool{false, true} {
		name := "unwatched-inline-reveal"
		if revealWatched {
			name = "watched-inline-reveal"
		}
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			address := historyAddress(t, "1")
			revealAddress := historyAddress(t, "2")
			if revealWatched {
				revealAddress = address
			}
			e.Venues = []Venue{{Venue: "jpg-v3", Address: address}}
			datum := "1801"
			hash := testDatumHash(t, datum)
			target := provider.Match{TxHash: strings.Repeat("b", 64), Address: address, DatumHash: hash, DatumType: "hash"}
			target.Value.Coins = "2000000"
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES($1,$2,0,$3,1,'{}',$4::jsonb)`, target.UTxO().Ref.String(), target.TxHash, address, store.JSON(target)); err != nil {
				t.Fatal(err)
			}
			if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", Work{Kind: "scan-output", Address: address, Venue: "jpg-v3", Match: &target}, "market-datum:"+target.UTxO().Ref.String(), 1800); err != nil {
				t.Fatal(err)
			}
			output := historyRawOutput(revealAddress, "2000000", "", "", datum)
			raw := historyRawTx(strings.Repeat("c", 64), []any{}, []any{output}, nil)
			persistHistoryFixture(t, e, Block{Height: 2, Slot: 2, Hash: strings.Repeat("d", 64), Transactions: []store.Document{raw}})
			stored, err := e.storedDatum(ctx, hash)
			if err != nil || stored != datum {
				t.Fatalf("inline preimage lost: %q %v", stored, err)
			}
			var ready bool
			if err := e.DB.Pool.QueryRow(ctx, `SELECT run_at<=now() FROM indexer_jobs WHERE idempotency_key=$1`, "market-datum:"+target.UTxO().Ref.String()).Scan(&ready); err != nil || !ready {
				t.Fatalf("hash repair not woken: %v %v", ready, err)
			}
			// Resolving the old hash uses local inline evidence and makes no HTTP call.
			e.Provider.Config.KupoURL = "http://127.0.0.1:1"
			if got, err := e.historyDatum(ctx, hash); err != nil || got != datum {
				t.Fatalf("local inline reuse: %q %v", got, err)
			}
			var retained int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_outputs WHERE transaction_id=$1`, strings.Repeat("c", 64)).Scan(&retained); err != nil {
				t.Fatal(err)
			}
			want := 0
			if revealWatched {
				want = 1
			}
			if retained != want {
				t.Fatalf("inline reveal changed output retention: %d != %d", retained, want)
			}
		})
	}
}

func TestRetainedInlineDatumAvailableForLaterHashOnlyOutput(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	address := historyAddress(t, "1")
	e.Venues = []Venue{{Venue: "jpg-v3", Address: address}}
	datum := "1801"
	hash := testDatumHash(t, datum)
	raw := historyRawTx(strings.Repeat("a", 64), []any{}, []any{historyRawOutput(address, "2000000", "", "", datum)}, nil)
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 1, Hash: strings.Repeat("b", 64), Transactions: []store.Document{raw}})
	got, err := e.storedDatum(ctx, hash)
	if err != nil || got != datum {
		t.Fatalf("retained inline preimage missing: %q %v", got, err)
	}
	// Unrelated inline evidence must not become an unbounded datum archive.
	other := historyRawTx(strings.Repeat("c", 64), []any{}, []any{historyRawOutput(historyAddress(t, "2"), "2000000", "", "", "02")}, nil)
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 2, Hash: strings.Repeat("d", 64), Transactions: []store.Document{other}})
	if got, err := e.storedDatum(ctx, testDatumHash(t, "02")); err != nil || got != "" {
		t.Fatalf("unreferenced inline retained: %q %v", got, err)
	}
}
