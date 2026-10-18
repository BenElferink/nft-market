package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Legacy hash-only items could exhaust their provider retries before recording
// a detached datum repair. Adopt only retained, watched, global-window evidence;
// no provider call or generic retry-budget reset is needed for this handoff.
func (e *Engine) recoverParkedMarketDatums(ctx context.Context, tx pgx.Tx) error {
	addresses := []string{}
	venues := map[string]string{}
	for _, v := range e.Watch() {
		addresses = append(addresses, v.Address)
		venues[v.Address] = v.Venue
	}
	rows, err := tx.Query(ctx, `SELECT f.job_id::text,f.idempotency_key,f.payload,h.body,h.created_slot
 FROM queue_failures f JOIN indexer_jobs j ON j.id=f.job_id
 JOIN chain_history_outputs h ON h.outref=(f.payload->'match'->>'transaction_id')||'#'||(f.payload->'match'->>'output_index')
 WHERE f.queue='market-indexer-item' AND f.parked_at IS NOT NULL AND f.resolved_at IS NULL
 AND j.finished_at IS NOT NULL AND j.last_error='upstream HTTP status 402'
 AND f.idempotency_key LIKE 'market-item:%' AND f.payload->>'kind'='scan-output'
 AND COALESCE(f.payload->>'policy','')='' AND f.payload->>'stream'='created'
 AND f.payload->>'address'=ANY($1::text[])
 AND h.created_slot<=(SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano')
 AND NOT EXISTS(SELECT FROM index_sync_failures s WHERE s.id='market-datum:'||h.outref)
 AND NOT EXISTS(SELECT FROM indexer_jobs active WHERE (active.idempotency_key=f.idempotency_key OR active.idempotency_key='market-datum:'||h.outref) AND active.finished_at IS NULL)
 ORDER BY f.failed_at,f.job_id LIMIT 20 FOR UPDATE OF f SKIP LOCKED`, addresses)
	if err != nil {
		return err
	}
	type candidate struct {
		id, key         string
		payload, output []byte
		slot            int64
	}
	candidates := []candidate{}
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.key, &c.payload, &c.output, &c.slot); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range candidates {
		var w Work
		var m provider.Match
		if json.Unmarshal(c.payload, &w) != nil || json.Unmarshal(c.output, &m) != nil {
			continue
		}
		if w.Match == nil || w.Match.Datum != nil || w.Window == "" || w.Item == "" || w.Epoch != 0 || w.Venue == "" || venues[w.Address] != w.Venue {
			continue
		}
		outref := m.UTxO().Ref.String()
		if !cardano.Hash.MatchString(m.TxHash) || !cardano.Hash.MatchString(m.DatumHash) || m.Created == nil || m.Created.Slot != c.slot || c.slot <= 0 || m.Address != w.Address || w.Match.Address != w.Address || w.Match.UTxO().Ref.String() != outref || w.Match.DatumHash != m.DatumHash || w.Item != outref || c.key != "market-item:"+w.Window+":"+outref {
			continue
		}
		// Match the normal completion lock order: work window, then address. A
		// concurrent completion owns its window; another dispatch can try later.
		var raw []byte
		var start, end int64
		err = tx.QueryRow(ctx, `SELECT body,start_slot,end_slot FROM work_windows WHERE id=$1 AND pipeline='market' AND entity_key=$2 AND epoch=$3 AND pending>0 AND completed_at IS NULL FOR UPDATE SKIP LOCKED`, w.Window, w.Address, w.Epoch).Scan(&raw, &start, &end)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		var parent Work
		if json.Unmarshal(raw, &parent) != nil || parent.Kind != "market-window" || parent.Window != w.Window || parent.Address != w.Address || parent.Venue != w.Venue || parent.Policy != "" || parent.Stream != "created" || parent.Epoch != w.Epoch || parent.Start != start || parent.End != end || start <= 0 || end <= start || c.slot < start || c.slot > end {
			continue
		}
		var state store.Document
		err = tx.QueryRow(ctx, `SELECT body FROM discover_addresses WHERE chain='cardano' AND address=$1 FOR UPDATE`, w.Address).Scan(&state)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if store.String(state, "createdWindow") != w.Window || store.Number(state, "createdSlot") != start {
			continue
		}
		// Insert-only is a concurrency fence: never reopen a repair that another
		// worker already adopted or resolved after this candidate was selected.
		now := time.Now().UnixMilli()
		tag, err := tx.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','market','market_datum',$2,$3,'market_datum_unavailable',true,1,$4,$4,$5::jsonb) ON CONFLICT(id) DO NOTHING`, "market-datum:"+outref, outref, w.Address, now, store.JSON(store.Document{"outref": outref, "datumHash": m.DatumHash}))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			continue
		}
		w.Match = &m
		if err = e.enqueueMarketDatumJob(ctx, tx, w); err != nil {
			return err
		}
		if err = e.completeMarket(ctx, tx, w); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE queue_failures SET resolved_at=now() WHERE job_id=$1::uuid AND resolved_at IS NULL`, c.id); err != nil {
			return err
		}
	}
	return nil
}
