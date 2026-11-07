package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

var acceptedOutref = regexp.MustCompile(`^[0-9a-f]{64}#(0|[1-9][0-9]*)$`)
var errAcceptedDatum = errors.New("accepted unavailable datum; awaiting verified bytes")

// Hash authentication at the cache boundary deliberately has no application
// datum interpretation/depth limit. Ledger data may be opaque to this market.
func validateHistoryDatum(hash, datum string) error {
	b, err := cardano.Bytes(datum)
	if err != nil || len(b) == 0 || !cardano.Hash.MatchString(hash) {
		return errors.New("invalid retained datum bytes")
	}
	sum := blake2b.Sum256(b)
	if hex.EncodeToString(sum[:]) != hash {
		return errors.New("retained datum hash mismatch")
	}
	return nil
}

// Check an exact entry before provider admission. Sharing its hash does not
// suppress new outputs, registry work or unrelated ordinary lookup failures.
func (e *Engine) acceptedDatum(ctx context.Context, m provider.Match) error {
	var recorded, pending bool
	err := e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM accepted_unavailable_datums a WHERE a.outref=$1 AND a.datum_hash=$2 AND a.address=$3),accepted_datum_pending($1,$2)`, m.UTxO().Ref.String(), m.DatumHash, m.Address).Scan(&recorded, &pending)
	if err != nil {
		return err
	}
	if !recorded {
		return nil
	}
	if m.Datum != nil {
		// A live/resync provider match is not the historical decode boundary.
		// Do not interpret object-shaped or hash-mismatching supplied datums.
		raw, ok := m.Datum.(string)
		if !ok {
			return errors.New("accepted entry requires exact datum CBOR bytes")
		}
		if err := validateHistoryDatum(m.DatumHash, raw); err != nil {
			return err
		}
		return e.DB.WithTx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2) ON CONFLICT(hash) DO UPDATE SET cbor=EXCLUDED.cbor WHERE chain_history_datums.cbor IS NULL`, m.DatumHash, raw); err != nil {
				return err
			}
			return wakeMarketDatumJobs(ctx, tx, m.DatumHash)
		})
	}
	if pending {
		return &deferredDatum{hash: m.DatumHash, outref: m.UTxO().Ref.String(), cause: errAcceptedDatum}
	}
	return nil
}

type AcceptedDatumEntry struct {
	Outref  string `json:"outref"`
	Hash    string `json:"hash"`
	Address string `json:"address"`
}

type AcceptedDatumManifest struct {
	Network        string               `json:"network"`
	Cohort         string               `json:"cohort"`
	Evidence       string               `json:"evidence"`
	EvidenceSHA256 string               `json:"evidenceSha256"`
	Entries        []AcceptedDatumEntry `json:"entries"`
}

func ParseAcceptedDatumManifest(raw []byte) (AcceptedDatumManifest, error) {
	var m AcceptedDatumManifest
	if len(raw) > 4<<20 {
		return m, errors.New("accepted datum manifest too large")
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, err
	}
	if d.Decode(new(any)) != io.EOF {
		return m, errors.New("trailing manifest content")
	}
	if m.Network != "mainnet" || len(m.Cohort) == 0 || len(m.Cohort) > 128 || !strings.HasPrefix(m.Evidence, "https://linear.app/") || len(m.Evidence) > 1024 || !cardano.Hash.MatchString(m.EvidenceSHA256) || len(m.Entries) == 0 || len(m.Entries) > 10000 {
		return m, errors.New("invalid accepted datum manifest metadata")
	}
	seen := map[string]bool{}
	for _, entry := range m.Entries {
		if !acceptedOutref.MatchString(entry.Outref) || !cardano.Hash.MatchString(entry.Hash) || !strings.HasPrefix(entry.Address, "addr1") || len(entry.Address) > 200 || seen[entry.Outref] {
			return m, errors.New("invalid or duplicate accepted datum entry")
		}
		seen[entry.Outref] = true
	}
	return m, nil
}

