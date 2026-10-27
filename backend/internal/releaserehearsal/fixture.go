package releaserehearsal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/jackc/pgx/v5/pgconn"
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
	migrations int
	watchHash  string
	identity   string
}

func digest(raw string) string { sum := sha256.Sum256([]byte(raw)); return hex.EncodeToString(sum[:]) }

func poolFor(ctx context.Context, role string) (*pgxpool.Pool, error) {
	switch role {
	case rehearsal.Admin, "aggro_api", "aggro_indexer", "aggro_console_web", "aggro_console_collector":
	default:
		return nil, errors.New("fixture role refused")
	}
	config, err := pgxpool.ParseConfig("postgresql://" + role + "@127.0.0.1:5432/aggro_rehearsal?sslmode=disable")
	if err != nil {
		return nil, errors.New("fixture pool unavailable")
	}
	config.MaxConns = 1
	config.MinConns = 0
	config.ConnConfig.Host = "127.0.0.1"
	config.ConnConfig.Port = 5432
	config.ConnConfig.User = role
	config.ConnConfig.Password = ""
	config.ConnConfig.Database = rehearsal.Database
	config.ConnConfig.TLSConfig = nil
	config.ConnConfig.Fallbacks = nil
	config.ConnConfig.ConnectTimeout = 2 * time.Second
	config.ConnConfig.RuntimeParams = map[string]string{"application_name": "nft321-fixture-helper", "search_path": "pg_catalog,public", "statement_timeout": "2500ms", "timezone": "UTC"}
	config.ConnConfig.LookupFunc = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	dialer := net.Dialer{Timeout: time.Second}
	config.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != "127.0.0.1:5432" {
			return nil, errors.New("fixed fixture database required")
		}
		return dialer.DialContext(ctx, network, address)
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("fixture pool unavailable")
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, errors.New("fixture database unavailable")
	}
	return pool, nil
}

func openFixture(ctx context.Context) (*fixture, error) {
	pool, err := poolFor(ctx, rehearsal.Admin)
	if err != nil {
		return nil, err
	}
	out := &fixture{pool: pool}
	fail := func() (*fixture, error) { pool.Close(); return nil, errors.New("fresh fixture validation failed") }
	var safe bool
	if err = pool.QueryRow(ctx, `SELECT current_database()='aggro_rehearsal' AND current_user='aggro_rehearsal_admin'
 AND inet_server_addr()='127.0.0.1'::inet AND inet_server_port()=5432
 AND current_setting('server_version_num')::integer BETWEEN 160000 AND 169999`).Scan(&safe); err != nil || !safe {
		return fail()
	}
	var identity string
	if err = pool.QueryRow(ctx, `SELECT system_identifier::text||':'||(SELECT oid::text FROM pg_database WHERE datname=current_database()) FROM pg_control_system()`).Scan(&identity); err != nil {
		return fail()
	}
	out.identity = digest(identity)
	if out.migrations, err = validateMigrations(ctx, pool); err != nil {
		return fail()
	}
	if err = validateRoles(ctx, pool); err != nil {
		return fail()
	}
	if out.watchHash, err = fixtureWatchHash(registry.Venues); err != nil {
		return fail()
	}
	if err = seed(ctx, pool, out.watchHash); err != nil {
		return fail()
	}
	if out.baseline, err = captureCohort(ctx, pool); err != nil || out.baseline.rows < 10 {
		return fail()
	}
	return out, nil
}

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

func validateMigrations(ctx context.Context, pool *pgxpool.Pool) (int, error) {
	inventory, err := rehearsal.Inventory()
	if err != nil || len(inventory) != 77 {
		return 0, errors.New("embedded migration inventory differs")
	}
	var count int
	for _, migration := range inventory {
		if migration.Phase == "transactional" {
			var hash string
			if pool.QueryRow(ctx, `SELECT checksum FROM public.schema_migrations WHERE id=$1`, strings.TrimSuffix(migration.ID, ".sql")).Scan(&hash) != nil || hash != migration.SHA256 {
				return 0, errors.New("release migration identity differs")
			}
			count++
		} else {
			var valid bool
			if pool.QueryRow(ctx, `SELECT i.indisvalid AND i.indisready AND c.relowner='aggro_migrator'::regrole
 FROM pg_index i JOIN pg_class c ON c.oid=i.indexrelid WHERE c.oid=to_regclass($1)`, "public."+migration.Index).Scan(&valid) != nil || !valid {
				return 0, errors.New("release concurrent index unavailable")
			}
		}
	}
	var observed int
	if pool.QueryRow(ctx, `SELECT count(*) FROM public.schema_migrations`).Scan(&observed) != nil || observed != count || count != 39 {
		return 0, errors.New("release migration count differs")
	}
	return len(inventory), nil
}

