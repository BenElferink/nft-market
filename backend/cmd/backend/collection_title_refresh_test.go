package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	titleKong  = "c56d4cceb8a8550534968e1bf165137ca41e908d2d780cc1402079bd"
	titleAda   = "b5240b3ae40bca2cc56b0fdfd7553724ccd18c56a98937d6b6f76265"
	titleOwner = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	titleFine  = "a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2"
	titleEmpty = "a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3"
)

// titleFixture stores assets for four policies, refreshes each (so the stored
// title is what the job derives), then forces the pre-fix titles.
func titleFixture(t *testing.T) (*store.DB, map[string]string) {
	t.Helper()
	db := mediaDB(t)
	mediaReset(t, db.Pool)
	ctx := context.Background()
	assets := map[string][]string{
		titleKong:  {"ChilledKong", "ChilledKong1000", "ChilledKong8888"},
		titleAda:   {"Ada Realm Plot x:-27 y:75", "Ada Realm Plot x:9 y:-1"},
		titleOwner: {"ChilledKong", "ChilledKong8888"},
		titleFine:  {"Fine Name"},
	}
	for policy, names := range assets {
		for i, name := range names {
			unit := string(rune('0'+i)) + "0"
			if err := store.UpsertAsset(ctx, db.Pool, store.Document{"unit": policy + unit, "policyId": policy, "assetName": unit, "quantity": "1", "name": name, "createdAtSlot": int64(4492800 + i), "fetchedAt": int64(1), "complete": true}); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.WithTx(ctx, func(tx pgx.Tx) error { return store.RefreshCollection(ctx, tx, policy) }); err != nil {
			t.Fatal(err)
		}
	}
	// A collection whose only asset is a CIP-68 reference token has no title input.
	if err := store.UpsertAsset(ctx, db.Pool, store.Document{"unit": titleEmpty + "000643b001", "policyId": titleEmpty, "assetName": "000643b001", "quantity": "1", "name": "Ref", "createdAtSlot": int64(4492800), "fetchedAt": int64(1), "complete": true}); err != nil {
		t.Fatal(err)
	}
	if err := db.WithTx(ctx, func(tx pgx.Tx) error { return store.RefreshCollection(ctx, tx, titleEmpty) }); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for policy := range assets {
		want[policy] = titleOf(t, db, policy)
	}
	titleStale(t, db)
	return db, want
}

// titleStale restores the pre-fix titles.
func titleStale(t *testing.T, db *store.DB) {
	t.Helper()
	mustExec(t, db.Pool, `UPDATE catalogue.collections SET title='Policy '||left(policy_id,8),body=body||jsonb_build_object('title','Policy '||left(policy_id,8)) WHERE policy_id=ANY($1)`, []string{titleKong, titleAda, titleFine})
	mustExec(t, db.Pool, `UPDATE catalogue.collections SET title='Owner pick',title_owner_set=true,body=body||'{"title":"Owner pick"}' WHERE policy_id=$1`, titleOwner)
	mustExec(t, db.Pool, `UPDATE catalogue.collections SET title='Hand set',body=body||'{"title":"Hand set"}' WHERE policy_id=$1`, titleEmpty)
}

func titleOf(t *testing.T, db *store.DB, policy string) string {
	t.Helper()
	var title, body string
	if err := db.Pool.QueryRow(context.Background(), `SELECT title,body->>'title' FROM catalogue.collections WHERE policy_id=$1`, policy).Scan(&title, &body); err != nil {
		t.Fatal(err)
	}
	if title != body {
		t.Fatalf("title %q and body.title %q differ", title, body)
	}
	return title
}

func titleRun(t *testing.T, db *store.DB, args ...string) (store.Document, string) {
	t.Helper()
	var manifest bytes.Buffer
	value, err := titleRefreshOperator(context.Background(), db, append(args, "--sleep", "0s"), &manifest, nil)
	if err != nil {
		t.Fatal(err)
	}
	return value, manifest.String()
}

func TestTitleRefreshArguments(t *testing.T) {
	for _, bad := range [][]string{{"--apply", "--dry-run"}, {"--batch-size", "0"}, {"--batch-size", "2001"}, {"--inverse"}, {"stray"}, {"--sleep", "-1s"}} {
		if _, err := parseTitleRefreshArguments(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	o, err := parseTitleRefreshArguments([]string{"--apply", "--inverse", "m.jsonl", "--batch-size", "5"})
	if err != nil || !o.Apply || !o.Inverse || o.Manifest != "m.jsonl" || o.BatchSize != 5 {
		t.Fatal(o, err)
	}
}

func TestTitleRefreshDryRunWritesManifestOnly(t *testing.T) {
	db, want := titleFixture(t)
	value, manifest := titleRun(t, db)
	if titleOf(t, db, titleKong) != "Policy c56d4cce" {
		t.Fatal("dry run wrote")
	}
	lines := strings.Split(strings.TrimSpace(manifest), "\n")
	if len(lines) != 3 {
		t.Fatalf("manifest %q", manifest)
	}
	for _, line := range lines {
		if !strings.Contains(line, `"old":"Policy `) {
			t.Fatal(line)
		}
	}
	for policy, title := range map[string]string{titleKong: "ChilledKong", titleAda: "Ada Realm Plot", titleFine: "Fine Name"} {
		if want[policy] != title || !strings.Contains(manifest, `{"policy":"`+policy+`","old":"Policy `+policy[:8]+`","new":"`+title+`"}`) {
			t.Fatal(policy, want[policy], manifest)
		}
	}
	s := value["summary"].(store.Document)
	if s["scanned"] != int64(5) || s["ownerSet"] != int64(1) || s["noAssets"] != int64(1) || s["planned"] != int64(3) || s["applied"] != int64(0) {
		t.Fatal(s)
	}
}

func TestTitleRefreshApplyMatchesRefreshJobAndInverseRestores(t *testing.T) {
	db, want := titleFixture(t)
	ctx := context.Background()
	// maintenance.Run claims a real repair fence on the test pool.
	if _, err := titleRefreshOperator(ctx, db, []string{"--apply"}, &bytes.Buffer{}, nil); err != nil {
		t.Fatal(err)
	}
	for policy, title := range want {
		if policy == titleOwner {
			continue
		}
		if got := titleOf(t, db, policy); got != title {
			t.Fatalf("%s=%q want %q (the refresh job's title)", policy[:8], got, title)
		}
	}
	if titleOf(t, db, titleOwner) != "Owner pick" || titleOf(t, db, titleEmpty) != "Hand set" {
		t.Fatal("owner-set or asset-less title overwritten")
	}
	// Idempotent: a second run plans nothing.
	again, manifest := titleRun(t, db, "--apply", "--batch-size", "1")
	if manifest != "" || again["summary"].(store.Document)["applied"] != int64(0) {
		t.Fatal("rerun was not a no-op", manifest)
	}
	// Inverse from the first run's manifest.
	titleStale(t, db)
	db2 := db
	_, saved := titleRun(t, db2, "--apply", "--batch-size", "2")
	file := filepath.Join(t.TempDir(), "manifest.jsonl")
	if err := os.WriteFile(file, []byte(saved+`{"operation":"collection-title-refresh"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A title edited after the apply is not restored.
	mustExec(t, db2.Pool, `UPDATE catalogue.collections SET title='Edited',body=body||'{"title":"Edited"}' WHERE policy_id=$1`, titleFine)
	dry, _ := titleRun(t, db2, "--inverse", file)
	if dry["summary"].(store.Document)["restorable"] != int64(2) {
		t.Fatal(dry)
	}
	done, _ := titleRun(t, db2, "--apply", "--inverse", file)
	s := done["summary"].(store.Document)
	if s["restored"] != int64(2) || s["skippedChanged"] != int64(1) {
		t.Fatal(s)
	}
	if titleOf(t, db2, titleKong) != "Policy c56d4cce" || titleOf(t, db2, titleAda) != "Policy b5240b3a" || titleOf(t, db2, titleFine) != "Edited" {
		t.Fatal("inverse result")
	}
}

func TestTitleRefreshSkipsTitleChangedByConcurrentRefresh(t *testing.T) {
	db, _ := titleFixture(t)
	change := []titleChange{{titleKong, "Policy c56d4cce", "ChilledKong"}}
	mustExec(t, db.Pool, `UPDATE catalogue.collections SET title='Concurrent' WHERE policy_id=$1`, titleKong)
	tx, err := db.Pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	_, applied, skipped, err := applyTitleChanges(context.Background(), tx, change, false)
	if err != nil || applied != 0 || skipped != 1 {
		t.Fatal(applied, skipped, err)
	}
}

func TestTitleRefreshApplyRequiresFence(t *testing.T) {
	db, _ := titleFixture(t)
	ctx := context.Background()
	if _, err := runTitleRefresh(ctx, db.Pool, titleRefreshOptions{Apply: true, BatchSize: 10}, &bytes.Buffer{}, nil); err == nil {
		t.Fatal("apply ran without a fence")
	}
	op, err := maintenance.BeginOperation(ctx, db.Pool, "repair", "title-test")
	if err != nil {
		t.Fatal(err)
	}
	defer op.Release(context.Background())
	stale := maintenance.WithOperation(ctx, &maintenance.Operation{Pool: db.Pool, Fence: maintenance.Fence{Kind: "repair", Owner: op.Fence.Owner, Token: op.Fence.Token + 1}})
	if _, err := runTitleRefresh(stale, db.Pool, titleRefreshOptions{Apply: true, BatchSize: 10}, &bytes.Buffer{}, nil); err == nil {
		t.Fatal("stale token accepted")
	}
	if titleOf(t, db, titleKong) != "Policy c56d4cce" {
		t.Fatal("refused run changed data")
	}
}

func TestTitleManifestIsValidated(t *testing.T) {
	ok := `{"policy":"` + titleKong + `","old":"Policy c56d4cce","new":"ChilledKong"}`
	if c, err := readTitleManifest(strings.NewReader(ok + "\n" + ok + "\n" + `{"summary":{}}` + "\n")); err != nil || len(c) != 1 {
		t.Fatal(c, err)
	}
	empty := `{"policy":"` + titleKong + `","old":"","new":"ChilledKong"}`
	if c, err := readTitleManifest(strings.NewReader(empty)); err != nil || len(c) != 1 || c[0].Old != "" {
		t.Fatal("an empty stored title must round-trip", c, err)
	}
	for _, bad := range []string{
		"", `{"summary":{}}`, "not json",
		`{"policy":"short","old":"a","new":"b"}`,
		`{"policy":"` + titleKong + `","old":"a","new":"a"}`,
		`{"policy":"` + titleKong + `","old":"a","new":""}`,
		`{"policy":"` + titleKong + `","old":"a","new":"b","extra":1}`,
		ok + "\n" + `{"policy":"` + titleKong + `","old":"x","new":"y"}`,
	} {
		if _, err := readTitleManifest(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// A refresh that holds the collection row while the batch waits must not be
// overwritten with a title derived from stems read before the wait.
func TestTitleRefreshWaitsForRefreshAndDerivesFromFreshStems(t *testing.T) {
	db, _ := titleFixture(t)
	ctx := context.Background()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT policy_id FROM catalogue.collections WHERE policy_id=$1 FOR UPDATE`, titleKong); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := titleRefreshOperator(ctx, db, []string{"--apply", "--sleep", "0s"}, &bytes.Buffer{}, nil)
		done <- err
	}()
	time.Sleep(700 * time.Millisecond)
	for _, q := range []string{
		`UPDATE catalogue.assets SET collection_stem='Fresh Name' WHERE policy_id='` + titleKong + `'`,
		`UPDATE catalogue.collections SET title='Fresh Name',body=body||'{"title":"Fresh Name"}' WHERE policy_id='` + titleKong + `'`,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := titleOf(t, db, titleKong); got != "Fresh Name" {
		t.Fatalf("a concurrent refresh was overwritten with %q", got)
	}
}

func TestTitleRefreshRoundTripFromEmptyStoredTitle(t *testing.T) {
	db, _ := titleFixture(t)
	mustExec(t, db.Pool, `UPDATE catalogue.collections SET title='',body=body||'{"title":""}' WHERE policy_id=$1`, titleKong)
	_, saved := titleRun(t, db, "--apply")
	if !strings.Contains(saved, `"old":"","new":"ChilledKong"`) {
		t.Fatal(saved)
	}
	file := filepath.Join(t.TempDir(), "m.jsonl")
	if err := os.WriteFile(file, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	titleRun(t, db, "--apply", "--inverse", file)
	if titleOf(t, db, titleKong) != "" {
		t.Fatal("inverse did not restore the empty title")
	}
}

// failOnce is a manifest writer whose first write fails with a retryable
// database error, as a batch transaction does when it loses a lock.
type failOnce struct {
	bytes.Buffer
	failed bool
}

func (w *failOnce) Write(p []byte) (int, error) {
	if !w.failed {
		w.failed = true
		return 0, &pgconn.PgError{Code: "40001"}
	}
	return w.Buffer.Write(p)
}

func TestTitleRefreshRetriedBatchWritesEachPolicyOnce(t *testing.T) {
	db, want := titleFixture(t)
	w := &failOnce{}
	if _, err := titleRefreshOperator(context.Background(), db, []string{"--apply", "--batch-size", "1", "--sleep", "0s"}, w, nil); err != nil {
		t.Fatal(err)
	}
	if !w.failed {
		t.Fatal("no batch retried")
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(w.String()), "\n") {
		var c titleChange
		if err := json.Unmarshal([]byte(line), &c); err != nil || seen[c.Policy] || c.New != want[c.Policy] {
			t.Fatalf("bad or repeated manifest line %q: %v", line, err)
		}
		seen[c.Policy] = true
	}
	if len(seen) == 0 {
		t.Fatal("empty manifest")
	}
	if _, err := readTitleManifest(strings.NewReader(w.String())); err != nil {
		t.Fatal("manifest not usable for rollback:", err)
	}
	for policy := range seen {
		if titleOf(t, db, policy) != want[policy] {
			t.Fatalf("%s not applied", policy[:8])
		}
	}
}
