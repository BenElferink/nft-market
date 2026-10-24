package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/jackc/pgx/v5"
)

// missingDatum retains the hash so expected absence can reschedule exactly the
// affected market item without consuming the generic queue retry budget.
type missingDatum struct{ hash string }

func (e *missingDatum) Error() string { return provider.ErrDatumUnavailable.Error() }
func (e *missingDatum) Unwrap() error { return provider.ErrDatumUnavailable }

type deferredDatum struct {
	hash  string
	cause error
	// Set only for an exact recorded output, never for a hash-wide outage.
	outref string
}

func (e *deferredDatum) Error() string { return e.cause.Error() }
func (e *deferredDatum) Unwrap() error { return e.cause }

var errDatumProbeInProgress = errors.New("datum provider lookup in progress")
var errDatumProviderOutage = errors.New("datum provider temporarily unavailable")

const datumLocalCheck = 30 * time.Minute
const datumOutageCheck = 5 * time.Minute

func datumBackoff(hash string, misses int) time.Duration {
	base := []time.Duration{30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour}
	step := min(misses, len(base)-1)
	if step < 0 {
		step = 0
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", hash, misses)))
	// Deterministic +/-10% jitter spreads a large missing cohort across a day.
	offset := int(binary.BigEndian.Uint16(sum[:2])%2001) - 1000
	return base[step] + time.Duration(offset)*base[step]/10000
}

func (e *Engine) storedDatum(ctx context.Context, hash string) (string, error) {
	var cbor *string
	var archived *int64
	err := e.DB.Pool.QueryRow(ctx, `SELECT cbor,archive_record_id FROM chain_history_datums WHERE hash=$1`, hash).Scan(&cbor, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if cbor == nil {
		if archived == nil || e.Evidence == nil {
			return "", errors.New("retained original datum requires verified archive")
		}
		p, err := e.Evidence.ReadEvidence(ctx, evidence.Key{Network: e.Provider.Config.Public.Network, Kind: evidence.Datum, Hash: hash})
		if err != nil {
			return "", err
		}
		raw := hex.EncodeToString(p.CBOR)
		if err = validateHistoryDatum(hash, raw); err != nil {
			return "", err
		}
		return raw, nil
	}
	if err = validateHistoryDatum(hash, *cbor); err != nil {
		return "", err
	}
	return *cbor, nil
}

func (e *Engine) historyDatum(ctx context.Context, hash string) (string, error) {
	if !cardano.Hash.MatchString(hash) {
		return "", errors.New("invalid datum hash")
	}
	if cbor, err := e.storedDatum(ctx, hash); err != nil || cbor != "" {
		return cbor, err
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO datum_lookup_state(hash) VALUES($1) ON CONFLICT DO NOTHING`, hash); err != nil {
		return "", err
	}
	var token int64
	var misses int
	err := e.DB.Pool.QueryRow(ctx, `UPDATE datum_lookup_state SET lease_until=now()+interval '3 minutes',lease_token=lease_token+1,updated_at=now() WHERE hash=$1 AND next_remote_at<=now() AND (lease_until IS NULL OR lease_until<=now()) RETURNING lease_token,misses`, hash).Scan(&token, &misses)
	if errors.Is(err, pgx.ErrNoRows) {
		// A witness may have committed between the first local read and the
		// lease attempt. Its preimage always wins over remote cooldown state.
		if cbor, localErr := e.storedDatum(ctx, hash); localErr != nil || cbor != "" {
			return cbor, localErr
		}
		// A concurrent lookup or durable cooldown owns the remote query. Keep
		// outage/in-flight distinct from confirmed absence.
		var kind string
		var active bool
		if err = e.DB.Pool.QueryRow(ctx, `SELECT COALESCE(failure_kind,''),COALESCE(lease_until>now(),false) FROM datum_lookup_state WHERE hash=$1`, hash).Scan(&kind, &active); err != nil {
			return "", err
		}
		if active {
			return "", &deferredDatum{hash: hash, cause: errDatumProbeInProgress}
		}
		if kind == "outage" {
			return "", &deferredDatum{hash: hash, cause: errDatumProviderOutage}
		}
		return "", &missingDatum{hash: hash}
	}
	if err != nil {
		return "", err
	}
	// Bound the entire provider chain below the three-minute database lease,
	// including each upstream's transport retries.
	probeCtx, cancelProbe := context.WithTimeout(ctx, 2*time.Minute)
	cbor, err := e.Provider.Datum(probeCtx, hash)
	cancelProbe()
	if err == nil {
		// Even a custom transport fixture cannot persist an unauthenticated
		// preimage into the historical datum table.
		err = provider.ValidateDatum(hash, cbor)
		if err == nil {
			err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2) ON CONFLICT(hash) DO UPDATE SET cbor=EXCLUDED.cbor WHERE chain_history_datums.cbor IS NULL`, hash, cbor); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `DELETE FROM datum_lookup_state WHERE hash=$1 AND lease_token=$2`, hash, token); err != nil {
					return err
				}
				return wakeMarketDatumJobs(ctx, tx, hash)
			})
			if err == nil {
				return cbor, nil
			}
		}
	}
	if errors.Is(err, provider.ErrDatumUnavailable) {
		_, updateErr := e.DB.Pool.Exec(ctx, `UPDATE datum_lookup_state SET misses=misses+1,next_remote_at=now()+$3::double precision*interval '1 second',lease_until=NULL,failure_kind='missing',updated_at=now() WHERE hash=$1 AND lease_token=$2`, hash, token, datumBackoff(hash, misses).Seconds())
		if updateErr != nil {
			return "", updateErr
		}
		return "", &missingDatum{hash: hash}
	}
	// Transport/admission/validation failures retain their cause, but a shared
	// outage cooldown prevents thousands of jobs from immediately repeating I/O.
	_, releaseErr := e.DB.Pool.Exec(ctx, `UPDATE datum_lookup_state SET lease_until=NULL,next_remote_at=now()+interval '5 minutes',failure_kind='outage',updated_at=now() WHERE hash=$1 AND lease_token=$2`, hash, token)
	if releaseErr != nil {
		return "", errors.Join(err, releaseErr)
	}
	return "", &deferredDatum{hash: hash, cause: err}
}

