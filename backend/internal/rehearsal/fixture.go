package rehearsal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/blake2b"
)

var invariantQueries = map[string]string{
	"activity":                   `SELECT to_jsonb(a)::text FROM activity a UNION ALL SELECT to_jsonb(m)::text FROM activity_members m ORDER BY 1`,
	"books":                      `SELECT jsonb_build_array('listing',id,price_num::text,body)::text FROM listings UNION ALL SELECT jsonb_build_array('offer',id,amount_lovelace,body)::text FROM offers ORDER BY 1`,
	"memberships":                `SELECT to_jsonb(m)::text FROM market_order_members m ORDER BY to_jsonb(m)::text`,
	"sales":                      `SELECT to_jsonb(s)::text FROM sales s UNION ALL SELECT to_jsonb(m)::text FROM sale_members m UNION ALL SELECT to_jsonb(v)::text FROM market_volume_totals v ORDER BY 1`,
	"loyalty":                    `SELECT to_jsonb(p)::text FROM loyalty_programs p UNION ALL SELECT to_jsonb(q)::text FROM loyalty_quotes q UNION ALL SELECT to_jsonb(c)::text FROM loyalty_candidates c UNION ALL SELECT to_jsonb(c)::text FROM loyalty_credits c ORDER BY 1`,
	"paymentsAndSignedIntent":    `SELECT to_jsonb(s)::text FROM loyalty_sessions s UNION ALL SELECT to_jsonb(p)::text FROM loyalty_payment_receipts p UNION ALL SELECT to_jsonb(c)::text FROM loyalty_payment_challenges c UNION ALL SELECT to_jsonb(a)::text FROM fee_authorizations a ORDER BY 1`,
	"signedResyncAndCursors":     `SELECT to_jsonb(s)::text FROM signed_write_receipts s UNION ALL SELECT to_jsonb(m)::text FROM market_resync_windows m UNION ALL SELECT to_jsonb(c)::text FROM chain_history_cursor c UNION ALL SELECT to_jsonb(c)::text FROM block_cursors c UNION ALL SELECT to_jsonb(c)::text FROM index_cursors c ORDER BY 1`,
	"claimsAndWindows":           `SELECT jsonb_build_array(id,queue,payload,idempotency_key,claim_token,locked_until,attempts,finished_at,waiting_datum_hash,waiting_datum_outref)::text FROM indexer_jobs UNION ALL SELECT jsonb_build_array(id,pipeline,pending,body,completed_at)::text FROM work_windows UNION ALL SELECT to_jsonb(w)::text FROM window_completions w ORDER BY 1`,
	"legacyUnknownAndKnownEmpty": `SELECT jsonb_build_array(transaction_id,transaction_index,reference_inputs,required_extra_signatories,spending_inputs,spending_redeemers,transaction_mint,minting_redeemers,validity_interval,transaction_fee)::text FROM chain_history_transactions ORDER BY transaction_id`,
}

