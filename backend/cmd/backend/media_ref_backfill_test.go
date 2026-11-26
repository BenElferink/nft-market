package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const pin = mediaGatewayPrefix

// Values the literal prefix swap rewrites (they start with the gateway prefix,
// whatever follows) and values it must leave alone in both directions.
var (
	mediaRegular = []string{
		pin + "QmAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		pin + "bafybeigdyrzt5sfp7udm7hu76uh7y26nf3efuylqabf3oclgtqy55fbzdi/1.png",
		pin + "QmBBB/a%20b.png?filename=a%20b.png",
		pin + "QmCCC/dir/f(1)'s!.png?filename=x&y=z",
		pin + "QmSpace/a b.png",
		pin + "QmAccent/áé ✓.png",
		pin + "QmParens/(1)/[x].png",
		pin + "QmFrag/a.png#frag",
		pin + "Qm%zz",
		pin + "QmPct/a%20b",
		pin + "QmPlus/a.png?filename=a+b",
		pin + "/QmLeadingSlash",
		pin + "/QmDouble//x",
		pin + "Qm\\back",
		pin + "QmNewline\n",
		pin,
	}
	// Pinata-like values that do not start with the exact prefix, other
	// gateways and non-IPFS values. None changes forward; none starts with
	// ipfs://, so none changes inverse either.
	mediaIrregular = []string{
		"https://GATEWAY.pinata.cloud/ipfs/QmUpper",
		"http://gateway.pinata.cloud/ipfs/QmHTTP",
		"https://gateway.pinata.cloud:443/ipfs/QmPort",
		" " + pin + "QmLeadingSpace",
		"https://gateway.pinata.cloud/ipfs",
	}
	mediaOther = []string{
		"https://arweave.net/abc123",
		"ar://abc123",
		"https://example.com/x.png",
		"https://ipfs.io/ipfs/QmOtherGateway",
		"/media/123",
		"data:image/png;base64,AAAA",
		"ipfs://QmAlreadyRef",
		"",
	}
)

func mediaDB(t *testing.T) *store.DB {
	t.Helper()
	return &store.DB{Pool: testdb.Open(t)}
}

func mustExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(sql[:min(60, len(sql))], err)
	}
}

