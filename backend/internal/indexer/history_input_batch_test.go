package indexer

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

type historyInputCountingTx struct {
	pgx.Tx
	lookups int
}

func (tx *historyInputCountingTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if strings.Contains(sql, "SELECT body FROM chain_history_outputs WHERE outref=ANY") {
		tx.lookups++
	}
	return tx.Tx.Query(ctx, sql, args...)
}

func historyInputBatchFixture(count int, withInputs bool) Block {
	b := Block{Height: 1, Slot: 100, Hash: strings.Repeat("e", 64)}
	for i := range count {
		inputs := []any{}
		if withInputs {
			inputs = append(inputs, store.Document{"transaction": store.Document{"id": fmt.Sprintf("%064x", i+1000)}, "index": 0})
		}
		b.Transactions = append(b.Transactions, historyRawTx(fmt.Sprintf("%064x", i+1), inputs, []any{}, nil))
	}
	return b
}

// Database round-trips are the performance contract: a block's transaction
// count must not multiply the retained-input read budget.
func TestHistoryBlockInputLookupBudget(t *testing.T) {
	for _, withInputs := range []bool{false, true} {
		t.Run(fmt.Sprint(withInputs), func(t *testing.T) {
			e := integrationEngine(t)
			b := historyInputBatchFixture(64, withInputs)
			var lookups int
			err := e.DB.WithTx(context.Background(), func(tx pgx.Tx) error {
				counted := &historyInputCountingTx{Tx: tx}
				err := e.persistHistoryBlock(context.Background(), counted, b)
				lookups = counted.lookups
				return err
			})
			want := 0
			if withInputs {
				want = 1
			}
			if err != nil || lookups != want {
				t.Fatalf("64 transactions: lookups=%d want=%d error=%v", lookups, want, err)
			}
		})
	}
}

func BenchmarkHistoryBlockInputLookups(b *testing.B) {
	e := integrationEngine(b)
	block := historyInputBatchFixture(64, true)
	ctx := context.Background()
	lookups := 0
	b.ResetTimer()
	for range b.N {
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
			counted := &historyInputCountingTx{Tx: tx}
			err := e.persistHistoryBlock(ctx, counted, block)
			lookups += counted.lookups
			return err
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(lookups)/float64(b.N), "input-queries/op")
}

func historyBatchInput(hash string) store.Document {
	return store.Document{"transaction": store.Document{"id": hash}, "index": 0}
}

func historyBatchRedeemer(index int, value string) store.Document {
	return store.Document{"validator": store.Document{"purpose": "spend", "index": index}, "redeemer": value}
}

func TestHistoryBlockInputBatchPreservesOrderedSpends(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	address, buyer := historyAddress(t, "1"), historyAddress(t, "2")
	e.Venues = []Venue{{"jpg-v3", address}}
	a, b, c, d := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	p := strings.Repeat("f", 56)
	unit := p + "01"
	seed := historyRawTx(a, []any{}, []any{historyRawOutput(address, "2000000", unit, "1", "")}, store.Document{p: store.Document{"01": "1"}})
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: a, Transactions: []store.Document{seed}})
	first := historyRawTx(b, []any{}, []any{historyRawOutput(address, "2000000", "", "", "")}, nil)
	// Wire order differs from canonical ledger order. Unknown inputs remain
	// absent; both existing and just-created retained inputs keep their indices.
	second := historyRawTx(c, []any{historyBatchInput(b), historyBatchInput(a), historyBatchInput(strings.Repeat("0", 64))}, []any{
		historyRawOutput(address, "2000000", "", "", ""), historyRawOutput(buyer, "2000000", unit, "1", ""),
	}, nil)
	second["redeemers"] = []any{historyBatchRedeemer(1, "d87980"), historyBatchRedeemer(2, "d87a80")}
	third := historyRawTx(d, []any{historyBatchInput(c)}, []any{}, nil)
	third["redeemers"] = []any{historyBatchRedeemer(0, "d87b80")}
	var lookups int
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		counted := &historyInputCountingTx{Tx: tx}
		err := e.persistHistoryBlock(ctx, counted, Block{Slot: 200, Hash: d, Transactions: []store.Document{first, second, third}})
		lookups = counted.lookups
		return err
	})
	if err != nil || lookups != 1 {
		t.Fatalf("lookups=%d error=%v", lookups, err)
	}
	for _, want := range []struct {
		hash, spend, redeemer string
		index                 uint32
	}{{a, c, "d87980", 1}, {b, c, "d87a80", 2}, {c, d, "d87b80", 0}} {
		rows, err := e.historyMatches(ctx, "*@"+want.hash, url.Values{})
		if err != nil || len(rows) == 0 || rows[0].Spent == nil || rows[0].Spent.InputIndex == nil || *rows[0].Spent.InputIndex != want.index || rows[0].Spent.TxHash != want.spend || rows[0].Spent.Redeemer != want.redeemer {
			t.Fatalf("%s: %v %v", want.hash, rows, err)
		}
	}
	produced, err := e.historyMatches(ctx, "*@"+c, url.Values{})
	if err != nil || len(produced) != 2 || produced[1].Address != buyer || produced[1].Spent != nil {
		t.Fatal("complete produced-output evidence", produced, err)
	}
	var outputs, tombstones, transactions int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_outputs),(SELECT count(*) FROM spent_market_outputs),(SELECT count(*) FROM chain_history_transactions)`).Scan(&outputs, &tombstones, &transactions); err != nil || outputs != 3 || tombstones != 3 || transactions != 4 {
		t.Fatal(outputs, tombstones, transactions, err)
	}
	asset, err := e.DB.Asset(ctx, unit)
	if err != nil || store.String(asset, "quantity") != "1" {
		t.Fatal(asset, err)
	}
}

func TestHistoryBlockInputBatchCIP68Updates(t *testing.T) {
	for _, hashed := range []bool{false, true} {
		t.Run(fmt.Sprint(hashed), func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			ref, user := p+"000643b001", p+"000de14001"
			address := historyAddress(t, "1") // Unwatched reference outputs must also be retained.
			var raw []store.Document
			for i, name := range []string{"first", "middle", "final"} {
				data, err := cardano.Encode(map[string]any{"name": name, "image": "https://example.com/" + name + ".png"})
				if err != nil {
					t.Fatal(err)
				}
				output := historyRawOutput(address, "2000000", ref, "1", hex.EncodeToString(data))
				inputs := []any{}
				var mint store.Document
				if i == 0 {
					mint = store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}}
				} else {
					inputs = append(inputs, historyBatchInput(fmt.Sprintf("%064x", i)))
				}
				tx := historyRawTx(fmt.Sprintf("%064x", i+1), inputs, []any{output}, mint)
				if hashed && i == 2 {
					h := blake2b.Sum256(data)
					delete(output, "datum")
					output["datumHash"] = hex.EncodeToString(h[:])
					tx["datums"] = store.Document{hex.EncodeToString(h[:]): hex.EncodeToString(data)}
				}
				raw = append(raw, tx)
			}
			persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("f", 64), Transactions: raw})
			asset, err := e.DB.Asset(ctx, user)
			if err != nil || store.String(asset, "name") != "final" || store.String(asset, "image") != "https://example.com/final.png" || store.String(asset, "quantity") != "1" || asset["complete"] != true {
				t.Fatal(asset, err)
			}
			var live, spent int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE spent_slot IS NULL),count(*) FILTER(WHERE spent_slot IS NOT NULL) FROM chain_history_outputs`).Scan(&live, &spent); err != nil || live != 1 || spent != 2 {
				t.Fatal(live, spent, err)
			}
		})
	}
}

