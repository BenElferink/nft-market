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

// datumMetadataPendingSQL is true when the outref walk from $2 would project
// anything: an output with datum hash $1 after $2 that is still live and holds
// a CIP-68 reference unit (referenceUnit: bytes 56..64 are 000643b0). It reads
// the same chain_history_datum_metadata_page index range as the walk.
const datumMetadataPendingSQL = `SELECT EXISTS(SELECT FROM chain_history_outputs o
 WHERE o.body->>'datum_hash'=$1 AND o.outref>$2 AND o.spent_slot IS NULL
 AND EXISTS(SELECT FROM unnest(o.units) u WHERE length(u)>=64 AND substr(u,57,8)='000643b0'))`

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
		if err := baseline.VerifyMetadataDatumIndex(ctx, tx); err != nil {
			return err
		}
		// Almost every revealed datum belongs to market or dependency outputs
		// with no live CIP-68 reference token, and the walk below projects
		// nothing for them. Decide that before the global history lock, which
		// every discover commit waits on (#335). The datum row committed before
		// this job. A discover commit that adds a qualifying output later, even
		// one in flight now, projects it itself from the stored datum; an output
		// spent later only stops qualifying, and spends are never undone. The
		// one writer that adds outputs without projecting them, the venue
		// backfill, could add a qualifying output in flight that the locked walk
		// would have waited for; its outputs sit at venue addresses and their
		// metadata is never projected from the backfill otherwise either.
		// Unit-page continuations (Start > 0) resume a qualifying output and keep
		// the locked path.
		if w.Start == 0 {
			var pending bool
			if err := tx.QueryRow(ctx, datumMetadataPendingSQL, w.TxHash, w.Item).Scan(&pending); err != nil {
				return err
			}
			if !pending {
				return nil
			}
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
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
