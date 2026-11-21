package indexer

import (
	"context"
	"errors"
	"sort"
	"strconv"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

const datumMetadataUnits = 32

func enqueueDatumMetadata(ctx context.Context, q store.Querier, w Work) error {
	w.Kind = "chain-datum-metadata"
	_, err := queue.Enqueue(ctx, q, "chain-indexer-asset", w, "datum-metadata:"+w.TxHash+":"+w.Item+":"+strconv.FormatInt(w.Start, 10), 0)
	return err
}

// One retained output and at most32 of its units per fenced commit. The durable
// outref/array cursor covers every dependency without hash-wide discovery work.
func (e *Engine) repairDatumMetadata(ctx context.Context, j *queue.Job, w Work) error {
	if !cardano.Hash.MatchString(w.TxHash) || w.Item != "" && !acceptedOutref.MatchString(w.Item) || w.Start < 0 || w.Start > 8000000 {
		return errors.New("invalid metadata datum repair cursor")
	}
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		if err := baseline.VerifyMetadataDatumIndex(ctx, tx); err != nil {
			return err
		}
		var outref string
		var units []string
		var total int64
		var live bool
		var err error
		if w.Start == 0 {
			err = tx.QueryRow(ctx, `SELECT outref,units[1:32],cardinality(units),spent_slot IS NULL FROM chain_history_outputs WHERE body->>'datum_hash'=$1 AND outref>$2 ORDER BY outref LIMIT 1`, w.TxHash, w.Item).Scan(&outref, &units, &total, &live)
		} else {
			err = tx.QueryRow(ctx, `SELECT outref,units[$3::int:$3::int+31],cardinality(units),spent_slot IS NULL FROM chain_history_outputs WHERE body->>'datum_hash'=$1 AND outref=$2`, w.TxHash, w.Item, w.Start).Scan(&outref, &units, &total, &live)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			if w.Start == 0 {
				return nil
			}
			w.Start = 0
			return enqueueDatumMetadata(ctx, tx, w)
		}
		if err != nil {
			return err
		}
		policies := map[string]*policyMediaState{}
		if live {
			ordered := []string{}
			for _, unit := range units {
				if referenceUnit(unit) && policies[unit[:56]] == nil {
					policies[unit[:56]] = &policyMediaState{}
					ordered = append(ordered, unit[:56])
				}
			}
			sort.Strings(ordered)
			for _, policy := range ordered {
				if _, err = tx.Exec(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policy); err != nil {
					return err
				}
			}
			for _, unit := range units {
				if !referenceUnit(unit) {
					continue
				}
				for _, label := range []string{"000643b0", "000de140", "0014df10", "001bc280"} {
					if err = e.projectHistoryAsset(ctx, tx, unit[:56]+label+unit[64:]); err != nil {
						return err
					}
				}
			}
		}
		for _, policy := range sortedPolicies(policies) {
			if err = e.refreshLockedPolicyArtwork(ctx, tx, policy); err != nil {
				return err
			}
		}
		start := w.Start
		if start == 0 {
			start = 1
		}
		w.Item, w.Start = outref, 0
		if live && start+datumMetadataUnits <= total {
			w.Start = start + datumMetadataUnits
		}
		return enqueueDatumMetadata(ctx, tx, w)
	})
}