func TestHistoryBlockInputBatchRejectsRepeatedConsumption(t *testing.T) {
	for _, source := range []string{"existing", "same-block", "already-spent"} {
		t.Run(source, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			address := historyAddress(t, "1")
			e.Venues = []Venue{{"jpg-v3", address}}
			a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
			create := historyRawTx(a, []any{}, []any{historyRawOutput(address, "2000000", "", "", "")}, nil)
			spend := historyRawTx(b, []any{historyBatchInput(a)}, []any{}, nil)
			duplicate := historyRawTx(c, []any{historyBatchInput(a)}, []any{}, nil)
			block := Block{Slot: 300, Hash: c}
			wantOutputs, wantTransactions, wantSpent := 1, 1, 0
			switch source {
			case "same-block":
				block.Transactions = []store.Document{create, spend, duplicate}
				wantOutputs, wantTransactions = 0, 0
			case "existing":
				persistHistoryFixture(t, e, Block{Slot: 100, Hash: a, Transactions: []store.Document{create}})
				block.Transactions = []store.Document{spend, duplicate}
			case "already-spent":
				persistHistoryFixture(t, e, Block{Slot: 100, Hash: a, Transactions: []store.Document{create}})
				persistHistoryFixture(t, e, Block{Slot: 200, Hash: b, Transactions: []store.Document{spend}})
				block.Transactions = []store.Document{duplicate}
				wantTransactions, wantSpent = 2, 1
			}
			err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.persistHistoryBlock(ctx, tx, block) })
			if err == nil || !strings.Contains(err.Error(), "consumed twice") {
				t.Fatal("double spend accepted", err)
			}
			var outputs, transactions, spent int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_outputs),(SELECT count(*) FROM chain_history_transactions),(SELECT count(*) FROM spent_market_outputs)`).Scan(&outputs, &transactions, &spent); err != nil || outputs != wantOutputs || transactions != wantTransactions || spent != wantSpent {
				t.Fatal("failed block leaked writes", outputs, transactions, spent, err)
			}
		})
	}
}

func TestHistoryBlockInputBatchMalformedLaterTransactionIsAtomic(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	first := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, store.Document{p: store.Document{"01": "1"}})
	malformed := historyRawTx(strings.Repeat("c", 64), []any{}, nil, nil)
	malformed["outputs"] = "invalid"
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return e.persistHistoryBlock(ctx, tx, Block{Slot: 100, Transactions: []store.Document{first, malformed}})
	})
	if err == nil {
		t.Fatal("malformed later transaction accepted")
	}
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_assets`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial mint survived", count, err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return e.persistHistoryBlock(canceled, tx, Block{Transactions: []store.Document{first}})
	})
	if err != context.Canceled {
		t.Fatal("cancellation lost", err)
	}
}
