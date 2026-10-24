package loadqualification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func localPool(ctx context.Context, raw, role string, max int32) (*pgxpool.Pool, error) {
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
	c.ConnConfig.RuntimeParams = map[string]string{"application_name": "nft197-local-smoke", "statement_timeout": "5000", "search_path": "public,pg_catalog"}
	c.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		host, _, e := net.SplitHostPort(conn.PgConn().Conn().RemoteAddr().String())
		if e != nil || host != "127.0.0.1" {
			return errors.New("nonloopback SQL peer")
		}
		var db, user string
		if e = conn.QueryRow(ctx, `SELECT current_database(),current_user`).Scan(&db, &user); e != nil || db != rehearsal.Database || user != role {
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
func seedLoadRows(ctx context.Context, p *pgxpool.Pool) ([]string, error) {
	wallet, err := cardano.FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
	if err != nil {
		return nil, err
	}
	other, err := cardano.FromKeys(strings.Repeat("33", 28), strings.Repeat("44", 28), "mainnet")
	if err != nil {
		return nil, err
	}
	wallets := []string{wallet, other}
	for i := 0; i < 64; i++ {
		policy := fmt.Sprintf("%056x", i%4+100)
		unit := policy + fmt.Sprintf("%04x", i)
		b := store.Document{"id": fmt.Sprintf("load-%03d", i), "chain": "cardano", "venue": fixtureVenues[i%4], "name": fmt.Sprintf("LoadAsset%03d", i), "image": "", "collectionPolicyId": policy, "seller": wallets[i%2], "priceLovelace": "9007199254740993", "asset": store.Document{"unit": unit, "policyId": policy, "assetName": fmt.Sprintf("%04x", i), "quantity": "1"}, "utxo": store.Document{"txHash": strings.Repeat("7", 64), "index": i}, "listedAtMs": int64(1000)}
		if err = store.UpsertListing(ctx, p, b, "local-load-fixture"); err != nil {
			return nil, err
		}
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
