package releaserehearsal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"sort"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/store"

	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	fixturePolicy = strings.Repeat("9", 56)
	mintPolicy    = strings.Repeat("a", 56)
	initialHash   = strings.Repeat("c", 64)
	mintedHash    = strings.Repeat("b", 64)
	fixtureTx     = strings.Repeat("e", 64)
	signedHash    = strings.Repeat("6", 64)
)

const fixtureListingName = "NFT321 preserved synthetic listing"

func preservedListing() store.Document {
	return store.Document{"id": "nft321-preserved-listing", "chain": "cardano", "venue": "aggro", "utxo": store.Document{"txHash": strings.Repeat("4", 64), "index": 1},
		"asset":              store.Document{"unit": fixturePolicy + "01", "policyId": fixturePolicy, "assetName": "01", "quantity": "1"},
		"collectionPolicyId": fixturePolicy, "seller": "nft321-synthetic-seller", "priceLovelace": "9007199254740993", "listedAtMs": int64(1000), "name": fixtureListingName, "image": ""}
}

type cohort struct {
	rows int
	hash string
}
type fixture struct {
	pool       *pgxpool.Pool
	baseline   cohort
	baselineID string
	watchHash  string
	identity   string
}

func digest(raw string) string { sum := sha256.Sum256([]byte(raw)); return hex.EncodeToString(sum[:]) }

func fixtureWatchHash(raw []byte) (string, error) {
	var venues []struct {
		Venue   string `json:"venue"`
		Address string `json:"address"`
	}
	if json.Unmarshal(raw, &venues) != nil || len(venues) == 0 || len(venues) > 100 {
		return "", errors.New("embedded venue inventory unavailable")
	}
	keys := []string{"mainnet", "historical-references-and-body-signers-v2"}
	for _, venue := range venues {
		if venue.Venue == "" || venue.Address == "" {
			return "", errors.New("embedded venue identity unavailable")
		}
		keys = append(keys, venue.Venue+":"+venue.Address)
	}
	sort.Strings(keys)
	return digest(strings.Join(keys, "\n")), nil
}