// SeedThrough029 is only a fresh-fixture initializer. It executes immutable
// embedded bytes and records their exact hashes. The actual DB.Migrate runner
// then proves the additive upgrade and concurrent-index phases on existing data.
func SeedThrough029(ctx context.Context, p *pgxpool.Pool) error {
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		return err
	}
	for _, f := range entries {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".sql") {
			continue
		}
		n, e := strconv.Atoi(f.Name()[:3])
		if e != nil || n > 29 {
			continue
		}
		body, e := migrations.Files.ReadFile(f.Name())
		if e != nil {
			return e
		}
		sum := sha256.Sum256(body)
		tx, e := p.Begin(ctx)
		if e != nil {
			return e
		}
		_, e = tx.Exec(ctx, string(body))
		if e == nil {
			_, e = tx.Exec(ctx, `INSERT INTO schema_migrations(id,checksum) VALUES($1,$2)`, strings.TrimSuffix(f.Name(), ".sql"), hex.EncodeToString(sum[:]))
		}
		if e != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("initial phase %s: %w", f.Name(), e)
		}
		if e = tx.Commit(ctx); e != nil {
			return e
		}
	}
	return seedApplication(ctx, p)
}
func seedApplication(ctx context.Context, p *pgxpool.Pool) error {
	policy, other, pay := strings.Repeat("a", 56), strings.Repeat("b", 56), strings.Repeat("c", 56)
	hash := strings.Repeat("d", 64)
	block := strings.Repeat("e", 64)
	ref := store.Document{"txHash": hash, "index": 3}
	manifest := store.Document{"version": 1, "orderId": "local-basket", "network": "mainnet", "profile": "jpg-v2-swap", "source": store.Document{"ref": ref, "address": "local-source", "datumHash": strings.Repeat("f", 64), "value": store.Document{"lovelace": "3000000"}}, "makerAuthority": strings.Repeat("f", 56), "refundAddress": "local-seller", "offered": []store.Document{{"unit": policy + "01", "quantity": "1"}, {"unit": policy + "02", "quantity": "7"}, {"unit": other + "01", "quantity": "1"}}, "obligations": []store.Document{{"payoutIndex": 0, "address": "local-seller", "exact": store.Document{"lovelace": "11000000", "assets": []store.Document{{"unit": pay, "quantity": "2"}}}, "wildcards": []store.Document{{"policyId": pay, "quantity": "3"}}}}}
	listing := store.Document{"id": "local-order", "chain": "cardano", "venue": "jpg-v2", "utxo": ref, "asset": store.Document{"unit": policy + "01", "policyId": policy, "assetName": "01", "quantity": "1"}, "collectionPolicyId": policy, "seller": "local-seller", "priceLovelace": "11000000", "listedAtMs": int64(1), "marketOrder": manifest}
	if err := store.UpsertListing(ctx, p, listing, "local-recovery"); err != nil {
		return err
	}
	offer := store.Document{}
	for k, v := range listing {
		offer[k] = v
	}
	offer["id"] = "local-offer"
	offer["kind"] = "asset"
	offer["policyId"] = pay
	offer["assetName"] = ""
	offer["amountLovelace"] = "11000000"
	offer["offeror"] = "local-buyer"
	if err := store.UpsertOffer(ctx, p, offer, "local-recovery"); err != nil {
		return err
	}
	sale := store.Document{"id": "local-basket-sale", "asset": store.Document{"unit": policy + "01", "quantity": "3"}, "priceScope": "order", "orderId": "local-order", "members": []store.Document{{"unit": policy + "01", "quantity": "3"}, {"unit": other + "01", "quantity": "18446744073709551615"}}, "collectionPolicyId": "", "priceLovelace": "9007199254740993", "soldAtMs": int64(1)}
	if err := store.UpsertSale(ctx, p, sale); err != nil {
		return err
	}
	native := store.Document{"id": "local-native-sale", "asset": store.Document{"unit": policy + "01", "quantity": "1"}, "priceScope": "order", "orderId": "local-native", "members": []store.Document{{"unit": policy + "01", "quantity": "1"}}, "collectionPolicyId": "", "priceLovelace": "0", "consideration": store.Document{"assets": store.Document{pay: "18446744073709551615"}}, "soldAtMs": int64(2)}
	if err := store.UpsertSale(ctx, p, native); err != nil {
		return err
	}
	activity := store.Document{"id": "local-activity", "priceScope": "order", "marketOrder": manifest, "members": sale["members"], "consideration": native["consideration"]}
	if _, err := p.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano','local-activity',$1,$2,1,'sold',$3)`, policy, policy+"01", store.JSON(activity)); err != nil {
		return err
	}
	statements := []struct {
		q    string
		args []any
	}{
		{`INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,stable_slot,stable_hash) VALUES('local-program','mainnet',100,$1,120,$2)`, []any{hash, block}},
		{`INSERT INTO loyalty_sessions(token_hash,network,payment_address,actor,expires_at) VALUES('local-session','mainnet','local-payment','local-actor','2099-01-01')`, nil},
		{`INSERT INTO loyalty_challenges(id,network,payment_address,signing_address,actor,message,expires_at,consumed_at) VALUES('local-challenge','mainnet','local-payment','local-signing','local-actor','fixture-only','2099-01-01','2026-01-01')`, nil},
		{`INSERT INTO loyalty_payment_challenges(id,network,session_hash,actor,active_payment_address,holding_address,message,expires_at,consumed_at) VALUES('local-proof','mainnet','local-session','local-actor','local-payment','local-holding','fixture-only','2099-01-01','2026-01-01')`, nil},
		{`INSERT INTO loyalty_payment_receipts(id,network,session_hash,actor,active_payment_address,holding_address,payment_key_hash,expires_at) VALUES('local-payment-receipt','mainnet','local-session','local-actor','local-payment','local-holding','local-key','2099-01-01')`, nil},
		{`INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash,holder_snapshot,benefits_config_version) VALUES('local-pending','local-program','mainnet','local-release','local-payment','local-actor',true,'buy',2,'local-operation',17,2,0,'2099-01-01',999999,$1,'{"balance":"9007199254740993"}','local-config'),('local-confirmed','local-program','mainnet','local-release','local-payment','local-actor',true,'buy',1,'local-confirmed-operation',16,2,0,'2099-01-01',999999,$2,'{}','local-config')`, []any{hash, block}},
		{`INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot,status,stable_slot,stable_hash) VALUES('mainnet',$1,'local-program','local-pending','local-actor',true,'buy',999999,'pending',NULL,NULL),('mainnet',$2,'local-program','local-confirmed','local-actor',true,'buy',999999,'confirmed',120,$2)`, []any{hash, block}},
		{`INSERT INTO loyalty_credits(program_id,network,body_hash,actor,slot,block_hash) VALUES('local-program','mainnet',$1,'local-actor',120,$1)`, []any{block}},
		{`INSERT INTO fee_authorizations(network,body_hash,quote_id,state,wallet_cbor,signed_cbor,authorization_witness,lease_token,lease_until) VALUES('mainnet',$1,'local-pending','submitted','d8799f00ff','d8799f1800ff','fixture-witness','retained-claim','2099-01-01')`, []any{hash}},
		{`INSERT INTO signed_write_receipts(id,created_at) VALUES('local-signed-resync',1)`, nil},
		{`INSERT INTO market_resync_windows(chain,address,policy_id,body) VALUES('cardano','local-source',$1,'{"epoch":7,"catalogPending":true,"cursor":120}')`, []any{policy}},
		{`INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at) VALUES('cardano',4,120,$1,1)`, []any{block}},
		{`INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',4,120,$1,'local-watch',120,1)`, []any{block}},
		{`INSERT INTO index_cursors(chain,body) VALUES('cardano','{"after":"local-policy","epoch":7}')`, nil},
		{`INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body) VALUES('local-window','market','local-source',7,100,120,1,'{"catalogPending":true,"signedResync":true}')`, nil},
		{`INSERT INTO window_completions(window_id,item_key) VALUES('local-window','local-completed-member')`, nil},
		{`INSERT INTO indexer_jobs(id,queue,payload,idempotency_key,claim_token,locked_until,attempts,waiting_datum_hash,waiting_datum_outref) VALUES('00000000-0000-4000-8000-000000000192','market-indexer-item','{"kind":"scan-output","windowId":"local-window"}','local-idempotency',41,'2099-01-01',2,$1,$2)`, []any{block, hash + "#3"}},
		{`INSERT INTO queue_failures(job_id,queue,payload,idempotency_key,parked_at) VALUES('00000000-0000-4000-8000-000000000192','market-indexer-item','{"kind":"scan-output","dormant":true}','local-idempotency',now())`, nil},
		{`INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) VALUES($1,$2,'local-source','local-cohort','disposable fixture; no live evidence')`, []any{hash + "#3", block}},
		{`INSERT INTO spent_market_outputs(outref,spend_tx,spent_slot) VALUES($1,$2,120)`, []any{hash + "#2", block}},
		{`INSERT INTO chain_history_transactions(transaction_id,slot,outputs) VALUES($1,100,'[]')`, []any{hash}},
		{`INSERT INTO chain_history_transactions(transaction_id,slot,outputs,transaction_index,reference_inputs,required_extra_signatories,spending_inputs,spending_redeemers,transaction_mint,minting_redeemers,validity_interval,transaction_fee) VALUES($1,120,'[]',0,'[]','[]','[]','{}','{}','{}','{}','0')`, []any{block}},
	}
	for _, s := range statements {
		if _, err := p.Exec(ctx, s.q, s.args...); err != nil {
			return err
		}
	}
	return checkSemantics(ctx, p)
}
func checkSemantics(ctx context.Context, p *pgxpool.Pool) error {
	checks := map[string]string{
		"complete activity membership and native consideration": `SELECT (SELECT count(*) FROM activity)=1 AND (SELECT count(*) FROM activity_members WHERE role='traded')=2 AND (SELECT count(*) FROM activity_members)=7 AND EXISTS(SELECT FROM activity WHERE body->>'priceScope'='order' AND body->'consideration'->'assets' IS NOT NULL)`,
		"canonical order and complete membership":               `SELECT (SELECT count(*) FROM listings)=1 AND (SELECT count(*) FROM market_order_members WHERE document_kind='listings')=5 AND (SELECT count(*) FROM market_order_members WHERE document_kind='offers')=5`,
		"one unallocated basket total and native zero ADA":      `SELECT (SELECT count(*) FROM sales)=2 AND (SELECT sum(volume_lovelace) FROM market_volume_totals)=9007199254740993 AND EXISTS(SELECT FROM sales WHERE id='local-native-sale' AND price_lovelace='0' AND body->'consideration'->'assets' IS NOT NULL)`,
		"pending and earned credit continuity":                  `SELECT EXISTS(SELECT FROM loyalty_candidates WHERE quote_id='local-pending' AND status='pending' AND stable_slot IS NULL) AND (SELECT count(*) FROM loyalty_credits)=1 AND EXISTS(SELECT FROM loyalty_payment_receipts WHERE id='local-payment-receipt') AND EXISTS(SELECT FROM fee_authorizations WHERE signed_cbor='d8799f1800ff' AND state='submitted' AND lease_token='retained-claim')`,
		"signed resync and unfinished claim":                    `SELECT EXISTS(SELECT FROM signed_write_receipts WHERE id='local-signed-resync') AND EXISTS(SELECT FROM indexer_jobs WHERE claim_token=41 AND attempts=2 AND finished_at IS NULL) AND EXISTS(SELECT FROM work_windows WHERE id='local-window' AND pending=1 AND completed_at IS NULL) AND (SELECT count(*) FROM window_completions)=1`,
		"NULL is distinct from known empty and zero":            `SELECT EXISTS(SELECT FROM chain_history_transactions WHERE reference_inputs IS NULL AND transaction_fee IS NULL AND transaction_index IS NULL) AND EXISTS(SELECT FROM chain_history_transactions WHERE reference_inputs='[]' AND transaction_fee='0' AND transaction_index=0)`,
	}
	names := make([]string, 0, len(checks))
	for n := range checks {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		var ok bool
		if err := p.QueryRow(ctx, checks[name]).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("semantic invariant failed: %s", name)
		}
	}
	return nil
}

