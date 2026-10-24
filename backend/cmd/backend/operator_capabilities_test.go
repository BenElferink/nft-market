package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/blake2b"
)

func operatorCapabilityDB(t *testing.T) (*store.DB, *store.DB) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL local disposable PostgreSQL required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("operator capability fixture requires loopback aggro_go_ci")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pc, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	pc.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = lock.Exec(context.Background(), `SELECT pg_advisory_unlock(714903518)`)
		lock.Release()
		pool.Close()
	})
	peer, _, err := net.SplitHostPort(lock.Conn().PgConn().Conn().RemoteAddr().String())
	if err != nil || (peer != "127.0.0.1" && peer != "::1") {
		t.Fatal("unsafe fixture peer")
	}
	var database string
	if err = lock.QueryRow(ctx, `SELECT current_database()`).Scan(&database); err != nil || database != "aggro_go_ci" {
		t.Fatal("unsafe fixture database")
	}
	for {
		var locked bool
		if err = lock.QueryRow(ctx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); err != nil {
			t.Fatal(err)
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	if _, err = pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public;
DO $$ DECLARE r text; BEGIN FOREACH r IN ARRAY ARRAY['aggro_operator','aggro_api','aggro_indexer','aggro_authorizer'] LOOP IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname=r) THEN EXECUTE format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 2',r); END IF; END LOOP; END $$;
ALTER ROLE aggro_operator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 2`); err != nil {
		t.Fatal(err)
	}
	owner := &store.DB{Pool: pool}
	if _, err = owner.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	u.User = url.User("aggro_operator")
	op, err := store.Open(ctx, config.Config{DatabaseURL: u.String(), DatabaseMaxConnections: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(op.Close)
	var role string
	var privileged, member bool
	if err = op.Pool.QueryRow(ctx, `SELECT current_user,rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls,EXISTS(SELECT FROM pg_auth_members WHERE member=(SELECT oid FROM pg_roles WHERE rolname=current_user)) FROM pg_roles WHERE rolname=current_user`).Scan(&role, &privileged, &member); err != nil || role != "aggro_operator" || privileged || member || op.Pool.Config().MaxConns != 1 {
		t.Fatal("fixture is not actual isolated nonprivileged operator/pool1", role, privileged, member, err)
	}
	return owner, op
}

func operatorEngine(op *store.DB) *indexer.Engine {
	return &indexer.Engine{DB: op, Provider: provider.New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, Runtime: config.DatabaseRuntime{Workload: "operator"}, HistorySource: "ogmios"})}
}

func operatorExec(t *testing.T, db *store.DB, sql string, args ...any) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func assertOperatorDenied(t *testing.T, op *store.DB, sql string, args ...any) {
	t.Helper()
	_, err := op.Pool.Exec(context.Background(), sql, args...)
	var pgerr *pgconn.PgError
	if !errors.As(err, &pgerr) || pgerr.Code != "42501" {
		t.Fatalf("wanted insufficient privilege for %s: %v", sql, err)
	}
}

func operatorProofServer(t *testing.T) *httptest.Server {
	t.Helper()
	protocol := json.RawMessage(`{"minFeeCoefficient":44,"minFeeConstant":{"ada":{"lovelace":155381}},"maxTransactionSize":{"bytes":16384},"maxValueSize":{"bytes":5000},"stakeCredentialDeposit":{"ada":{"lovelace":2000000}},"stakePoolDeposit":{"ada":{"lovelace":500000000}},"delegateRepresentativeDeposit":{"ada":{"lovelace":500000000}},"governanceActionDeposit":{"ada":{"lovelace":100000000000}},"scriptExecutionPrices":{"memory":"577/10000","cpu":"721/10000000"},"maxExecutionUnitsPerTransaction":{"memory":14000000,"cpu":10000000000},"minUtxoDepositCoefficient":4310,"collateralPercentage":150,"maxCollateralInputs":3,"minFeeReferenceScripts":{"base":15},"plutusCostModels":{"plutus:v1":[100,-20],"plutus:v2":[200,-30],"plutus:v3":[300,-40]}}`)
	srv := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/checkpoints" {
			_ = json.NewEncoder(out).Encode([]provider.Point{{Slot: 100, Hash: strings.Repeat("a", 64)}})
			return
		}
		conn, err := websocket.Accept(out, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var request struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					Points []store.Document `json:"points"`
				} `json:"params"`
			}
			if err = json.Unmarshal(raw, &request); err != nil {
				t.Error(err)
				return
			}
			var result any
			switch request.Method {
			case "queryNetwork/genesisConfiguration":
				result = store.Document{"networkMagic": 764824073}
			case "queryLedgerState/protocolParameters":
				result = protocol
			case "queryNetwork/tip":
				result = store.Document{"slot": 10000, "id": strings.Repeat("b", 64)}
			case "findIntersection":
				if len(request.Params.Points) != 1 {
					t.Error("expected exact checkpoint proof")
					return
				}
				result = store.Document{"intersection": request.Params.Points[0]}
			default:
				t.Error("unexpected operator provider call", request.Method)
				return
			}
			if err = conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request.ID, "result": result})); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOperatorCommandCapabilitiesPoolOne(t *testing.T) {
	owner, op := operatorCapabilityDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	e := operatorEngine(op)
	srv := operatorProofServer(t)
	e.Provider.Config.OgmiosURL, e.Provider.Config.KupoURL = srv.URL, srv.URL
	e.Provider.Config.ProviderAdmission.Required = true
	e.Provider.ConfigureAdmission(op)
	t.Cleanup(e.Close)
	e.Venues = []indexer.Venue{{Venue: "jpg-v3", Address: "operator-venue"}}
	keys := []string{"mainnet", "historical-references-and-body-signers-v2", "jpg-v3:operator-venue"}
	sort.Strings(keys)
	watch := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	hash := strings.Repeat("c", 64)
	operatorExec(t, owner, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,5100,$1,$2,5100,1)`, hash, hex.EncodeToString(watch[:]))
	operatorExec(t, owner, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano','operator-venue','{"createdSlot":5100,"spentSlot":5100}')`)
	if err := e.Provider.Verify(provider.WithAdmissionClass(ctx, provider.AdmissionStartup), e.ProofAddresses()); err != nil {
		t.Fatal("chain-check identity path", err)
	}
	if p, err := e.Provider.Protocol(ctx); err != nil || p.MaxTxSize != 16384 {
		t.Fatal("chain-check protocol path", p, err)
	}
	if slot, err := e.Provider.Tip(ctx); err != nil || slot != 10000 {
		t.Fatal("chain-check tip path", slot, err)
	}
	if out, err := e.ReplayCheck(ctx, 5000); err != nil || out["chainSlot"] != int64(5100) {
		t.Fatal("replay-check actual operator", out, err)
	}
	args := []string{"operator-program", "5100", hash}
	if _, err := activateLoyalty(ctx, op, e, args, false); err == nil {
		t.Fatal("operator activation had no repair owner")
	}
	operation, err := maintenance.BeginOperation(ctx, op.Pool, "repair", "operator-capability-test")
	if err != nil {
		t.Fatal(err)
	}
	defer operation.Release(context.Background())
	owned := maintenance.WithOperation(ctx, operation)
	stale := *operation
	stale.Fence.Token++
	if _, err := activateLoyalty(maintenance.WithOperation(ctx, &stale), op, e, args, false); err == nil {
		t.Fatal("stale repair token activated program")
	}
	if _, err := activateLoyalty(owned, op, e, args, false); err != nil {
		t.Fatal("loyalty-activate actual operator", err)
	}
	for _, sql := range []string{
		`SELECT public.operator_loyalty_point('forged','unknown',5100,repeat('c',64),false,$1,$2)`,
		`SELECT public.operator_loyalty_point('forged','mainnet',5101,repeat('c',64),false,$1,$2)`,
		`SELECT public.operator_loyalty_point('forged','mainnet',5100,repeat('d',64),false,$1,$2)`,
	} {
		if _, err = op.Pool.Exec(ctx, sql, operation.Fence.Owner, operation.Fence.Token); err == nil {
			t.Fatal("fixed loyalty capability accepted a forged target", sql)
		}
	}
	operatorExec(t, owner, `UPDATE loyalty_programs SET health='suspended',stable_slot=5200,stable_hash=repeat('d',64) WHERE id='operator-program';
INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash) VALUES('operator-quote','operator-program','mainnet','fixture','addr','actor',true,'list',1,'fixture',0,0,1,now()+interval '1 hour',10000,repeat('d',64));
INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot,status,stable_slot,stable_hash) VALUES('mainnet',repeat('d',64),'operator-program','operator-quote','actor',true,'list',10000,'confirmed',5200,repeat('d',64));
INSERT INTO loyalty_credits(program_id,network,body_hash,actor,slot,block_hash) VALUES('operator-program','mainnet',repeat('d',64),'actor',5200,repeat('d',64))`)
	if _, err = activateLoyalty(owned, op, e, args, true); err != nil {
		t.Fatal("loyalty-rewind actual operator", err)
	}
	var restored bool
	if err = owner.Pool.QueryRow(ctx, `SELECT (SELECT health='healthy' AND activation_slot=5100 AND stable_slot=5100 FROM loyalty_programs WHERE id='operator-program') AND NOT EXISTS(SELECT FROM loyalty_credits) AND EXISTS(SELECT FROM loyalty_candidates WHERE status='pending' AND stable_slot IS NULL)`).Scan(&restored); err != nil || !restored {
		t.Fatal("rewind did not preserve immutable activation/reset credits", restored, err)
	}
	if err = operation.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = op.Pool.Exec(ctx, `SELECT public.operator_loyalty_point('stale','mainnet',5100,$1,false,$2,$3)`, hash, operation.Fence.Owner, operation.Fence.Token); err == nil {
		t.Fatal("released repair token reused")
	}
	for _, pipeline := range []string{"chain", "chain", "market", "market"} {
		if err = e.Kick(ctx, pipeline); err != nil {
			t.Fatal("queue-kick actual operator", err)
		}
	}
	if err = e.Kick(ctx, "arbitrary"); err == nil {
		t.Fatal("arbitrary queue kick accepted")
	}
	if _, err = op.Pool.Exec(ctx, `SELECT public.operator_queue_kick('market-indexer-item')`); err == nil {
		t.Fatal("fixed kick capability accepted an arbitrary queue")
	}
	var jobs int
	if err = owner.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE (queue='chain-indexer-discover' AND payload='{"kind":"chain-start"}') OR (queue='market-indexer' AND payload='{"kind":"market-start"}')`).Scan(&jobs); err != nil || jobs != 2 {
		t.Fatal("queue kick lost idempotency or fixed payload", jobs, err)
	}
	var businessOwner string
	if err = owner.Pool.QueryRow(ctx, `SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid='public.loyalty_programs'::regclass`).Scan(&businessOwner); err != nil || businessOwner == "" || businessOwner == "aggro_operator" {
		t.Fatal("fixture requires an existing business owner distinct from the operator", businessOwner, err)
	}
	for _, sql := range []string{
		`UPDATE chain_history_cursor SET slot=0`, `UPDATE indexer_jobs SET claim_token=0`, `DELETE FROM signed_write_receipts`, `UPDATE loyalty_programs SET health='healthy'`, `DELETE FROM loyalty_credits`, `INSERT INTO loyalty_quotes(id) VALUES('forged')`, `SELECT token_hash FROM loyalty_sessions`, `UPDATE provider_admission_ports SET lease_owner=''`, `SELECT provider_session_confirm_terminated('mainnet','ogmios','x','x',1,true,repeat('a',64))`, `SELECT maintenance_assert_owner('repair','x',1)`, `SELECT operator_assert_repair('',0)`, `SELECT operator_accept_datum_record('x','x','x','x','x','x',false)`, `UPDATE evidence_archive_records SET hot_payload=NULL`, `DELETE FROM evidence_archive_pins`, `INSERT INTO evidence_archive_restore_proofs VALUES('x','x','x',now())`, `UPDATE capacity_controls SET armed=true`, "SET ROLE " + pgx.Identifier{businessOwner}.Sanitize(),
	} {
		assertOperatorDenied(t, op, sql)
	}
	var exposed bool
	if err = owner.Pool.QueryRow(ctx, `SELECT bool_or(has_function_privilege(r,'public.operator_loyalty_point(text,text,bigint,text,boolean,text,bigint)','EXECUTE') OR has_function_privilege(r,'public.operator_restore_datum(text,bigint,text)','EXECUTE') OR has_function_privilege(r,'public.operator_queue_kick(text)','EXECUTE')) FROM unnest(ARRAY['aggro_api','aggro_indexer','aggro_authorizer']) r`).Scan(&exposed); err != nil || exposed {
		t.Fatal("operator capabilities widened a runtime role", exposed, err)
	}
}

func operatorDatumFixture(t *testing.T, owner, op *store.DB) (*indexer.Engine, provider.Match, []byte) {
	t.Helper()
	digest := blake2b.Sum256([]byte{0x18, 0x01})
	m := provider.Match{TxHash: strings.Repeat("e", 64), Address: "addr1operatorfixture", DatumHash: hex.EncodeToString(digest[:]), DatumType: "hash"}
	m.Value.Coins = "2000000"
	operatorExec(t, owner, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,spent_slot,units,body) VALUES($1,$2,0,$3,1,2,'{}',$4)`, m.UTxO().Ref.String(), m.TxHash, m.Address, store.JSON(m))
	operatorExec(t, owner, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','market','market_datum',$2,$3,'market_datum_unavailable',true,1,1,1,$4)`, "market-datum:"+m.UTxO().Ref.String(), m.UTxO().Ref.String(), m.Address, store.JSON(store.Document{"datumHash": m.DatumHash}))
	if _, err := queue.Enqueue(context.Background(), owner.Pool, "market-indexer-item", indexer.Work{Kind: "market-item", Match: &m}, "market-datum:"+m.UTxO().Ref.String(), 3600); err != nil {
		t.Fatal(err)
	}
	manifest := indexer.AcceptedDatumManifest{Network: "mainnet", Cohort: "operator-fixture", Evidence: "https://linear.app/yulegent/issue/NFT-231", EvidenceSHA256: strings.Repeat("a", 64), Entries: []indexer.AcceptedDatumEntry{{Outref: m.UTxO().Ref.String(), Hash: m.DatumHash, Address: m.Address}}}
	return operatorEngine(op), m, store.JSON(manifest)
}