func jsonText(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The SQL rewrite is a literal prefix swap: byte identical remainder, nothing
// else touched, in both directions.
func TestMediaRefRewriteIsLiteralPrefixSwap(t *testing.T) {
	pool := mediaDB(t).Pool
	ctx := context.Background()
	forward, inverse := mediaRewrite("$2::text", false), mediaRewrite("$2::text", true)
	for _, v := range append(append(append([]string{}, mediaRegular...), mediaIrregular...), mediaOther...) {
		var out, back string
		if err := pool.QueryRow(ctx, `SELECT `+forward, mediaForwardRegex, v).Scan(&out); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT `+inverse, mediaInverseRegex, v).Scan(&back); err != nil {
			t.Fatal(err)
		}
		if rest, ok := strings.CutPrefix(v, pin); ok {
			if out != "ipfs://"+rest {
				t.Fatalf("forward %q -> %q", v, out)
			}
			if back != v {
				t.Fatalf("inverse changed a gateway value %q -> %q", v, back)
			}
			var restored string
			if err := pool.QueryRow(ctx, `SELECT `+inverse, mediaInverseRegex, out).Scan(&restored); err != nil || restored != v {
				t.Fatalf("round trip %q -> %q -> %q %v", v, out, restored, err)
			}
			continue
		}
		if out != v {
			t.Fatalf("forward changed a non-gateway value %q -> %q", v, out)
		}
		if rest, ok := strings.CutPrefix(v, "ipfs://"); ok {
			if back != pin+rest {
				t.Fatalf("inverse %q -> %q", v, back)
			}
		} else if back != v {
			t.Fatalf("inverse changed a non-ipfs value %q -> %q", v, back)
		}
	}
}

func TestMediaRefArguments(t *testing.T) {
	o, err := parseMediaRefArguments(nil)
	if err != nil || o.Apply || o.Inverse || o.BatchSize != 1000 || o.Sleep != 200*time.Millisecond {
		t.Fatal("defaults must be a dry run", o, err)
	}
	if o.ScanRows != 5000 {
		t.Fatal("default scan window", o.ScanRows)
	}
	o, err = parseMediaRefArguments([]string{"--apply", "--inverse", "--batch-size", "50", "--scan-rows", "200", "--sleep", "0s"})
	if err != nil || !o.Apply || !o.Inverse || o.BatchSize != 50 || o.ScanRows != 200 || o.Sleep != 0 {
		t.Fatal(o, err)
	}
	for _, bad := range [][]string{{"--apply", "--dry-run"}, {"--batch-size", "0"}, {"--batch-size", "5001"}, {"--scan-rows", "0"}, {"--scan-rows", "50001"}, {"--sleep", "-1s"}, {"--sleep", "2m"}, {"extra"}, {"--unknown"}} {
		if _, err := parseMediaRefArguments(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// mediaRows describes every row the fixture inserts. Row i of each table

// mediaShapes is the value of row i in every table. The already-converted
// ipfs:// value is only included when the test does not invert, because the
// inverse deliberately converts every ipfs:// value on the targeted fields.
func mediaShapes(withRef bool) []string {
	shapes := append(append([]string{}, mediaRegular...), mediaIrregular...)
	for _, v := range mediaOther {
		if withRef || v != "ipfs://QmAlreadyRef" {
			shapes = append(shapes, v)
		}
	}
	return shapes
}

func mediaPolicy(i int) string { return fmt.Sprintf("%056x", i+1) }

func mediaInsert(t *testing.T, pool *pgxpool.Pool, shapes []string) {
	t.Helper()
	meta := map[string]any{"721": map[string]any{"p": map[string]any{"n": map[string]any{"image": mediaRegular[0], "files": []any{map[string]any{"src": mediaRegular[1]}}}}}}
	for i, v := range shapes {
		policy := mediaPolicy(i)
		unit := policy + fmt.Sprintf("%04x", i)
		id := fmt.Sprintf("rt-%02d", i)
		files := []any{map[string]any{"src": v, "mediaType": "image/png"}, map[string]any{"src": mediaRegular[(i+2)%len(mediaRegular)]}, map[string]any{"mediaType": "none"}, "stringelement", 5, map[string]any{"src": 7}, map[string]any{"src": mediaOther[0]}}
		mustExec(t, pool, `INSERT INTO catalogue.assets(chain,unit,policy_id,image,body) VALUES('cardano',$1,$2,$3,$4::jsonb)`, unit, policy, v,
			jsonText(t, map[string]any{"image": v, "files": files, "metadata": meta, "other": mediaRegular[2], "name": "n" + id}))
		order := map[string]any{"orderId": "o-" + id, "offered": []any{map[string]any{"unit": unit, "quantity": "1"}}}
		mustExec(t, pool, `INSERT INTO catalogue.offers(chain,id,policy_id,unit,kind,amount_lovelace,body) VALUES('cardano',$1,$2,$3,'asset','5000000',$4::jsonb)`, id, policy, unit,
			jsonText(t, map[string]any{"image": v, "files": files, "metadata": meta, "marketOrder": map[string]any{"orderId": "of-" + id, "offered": []any{map[string]any{"unit": unit, "quantity": "1"}}}}))
		mustExec(t, pool, `INSERT INTO catalogue.listings(chain,id,collection_policy_id,unit,price_num,body) VALUES('cardano',$1,$2,$3,5000000,$4::jsonb)`, id, policy, unit,
			jsonText(t, map[string]any{"image": v, "files": files, "metadata": meta, "marketOrder": order}))
		member := []any{map[string]any{"unit": unit, "quantity": "1"}}
		mustExec(t, pool, `INSERT INTO catalogue.sales(chain,id,collection_policy_id,unit,price_lovelace,body) VALUES('cardano',$1,$2,$3,'5000000',$4::jsonb)`, id, policy, unit,
			jsonText(t, map[string]any{"image": v, "metadata": meta, "members": member}))
		mustExec(t, pool, `INSERT INTO catalogue.activity(chain,id,policy_id,unit,kind,body) VALUES('cardano',$1,$2,$3,'sale',$4::jsonb)`, id, policy, unit,
			jsonText(t, map[string]any{"image": v, "metadata": meta, "members": member}))
		banner := mediaRegular[i%len(mediaRegular)]
		mustExec(t, pool, `INSERT INTO catalogue.collections(chain,policy_id,logo,banner,body) VALUES('cardano',$1,$2,$3,$4::jsonb)`, policy, v, banner,
			jsonText(t, map[string]any{"logo": v, "banner": banner, "latestMintImage": v, "metadata": meta, "socials": map[string]any{"x": mediaRegular[0]}}))
	}
}

func mediaRegularValue(v string) bool {
	return strings.HasPrefix(v, mediaGatewayPrefix)
}

func mediaWant(v string) string {
	if mediaRegularValue(v) {
		return mediaRefPrefix + strings.TrimPrefix(v, mediaGatewayPrefix)
	}
	return v
}

// verifyConverted asserts, field by field, that every targeted regular value
// is the literal prefix swap of what was stored, that irregular and foreign values
// are untouched, and that untargeted keys keep their stored value.
func verifyConverted(t *testing.T, pool *pgxpool.Pool, shapes []string) {
	t.Helper()
	ctx := context.Background()
	for i, v := range shapes {
		want := mediaWant(v)
		wantSecond := mediaWant(mediaRegular[(i+2)%len(mediaRegular)])
		for _, c := range []struct{ table, key, id string }{
			{"catalogue.assets", "unit", fmt.Sprintf("%s%04x", mediaPolicy(i), i)},
			{"catalogue.listings", "id", fmt.Sprintf("rt-%02d", i)},
			{"catalogue.offers", "id", fmt.Sprintf("rt-%02d", i)},
		} {
			var img, f0, f1, f6, f3, f2, metaImg, metaFile string
			err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT body->>'image',body->'files'->0->>'src',body->'files'->1->>'src',body->'files'->6->>'src',body->'files'->>3,COALESCE(body->'files'->2->>'src','-'),body#>>'{metadata,721,p,n,image}',body#>>'{metadata,721,p,n,files,0,src}' FROM %s WHERE %s=$1`, c.table, c.key), c.id).Scan(&img, &f0, &f1, &f6, &f3, &f2, &metaImg, &metaFile)
			if err != nil {
				t.Fatal(err)
			}
			if img != want || f0 != want || f1 != wantSecond || f6 != mediaOther[0] || f3 != "stringelement" || f2 != "-" || metaImg != mediaRegular[0] || metaFile != mediaRegular[1] {
				t.Fatalf("%s row %d: %q %q %q %q %q %q %q %q", c.table, i, img, f0, f1, f6, f3, f2, metaImg, metaFile)
			}
		}
		var col, other string
		if err := pool.QueryRow(ctx, `SELECT image,body->>'other' FROM catalogue.assets WHERE unit=$1`, fmt.Sprintf("%s%04x", mediaPolicy(i), i)).Scan(&col, &other); err != nil || col != want || other != mediaRegular[2] {
			t.Fatalf("asset column row %d: %q %q %v", i, col, other, err)
		}
		for _, table := range []string{"catalogue.sales", "catalogue.activity"} {
			var img, metaImg string
			if err := pool.QueryRow(ctx, `SELECT body->>'image',body#>>'{metadata,721,p,n,image}' FROM `+table+` WHERE id=$1`, fmt.Sprintf("rt-%02d", i)).Scan(&img, &metaImg); err != nil || img != want || metaImg != mediaRegular[0] {
				t.Fatalf("%s row %d: %q %q %v", table, i, img, metaImg, err)
			}
		}
		var logo, banner, mint, social, metaImg, bodyLogo, bodyBanner string
		if err := pool.QueryRow(ctx, `SELECT logo,banner,body->>'latestMintImage',body#>>'{socials,x}',body#>>'{metadata,721,p,n,image}',body->>'logo',body->>'banner' FROM catalogue.collections WHERE policy_id=$1`, mediaPolicy(i)).Scan(&logo, &banner, &mint, &social, &metaImg, &bodyLogo, &bodyBanner); err != nil {
			t.Fatal(err)
		}
		bannerWant := mediaWant(mediaRegular[i%len(mediaRegular)])
		if logo != want || mint != want || bodyLogo != want || banner != bannerWant || bodyBanner != bannerWant || social != mediaRegular[0] || metaImg != mediaRegular[0] {
			t.Fatalf("collection row %d: %q %q %q %q %q", i, logo, banner, mint, social, metaImg)
		}
	}
}