// This dormant local observer makes the new ownership/fence and each durable
// deadline part of the exact dump/restore table comparison. No collector runs.
func seedSQLObserver(ctx context.Context, p *pgxpool.Pool) error {
	_, err := p.Exec(ctx, `INSERT INTO console_observe.sql_observer(singleton,owner,fence,lease_until,pipeline_due,database_due,activity_due,history_due,cleanup_due) VALUES(true,$1,41,'2026-01-01T00:00:01Z','2026-01-01T00:00:02Z','2026-01-01T00:00:03Z','2026-01-01T00:00:04Z','2026-01-01T00:00:05Z','2026-01-01T00:00:06Z')`, strings.Repeat("f", 64))
	return err
}

func legacyDigests(ctx context.Context, p *pgxpool.Pool) (map[string]Digest, error) {
	r := map[string]Digest{}
	for n, q := range invariantQueries {
		d, e := fingerprint(ctx, p, q)
		if e != nil {
			return nil, e
		}
		r[n] = d
	}
	return r, nil
}
func sameLegacy(a, b map[string]Digest) error {
	for n, d := range a {
		if other, ok := b[n]; !ok || d != other {
			return fmt.Errorf("additive upgrade changed %s", n)
		}
	}
	return nil
}

type originalCase struct {
	kind evidence.Kind
	raw  []byte
	hash string
}