func validateRoles(ctx context.Context, pool *pgxpool.Pool) error {
	var valid bool
	err := pool.QueryRow(ctx, `SELECT count(*)=4 AND bool_and(NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole AND NOT rolreplication AND NOT rolbypassrls)
 AND NOT bool_or(pg_has_role(oid,'aggro_migrator','MEMBER'))
 FROM pg_roles WHERE rolname IN('aggro_api','aggro_indexer','aggro_console_web','aggro_console_collector')`).Scan(&valid)
	if err != nil || !valid {
		return errors.New("runtime role boundary differs")
	}
	probes := []struct{ role, allow, deny string }{
		{"aggro_api", `SELECT id FROM public.listings LIMIT 1`, `SELECT * FROM public.fee_authorizations LIMIT 1`},
		{"aggro_indexer", `SELECT name FROM public.worker_leases LIMIT 1`, `SELECT * FROM public.fee_authorizations LIMIT 1`},
		{"aggro_console_web", `SELECT * FROM console_observe.snapshots LIMIT 1`, `SELECT console_observe.runtime_provider_recovery()`},
		{"aggro_console_collector", `SELECT console_observe.runtime_provider_recovery()`, `SELECT * FROM public.provider_session_recovery_episodes LIMIT 1`},
	}
	for _, probe := range probes {
		p, err := poolFor(ctx, probe.role)
		if err != nil {
			return errors.New("runtime role connection unavailable")
		}
		_, allow := p.Exec(ctx, probe.allow)
		_, deny := p.Exec(ctx, probe.deny)
		p.Close()
		var pg *pgconn.PgError
		if allow != nil || !errors.As(deny, &pg) || pg.Code != "42501" {
			return errors.New("runtime grant allow/deny proof differs")
		}
	}
	return nil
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
	if _, err = tx.Exec(ctx, `INSERT INTO public.collections(chain,policy_id,nft_count,assets_complete,policy_locked,catalog_cursor_slot,body)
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
		{`INSERT INTO public.loyalty_programs(id,network,activation_slot,activation_hash)VALUES('nft321-preserved-program','mainnet',100,$1)`, []any{signedHash}},
		{`INSERT INTO public.loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash,holder_snapshot,benefits_config_version)
 VALUES('nft321-preserved-quote','nft321-preserved-program','mainnet','synthetic-unactivated','synthetic-payment','synthetic-actor',true,'buy',1,'nft321-preserved-intent',17,2,0,'2099-01-01',999999999,$1,'{"balance":"9007199254740993"}','synthetic')`, []any{signedHash}},
		{`INSERT INTO public.loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot,status)
 VALUES('mainnet',$1,'nft321-preserved-program','nft321-preserved-quote','synthetic-actor',true,'buy',999999999,'pending')`, []any{signedHash}},
		{`INSERT INTO public.fee_authorizations(network,body_hash,quote_id,state,wallet_cbor,signed_cbor,authorization_witness,lease_token,lease_until)
 VALUES('mainnet',$1,'nft321-preserved-quote','submitted','d8799f00ff','d8799f1800ff','synthetic-retained-witness','synthetic-retained-claim','2099-01-01')`, []any{signedHash}},
		{`INSERT INTO public.signed_write_receipts(id,created_at)VALUES('nft321-preserved-resync',321)`, nil},
		{`INSERT INTO public.chain_history_transactions(transaction_id,slot,outputs)VALUES(repeat('8',64),100000000,'[]')`, nil},
		{`INSERT INTO public.chain_history_transactions(transaction_id,slot,outputs,transaction_index,reference_inputs,required_extra_signatories,spending_inputs,spending_redeemers,transaction_mint,minting_redeemers,validity_interval,transaction_fee)
 VALUES(repeat('7',64),100000000,'[]',0,'[]','[]','[]','{}','{}','{}','{}','0')`, nil},
		{`INSERT INTO public.chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at)VALUES('cardano',1,$1,$2,$3,$1,0)`, []any{fixtureSlot, initialHash, watch}},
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
 SELECT jsonb_build_array('collection',to_jsonb(t))::text AS document FROM public.collections t WHERE policy_id=repeat('9',56)
 UNION ALL SELECT jsonb_build_array('listing',to_jsonb(t))::text FROM public.listings t WHERE id='nft321-preserved-listing'
 UNION ALL SELECT jsonb_build_array('members',to_jsonb(t))::text FROM public.market_order_members t WHERE document_id='nft321-preserved-listing' AND document_kind='listings'
 UNION ALL SELECT jsonb_build_array('sale',to_jsonb(t))::text FROM public.sales t WHERE id='nft321-preserved-sale'
 UNION ALL SELECT jsonb_build_array('sale-member',to_jsonb(t))::text FROM public.sale_members t WHERE sale_id='nft321-preserved-sale'
 UNION ALL SELECT jsonb_build_array('volume',to_jsonb(t))::text FROM public.market_volume_totals t WHERE chain='cardano' AND policy_id=repeat('9',56)
 UNION ALL SELECT jsonb_build_array('program',to_jsonb(t))::text FROM public.loyalty_programs t WHERE id='nft321-preserved-program'
 UNION ALL SELECT jsonb_build_array('quote',to_jsonb(t))::text FROM public.loyalty_quotes t WHERE id='nft321-preserved-quote'
 UNION ALL SELECT jsonb_build_array('candidate',to_jsonb(t))::text FROM public.loyalty_candidates t WHERE quote_id='nft321-preserved-quote'
 UNION ALL SELECT jsonb_build_array('authorization',to_jsonb(t))::text FROM public.fee_authorizations t WHERE quote_id='nft321-preserved-quote'
 UNION ALL SELECT jsonb_build_array('signed-resync',to_jsonb(t))::text FROM public.signed_write_receipts t WHERE id='nft321-preserved-resync'
 UNION ALL SELECT jsonb_build_array('known-empty-or-unknown',to_jsonb(t))::text FROM public.chain_history_transactions t WHERE transaction_id IN(repeat('7',64),repeat('8',64))
) preserved ORDER BY document`

func captureCohort(ctx context.Context, pool *pgxpool.Pool) (cohort, error) {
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

func denied(err error) bool { var pg *pgconn.PgError; return errors.As(err, &pg) && pg.Code == "42501" }