func wakeMarketDatumJobs(ctx context.Context, tx pgx.Tx, hash string) error {
	var cbor string
	if err := tx.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1`, hash).Scan(&cbor); err != nil {
		return err
	}
	if err := validateHistoryDatum(hash, cbor); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE accepted_unavailable_datums SET revealed_at=COALESCE(revealed_at,now()) WHERE datum_hash=$1`, hash); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE indexer_jobs SET run_at=now() WHERE queue='market-indexer-item' AND finished_at IS NULL AND (waiting_datum_hash=$1 OR payload->'match'->>'datum_hash'=$1) AND run_at>now()`, hash)
	return err
}

// rescheduleMissingDatum uses the existing fenced claim. The parent window is
// deliberately untouched; detached output repairs already completed it when
// first scheduled, while spend/registry items still own their receipt.
func (e *Engine) rescheduleDatum(ctx context.Context, j *queue.Job, hash string, delay time.Duration, cause error) error {
	return e.rescheduleDatumEntry(ctx, j, hash, "", delay, cause)
}

func (e *Engine) rescheduleDatumEntry(ctx context.Context, j *queue.Job, hash, outref string, delay time.Duration, cause error) error {
	return e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT claim_token=$2 AND COALESCE(locked_until>now(),false) AND finished_at IS NULL FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, j.ID, j.Token).Scan(&live); err != nil {
			return err
		}
		if !live {
			return queue.ErrLostClaim
		}
		// Locking the job before this read prevents an ingestion wake from being
		// overwritten with a later time. If ingestion commits first, the datum
		// is visible here; if it commits second, its wake wins.
		var available bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM chain_history_datums WHERE hash=$1)`, hash).Scan(&available); err != nil {
			return err
		}
		if available {
			delay = 0
		}
		tag, err := tx.Exec(ctx, `UPDATE indexer_jobs SET run_at=now()+$3::double precision*interval '1 second',locked_until=NULL,attempts=0,last_error=$4,waiting_datum_hash=$5,waiting_datum_outref=NULLIF($6,'') WHERE id=$1::uuid AND claim_token=$2 AND finished_at IS NULL AND locked_until>now()`, j.ID, j.Token, delay.Seconds(), cause.Error(), hash, outref)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return queue.ErrLostClaim
		}
		return nil
	})
}