func TestOperatorAcceptedDatumDryRunAndFencedApply(t *testing.T) {
	owner, op := operatorCapabilityDB(t)
	e, m, raw := operatorDatumFixture(t, owner, op)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var before string
	if err := owner.Pool.QueryRow(ctx, `SELECT row_to_json(j)::text FROM indexer_jobs j`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if out, err := e.AcceptUnavailableDatums(ctx, raw, false); err != nil || out["applied"] != false || out["awaitingBytes"] != 1 {
		t.Fatal("operator datum dryrun", out, err)
	}
	if _, err := e.AcceptUnavailableDatums(ctx, raw, true); err == nil {
		t.Fatal("operator apply without maintenance owner succeeded")
	}
	operation, err := maintenance.BeginOperation(ctx, op.Pool, "repair", "operator-datum-test")
	if err != nil {
		t.Fatal(err)
	}
	defer operation.Release(context.Background())
	owned := maintenance.WithOperation(ctx, operation)
	if _, err = op.Pool.Exec(ctx, `SELECT public.operator_accept_datums(jsonb_build_array(jsonb_build_object('outref',$1::text,'hash',$2::text,'address',$3::text,'hasBytes',false)),'operator-fixture','https://linear.app/yulegent/issue/NFT-231',repeat('a',64),$4,$5)`, strings.Repeat("a", 64)+"#0", m.DatumHash, m.Address, operation.Fence.Owner, operation.Fence.Token); err == nil {
		t.Fatal("fixed acceptance capability bypassed retained output/failure identity")
	}
	stale := *operation
	stale.Fence.Token++
	if _, err = e.AcceptUnavailableDatums(maintenance.WithOperation(ctx, &stale), raw, true); err == nil {
		t.Fatal("stale repair token accepted disposition")
	}
	operatorExec(t, owner, `UPDATE indexer_jobs SET locked_until=now()+interval '1 minute'`)
	if _, err = e.AcceptUnavailableDatums(owned, raw, true); err == nil || !strings.Contains(err.Error(), "active queue claim") {
		t.Fatal("live claimant was not preserved", err)
	}
	operatorExec(t, owner, `UPDATE indexer_jobs SET locked_until=NULL`)
	operatorExec(t, owner, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'02')`, m.DatumHash)
	if _, err = e.AcceptUnavailableDatums(owned, raw, true); err == nil || !strings.Contains(err.Error(), "hash mismatch") {
		t.Fatal("unauthenticated original bytes accepted", err)
	}
	operatorExec(t, owner, `DELETE FROM chain_history_datums WHERE hash=$1`, m.DatumHash)
	if out, err := e.AcceptUnavailableDatums(owned, raw, true); err != nil || out["applied"] != true || out["awaitingBytes"] != 1 {
		t.Fatal("operator datum apply", out, err)
	}
	if out, err := e.AcceptUnavailableDatums(owned, raw, true); err != nil || out["alreadyRecorded"] != 1 {
		t.Fatal("operator datum idempotency", out, err)
	}
	var after string
	var recorded, unresolved int
	if err = owner.Pool.QueryRow(ctx, `SELECT (SELECT row_to_json(j)::text FROM indexer_jobs j),(SELECT count(*) FROM accepted_unavailable_datums),(SELECT count(*) FROM index_sync_failures WHERE resolved_at IS NULL)`).Scan(&after, &recorded, &unresolved); err != nil || before != after || recorded != 1 || unresolved != 1 {
		t.Fatal("operator apply rewrote queue/failure evidence", recorded, unresolved, err)
	}
	assertOperatorDenied(t, op, `INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) VALUES($1,$2,'addr1x','fake','fake')`, strings.Repeat("a", 64)+"#0", m.DatumHash)
}

func TestOperatorColdDatumOriginalsAndReaderPins(t *testing.T) {
	for _, mode := range []string{"valid", "wrong-generation", "corrupt", "wrong-source"} {
		t.Run(mode, func(t *testing.T) {
			owner, op := operatorCapabilityDB(t)
			e, m, raw := operatorDatumFixture(t, owner, op)
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			operatorExec(t, owner, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'1801')`, m.DatumHash)
			objects := &archivetest.Memory{}
			policy := archive.Policy{Bucket: "operator-evidence-test", Prefix: "evidence/", Network: "mainnet"}
			a := &store.EvidenceArchive{DB: owner, Objects: objects, Policy: policy}
			if _, count, err := a.EnqueueHistoricalDatums(ctx, "", 1); err != nil || count != 1 {
				t.Fatal(count, err)
			}
			if done, err := (archive.Worker{Repository: a, Objects: objects, Policy: policy}).RunOnce(ctx); err != nil || !done {
				t.Fatal(done, err)
			}
			cold := func() {
				t.Helper()
				operatorExec(t, owner, `UPDATE evidence_archive_records SET hot_payload=NULL; UPDATE chain_history_datums SET cbor=NULL`)
			}
			cold() // Synthetic already-archived fixture; no retention/cutover claim.
			var recordID int64
			if err := owner.Pool.QueryRow(ctx, `SELECT id FROM evidence_archive_records`).Scan(&recordID); err != nil {
				t.Fatal(err)
			}
			reader := &store.EvidenceArchive{DB: op, Objects: objects, Policy: policy}
			e.Evidence = reader
			switch mode {
			case "wrong-generation":
				objects.WrongGeneration = true
			case "corrupt":
				var name string
				if err := owner.Pool.QueryRow(ctx, `SELECT locator->>'object' FROM evidence_archive_records`).Scan(&name); err != nil {
					t.Fatal(err)
				}
				objects.Corrupt(policy.Bucket, name)
			case "wrong-source":
				reader.Policy.Bucket = "unreviewed-evidence-source"
			case "valid":
				// Caller-created shadows must not alter either the trusted lookup
				// or the mirror invoked by the fixed restoration capability.
				operatorExec(t, op, `CREATE TEMP TABLE evidence_archive_records(poison text); CREATE TEMP TABLE evidence_archive_manifests(poison text)`)
			}
			objects.BeforeRange = func() {
				if op.Pool.Stat().AcquiredConns() != 0 {
					t.Error("operator object I/O retained a SQL connection")
				}
			}
			out, err := e.AcceptUnavailableDatums(ctx, raw, false)
			if mode != "valid" {
				if err == nil {
					t.Fatal("invalid cold source accepted", out)
				}
				var untouched bool
				if err = owner.Pool.QueryRow(ctx, `SELECT (SELECT cbor IS NULL FROM chain_history_datums) AND NOT EXISTS(SELECT FROM accepted_unavailable_datums) AND NOT EXISTS(SELECT FROM evidence_archive_pins)`).Scan(&untouched); err != nil || !untouched {
					t.Fatal("invalid cold bytes changed state", untouched, err)
				}
				return
			}
			if err != nil || out["verifiedBytesAvailable"] != 1 || out["applied"] != false || objects.Ranges == 0 {
				t.Fatal("cold operator dryrun", out, objects.Ranges, err)
			}
			var intact bool
			if err = owner.Pool.QueryRow(ctx, `SELECT (SELECT cbor='1801' FROM chain_history_datums) AND NOT EXISTS(SELECT FROM accepted_unavailable_datums) AND NOT EXISTS(SELECT FROM evidence_archive_pins) AND NOT EXISTS(SELECT FROM operator_archive_readers)`).Scan(&intact); err != nil || !intact {
				t.Fatal("cold dryrun re-encoded bytes or leaked pin/disposition", intact, err)
			}
			cold()
			operation, err := maintenance.BeginOperation(ctx, op.Pool, "repair", "operator-cold-test")
			if err != nil {
				t.Fatal(err)
			}
			defer operation.Release(context.Background())
			if out, err = e.AcceptUnavailableDatums(maintenance.WithOperation(ctx, operation), raw, true); err != nil || out["verifiedBytesAvailable"] != 1 || out["applied"] != true {
				t.Fatal("cold operator apply", out, err)
			}
			if err = owner.Pool.QueryRow(ctx, `SELECT (SELECT cbor='1801' FROM chain_history_datums) AND (SELECT revealed_at IS NOT NULL FROM accepted_unavailable_datums) AND NOT EXISTS(SELECT FROM evidence_archive_pins) AND NOT EXISTS(SELECT FROM operator_archive_readers) AND EXISTS(SELECT FROM index_sync_failures WHERE resolved_at IS NULL)`).Scan(&intact); err != nil || !intact {
				t.Fatal("cold apply changed original/receipt or leaked reader pin", intact, err)
			}
			if _, err = op.Pool.Exec(ctx, `SELECT public.operator_restore_datum('preprod',$1,'1801')`, recordID); err == nil {
				t.Fatal("cross-network archive restore succeeded")
			}
			if _, err = op.Pool.Exec(ctx, `SELECT public.operator_restore_datum('mainnet',$1,'02')`, recordID); err == nil {
				t.Fatal("forged original datum restored")
			}
			if _, err = op.Pool.Exec(ctx, `SELECT operator_release_reader('reader:'||repeat('a',32))`); err == nil {
				t.Fatal("operator released an unowned reader pin")
			}
		})
	}
}
