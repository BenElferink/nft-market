package loadqualification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"

	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func localPool(ctx context.Context, raw, role string, max int32) (*pgxpool.Pool, error) {
	return localPoolWithTracer(ctx, raw, role, max, nil)
}

func localPoolWithTracer(ctx context.Context, raw, role string, max int32, tracer pgx.QueryTracer) (*pgxpool.Pool, error) {
	if tracer != nil && role != "aggro_api" {
		return nil, errors.New("only the local API role may be traced")
	}
	u, err := rehearsal.LocalURL(raw)
	if err != nil {
		return nil, errors.New("unsafe local SQL fixture URL")
	}
	u.User = url.User(role)
	u.Path = "/" + rehearsal.Database
	c, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, errors.New("invalid local pool")
	}
	c.MaxConns = max
	c.MinConns = 0
	c.ConnConfig.Tracer = tracer
	c.ConnConfig.RuntimeParams = map[string]string{"application_name": "nft197-local-smoke", "statement_timeout": "5000", "search_path": "public,pg_catalog"}
	c.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		host, _, e := net.SplitHostPort(conn.PgConn().Conn().RemoteAddr().String())
		if e != nil || host != "127.0.0.1" {
			return errors.New("nonloopback SQL peer")
		}
		var db, user string
		if e = conn.QueryRow(poolIdentityContext(ctx), `SELECT current_database(),current_user`).Scan(&db, &user); e != nil || db != rehearsal.Database || user != role {
			return errors.New("local SQL identity differs")
		}
		return nil
	}
	p, err := pgxpool.NewWithConfig(ctx, c)
	if err != nil {
		return nil, err
	}
	if err = p.Ping(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}
func seedFixtureRows(ctx context.Context, p *pgxpool.Pool, spec fixtureSpec) ([]string, error) {
	wallets, err := spec.walletsForFixture()
	if err != nil {
		return nil, err
	}
	tx, err := p.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	for i := 0; i < spec.rows; i++ {
		if err = store.UpsertListing(ctx, tx, spec.listing(i, wallets), "local-load-fixture"); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return wallets, nil
}
func fixtureDigest(s rehearsal.Snapshot) (string, map[string]int64, error) {
	rows := map[string]int64{}
	for k, v := range s.Tables {
		rows[k] = v.Rows
	}
	b, e := json.Marshal(s.Tables)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), rows, e
}
func economicEqual(a, b rehearsal.Snapshot) bool {
	for k, v := range a.Invariants {
		if other, ok := b.Invariants[k]; !ok || other != v {
			return false
		}
	}
	return len(a.Invariants) == len(b.Invariants)
}

// Only this dedicated harness queue may differ. Original claims, all windows
// and every completion receipt retain a byte-exact canonical SQL digest.
func originalQueueDigest(ctx context.Context, q store.Querier) (rehearsal.Digest, error) {
	rows, err := q.Query(ctx, `SELECT jsonb_build_array('job',to_jsonb(j))::text FROM indexer_jobs j WHERE queue<>'local-load-qualification' UNION ALL SELECT jsonb_build_array('window',to_jsonb(w))::text FROM work_windows w UNION ALL SELECT jsonb_build_array('completion',to_jsonb(c))::text FROM window_completions c ORDER BY 1`)
	if err != nil {
		return rehearsal.Digest{}, err
	}
	defer rows.Close()
	h := sha256.New()
	var n int64
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			return rehearsal.Digest{}, err
		}
		n++
		if n > 10000 || len(value) > 4*1024*1024 {
			return rehearsal.Digest{}, errors.New("original claim fixture exceeds bound")
		}
		h.Write([]byte(value))
		h.Write([]byte{0})
	}
	if err = rows.Err(); err != nil {
		return rehearsal.Digest{}, err
	}
	return rehearsal.Digest{Rows: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
func verifyOriginalClaimGuards(ctx context.Context, p *pgxpool.Pool) error {
	before, err := originalQueueDigest(ctx, p)
	if err != nil || before.Rows < 3 {
		return errors.New("original claim fixtures absent")
	}
	for _, sql := range []string{`UPDATE indexer_jobs SET claim_token=claim_token+1 WHERE id='00000000-0000-4000-8000-000000000192'`, `UPDATE work_windows SET pending=pending+1 WHERE id='local-window'`, `UPDATE window_completions SET item_key=item_key||':local-negative-probe' WHERE window_id='local-window'`} {
		tx, e := p.Begin(ctx)
		if e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, sql)
		if e != nil || tag.RowsAffected() != 1 {
			tx.Rollback(ctx)
			return errors.New("original claim negative probe failed")
		}
		after, e := originalQueueDigest(ctx, tx)
		rollback := tx.Rollback(ctx)
		if e != nil || rollback != nil || before == after {
			return errors.New("changed original claim state went undetected")
		}
	}
	after, err := originalQueueDigest(ctx, p)
	if err != nil || before != after {
		return errors.New("negative probes did not preserve original claim state")
	}
	return nil
}