var mediaProjections = []string{"catalogue.market_order_members", "catalogue.sale_members", "catalogue.activity_members", "catalogue.market_volume_totals"}

func TestMediaRefBackfillConvertsEveryFieldAndOnlyThose(t *testing.T) {
	db := mediaDB(t)
	pool := db.Pool
	mediaReset(t, pool)
	shapes := mediaShapes(true)
	mediaInsert(t, pool, shapes)
	before := mediaSnapshot(t, pool)

	// Dry run is the default and changes nothing.
	dry := mediaApply(t, db, "--sleep", "0s")
	if dry["apply"] != false || dry["changedRows"] != nil {
		t.Fatal("default must be a dry run", dry)
	}
	// Assets, listings and collections always carry a second regular value (a
	// file source or the banner); sales and activity only the row's own value.
	expected := func(table string) int64 {
		if table == "catalogue.sales" || table == "catalogue.activity" {
			return int64(len(mediaRegular))
		}
		return int64(len(shapes))
	}
	for table, n := range eligibleRows(dry, "before") {
		if n != expected(table) {
			t.Fatalf("%s eligible rows %d, want %d", table, n, expected(table))
		}
	}
	if fmt.Sprint(before) != fmt.Sprint(mediaSnapshot(t, pool)) {
		t.Fatal("dry run changed data")
	}
	if fence, err := maintenance.ReadFence(context.Background(), pool); err != nil || fence.Kind != "" {
		t.Fatal("dry run must not claim the fence", fence, err)
	}

	// Apply across several batches.
	applied := mediaApply(t, db, "--apply", "--batch-size", "2", "--sleep", "0s")
	if applied["batches"].(int) <= len(mediaTables) {
		t.Fatal("expected more than one batch per table", applied["batches"])
	}
	for table, n := range applied["changedRows"].(store.Document) {
		if n.(int64) != expected(table) {
			t.Fatalf("%s changed %v rows", table, n)
		}
	}
	for table, n := range eligibleRows(applied, "after") {
		if n != 0 {
			t.Fatalf("%s still eligible: %d", table, n)
		}
	}
	if fence, err := maintenance.ReadFence(context.Background(), pool); err != nil || fence.Kind != "" {
		t.Fatal("fence must be released after a successful run", fence, err)
	}
	verifyConverted(t, pool, shapes)
	after := mediaSnapshot(t, pool)
	for _, table := range mediaProjections {
		if before[table] != after[table] {
			t.Fatalf("%s changed", table)
		}
	}

	// Idempotent: a second run changes zero rows.
	second := mediaApply(t, db, "--apply", "--batch-size", "2", "--sleep", "0s")
	if changedTotal(second) != 0 || fmt.Sprint(after) != fmt.Sprint(mediaSnapshot(t, pool)) {
		t.Fatal("second run changed rows", second["changedRows"])
	}
	// Irregular gateway values and untargeted keys remain visible to the
	// whole-body cross-check.
	for table, c := range second["after"].(store.Document) {
		if c.(store.Document)["bodyGatewayOutsideMetadata"].(int64) == 0 {
			t.Fatalf("%s: irregular or untargeted gateway values must stay counted", table)
		}
		if _, ok := c.(store.Document)["gatewayBodyKeys"].(store.Document)["metadata"]; ok {
			t.Fatalf("%s: metadata must never be listed", table)
		}
	}
	// The untargeted key is named in the output.
	if keys := second["after"].(store.Document)["catalogue.assets"].(store.Document)["gatewayBodyKeys"].(store.Document); keys["other"] != int64(len(shapes)) {
		t.Fatal("untargeted key not listed by name", keys)
	}
}

