package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/testsupport"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The statement before NFT-460, verbatim: the semantics the bounded form keeps.
const unboundedCaptureDependenciesSQL = `WITH related AS(SELECT r.id,r.kind FROM evidence_archive_records r WHERE r.network=$2 AND r.id<>$1 AND (r.context->>'transactionId'=$3 OR (r.kind='datum' AND EXISTS(SELECT FROM evidence_archive_observations o WHERE o.record_id=r.id AND o.context->>'transactionId'=$3)))) INSERT INTO evidence_archive_dependencies(parent_id,child_id) SELECT id,$1 FROM related WHERE kind<>'datum' UNION SELECT $1,id FROM related WHERE $4<>'datum' ON CONFLICT DO NOTHING`

func dependencyEdges(t *testing.T, q Querier) []string {
	t.Helper()
	rows, err := q.Query(context.Background(), `SELECT parent_id||'>'||child_id FROM evidence_archive_dependencies ORDER BY parent_id,child_id`)
	if err != nil {
		t.Fatal(err)
	}
	edges, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return edges
}

func TestArchiveDependenciesMatchUnboundedQuery(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	random := rand.New(rand.NewPCG(460, 1))
	transactions := make([]string, 7)
	for i := range transactions {
		transactions[i] = fmt.Sprintf("%064x", i+1)
	}
	networks := []string{"mainnet", "mainnet", "mainnet", "preprod"}
	kinds := []string{"datum", "datum", "datum", "transaction-body", "witness-set", "auxiliary-data"}
	origin := func() string {
		switch random.IntN(len(transactions) + 5) {
		case 0:
			return `{}`
		case 1:
			return `{"transactionId":null}`
		case 2:
			return `{"transactionId":""}`
		case 3:
			return `[]`
		case 4:
			return `"scalar"`
		}
		return `{"transactionId":"` + transactions[random.IntN(len(transactions))] + `"}`
	}

	tx, err := a.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var ids []int64
	// More than 64 records are observed with one transaction, past a worker page.
	for i := range 260 {
		var id int64
		if err = tx.QueryRow(ctx, `INSERT INTO evidence_archive_records(network,kind,hash,metadata,context,payload_sha256,payload_bytes,hot_payload)
VALUES($1,$2,$3,'{}',$4::jsonb,encode(sha256('\x00'::bytea),'hex'),1,'\x00') RETURNING id`, networks[random.IntN(len(networks))], kinds[random.IntN(len(kinds))], fmt.Sprintf("%064x", i), origin()).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		observed := []string{origin(), origin()}[:random.IntN(3)]
		if i%3 == 0 {
			observed = append(observed, `{"transactionId":"`+transactions[0]+`"}`)
		}
		for n, body := range observed {
			if _, err = tx.Exec(ctx, `INSERT INTO evidence_archive_observations(record_id,observation_sha256,metadata,context) VALUES($1,$2,'{}',$3::jsonb)`, id, fmt.Sprintf("%064x", n), body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO evidence_archive_dependencies(parent_id,child_id) VALUES($1,$2),($2,$3)`, ids[0], ids[1], ids[2]); err != nil {
		t.Fatal(err)
	}

	added := 0
	for i := range 1500 {
		id := ids[random.IntN(len(ids))]
		network := append(networks, "preview")[random.IntN(len(networks)+1)]
		kind := kinds[random.IntN(len(kinds))]
		transaction := append(transactions, "", strings.Repeat("f", 64))[random.IntN(len(transactions)+2)]
		var results [2][]string
		for j, statement := range []string{unboundedCaptureDependenciesSQL, captureDependenciesSQL} {
			sp, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = sp.Exec(ctx, statement, id, network, transaction, kind); err != nil {
				t.Fatal(err)
			}
			results[j] = dependencyEdges(t, sp)
			if err = sp.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(results[0], results[1]) {
			t.Fatalf("case %d (id=%d network=%s kind=%s tx=%s): old %d edges, new %d", i, id, network, kind, transaction, len(results[0]), len(results[1]))
		}
		added += len(results[0]) - 2
	}
	if added < 1000 {
		t.Fatal("differential cases exercised too few edges", added)
	}
}

func TestArchiveCaptureLinksComponentsAndDatumsInEitherOrder(t *testing.T) {
	for _, datumFirst := range []bool{false, true} {
		t.Run(fmt.Sprint("datum-first=", datumFirst), func(t *testing.T) {
			a, _ := archiveDB(t)
			creator, reuser := strings.Repeat("a", 64), strings.Repeat("b", 64)
			datum, c := originalDatum(t, []byte{0x18, 0x2a}, creator)
			index := uint32(0)
			component := func(kind evidence.Kind, transaction string, body byte) int64 {
				p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: kind, Hash: transaction}, []byte{body}, evidence.Provenance{Source: "original-source", BlockHash: strings.Repeat("c", 64), TransactionIndex: &index})
				if err != nil {
					t.Fatal(err)
				}
				return captureArchive(t, a, p, archive.Context{Reason: "history", BlockSlot: 100, TransactionID: transaction, ObservedAt: time.Now().UTC()})
			}
			reused := c
			reused.TransactionID, reused.Outref = reuser, reuser+"#0"
			var datumID int64
			if datumFirst {
				datumID = captureArchive(t, a, datum, c)
				captureArchive(t, a, datum, reused)
			}
			body := component(evidence.TransactionBody, creator, 0x80)
			witness := component(evidence.WitnessSet, creator, 0xa0)
			other := component(evidence.TransactionBody, reuser, 0x81)
			if !datumFirst {
				datumID = captureArchive(t, a, datum, c)
				captureArchive(t, a, datum, reused)
			}
			want := []string{
				fmt.Sprintf("%d>%d", body, witness), fmt.Sprintf("%d>%d", body, datumID),
				fmt.Sprintf("%d>%d", witness, body), fmt.Sprintf("%d>%d", witness, datumID),
				// Known to the reuser only through the datum's second observation.
				fmt.Sprintf("%d>%d", other, datumID),
			}
			got := dependencyEdges(t, a.DB.Pool)
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatal("dependency closure", got, want)
			}
		})
	}
}

func TestArchiveDependenciesReadOnlyTheirTransaction(t *testing.T) {
	for _, statistics := range []string{"none", "stale", "fresh"} {
		t.Run(statistics, func(t *testing.T) {
			a, _ := archiveDB(t)
			ctx := context.Background()
			conn, err := a.DB.Pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Release()
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := conn.Exec(ctx, sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`ALTER TABLE evidence_archive_records SET (autovacuum_enabled=false)`)
			exec(`ALTER TABLE evidence_archive_observations SET (autovacuum_enabled=false)`)
			seed := func(kind string, count int) {
				exec(`INSERT INTO evidence_archive_records(network,kind,hash,metadata,context,payload_sha256,payload_bytes,hot_payload)
SELECT 'mainnet',$1::text,encode(sha256(convert_to($1::text||g,'utf8')),'hex'),'{}',jsonb_build_object('transactionId',lpad(to_hex(g),64,'0')),encode(sha256('\x00'::bytea),'hex'),1,'\x00'
FROM generate_series(1,$2::int) g`, kind, count)
				exec(`INSERT INTO evidence_archive_observations(record_id,observation_sha256,metadata,context)
SELECT id,hash,metadata,context FROM evidence_archive_records WHERE kind=$1`, kind)
			}
			seed("transaction-body", 3000)
			if statistics == "stale" {
				exec(`ANALYZE evidence_archive_records`)
				exec(`ANALYZE evidence_archive_observations`)
			}
			seed("datum", 10000)
			if statistics == "fresh" {
				exec(`ANALYZE evidence_archive_records`)
				exec(`ANALYZE evidence_archive_observations`)
			}
			var id int64
			transaction := fmt.Sprintf("%064x", 2500)
			if err = conn.QueryRow(ctx, `SELECT id FROM evidence_archive_records WHERE kind='transaction-body' AND context->>'transactionId'=$1`, transaction).Scan(&id); err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
				args := []any{id, "mainnet", transaction, "transaction-body"}
				if rows, _ := testsupport.PlanVisits(t, conn.Conn(), "evidence_archive_records", mode, unboundedCaptureDependenciesSQL, args...); rows < 10000 {
					t.Fatalf("%s: fixture no longer reproduces the datum scan: %v rows", mode, rows)
				}
				if rows, _ := testsupport.PlanVisits(t, conn.Conn(), "evidence_archive_records", mode, captureDependenciesSQL, args...); rows >= 100 {
					t.Fatalf("%s: capture read %v records", mode, rows)
				}
			}
		})
	}
}

type capturedStatementsTx struct {
	pgx.Tx
	statements []string
}

func (tx *capturedStatementsTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tx.statements = append(tx.statements, sql)
	return tx.Tx.Exec(ctx, sql, args...)
}

func TestArchiveCaptureRunsBoundedDependencyQuery(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	p, c := originalDatum(t, []byte{0x18, 0x2b}, strings.Repeat("a", 64))
	recorded := &capturedStatementsTx{}
	if err := a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		recorded.Tx = tx
		_, err := a.Capture(ctx, recorded, p, c)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(recorded.statements, captureDependenciesSQL) {
		t.Fatal("capture bypassed the bounded dependency query")
	}
}