// Reconcile all entries before committing anything. Dry-run uses the identical
// checks and rolls back. It never calls a provider, clears a receipt or rewrites
// the queue. A live claimant blocks cutover; retry the command after it drains.
func (e *Engine) AcceptUnavailableDatums(ctx context.Context, raw []byte, apply bool) (map[string]any, error) {
	m, err := ParseAcceptedDatumManifest(raw)
	if err != nil {
		return nil, err
	}
	if e.Provider.Config.Public.Network != m.Network {
		return nil, errors.New("accepted manifest network mismatch")
	}
	fence, owned := maintenance.OperationFromContext(ctx)
	if apply && e.Provider.Config.Runtime.Workload == "operator" && (!owned || fence.Kind != "repair" || fence.Owner == "" || fence.Token < 1) {
		return nil, errors.New("datum acceptance requires a fenced repair operation")
	}
	hashes := make([]string, 0, len(m.Entries))
	for _, entry := range m.Entries {
		hashes = append(hashes, entry.Hash)
	}
	var releaseArchive func()
	var pinErr error
	if e.Provider.Config.Runtime.Workload == "operator" && e.Evidence != nil {
		pinner, ok := e.Evidence.(interface {
			PinOperatorHistoricalDatums(context.Context, []string) (func(), error)
		})
		if !ok {
			return nil, errors.New("operator evidence reader lacks scoped datum pins")
		}
		releaseArchive, pinErr = pinner.PinOperatorHistoricalDatums(ctx, hashes)
	} else {
		releaseArchive, pinErr = e.PinHistoryDatums(ctx, "", hashes...)
	}
	if pinErr != nil {
		return nil, pinErr
	}
	defer releaseArchive()
	tx, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='15s'; SELECT pg_advisory_xact_lock(15703266)`); err != nil {
		return nil, err
	}
	refs := make([]string, len(m.Entries))
	for i, entry := range m.Entries {
		refs[i] = entry.Outref
	}
	// Scan the unfinished queue once, rather than once per manifest entry.
	// Uncorrelated IN subqueries build bounded membership sets even when the
	// statement uses bind parameters. Preserve all three dependency identities
	// and fence the matching rows in one global lock order without mutating jobs.
	rows, err := tx.Query(ctx, `SELECT active FROM operations.operator_lock_datum_claims($1::text[])`, refs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var active bool
		if err = rows.Scan(&active); err != nil || active {
			rows.Close()
			return nil, errors.New("accepted entry has an active queue claim; wait for ordinary completion")
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	available, existing := 0, 0
	type acceptedWrite struct {
		AcceptedDatumEntry
		HasBytes bool `json:"hasBytes"`
	}
	pending := []acceptedWrite{}
	for _, entry := range m.Entries {
		var body []byte
		if err = tx.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, entry.Outref).Scan(&body); err != nil {
			return nil, fmt.Errorf("manifest output %s not retained: %w", entry.Outref, err)
		}
		var match provider.Match
		if json.Unmarshal(body, &match) != nil || match.UTxO().Ref.String() != entry.Outref || match.Address != entry.Address || match.DatumHash != entry.Hash {
			return nil, fmt.Errorf("manifest output %s does not match retained identity", entry.Outref)
		}
		var failure bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM index_sync_failures WHERE id='market-datum:'||$1 AND chain='cardano' AND pipeline='market' AND entity_type='market_datum' AND entity_key=$1 AND venue_address=$2 AND body->>'datumHash'=$3)`, entry.Outref, entry.Address, entry.Hash).Scan(&failure); err != nil || !failure {
			return nil, fmt.Errorf("manifest output %s lacks matching retained failure evidence", entry.Outref)
		}
		var cbor string
		err = tx.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1`, entry.Hash).Scan(&cbor)
		hasBytes := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if hasBytes {
			if err = validateHistoryDatum(entry.Hash, cbor); err != nil {
				return nil, err
			}
			available++
		}
		var hash, address, cohort, evidence string
		err = tx.QueryRow(ctx, `SELECT datum_hash,address,cohort,evidence FROM accepted_unavailable_datums WHERE outref=$1`, entry.Outref).Scan(&hash, &address, &cohort, &evidence)
		evidenceRef := m.Evidence + " sha256:" + m.EvidenceSHA256
		if err == nil {
			if hash != entry.Hash || address != entry.Address || cohort != m.Cohort || evidence != evidenceRef {
				return nil, errors.New("conflicting accepted entry")
			}
			existing++
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		} else if apply {
			pending = append(pending, acceptedWrite{entry, hasBytes})
		}
	}
	if apply {
		if len(pending) > 0 {
			body, err := json.Marshal(pending)
			if err != nil {
				return nil, err
			}
			if _, err = tx.Exec(ctx, `SELECT operations.operator_accept_datums($1::jsonb,$2,$3,$4,$5,$6)`, body, m.Cohort, m.Evidence, m.EvidenceSHA256, fence.Owner, fence.Token); err != nil {
				return nil, err
			}
		}
		if err = tx.Commit(ctx); err != nil {
			return nil, err
		}
	}
	return map[string]any{"cohort": m.Cohort, "entries": len(m.Entries), "alreadyRecorded": existing, "verifiedBytesAvailable": available, "awaitingBytes": len(m.Entries) - available, "applied": apply}, nil
}
