package loadqualification

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

const mixedPrice = "9007199254740993"
const mixedUpdatedPrice = "9007199254741093"
const mixedVolume = "18014398509481986"

type MixedDatasetEvidence struct {
	Collections *int64 `json:"collections"`
	Assets      *int64 `json:"assets"`
	Sales       *int64 `json:"sales"`
	Activity    *int64 `json:"activity"`
}

type MixedArchiveEvidence struct {
	Scope                   string `json:"scope"`
	Records                 int    `json:"records"`
	Probes                  int    `json:"probes"`
	ColdReads               int    `json:"coldReads"`
	UnavailableRejected     int    `json:"unavailableRejected"`
	CorruptionRejected      bool   `json:"corruptionRejected"`
	RepairedReadPassed      bool   `json:"repairedReadPassed"`
	NetworkMismatchRejected bool   `json:"networkMismatchRejected"`
	OriginalBytesPreserved  bool   `json:"originalBytesPreserved"`
	ObjectRanges            int    `json:"objectRanges"`
}

type MixedIndexingEvidence struct {
	Scope                    string     `json:"scope"`
	Jobs                     int        `json:"jobs"`
	Completed                int        `json:"completed"`
	FirstAttempt             int        `json:"firstAttempt"`
	RetryAttempt             int        `json:"retryAttempt"`
	RetryAt                  *time.Time `json:"retryAt"`
	ClaimedRetryAt           *time.Time `json:"claimedRetryAt"`
	NotBeforeDeadline        bool       `json:"notBeforeDeadline"`
	RetryFailures            int        `json:"retryFailures"`
	EffectsObserved          int        `json:"effectsObserved"`
	DuplicateCallbacksFenced int        `json:"duplicateCallbacksFenced"`
	InitialReadPassed        bool       `json:"initialReadPassed"`
	FreshReadPassed          bool       `json:"freshReadPassed"`
	FreshRows                int        `json:"freshRows"`
	OwnedRowsRestored        bool       `json:"ownedRowsRestored"`
	OriginalRowsUnchanged    bool       `json:"originalRowsUnchanged"`
	FailurePersisted         bool       `json:"failurePersisted"`
}

type MixedEvidence struct {
	Scope    string                `json:"scope"`
	Dataset  MixedDatasetEvidence  `json:"dataset"`
	Archive  MixedArchiveEvidence  `json:"archive"`
	Indexing MixedIndexingEvidence `json:"indexing"`
}

type mixedFixture struct {
	spec     fixtureSpec
	wallets  []string
	pool     *pgxpool.Pool
	before   map[string]store.Document
	guard    string
	evidence MixedEvidence
	archive  *mixedArchive
}

func newMixedEvidence() MixedEvidence {
	return MixedEvidence{Scope: "fixed synthetic local catalog/history, direct archive reader and eight projection jobs; not chain/provider ingestion, native freshness, deployment or capacity proof",
		Archive:  MixedArchiveEvidence{Scope: "direct store.EvidenceArchive reader over immutable local memory objects; separate from HTTP/API SQL profiling and provider-based chain GET routes; cold fixture setup is not production eviction/retention proof"},
		Indexing: MixedIndexingEvidence{Scope: "eight exact owned listing/event projections through real queue claim/fail/commit, one natural30second retry; private no-store readers; not chain indexing or provider freshness"}}
}

func mixedPolicy(i int) string   { return fmt.Sprintf("%056x", 100+i) }
func mixedSaleID(i int) string   { return fmt.Sprintf("mixed-sale-%03d", i) }
func mixedEventID(i int) string  { return fmt.Sprintf("mixed-activity-%03d", i) }
func mixedEffectID(i int) string { return fmt.Sprintf("mixed-effect-%02d", i) }

func mixedSale(spec fixtureSpec, wallets []string, i int) store.Document {
	v := spec.identity(i, wallets)
	return store.Document{"id": mixedSaleID(i), "chain": "cardano", "venue": v.Venue, "asset": store.Document{"unit": v.Unit, "policyId": v.Policy, "assetName": v.AssetName, "quantity": "1"},
		"collectionPolicyId": v.Policy, "name": v.Name, "image": "", "priceLovelace": mixedPrice, "soldAtMs": int64(6000 - i), "soldAt": time.UnixMilli(int64(6000 - i)).UTC().Format(time.RFC3339Nano)}
}

func mixedEvent(spec fixtureSpec, wallets []string, i int) store.Document {
	v := spec.identity(i, wallets)
	return store.Document{"id": mixedEventID(i), "chain": "cardano", "kind": "list", "policyId": v.Policy, "unit": v.Unit, "venue": "aggro", "name": v.Name, "image": "", "amountLovelace": mixedPrice,
		"atMs": int64(7000 - i), "at": time.UnixMilli(int64(7000 - i)).UTC().Format(time.RFC3339Nano), "listingId": "mixed-history-" + spec.number(i)}
}

