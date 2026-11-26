package store

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/testsupport"
	"github.com/jackc/pgx/v5"
)

// The media refresh before #272: the statement, then a fresh read of the row
// and one lookup for each of logo and banner. Its mint row is the current rule
// (latestMintCTE); the differential covers only how the lookups are consolidated.
func refreshMediaWithSeparateLookups(ctx context.Context, tx pgx.Tx, policy string, markIncomplete bool) error {
	_, err := tx.Exec(ctx, `WITH `+latestMintCTE+`,
media AS(
 SELECT CASE WHEN media_owner_set OR logo LIKE '%/media/%' OR banner LIKE '%/media/%' THEN logo ELSE COALESCE((SELECT image FROM mint),logo) END AS logo,
 CASE WHEN media_owner_set OR logo LIKE '%/media/%' OR banner LIKE '%/media/%' THEN banner ELSE COALESCE((SELECT image FROM mint),banner) END AS banner
 FROM collections WHERE chain='cardano' AND policy_id=$1
)
UPDATE collections SET assets_complete=CASE WHEN $2::boolean THEN false ELSE assets_complete END,logo=media.logo,banner=media.banner,
 body=(body-'latestMintUnit')||CASE WHEN $2::boolean THEN '{"assetsComplete":false}'::jsonb ELSE '{}'::jsonb END||jsonb_build_object('logo',media.logo,'banner',media.banner,'latestMintImage',COALESCE((SELECT image FROM mint),''))
 ||CASE WHEN COALESCE((SELECT is_nft FROM mint),false) THEN jsonb_build_object('latestMintUnit',(SELECT unit FROM mint)) ELSE '{}'::jsonb END
FROM media WHERE chain='cardano' AND policy_id=$1`, policy, markIncomplete)
	if err != nil {
		return err
	}
	var logo, banner string
	err = tx.QueryRow(ctx, `SELECT COALESCE(logo,''),COALESCE(banner,'') FROM collections WHERE chain='cardano' AND policy_id=$1`, policy).Scan(&logo, &banner)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	patch := Document{"mediaUnitsFor": logo + "\n" + banner}
	for key, value := range map[string]string{"logoUnit": logo, "bannerUnit": banner} {
		unit, err := collectionMediaUnit(ctx, tx, policy, value)
		if err != nil {
			return err
		}
		if unit != "" {
			patch[key] = unit
		}
	}
	_, err = tx.Exec(ctx, `UPDATE collections SET body=(body-ARRAY['logoUnit','bannerUnit'])||$2::jsonb WHERE chain='cardano' AND policy_id=$1 AND jsonb_typeof(body)='object'`, policy, JSON(patch))
	return err
}

func TestCollectionMediaRefreshMatchesSeparateLookups(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	random := rand.New(rand.NewPCG(460, 2))
	pick := func(values ...string) string { return values[random.IntN(len(values))] }
	media := []string{"", "ipfs://a", "ipfs://b/c%20d.png", pinataIPFSPrefix + "a", pinataIPFSPrefix + "b/c%20d.png", "ipfs://", pinataIPFSPrefix, "https://example.com/a", "/media/upload", "ipfs://x/media/y"}

	outer, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Rollback(ctx)
	matched, failed := 0, 0
	for i := range 1500 {
		policy := fmt.Sprintf("%056x", i+1)
		missing := random.IntN(20) == 0
		if !missing {
			body := []string{`{}`, `{}`, `{}`, `{}`, `{}`, `{"logoUnit":"stale","bannerUnit":"stale","latestMintUnit":"stale"}`, `[]`, `"scalar"`, `null`}[random.IntN(9)]
			if _, err = outer.Exec(ctx, `INSERT INTO collections(chain,policy_id,logo,banner,media_owner_set,assets_complete,body) VALUES('cardano',$1,$2,$3,$4,true,$5::jsonb)`, policy, pick(media...), pick(media...), random.IntN(4) == 0, body); err != nil {
				t.Fatal(err)
			}
		}
		for n := range random.IntN(6) {
			name := pick("000643b0", "000643B0", "000de140", "000DE140", "0014df10", "001bc280", "") + fmt.Sprintf("%04x", n)
			var quantity, image, slot any = pick("1", "1", "1", "2", "0"), pick(media...), int64(random.IntN(4))
			if random.IntN(15) == 0 {
				quantity = nil
			}
			if random.IntN(15) == 0 {
				image = nil
			}
			if random.IntN(15) == 0 {
				slot = nil
			}
			if _, err = outer.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,fetched_at,created_at_slot,image,body) VALUES('cardano',$1,$2,$3,$4,$5,$6,$7,'{}')`, policy+name, policy, name, quantity, random.IntN(2), slot, image); err != nil {
				t.Fatal(err)
			}
		}
		mark := random.IntN(2) == 0
		var rows, failures [2]string
		for j, run := range []func(context.Context, pgx.Tx, string, bool) error{refreshMediaWithSeparateLookups, RefreshLockedCollectionMedia} {
			sp, err := outer.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if runErr := run(ctx, sp, policy, mark); runErr != nil {
				failures[j] = runErr.Error()
			} else if err = sp.QueryRow(ctx, `SELECT COALESCE((SELECT to_jsonb(c)::text FROM collections c WHERE chain='cardano' AND policy_id=$1),'')`, policy).Scan(&rows[j]); err != nil {
				t.Fatal(err)
			}
			if err = sp.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if rows[0] != rows[1] || failures[0] != failures[1] {
			t.Fatalf("case %d differs:\nold %s %s\nnew %s %s", i, rows[0], failures[0], rows[1], failures[1])
		}
		if strings.Contains(rows[0], `"logoUnit": "0`) {
			matched++
		}
		if failures[0] != "" {
			failed++
		}
	}
	if matched < 50 || failed < 20 {
		t.Fatal("differential cases missed a branch", matched, failed)
	}
}