func archiveOriginals() []originalCase {
	cases := []originalCase{{kind: evidence.Datum, raw: []byte{0xd8, 0x79, 0x9f, 0x18, 0x00, 0xff}}, {kind: evidence.Datum, raw: []byte{0xd8, 0x79, 0x9f, 0x18, 0x01, 0xff}}, {kind: evidence.TransactionBody, raw: []byte{0xa0}}, {kind: evidence.WitnessSet, raw: []byte{0xa0}}}
	for i := range cases {
		sum := blake2b.Sum256(cases[i].raw)
		cases[i].hash = hex.EncodeToString(sum[:])
	}
	return cases
}
func seedArchive(ctx context.Context, db *store.DB, objects *FileObjects) error {
	a := &store.EvidenceArchive{DB: db, Objects: objects, Policy: archivePolicy}
	idx := uint32(2)
	ids := []int64{}
	for i, c := range archiveOriginals() {
		p, e := evidence.Capture(evidence.Key{Network: "preview", Kind: c.kind, Hash: c.hash}, c.raw, evidence.Provenance{Source: "local-recovery-fixture", BlockHash: strings.Repeat("1", 64), TransactionIndex: &idx})
		if e != nil {
			return e
		}
		transaction := strings.Repeat("2", 64)
		if c.kind != evidence.Datum {
			transaction = c.hash
		}
		origin := archive.Context{Reason: "history", BlockSlot: 140, TransactionID: transaction, Outref: transaction + "#1", ObservedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		var id int64
		if e = db.WithTx(ctx, func(tx pgx.Tx) error { var e error; id, e = a.Capture(ctx, tx, p, origin); return e }); e != nil {
			return e
		}
		ids = append(ids, id)
		if i == 0 {
			other := origin
			other.BlockSlot = 150
			other.TransactionID = strings.Repeat("3", 64)
			other.Outref = other.TransactionID + "#2"
			if e = db.WithTx(ctx, func(tx pgx.Tx) error { _, e := a.Capture(ctx, tx, p, other); return e }); e != nil {
				return e
			}
		}
		if i < 2 || i == 3 {
			if done, e := (archive.Worker{Repository: a, Objects: objects, Policy: archivePolicy}).RunOnce(ctx); e != nil || !done {
				return errors.Join(e, errors.New("archive fixture delivery incomplete"))
			}
		}
		if c.kind == evidence.Datum {
			if _, e = db.Pool.Exec(ctx, `UPDATE evidence_archive_records SET legacy_datum_hash=$2 WHERE id=$1`, id, c.hash); e != nil {
				return e
			}
			// Existing cold source data is fixture state, not an operational eviction.
			if _, e = db.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor,archive_record_id) VALUES($1,NULL,$2)`, c.hash, id); e != nil {
				return e
			}
			if _, e = db.Pool.Exec(ctx, `UPDATE evidence_archive_records SET hot_payload=NULL WHERE id=$1`, id); e != nil {
				return e
			}
		}
	}
	// A pinned original transaction component retains its complete dependency
	// identity while older cold datum packs continue to use their old generations.
	if e := db.WithTx(ctx, func(tx pgx.Tx) error {
		if e := a.Depend(ctx, tx, ids[2], ids[3]); e != nil {
			return e
		}
		return a.Pin(ctx, tx, "replay", "local-recovery", []int64{ids[2]})
	}); e != nil {
		return e
	}
	_, e := db.Pool.Exec(ctx, `INSERT INTO worker_leases(name,owner,fence,lease_until) VALUES('chain-source:preview','local-recovery-owner',53,'2099-01-01')`)
	return e
}

var archivePolicy = archive.Policy{Bucket: "private-local-recovery-fixture", Prefix: "evidence/", Network: "preview"}
