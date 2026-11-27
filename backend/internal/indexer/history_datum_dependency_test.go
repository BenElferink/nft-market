package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// legacyHistoryDatumDependencySQL is the pre-#335 statement, kept as the oracle:
// one OR over transaction_id, spend_tx and outref, which scans the whole table.
const legacyHistoryDatumDependencySQL = `WITH t AS(SELECT outputs,spending_inputs,reference_inputs FROM chain_history_transactions WHERE transaction_id=$1), refs AS(SELECT i->>'txHash'||'#'||(i->>'index') AS outref FROM t CROSS JOIN LATERAL jsonb_array_elements(COALESCE(t.spending_inputs,'[]'::jsonb)||COALESCE(t.reference_inputs,'[]'::jsonb)) i), deps AS(SELECT o.body->>'datum_hash' AS hash FROM chain_history_outputs o WHERE o.transaction_id=$1 OR o.spend_tx=$1 OR o.outref IN(SELECT outref FROM refs) UNION SELECT i->>'datum_hash' FROM t CROSS JOIN LATERAL jsonb_array_elements(t.outputs) i) SELECT DISTINCT hash FROM deps WHERE hash ~ '^[a-f0-9]{64}$' ORDER BY hash LIMIT 8193`

func datumDependencyHashes(t *testing.T, e *Engine, sql, transaction string) []string {
	t.Helper()
	rows, err := e.DB.Pool.Query(context.Background(), sql, transaction)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	hashes := []string{}
	for rows.Next() {
		var h string
		if err = rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return hashes
}

type datumDependencyFixture struct {
	e   *Engine
	seq int
}

func (f *datumDependencyFixture) hash(prefix string) string {
	f.seq++
	return fmt.Sprintf("%s%063x", prefix, f.seq)
}

// output stores one retained output; spend is "" while unspent.
func (f *datumDependencyFixture) output(t *testing.T, tx string, index int, datum, spend string, spentSlot int64) string {
	t.Helper()
	outref := fmt.Sprintf("%s#%d", tx, index)
	body := map[string]any{"txHash": tx, "index": index}
	if datum != "" {
		body["datum_hash"] = datum
	}
	raw, _ := json.Marshal(body)
	var spendTx, slot any
	if spend != "" {
		spendTx, slot = spend, spentSlot
	}
	if _, err := f.e.DB.Pool.Exec(context.Background(), `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body,spend_tx,spent_slot) VALUES($1,$2,$3,'addr_fixture',10,'{}',$4::jsonb,$5,$6)`, outref, tx, index, string(raw), spendTx, slot); err != nil {
		t.Fatal(err)
	}
	return outref
}

func refsJSON(outrefs ...string) string {
	refs := []map[string]any{}
	for _, o := range outrefs {
		tx, index, _ := strings.Cut(o, "#")
		var n int
		fmt.Sscan(index, &n)
		refs = append(refs, map[string]any{"txHash": tx, "index": n})
	}
	raw, _ := json.Marshal(refs)
	return string(raw)
}

// transaction stores a retained transaction row the way history.go does: a
// successful one records its inputs, a phase-2 failure records none.
func (f *datumDependencyFixture) transaction(t *testing.T, id string, successful bool, inputs, references []string, outputDatums ...string) {
	t.Helper()
	outputs := []map[string]any{}
	for i, d := range outputDatums {
		outputs = append(outputs, map[string]any{"txHash": id, "index": i, "datum_hash": d})
	}
	rawOutputs, _ := json.Marshal(outputs)
	var spending any
	if successful {
		spending = refsJSON(inputs...)
	}
	if _, err := f.e.DB.Pool.Exec(context.Background(), `INSERT INTO chain_history_transactions(transaction_id,slot,outputs,reference_inputs,transaction_index,spends_inputs,spending_inputs) VALUES($1,20,$2::jsonb,$3::jsonb,0,$4,$5::jsonb)`, id, string(rawOutputs), refsJSON(references...), successful, spending); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryDatumDependencyMatchesLegacyClosure(t *testing.T) {
	e := integrationEngine(t)
	f := &datumDependencyFixture{e: e}
	source, other, success, failed, orphan, unknown := f.hash("a"), f.hash("b"), f.hash("c"), f.hash("d"), f.hash("e"), f.hash("f")

	// Outputs created by source: two spent by success, one referenced by it,
	// one spent as collateral by the failed transaction, one never touched.
	spentA := f.output(t, source, 0, f.hash("1"), success, 20)
	spentB := f.output(t, source, 1, "", success, 20)
	referenced := f.output(t, source, 2, f.hash("2"), "", 0)
	collateral := f.output(t, source, 3, f.hash("3"), failed, 20)
	f.output(t, source, 4, f.hash("4"), "", 0)
	// An input of success that is not retained (only the row records it), and
	// an orphan spend whose spending transaction row is absent.
	notRetained := other + "#9"
	f.output(t, other, 0, f.hash("5"), orphan, 20)
	// Outputs created by success, with and without a datum, and one that a body
	// datum also names (deduplicated).
	shared := f.hash("6")
	f.output(t, success, 0, shared, "", 0)
	f.output(t, success, 1, "not-a-datum-hash", "", 0)

	f.transaction(t, source, true, nil, nil, f.hash("7"))
	f.transaction(t, success, true, []string{spentA, spentB, notRetained}, []string{referenced}, shared, f.hash("8"))
	f.transaction(t, failed, false, nil, nil, f.hash("9"))
	_ = collateral

	for _, tx := range []string{source, other, success, failed, orphan, unknown} {
		want := datumDependencyHashes(t, e, legacyHistoryDatumDependencySQL, tx)
		got := datumDependencyHashes(t, e, historyDatumDependencySQL, tx)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("closure of %s differs\n got %v\nwant %v", tx[:1], got, want)
		}
	}
	// The cases are not vacuous.
	if n := len(datumDependencyHashes(t, e, historyDatumDependencySQL, success)); n != 4 {
		t.Fatal("successful closure", n)
	}
	if n := len(datumDependencyHashes(t, e, historyDatumDependencySQL, failed)); n != 2 {
		t.Fatal("collateral closure", n)
	}
	if n := len(datumDependencyHashes(t, e, historyDatumDependencySQL, orphan)); n != 1 {
		t.Fatal("orphan spend closure", n)
	}
}

// The unindexed spend_tx scan must not run for a transaction whose row records
// its inputs: that scan was the whole cost of the statement in production.
func TestHistoryDatumDependencySkipsSpendScanForRecordedInputs(t *testing.T) {
	e := integrationEngine(t)
	f := &datumDependencyFixture{e: e}
	source, success, failed := f.hash("a"), f.hash("c"), f.hash("d")
	spent := f.output(t, source, 0, f.hash("1"), success, 20)
	f.output(t, source, 1, f.hash("2"), failed, 20)
	f.transaction(t, success, true, []string{spent}, nil)
	f.transaction(t, failed, false, nil, nil)

	spendScanLoops := func(tx string) (int, bool) {
		var raw []byte
		if err := e.DB.Pool.QueryRow(context.Background(), "EXPLAIN (ANALYZE, FORMAT JSON) "+historyDatumDependencySQL, tx).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var plans []map[string]any
		if err := json.Unmarshal(raw, &plans); err != nil {
			t.Fatal(err)
		}
		loops, found := 0, false
		var walk func(map[string]any)
		walk = func(n map[string]any) {
			if filter, _ := n["Filter"].(string); strings.Contains(filter, "spend_tx") {
				found = true
				l, _ := n["Actual Loops"].(float64)
				loops += int(l)
			}
			if cond, _ := n["Index Cond"].(string); strings.Contains(cond, "spend_tx") {
				found = true
			}
			children, _ := n["Plans"].([]any)
			for _, c := range children {
				walk(c.(map[string]any))
			}
		}
		walk(plans[0]["Plan"].(map[string]any))
		return loops, found
	}
	if loops, found := spendScanLoops(success); !found || loops != 0 {
		t.Fatalf("spend_tx scan ran for a successful transaction: found=%v loops=%d", found, loops)
	}
	if loops, found := spendScanLoops(failed); !found || loops == 0 {
		t.Fatalf("spend_tx scan skipped for a collateral spend: found=%v loops=%d", found, loops)
	}
}
