package api

import (
	"bytes"
	"context"
	"github.com/benelferink/nft-market/backend/internal/store"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func replayRequest(t *testing.T, source *http.Request) func() *http.Request {
	t.Helper()
	b, err := io.ReadAll(source.Body)
	if err != nil {
		t.Fatal(err)
	}
	return func() *http.Request {
		r := source.Clone(context.Background())
		r.Body = io.NopCloser(bytes.NewReader(b))
		return r
	}
}
func TestResyncProofCannotReplayAfterEarlierEpochCompletes(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	request := replayRequest(t, f.resyncRequest())
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, "INSERT INTO signed_write_receipts(id,created_at) VALUES($1,$2)", strings.Repeat("f", 64), time.Now().Add(-7*time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.resync(request()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE collections SET sync_status='complete',catalog_cursor_slot=100 WHERE policy_id=$1", f.policy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE indexer_jobs SET finished_at=now()"); err != nil {
		t.Fatal(err)
	}
	_, err := f.server.resync(request())
	publicStatus(t, err, 409)
	var epoch, cursor int64
	var jobs, receipts int
	if err = db.Pool.QueryRow(ctx, "SELECT catalog_epoch,catalog_cursor_slot,(SELECT count(*) FROM indexer_jobs),(SELECT count(*) FROM signed_write_receipts) FROM collections WHERE policy_id=$1", f.policy).Scan(&epoch, &cursor, &jobs, &receipts); err != nil || epoch != 1 || cursor != 100 || jobs != 2 || receipts != 1 {
		t.Fatalf("replay rewound complete epoch or expiry cleanup failed: %d %d jobs=%d receipts=%d %v", epoch, cursor, jobs, receipts, err)
	}
}

func TestFreshSignedResyncIsNotSuppressedByUnfinishedEarlierInitializer(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	ctx := context.Background()
	if _, err := f.server.resync(f.resyncRequest()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET sync_status=NULL,catalog_epoch=99,body=body-'syncStatus' WHERE policy_id=$1`, f.policy); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := f.server.resync(f.resyncRequest()); err != nil {
		t.Fatal(err)
	}
	var marketJobs, catalogJobs int
	var generation, epoch int64
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='sync-market-policy'),(SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='policy-window'),(body->>'marketResyncEpoch')::bigint,catalog_epoch FROM collections WHERE policy_id=$1`, f.policy).Scan(&marketJobs, &catalogJobs, &generation, &epoch); err != nil || marketJobs != 2 || catalogJobs != 2 || generation != 2 || epoch != 100 {
		t.Fatalf("generation enqueue suppressed: market=%d catalog=%d gen=%d epoch=%d error=%v", marketJobs, catalogJobs, generation, epoch, err)
	}
	var captured int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='sync-market-policy' AND (payload->>'epoch')::bigint IN (1,2)`).Scan(&captured); err != nil || captured != 2 {
		t.Fatalf("market generation omitted: %d %v", captured, err)
	}
}
func TestFailedResyncDoesNotConsumeProofReceipt(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	f.seedCollection()
	request := replayRequest(t, f.resyncRequest())
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `CREATE FUNCTION application.qa_reject_replay_job() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'private failure'; END $$; CREATE TRIGGER qa_reject_replay_job BEFORE INSERT ON indexer_jobs FOR EACH ROW EXECUTE FUNCTION application.qa_reject_replay_job()`); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.server.wrap(f.server.resync, 0)(w, request())
	if w.Code != 503 {
		t.Fatalf("queue failure=%d", w.Code)
	}
	var n int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM signed_write_receipts").Scan(&n); err != nil || n != 0 {
		t.Fatalf("failed resync consumed proof: count=%d %v", n, err)
	}
	if _, err := db.Pool.Exec(ctx, "DROP TRIGGER qa_reject_replay_job ON indexer_jobs"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.resync(request()); err != nil {
		t.Fatalf("same proof could not retry rolled-back resync: %v", err)
	}
}
func TestSignedUploadReplaysReturnApprovedURLWithoutNewBytes(t *testing.T) {
	db := integrationDB(t)
	f := newOwnershipFixture(t, db, true)
	objects := &uploadStorage{}
	f.server.Media.Objects = objects
	request := replayRequest(t, f.uploadRequest(uploadBytes(), "valid"))
	first, err := f.server.upload(request())
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.server.upload(request())
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.Pool.QueryRow(context.Background(), "SELECT count(*) FROM media").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if objects.writes != 1 || count != 1 || string(store.JSON(first)) != string(store.JSON(second)) {
		t.Fatalf("upload replay stored duplicate content: first=%v second=%v writes=%d rows=%d", first, second, objects.writes, count)
	}
}