func (e *Engine) rescheduleMissingDatum(ctx context.Context, j *queue.Job, missing *missingDatum) error {
	return e.rescheduleDatum(ctx, j, missing.hash, datumLocalCheck, missing)
}

// Match the history index's partial predicate explicitly: equality to f.id alone
// cannot prove it to PostgreSQL and would scan all historical jobs per failure.
const missingDatumRepairsQuery = `SELECT f.id,f.entity_key,f.venue_address,f.body->>'datumHash',j.payload,h.body,
  EXISTS(SELECT FROM chain_history_datums d WHERE d.hash=f.body->>'datumHash')
 FROM index_sync_failures f
 LEFT JOIN LATERAL (SELECT payload FROM indexer_jobs WHERE queue='market-indexer-item' AND idempotency_key LIKE 'market-datum:%' AND idempotency_key=f.id ORDER BY created_at DESC LIMIT 1) j ON true
 LEFT JOIN chain_history_outputs h ON h.outref=f.entity_key
 WHERE f.chain='cardano' AND f.pipeline='market' AND f.entity_type='market_datum' AND f.retryable AND f.resolved_at IS NULL
 AND f.venue_address=ANY($2::text[])
 AND NOT public.accepted_datum_pending(f.entity_key,f.body->>'datumHash')
 AND (j.payload IS NOT NULL OR h.body IS NOT NULL)
 AND (f.last_failed_at<$1 OR EXISTS(SELECT FROM chain_history_datums d WHERE d.hash=f.body->>'datumHash'))
 AND NOT EXISTS(SELECT FROM indexer_jobs active WHERE active.idempotency_key=f.id AND active.finished_at IS NULL)
 ORDER BY f.last_failed_at,f.id LIMIT 20 FOR UPDATE OF f SKIP LOCKED`

// recoverMissingDatumRepairs repairs older exhausted jobs in bounded batches.
// A retained output supplies the payload when the old job receipt was pruned.
// The unresolved per-output failure remains the durable source of work until
// normal scanOutput completion resolves it.
func (e *Engine) recoverMissingDatumRepairs(ctx context.Context, tx pgx.Tx) error {
	venues := e.Watch()
	addresses := make([]string, 0, len(venues))
	for _, venue := range venues {
		addresses = append(addresses, venue.Address)
	}
	rows, err := tx.Query(ctx, missingDatumRepairsQuery, time.Now().Add(-datumLocalCheck).UnixMilli(), addresses)
	if err != nil {
		return err
	}
	type candidate struct {
		id, outref, address, hash string
		payload, output           []byte
		available                 bool
	}
	pending := []candidate{}
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.outref, &c.address, &c.hash, &c.payload, &c.output, &c.available); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, c := range pending {
		var w Work
		if len(c.payload) > 0 {
			if err = json.Unmarshal(c.payload, &w); err != nil {
				return err
			}
		} else if len(c.output) > 0 {
			var m provider.Match
			if err = json.Unmarshal(c.output, &m); err != nil {
				return err
			}
			w = Work{Kind: "scan-output", Address: c.address, Match: &m}
			for _, venue := range venues {
				if venue.Address == c.address {
					w.Venue = venue.Venue
					break
				}
			}
			if w.Venue == "" {
				return errors.New("watched market datum repair has no venue")
			}
		} else {
			return errors.New("missing durable market datum repair payload")
		}
		if w.Kind != "scan-output" || w.Match == nil || w.Match.UTxO().Ref.String() != c.outref || w.Match.DatumHash != c.hash {
			return errors.New("invalid durable market datum repair")
		}
		w.Window, w.Item, w.Policy, w.GapID, w.Epoch = "", "", "", "", 0
		delay := 1800
		if c.available {
			delay = 0
		}
		created, err := queue.Enqueue(ctx, tx, "market-indexer-item", w, c.id, delay)
		if err != nil {
			return err
		}
		if !created {
			continue
		}
		if _, err = tx.Exec(ctx, `UPDATE index_sync_failures SET last_failed_at=$2 WHERE id=$1`, c.id, time.Now().UnixMilli()); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE queue_failures SET resolved_at=now() WHERE queue='market-indexer-item' AND idempotency_key=$1 AND resolved_at IS NULL`, c.id); err != nil {
			return err
		}
	}
	return nil
}