func TestMediaRefBackfillInverseRoundTripIsByteIdentical(t *testing.T) {
	db := mediaDB(t)
	pool := db.Pool
	mediaReset(t, pool)
	mediaInsert(t, pool, mediaShapes(false))
	original := mediaSnapshot(t, pool)

	forward := mediaApply(t, db, "--apply", "--batch-size", "3", "--sleep", "0s")
	converted := mediaSnapshot(t, pool)
	if fmt.Sprint(original) == fmt.Sprint(converted) {
		t.Fatal("forward changed nothing")
	}
	inverse := mediaApply(t, db, "--apply", "--inverse", "--batch-size", "3", "--sleep", "0s")
	if changedTotal(inverse) != changedTotal(forward) {
		t.Fatal("inverse changed a different row count", inverse["changedRows"], forward["changedRows"])
	}
	got := mediaSnapshot(t, pool)
	for k := range got {
		if got[k] != original[k] {
			t.Errorf("inverse did not restore %s byte for byte", k)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	// Forward again reproduces the converted state, and each direction is idempotent.
	mediaApply(t, db, "--apply", "--sleep", "0s")
	if fmt.Sprint(mediaSnapshot(t, pool)) != fmt.Sprint(converted) {
		t.Fatal("forward after inverse differs")
	}
	mediaApply(t, db, "--apply", "--inverse", "--sleep", "0s")
	if changedTotal(mediaApply(t, db, "--apply", "--inverse", "--sleep", "0s")) != 0 {
		t.Fatal("inverse not idempotent")
	}
}

func mediaSnapshot(t *testing.T, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range []string{"catalogue.assets", "catalogue.listings", "catalogue.offers", "catalogue.sales", "catalogue.activity", "catalogue.collections", "catalogue.market_order_members", "catalogue.sale_members", "catalogue.activity_members", "catalogue.market_volume_totals"} {
		var text string
		if err := pool.QueryRow(context.Background(), `SELECT COALESCE(string_agg(to_jsonb(t)::text,E'\n' ORDER BY to_jsonb(t)::text),'') FROM `+table+` t`).Scan(&text); err != nil {
			t.Fatal(table, err)
		}
		out[table] = text
	}
	return out
}

func mediaReset(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, table := range []string{"catalogue.assets", "catalogue.listings", "catalogue.offers", "catalogue.sales", "catalogue.activity", "catalogue.collections"} {
		mustExec(t, pool, `TRUNCATE `+table)
	}
	mustExec(t, pool, `TRUNCATE catalogue.market_volume_totals`)
}

func mediaApply(t *testing.T, db *store.DB, args ...string) store.Document {
	t.Helper()
	value, err := mediaRefOperator(context.Background(), db, args)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func changedTotal(v store.Document) int64 {
	var total int64
	for _, n := range v["changedRows"].(store.Document) {
		total += n.(int64)
	}
	return total
}

func eligibleRows(v store.Document, phase string) map[string]int64 {
	out := map[string]int64{}
	for table, c := range v[phase].(store.Document) {
		out[table] = c.(store.Document)["eligibleRows"].(int64)
	}
	return out
}

func TestMediaRefBackfillRequiresFenceAndWaitsOutArchiveWindow(t *testing.T) {
	db := mediaDB(t)
	pool := db.Pool
	ctx := context.Background()
	mediaReset(t, pool)
	mediaInsert(t, pool, mediaShapes(false))
	before := mediaSnapshot(t, pool)

	// Apply without a repair operation in the context is refused.
	if _, err := runMediaRefBackfill(ctx, pool, mediaRefOptions{Apply: true, BatchSize: 10}, nil); err == nil {
		t.Fatal("apply ran without a fence")
	}
	// A dry-run fence (no owner) cannot be forged by an empty owner and token 0.
	op, err := maintenance.BeginOperation(ctx, pool, "repair", "media-ref-test")
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			op.Release(context.Background())
		}
	}()
	stale := maintenance.WithOperation(ctx, &maintenance.Operation{Pool: pool, Fence: maintenance.Fence{Kind: "repair", Owner: op.Fence.Owner, Token: op.Fence.Token + 1}})
	if _, err := runMediaRefBackfill(stale, pool, mediaRefOptions{Apply: true, BatchSize: 10}, nil); err == nil {
		t.Fatal("stale token accepted")
	}
	if fmt.Sprint(before) != fmt.Sprint(mediaSnapshot(t, pool)) {
		t.Fatal("refused runs changed data")
	}

	// An archive window holds evidence_archive_guard exclusively; the row guard
	// on listings waits for it, so the batch times out instead of hanging, and
	// the rerun after the window closes completes the job.
	oldTimeout, oldAttempts := mediaLockTimeout, mediaMaxAttempts
	mediaLockTimeout, mediaMaxAttempts = "150ms", 1
	defer func() { mediaLockTimeout, mediaMaxAttempts = oldTimeout, oldAttempts }()
	window, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := window.Exec(ctx, `SELECT id FROM operations.evidence_archive_guard WHERE id=1 FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	work := maintenance.WithOperation(ctx, op)
	start := time.Now()
	if _, err := runMediaRefBackfill(work, pool, mediaRefOptions{Apply: true, BatchSize: 10}, nil); err == nil {
		t.Fatal("batch passed an exclusive archive window")
	} else if !strings.Contains(err.Error(), "catalogue.listings") {
		t.Fatal("expected the listings guard to block", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("lock wait was not bounded")
	}
	if err := window.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	mediaLockTimeout, mediaMaxAttempts = oldTimeout, oldAttempts
	// Tables before listings were already committed in their own batches;
	// the rerun converges and a further pass is a no-op.
	value, err := runMediaRefBackfill(work, pool, mediaRefOptions{Apply: true, BatchSize: 10}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for table, n := range eligibleRows(value, "after") {
		if n != 0 {
			t.Fatal(table, "still eligible", n)
		}
	}
	if err := op.Release(ctx); err != nil {
		t.Fatal(err)
	}
	released = true
	again, err := mediaRefOperator(ctx, db, []string{"--apply", "--sleep", "0s"})
	if err != nil || changedTotal(again) != 0 {
		t.Fatal("rerun was not a no-op", err)
	}
	cur := mediaSnapshot(t, pool)
	for _, table := range []string{"catalogue.market_order_members", "catalogue.sale_members", "catalogue.activity_members", "catalogue.market_volume_totals"} {
		if before[table] != cur[table] {
			t.Fatalf("%s changed", table)
		}
	}
}

// Real owner admission needs a Render-private hostname, private DNS and a
// TLS-enabled PostgreSQL (store.databasePoolConfig), which a disposable
// loopback database cannot provide. This drives the real runOperator dispatch up
// to that admission boundary instead: arguments are validated before any
// connection, a live market is refused, and valid arguments reach owner admission
// (which then refuses this non-operator configuration).
func TestMediaRefBackfillOperatorDispatchValidatesBeforeAdmission(t *testing.T) {
	ctx := context.Background()
	c := config.Config{DatabaseURL: "postgresql://leak-canary@localhost/unused"}
	for _, args := range [][]string{
		{"media-ref-backfill", "--apply", "--dry-run"},
		{"media-ref-backfill", "--batch-size", "0"},
		{"media-ref-backfill", "stray"},
	} {
		if err := runOperator(ctx, c, args); err == nil || strings.Contains(err.Error(), "Render") || strings.Contains(err.Error(), "leak-canary") || !strings.Contains(err.Error(), "media-ref-backfill") {
			t.Fatal("bad arguments must fail before admission", args, err)
		}
	}
	live := c
	live.Activation.MarketIsLive = true
	if err := runOperator(ctx, live, []string{"media-ref-backfill"}); err == nil || !strings.Contains(err.Error(), "trading disabled") {
		t.Fatal("live market accepted", err)
	}
	t.Setenv("DATABASE_OWNER_URL_FILE", "/nonexistent")
	if err := runOperator(ctx, c, []string{"media-ref-backfill"}); err == nil || !strings.Contains(err.Error(), "reserved for the fixed upgrade") {
		t.Fatal("owner URL file accepted", err)
	}
	t.Setenv("DATABASE_OWNER_URL_FILE", "")
	err := runOperator(ctx, c, []string{"media-ref-backfill", "--dry-run"})
	if err == nil || strings.Contains(err.Error(), "leak-canary") || !strings.Contains(err.Error(), "single-connection workload") {
		t.Fatal("valid arguments did not reach owner admission", err)
	}
}

func TestMediaRefBackfillNonObjectBodiesConvertColumnsAndLeaveBodyAlone(t *testing.T) {
	db := mediaDB(t)
	pool := db.Pool
	mediaReset(t, pool)
	p1, p2, p3 := mediaPolicy(1), mediaPolicy(2), mediaPolicy(3)
	mustExec(t, pool, `INSERT INTO catalogue.assets(chain,unit,policy_id,image,body) VALUES('cardano',$1,$2,$3,'[]'::jsonb),('cardano',$4,$2,$5,'"scalar"'::jsonb)`, p1+"00", p1, mediaRegular[0], p1+"01", mediaRegular[1])
	mustExec(t, pool, `INSERT INTO catalogue.collections(chain,policy_id,logo,banner,body) VALUES('cardano',$1,$2,$3,'[]'::jsonb)`, p2, mediaRegular[2], mediaRegular[3])
	mustExec(t, pool, `INSERT INTO catalogue.collections(chain,policy_id,logo,banner,body) VALUES('cardano',$1,'','','{"logo":"x"}'::jsonb)`, p3)
	dry := mediaApply(t, db, "--sleep", "0s")
	before := dry["before"].(store.Document)
	if before["catalogue.assets"].(store.Document)["nonObjectBodyRows"].(int64) != 2 || before["catalogue.collections"].(store.Document)["nonObjectBodyRows"].(int64) != 1 {
		t.Fatal("non-object bodies not counted", before)
	}
	mediaApply(t, db, "--apply", "--sleep", "0s")
	var logo, banner, body string
	if err := pool.QueryRow(context.Background(), `SELECT logo,banner,body::text FROM catalogue.collections WHERE policy_id=$1`, p2).Scan(&logo, &banner, &body); err != nil || logo != mediaWant(mediaRegular[2]) || banner != mediaWant(mediaRegular[3]) || body != "[]" {
		t.Fatal("collection with array body", logo, banner, body, err)
	}
	for unit, want := range map[string]string{p1 + "00": "[]", p1 + "01": `"scalar"`} {
		var image, b string
		if err := pool.QueryRow(context.Background(), `SELECT image,body::text FROM catalogue.assets WHERE unit=$1`, unit).Scan(&image, &b); err != nil || b != want || !strings.HasPrefix(image, "ipfs://") {
			t.Fatal("asset with non-object body", unit, image, b, err)
		}
	}
	if changedTotal(mediaApply(t, db, "--apply", "--sleep", "0s")) != 0 {
		t.Fatal("not idempotent with non-object bodies")
	}
}

func TestMediaRefBackfillRetriesFenceLockContention(t *testing.T) {
	if !retryableMediaError(&pgconn.PgError{Code: "P0001", Message: "maintenance owner is unavailable"}) || retryableMediaError(&pgconn.PgError{Code: "P0001", Message: "maintenance owner differs"}) || retryableMediaError(errors.New("x")) {
		t.Fatal("retry classification")
	}
	db := mediaDB(t)
	pool := db.Pool
	ctx := context.Background()
	mediaReset(t, pool)
	mediaInsert(t, pool, mediaShapes(false)[:3])
	op, err := maintenance.BeginOperation(ctx, pool, "repair", "media-ref-contention")
	if err != nil {
		t.Fatal(err)
	}
	defer op.Release(context.Background())
	// Another admission holds the fence advisory lock; pg_try_advisory_xact_lock
	// fails inside operator_assert_repair until it is released.
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(ctx, `SELECT pg_advisory_xact_lock(1095191378)`); err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(1500 * time.Millisecond)
		holder.Rollback(context.Background())
		close(released)
	}()
	oldAttempts := mediaMaxAttempts
	mediaMaxAttempts = 6
	defer func() { mediaMaxAttempts = oldAttempts }()
	value, err := runMediaRefBackfill(maintenance.WithOperation(ctx, op), pool, mediaRefOptions{Apply: true, BatchSize: 10}, nil)
	<-released
	if err != nil {
		t.Fatal("contention was not retried", err)
	}
	for table, n := range eligibleRows(value, "after") {
		if n != 0 {
			t.Fatal(table, "still eligible", n)
		}
	}
}

// progressCancel cancels the run after the first committed batch is reported.
type progressCancel struct {
	cancel context.CancelFunc
	lines  int
}

func (p *progressCancel) Write(b []byte) (int, error) {
	p.lines++
	p.cancel()
	return len(b), nil
}

// #289: a sparse tail (eligible rows only near the end of a large table) must
// not make any statement scan the table. Every batch reads one window of
// scan-rows primary keys; a stopped run resumes; the final count is 0.
func TestMediaRefBackfillScansBoundedWindowsAndResumes(t *testing.T) {
	db := mediaDB(t)
	pool := db.Pool
	ctx := context.Background()
	mediaReset(t, pool)
	const rows = 20000
	// Gateway form only at rows 7, 10000 and the last five; ipfs:// elsewhere.
	mustExec(t, pool, `INSERT INTO catalogue.assets(chain,unit,policy_id,image,body)
SELECT 'cardano',u,substr(u,1,56),img,jsonb_build_object('image',img,'files',jsonb_build_array(jsonb_build_object('src',img)))
FROM (SELECT lpad(to_hex(g),64,'0') AS u, CASE WHEN g IN (7,10000) OR g>$1-5 THEN $2||'QmTail'||g ELSE 'ipfs://QmDone'||g END AS img FROM generate_series(1,$1) g) s`, rows, mediaGatewayPrefix)
	mustExec(t, pool, `ANALYZE catalogue.assets`)

	// Each statement is a primary-key range read, also as a generic plan.
	assets := mediaTables[0]
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	for i, q := range []string{assets.windowEndSQL(false), assets.windowEndSQL(true), assets.selectSQL(true, true), assets.selectSQL(false, true)} {
		var plan []string
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(context.Background())
		if _, err := tx.Exec(ctx, `SET LOCAL plan_cache_mode=force_generic_plan`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, fmt.Sprintf("PREPARE bounded%d AS ", i)+q); err != nil {
			t.Fatal(q, err)
		}
		n := 0
		for _, m := range regexp.MustCompile(`\$(\d+)`).FindAllStringSubmatch(q, -1) {
			if v, _ := strconv.Atoi(m[1]); v > n {
				n = v
			}
		}
		params := make([]string, n)
		for i := range params {
			params[i] = "NULL"
		}
		r, err := tx.Query(ctx, fmt.Sprintf("EXPLAIN EXECUTE bounded%d(", i)+strings.Join(params, ",")+")")
		if err != nil {
			t.Fatal(q, err)
		}
		for r.Next() {
			var line string
			if err := r.Scan(&line); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, line)
		}
		r.Close()
		text := strings.Join(plan, "\n")
		if strings.Contains(text, "Seq Scan") || !strings.Contains(text, "Index") {
			t.Fatalf("not a bounded index range read:\n%s\n%s", q, text)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	conn.Release()

	op, err := maintenance.BeginOperation(ctx, pool, "repair", "media-ref-windows")
	if err != nil {
		t.Fatal(err)
	}
	defer op.Release(context.Background())
	opts := mediaRefOptions{Apply: true, BatchSize: 2, ScanRows: 500}
	// Stop the run right after its first committed batch.
	stopCtx, cancel := context.WithCancel(maintenance.WithOperation(ctx, op))
	stop := &progressCancel{cancel: cancel}
	if _, err := runMediaRefBackfill(stopCtx, pool, opts, stop); !errors.Is(err, context.Canceled) {
		t.Fatal("run did not stop", err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM catalogue.assets WHERE image LIKE $1`, mediaGatewayPrefix+"%").Scan(&left); err != nil || left != 6 || stop.lines != 1 {
		t.Fatal("first batch did not commit alone", left, stop.lines, err)
	}
	// The rerun resumes (the run is idempotent) and walks every window.
	value, err := runMediaRefBackfill(maintenance.WithOperation(ctx, op), pool, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := value["changedRows"].(store.Document)["catalogue.assets"].(int64); n != 6 {
		t.Fatal("rerun changed", n)
	}
	// 20000 keys in windows of 500 plus the full-batch continuations, plus one
	// final empty window for each of the other five (empty) tables.
	if b := value["batches"].(int); b < rows/500 || b > rows/500+10 {
		t.Fatal("unexpected window count", b)
	}
	for table, n := range eligibleRows(value, "after") {
		if n != 0 {
			t.Fatal(table, "still eligible", n)
		}
	}
	var mismatch int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM catalogue.assets WHERE image<>body->>'image' OR image<>body->'files'->0->>'src' OR image NOT LIKE 'ipfs://%'`).Scan(&mismatch); err != nil || mismatch != 0 {
		t.Fatal("rows not fully converted", mismatch, err)
	}
}