func seedMixedFixture(ctx context.Context, pool *pgxpool.Pool, spec fixtureSpec, wallets []string) (*mixedFixture, error) {
	m := &mixedFixture{spec: spec, wallets: wallets, pool: pool, before: map[string]store.Document{}, evidence: newMixedEvidence()}
	if spec.name != MixedFixture || len(wallets) != 64 {
		return nil, errors.New("mixed fixture identity differs")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	for i := 0; i < spec.rows; i++ {
		v := spec.identity(i, wallets)
		if err = store.UpsertAsset(ctx, tx, store.Document{"unit": v.Unit, "chain": "cardano", "policyId": v.Policy, "assetName": v.AssetName, "quantity": "1", "complete": true,
			"name": v.Name, "image": "", "fetchedAt": int64(1000), "createdAtSlot": int64(100 + i)}); err != nil {
			return nil, err
		}
	}
	for i := 0; i < 128; i++ {
		if err = store.UpsertSale(ctx, tx, mixedSale(spec, wallets, i)); err != nil {
			return nil, err
		}
	}
	for i := 0; i < 256; i++ {
		if err = indexer.PersistEvent(ctx, tx, mixedEvent(spec, wallets, i)); err != nil {
			return nil, err
		}
	}
	for i := 0; i < 64; i++ {
		if err = store.RefreshCollection(ctx, tx, mixedPolicy(i)); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	policies := make([]string, 64)
	for i := range policies {
		policies[i] = mixedPolicy(i)
	}
	var collections, assets, sales, activity int64
	if err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM collections WHERE chain='cardano' AND policy_id=ANY($1::text[])),(SELECT count(*) FROM assets WHERE chain='cardano' AND policy_id=ANY($1::text[])),(SELECT count(*) FROM sales WHERE chain='cardano' AND id=ANY($2::text[])),(SELECT count(*) FROM activity WHERE chain='cardano' AND id=ANY($3::text[]))`, policies, mixedSaleIDs(), mixedEventIDs()).Scan(&collections, &assets, &sales, &activity); err != nil {
		return nil, err
	}
	m.evidence.Dataset = MixedDatasetEvidence{&collections, &assets, &sales, &activity}
	if collections != 64 || assets != 4096 || sales != 128 || activity != 256 {
		return nil, errors.New("mixed dataset differs")
	}
	for i := 0; i < 8; i++ {
		id := spec.identity(8+i, wallets).ID
		var body store.Document
		if err = pool.QueryRow(ctx, `SELECT body FROM listings WHERE chain='cardano' AND id=$1 AND run_id='local-load-fixture'`, id).Scan(&body); err != nil {
			return nil, err
		}
		m.before[id] = body
	}
	if m.guard, err = m.ownedDigest(ctx); err != nil {
		return nil, err
	}
	if m.archive, err = seedMixedArchive(ctx, pool); err != nil {
		return nil, err
	}
	m.evidence.Archive.Records = 8
	return m, nil
}

func mixedSaleIDs() []string {
	v := make([]string, 128)
	for i := range v {
		v[i] = mixedSaleID(i)
	}
	return v
}
func mixedEventIDs() []string {
	v := make([]string, 256)
	for i := range v {
		v[i] = mixedEventID(i)
	}
	return v
}
func mixedEffectIDs() []string {
	v := make([]string, 8)
	for i := range v {
		v[i] = mixedEffectID(i)
	}
	return v
}

func (m *mixedFixture) ownedIDs() []string {
	v := make([]string, 8)
	for i := range v {
		v[i] = m.spec.identity(8+i, m.wallets).ID
	}
	return v
}

func (m *mixedFixture) ownedDigest(ctx context.Context) (string, error) {
	rows, err := m.pool.Query(ctx, `SELECT to_jsonb(l)::text FROM listings l WHERE chain='cardano' AND id=ANY($1::text[]) ORDER BY id`, m.ownedIDs())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err = rows.Scan(&value); err != nil {
			return "", err
		}
		values = append(values, value)
	}
	if rows.Err() != nil || len(values) != 8 {
		return "", errors.New("mixed owned rows differ")
	}
	return digestStrings(values), nil
}

func digestStrings(values []string) string {
	return digestBytes([]byte(strings.Join(values, "\x00")))
}

func (m *mixedFixture) restoreOwned(ctx context.Context) error {
	tx, err := m.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, id := range m.ownedIDs() {
		body := m.before[id]
		if body == nil || store.String(body, "id") != id {
			return errors.New("mixed restore identity differs")
		}
		if err = store.UpsertListing(ctx, tx, body, "local-load-fixture"); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `DELETE FROM activity WHERE chain='cardano' AND id=ANY($1::text[]) AND body->>'localFixture'='mixed-indexing'`, mixedEffectIDs())
	if err != nil || tag.RowsAffected() != 8 {
		return errors.New("mixed exact effect cleanup differs")
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	after, err := m.ownedDigest(ctx)
	if err != nil || after != m.guard {
		return errors.New("mixed owned rows not restored exactly")
	}
	m.evidence.Indexing.OwnedRowsRestored = true
	return nil
}

// Every table/catalog row must remain exact after restoring the eight owned
// projections. The existing harness queue alone changes; its original rows and
// every work window/completion are bound by the separate exact SQL digest.
func mixedSnapshotEqual(before, after rehearsal.Snapshot) bool {
	if len(before.Tables) == 0 || len(before.Tables) != len(after.Tables) || len(before.Catalog) == 0 || len(before.Catalog) != len(after.Catalog) || !economicEqual(before, after) {
		return false
	}
	original, ok := before.Invariants["claimsAndWindows"]
	if !ok || original.Rows < 3 || original != after.Invariants["claimsAndWindows"] {
		return false
	}
	if _, ok := before.Tables["operations.indexer_jobs"]; !ok {
		return false
	}
	for name, want := range before.Tables {
		if name == "operations.indexer_jobs" {
			continue
		}
		if got, ok := after.Tables[name]; !ok || got != want {
			return false
		}
	}
	for name, want := range before.Catalog {
		if got, ok := after.Catalog[name]; !ok || got != want {
			return false
		}
	}
	return true
}