func seed(ctx context.Context, pool *pgxpool.Pool, watch string) error {
	var empty bool
	if pool.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM listings) AND NOT EXISTS(SELECT FROM sales)
 AND NOT EXISTS(SELECT FROM chain_history_cursor) AND NOT EXISTS(SELECT FROM provider_admission_ports)
 AND NOT EXISTS(SELECT FROM worker_processes) AND NOT EXISTS(SELECT FROM indexer_jobs)
 AND NOT EXISTS(SELECT FROM loyalty_programs) AND NOT EXISTS(SELECT FROM fee_authorizations)`).Scan(&empty) != nil || !empty {
		return errors.New("application fixture is not empty")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	listing := preservedListing()
	if _, err = tx.Exec(ctx, `INSERT INTO collections(chain,policy_id,nft_count,assets_complete,policy_locked,catalog_cursor_slot,body)
 VALUES('cardano',$1,1,true,true,100005000,'{"name":"NFT321 synthetic preserved cohort","assetsComplete":true}')`, fixturePolicy); err != nil {
		return err
	}
	if err = store.UpsertListing(ctx, tx, listing, "nft321-fixture"); err != nil {
		return err
	}
	sale := store.Document{"id": "nft321-preserved-sale", "asset": store.Document{"unit": fixturePolicy + "01", "quantity": "3"}, "collectionPolicyId": fixturePolicy,
		"priceLovelace": "9007199254740993", "soldAtMs": int64(1000), "priceScope": "order", "orderId": "nft321-preserved-order",
		"members": []store.Document{{"unit": fixturePolicy + "01", "quantity": "3"}}}
	if err = store.UpsertSale(ctx, tx, sale); err != nil {
		return err
	}
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash)VALUES('nft321-preserved-program','mainnet',100,$1)`, []any{signedHash}},
		{`INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash,holder_snapshot,benefits_config_version)
 VALUES('nft321-preserved-quote','nft321-preserved-program','mainnet','synthetic-unactivated','synthetic-payment','synthetic-actor',true,'buy',1,'nft321-preserved-intent',17,2,0,'2099-01-01',999999999,$1,'{"balance":"9007199254740993"}','synthetic')`, []any{signedHash}},
		{`INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot,status)
 VALUES('mainnet',$1,'nft321-preserved-program','nft321-preserved-quote','synthetic-actor',true,'buy',999999999,'pending')`, []any{signedHash}},
		{`INSERT INTO fee_authorizations(network,body_hash,quote_id,state,wallet_cbor,signed_cbor,authorization_witness,lease_token,lease_until)
 VALUES('mainnet',$1,'nft321-preserved-quote','submitted','d8799f00ff','d8799f1800ff','synthetic-retained-witness','synthetic-retained-claim','2099-01-01')`, []any{signedHash}},
		{`INSERT INTO signed_write_receipts(id,created_at)VALUES('nft321-preserved-resync',321)`, nil},
		{`INSERT INTO chain_history_transactions(transaction_id,slot,outputs)VALUES(repeat('8',64),100000000,'[]')`, nil},
		{`INSERT INTO chain_history_transactions(transaction_id,slot,outputs,transaction_index,reference_inputs,required_extra_signatories,spending_inputs,spending_redeemers,transaction_mint,minting_redeemers,validity_interval,transaction_fee)
 VALUES(repeat('7',64),100000000,'[]',0,'[]','[]','[]','{}','{}','{}','{}','0')`, nil},
		{`INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at)VALUES('cardano',1,$1,$2,$3,$1,0)`, []any{fixtureSlot, initialHash, watch}},
	}
	for _, s := range statements {
		if _, err = tx.Exec(ctx, s.sql, s.args...); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Every preserved row is captured whole. Runtime-created rows are checked by
// their own exact checkpoint, quantity, job and recovery invariants, not removed
// from a global table digest through broad exclusions.
const cohortSQL = `SELECT document FROM (
 SELECT jsonb_build_array('collection',to_jsonb(t))::text AS document FROM collections t WHERE policy_id=repeat('9',56)
 UNION ALL SELECT jsonb_build_array('listing',to_jsonb(t))::text FROM listings t WHERE id='nft321-preserved-listing'
 UNION ALL SELECT jsonb_build_array('members',to_jsonb(t))::text FROM market_order_members t WHERE document_id='nft321-preserved-listing' AND document_kind='listings'
 UNION ALL SELECT jsonb_build_array('sale',to_jsonb(t))::text FROM sales t WHERE id='nft321-preserved-sale'
 UNION ALL SELECT jsonb_build_array('sale-member',to_jsonb(t))::text FROM sale_members t WHERE sale_id='nft321-preserved-sale'
 UNION ALL SELECT jsonb_build_array('volume',to_jsonb(t))::text FROM market_volume_totals t WHERE chain='cardano' AND policy_id=repeat('9',56)
 UNION ALL SELECT jsonb_build_array('program',to_jsonb(t))::text FROM loyalty_programs t WHERE id='nft321-preserved-program'
 UNION ALL SELECT jsonb_build_array('quote',to_jsonb(t))::text FROM loyalty_quotes t WHERE id='nft321-preserved-quote'
 UNION ALL SELECT jsonb_build_array('candidate',to_jsonb(t))::text FROM loyalty_candidates t WHERE quote_id='nft321-preserved-quote'
 UNION ALL SELECT jsonb_build_array('authorization',to_jsonb(t))::text FROM fee_authorizations t WHERE quote_id='nft321-preserved-quote'
 UNION ALL SELECT jsonb_build_array('signed-resync',to_jsonb(t))::text FROM signed_write_receipts t WHERE id='nft321-preserved-resync'
 UNION ALL SELECT jsonb_build_array('known-empty-or-unknown',to_jsonb(t))::text FROM chain_history_transactions t WHERE transaction_id IN(repeat('7',64),repeat('8',64))
) preserved ORDER BY document`

func captureCohort(ctx context.Context, pool store.Querier) (cohort, error) {
	rows, err := pool.Query(ctx, cohortSQL)
	if err != nil {
		return cohort{}, err
	}
	defer rows.Close()
	hash := sha256.New()
	n := 0
	bytes := 0
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			return cohort{}, errors.New("preserved row unavailable")
		}
		n++
		bytes += len(raw)
		if n > 100 || bytes > 256<<10 {
			return cohort{}, errors.New("preserved cohort exceeded bound")
		}
		hash.Write([]byte(raw))
		hash.Write([]byte{0})
	}
	if rows.Err() != nil {
		return cohort{}, errors.New("preserved cohort unavailable")
	}
	return cohort{n, hex.EncodeToString(hash.Sum(nil))}, nil
}