type mediaStatementTx struct {
	pgx.Tx
	lookups int
	refresh string
}

func (tx *mediaStatementTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if strings.Contains(sql, "image=ANY(") {
		tx.lookups++
	}
	if strings.HasPrefix(sql, "WITH mint AS") {
		tx.refresh = sql
	}
	return tx.Tx.QueryRow(ctx, sql, args...)
}

func TestCollectionMediaRefreshScansPolicyOncePerAnswer(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	policy := strings.Repeat("9", 56)
	catalogAsset(t, db, policy, "000de14001", "1", "Old", "ipfs://old", 10)
	catalogAsset(t, db, policy, "000de14002", "1", "Other", "ipfs://other", 20)
	catalogAsset(t, db, policy, "000de14003", "1", "New", "ipfs://new", 30)
	refresh(t, db, policy)
	for _, test := range []struct {
		name, logo, banner string
		owner              bool
		lookups            int
	}{
		{"derived", "ipfs://old", "ipfs://old", false, 0},
		{"owner twin of mint", pinataIPFSPrefix + "new", "ipfs://new", true, 0},
		{"same older artwork", "ipfs://old", "ipfs://old", true, 1},
		{"two older artworks", "ipfs://old", "ipfs://other", true, 2},
		{"one derivable", "ipfs://new", "ipfs://old", true, 1},
		{"not ipfs", "https://example.com/a", "", true, 0},
	} {
		setCollectionMedia(t, db, policy, test.logo, test.banner, test.owner)
		counted := &mediaStatementTx{}
		if err := db.WithTx(ctx, func(tx pgx.Tx) error {
			counted.Tx = tx
			return RefreshLockedCollectionMedia(ctx, counted, policy, true)
		}); err != nil {
			t.Fatal(err)
		}
		if counted.lookups != test.lookups {
			t.Fatalf("%s: %d media lookups, want %d", test.name, counted.lookups, test.lookups)
		}
		func() {
			conn, err := db.Pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Release()
			// RETURNING must reuse the chosen row rather than scan again: the only
			// assets scans are latestMintCTE's two lookups (#257).
			if _, scans := testsupport.PlanVisits(t, conn.Conn(), "assets", "force_generic_plan", counted.refresh, policy, true); scans != 2 {
				t.Fatalf("%s: refresh statement scans assets %d times", test.name, scans)
			}
			// pgx would expect values for the placeholders; GENERIC_PLAN needs none.
			results, err := conn.Conn().PgConn().Exec(ctx, "EXPLAIN (VERBOSE, GENERIC_PLAN, COSTS OFF) "+counted.refresh).ReadAll()
			if err != nil || len(results) != 1 {
				t.Fatal("no plan", err)
			}
			// The lookups return the chosen row's unit and image, never a second
			// lookup by image.
			scanning, checked := false, false
			for _, row := range results[0].Rows {
				line := string(row[0])
				if strings.Contains(line, "->") {
					scanning = strings.Contains(line, " on catalogue.assets")
				}
				if scanning && strings.HasPrefix(strings.TrimSpace(line), "Output:") {
					checked = true
				}
			}
			if !checked {
				t.Fatalf("%s: no assets scan in the plan", test.name)
			}
		}()
	}
}
