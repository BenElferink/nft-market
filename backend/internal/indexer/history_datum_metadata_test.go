package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func installMetadataIndexFixture(t *testing.T, e *Engine) {
	t.Helper()
	ctx := context.Background()
	c, err := e.DB.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	if _, err = baseline.InstallMetadataDatumIndex(ctx, c.Conn()); err != nil {
		t.Fatal(err)
	}
}
func drainMetadataDatumFixtures(t *testing.T, e *Engine) int {
	t.Helper()
	ctx := context.Background()
	count := 0
	for count < 100 {
		j, err := e.Queue.Claim(ctx, "chain-indexer-asset")
		if err != nil {
			t.Fatal(err)
		}
		if j == nil {
			return count
		}
		var w Work
		if err = json.Unmarshal(j.Payload, &w); err != nil || w.Kind != "chain-datum-metadata" {
			t.Fatal(w, err)
		}
		if err = e.Process(ctx, j); err != nil {
			t.Fatal(err)
		}
		count++
	}
	t.Fatal("metadata repair failed to finish bounded pages")
	return count
}

func TestHistoryDatumMetadataBoundedDurableFanout(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	installMetadataIndexFixture(t, e)
	p := fmt.Sprintf("%056x", 1)
	hash := fmt.Sprintf("%064x", 2)
	// More than one output and more than one unit page. Their common direct
	// metadata preimage is revealed only after all hashed references exist.
	datum := cborHex(t, store.Document{"name": "recovered", "image": "ipfs://recovered"})
	// Use its actual authenticated hash in the witness.
	decoded, err := decodeHistoryTransaction(historyRawTx(hash, []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", p+"000643b000", "1", datum)}, nil), Block{}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	var datumHash string
	for h := range decoded.Datums {
		datumHash = h
	}
	units := []string{}
	mints := store.Document{}
	for i := 0; i < datumMetadataUnits+4; i++ {
		suffix := fmt.Sprintf("%04x", i)
		ref, user := p+"000643b0"+suffix, p+"000de140"+suffix
		units = append(units, ref)
		mints[ref[56:]], mints[user[56:]] = "1", "1"
	}
	output := historyRawOutput(historyAddress(t, "1"), "2000000", "", "", "")
	values := store.Document{}
	for _, unit := range units[:len(units)-1] {
		values[unit[56:]] = "1"
	}
	mapOf(output["value"])[p] = values
	output["datumHash"] = datumHash
	second := historyRawOutput(historyAddress(t, "1"), "2000000", units[len(units)-1], "1", "")
	second["datumHash"] = datumHash
	raw := historyRawTx(hash, []any{}, []any{output, second}, store.Document{p: mints})
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
	witness := historyRawTx(fmt.Sprintf("%064x", 3), []any{}, []any{}, nil)
	witness["datums"] = store.Document{datumHash: datum}
	persistHistoryFixture(t, e, Block{Slot: 101, Transactions: []store.Document{witness}})
	var n int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE name='recovered'`).Scan(&n); err != nil || n != 0 {
		t.Fatal("discovery performed fanout", n, err)
	}
	first, err := e.Queue.Claim(ctx, "chain-indexer-asset")
	if err != nil || first == nil {
		t.Fatal(first, err)
	}
	// Missing required index fails closed, retaining the durable job.
	if _, err = e.DB.Pool.Exec(ctx, `DROP INDEX catalogue.chain_history_datum_metadata_page`); err != nil {
		t.Fatal(err)
	}
	if err = e.Process(ctx, first); err == nil {
		t.Fatal("missing index admitted")
	}
	installMetadataIndexFixture(t, e)
	// A failing projection must roll back both display writes and continuation.
	if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.fail_metadata_page() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.name='recovered' THEN RAISE EXCEPTION 'forced metadata page failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_metadata_page BEFORE INSERT ON assets FOR EACH ROW EXECUTE FUNCTION application.fail_metadata_page()`); err != nil {
		t.Fatal(err)
	}
	if err = e.Process(ctx, first); err == nil {
		t.Fatal("forced failure accepted")
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-asset' AND finished_at IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatal("partial continuation escaped rollback", n, err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER fail_metadata_page ON assets; DROP FUNCTION application.fail_metadata_page()`); err != nil {
		t.Fatal(err)
	}
	if err = e.Process(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE name='recovered'`).Scan(&n); err != nil || n != datumMetadataUnits*2 {
		t.Fatal("page exceeded or missed bound", n, err)
	}
	// A fresh Engine/Queue resumes the payload cursor; later-page burn stays absent.
	restarted := &Engine{DB: e.DB, Queue: queue.Queue{DB: e.DB}, Provider: e.Provider}
	burned := p + "000de140" + fmt.Sprintf("%04x", datumMetadataUnits+2)
	persistHistoryFixture(t, e, Block{Slot: 102, Transactions: []store.Document{historyRawTx(fmt.Sprintf("%064x", 4), []any{}, []any{}, store.Document{p: store.Document{burned[56:]: "-1"}})}})
	if pages := drainMetadataDatumFixtures(t, restarted); pages != 3 {
		t.Fatal("unexpected continuation count", pages)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE name='recovered'`).Scan(&n); err != nil || n != (datumMetadataUnits+4)*2-1 {
		t.Fatal("cohort lost or burn resurrected", n, err)
	}
	if a, err := e.DB.Asset(ctx, burned); err != nil || a != nil {
		t.Fatal(a, err)
	}
	// Continuations deduplicate by exact immutable hash/outref/array cursor.
	if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		w := Work{TxHash: datumHash, Item: hash + "#0", Start: 33}
		if err := enqueueDatumMetadata(ctx, tx, w); err != nil {
			return err
		}
		return enqueueDatumMetadata(ctx, tx, w)
	}); err != nil {
		t.Fatal(err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE finished_at IS NULL AND queue='chain-indexer-asset'`).Scan(&n); err != nil || n != 1 {
		t.Fatal("cursor dedup failed", n, err)
	}
}

func TestHistoryDatumMetadataWaitsForOwnerCollectionUpdate(t *testing.T) {
	e := integrationEngine(t)
	installMetadataIndexFixture(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := fmt.Sprintf("%056x", 9)
	ref, user := p+"000643b041", p+"000de14041"
	datum := cborHex(t, store.Document{"name": "Automatic 1", "image": "ipfs://automatic"})
	probe, err := decodeHistoryTransaction(historyRawTx(fmt.Sprintf("%064x", 8), []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", datum)}, nil), Block{}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	var datumHash string
	for h := range probe.Datums {
		datumHash = h
	}
	output := historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", "")
	output["datumHash"] = datumHash
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{historyRawTx(fmt.Sprintf("%064x", 8), []any{}, []any{output}, store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}})}})
	witness := historyRawTx(fmt.Sprintf("%064x", 9), []any{}, []any{}, nil)
	witness["datums"] = store.Document{datumHash: datum}
	persistHistoryFixture(t, e, Block{Slot: 101, Transactions: []store.Document{witness}})
	owner, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Rollback(context.Background())
	if _, err = owner.Exec(ctx, `UPDATE collections SET title='Owner title',logo='https://example.com/owner',banner='https://example.com/banner',title_owner_set=true,media_owner_set=true,body=body||'{"title":"Owner title","logo":"https://example.com/owner","banner":"https://example.com/banner"}'::jsonb WHERE chain='cardano' AND policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	var xid string
	if err = owner.QueryRow(ctx, `SELECT pg_current_xact_id()::text`).Scan(&xid); err != nil {
		t.Fatal(err)
	}
	j, err := e.Queue.Claim(ctx, "chain-indexer-asset")
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	finished := make(chan error, 1)
	go func() { finished <- e.Process(ctx, j) }()
	// The owner does not take the global history fence. Its row lock must still
	// serialize metadata projection and the derived collection/CMS reads.
	for {
		var waiting bool
		if err = e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='transactionid' AND transactionid=$1::xid AND NOT granted)`, xid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case err := <-finished:
			t.Fatal("repair bypassed owner row lock", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err = owner.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-finished; err != nil {
		t.Fatal(err)
	}
	collection, err := e.DB.Collection(ctx, p)
	if err != nil || collection["title"] != "Owner title" || collection["logo"] != "https://example.com/owner" || collection["banner"] != "https://example.com/banner" {
		t.Fatal("owner CMS overwritten", collection, err)
	}
	a, err := e.DB.Asset(ctx, user)
	if err != nil || a["name"] != "Automatic 1" {
		t.Fatal("metadata not projected", a, err)
	}
}

// datumRevealFixture stores one output holding a CIP-68 reference unit under a
// datum hash, optionally spends it, then reveals the datum, which enqueues one
// metadata repair job. It returns the user token the repair would project.
func datumRevealFixture(t *testing.T, e *Engine, spend bool) string {
	t.Helper()
	p := fmt.Sprintf("%056x", 21)
	ref, user := p+"000643b051", p+"000de14051"
	created := fmt.Sprintf("%064x", 22)
	datum := cborHex(t, store.Document{"name": "Late reveal", "image": "ipfs://late"})
	probe, err := decodeHistoryTransaction(historyRawTx(created, []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", datum)}, nil), Block{}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	var datumHash string
	for h := range probe.Datums {
		datumHash = h
	}
	output := historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", "")
	output["datumHash"] = datumHash
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{historyRawTx(created, []any{}, []any{output}, store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}})}})
	if spend {
		// The reference token moves to an output with no datum hash.
		moved := historyRawOutput(historyAddress(t, "2"), "2000000", ref, "1", "")
		persistHistoryFixture(t, e, Block{Slot: 101, Transactions: []store.Document{historyRawTx(fmt.Sprintf("%064x", 23), []any{store.Document{"transaction": store.Document{"id": created}, "index": 0}}, []any{moved}, nil)}})
	}
	witness := historyRawTx(fmt.Sprintf("%064x", 24), []any{}, []any{}, nil)
	witness["datums"] = store.Document{datumHash: datum}
	persistHistoryFixture(t, e, Block{Slot: 102, Transactions: []store.Document{witness}})
	return user
}

// A revealed datum whose outputs hold no live reference unit projects nothing,
// so its repair finishes without the global history lock that every discover
// commit waits on, and leaves no continuation behind (#335). A qualifying one
// still waits for the lock and projects.
func TestHistoryDatumMetadataSkipsHistoryLockWithoutLiveReference(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spend bool
	}{{"spent-reference", true}, {"live-reference", false}} {
		t.Run(tc.name, func(t *testing.T) {
			e := integrationEngine(t)
			installMetadataIndexFixture(t, e)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			user := datumRevealFixture(t, e, tc.spend)
			holder, err := e.DB.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Rollback(context.Background())
			if _, err = holder.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
				t.Fatal(err)
			}
			j, err := e.Queue.Claim(ctx, "chain-indexer-asset")
			if err != nil || j == nil {
				t.Fatal(j, err)
			}
			finished := make(chan error, 1)
			go func() { finished <- e.Process(ctx, j) }()
			if tc.spend {
				select {
				case err = <-finished:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("repair with nothing to project waited for the history lock")
				}
				var open int
				if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-asset' AND finished_at IS NULL`).Scan(&open); err != nil || open != 0 {
					t.Fatal("continuation left behind", open, err)
				}
				if a, err := e.DB.Asset(ctx, user); err != nil || a["name"] == "Late reveal" {
					t.Fatal("spent reference projected", a, err)
				}
				return
			}
			for {
				var waiting bool
				if err = e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND classid=0 AND objid=714903519::oid AND NOT granted)`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case err := <-finished:
					t.Fatal("qualifying repair bypassed the history lock", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
			}
			if err = holder.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if err = <-finished; err != nil {
				t.Fatal(err)
			}
			if a, err := e.DB.Asset(ctx, user); err != nil || a["name"] != "Late reveal" {
				t.Fatal("metadata not projected", a, err)
			}
		})
	}
}

// The pre-lock check agrees with referenceUnit on every unit shape.
func TestDatumMetadataPendingMatchesReferenceUnit(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := fmt.Sprintf("%056x", 31)
	for _, unit := range []string{p + "000643b0", p + "000643b001", p + "000de14001", p + "000643b", p, p + "100643b001", p + "00064" + "3b001"} {
		var got bool
		if err := e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM unnest(ARRAY[$1]::text[]) u WHERE length(u)>=64 AND substr(u,57,8)='000643b0')`, unit).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != referenceUnit(unit) {
			t.Fatal("pending predicate differs from referenceUnit", unit, got)
		}
	}
	if !strings.Contains(datumMetadataPendingSQL, "length(u)>=64 AND substr(u,57,8)='000643b0'") {
		t.Fatal("pending SQL no longer uses the checked predicate")
	}
}
