package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
)

// latestMintSingleSortCTE is latestMintCTE before #257: one scan of the policy
// ordered NFT first. The two-lookup form must name the same row.
const latestMintSingleSortCTE = `mint AS(SELECT image,unit,is_nft FROM(
 SELECT image,unit,COALESCE(` + nftSQL + `,false) AS is_nft FROM assets WHERE ` + latestMintRowSQL + `
 ORDER BY is_nft DESC,` + latestMintKeysSQL + ` LIMIT 1) latest)`

type mintRow struct {
	name            string
	quantity, image *string
	slot            *int64
	fetched         int64
}

func ptr[T any](v T) *T { return &v }

func readMint(t *testing.T, q Querier, cte, policy string) string {
	t.Helper()
	var image, unit string
	var nft bool
	err := q.QueryRow(context.Background(), `WITH `+cte+` SELECT image,unit,is_nft FROM mint`, policy).Scan(&image, &unit, &nft)
	if errors.Is(err, pgx.ErrNoRows) {
		return "none"
	}
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s %s %t", image, strings.TrimPrefix(unit, policy), nft)
}

func insertMintRows(t *testing.T, db *DB, policy string, rows []mintRow) {
	t.Helper()
	for _, r := range rows {
		if _, err := db.Pool.Exec(context.Background(), `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,image,created_at_slot,fetched_at,body)
 VALUES('cardano',$1||$2,$1,$2,$3,$4,$5,$6,'{}')`, policy, r.name, r.quantity, r.image, r.slot, r.fetched); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLatestMintLookupsMatchSingleSort(t *testing.T) {
	db := catalogDB(t)
	one, img := ptr("1"), ptr("ipfs://a")
	// The ties, NULLs and kinds that decide the row, each in its own policy;
	// want is the row both forms must name.
	cases := []struct {
		name string
		rows []mintRow
		want string
	}{
		{"equal slot, newer fetch wins", []mintRow{{"01", one, ptr("ipfs://old"), ptr(int64(5)), 1}, {"02", one, ptr("ipfs://new"), ptr(int64(5)), 2}}, "ipfs://new 02 true"},
		{"equal slot and fetch, higher name wins", []mintRow{{"0a", one, ptr("ipfs://a"), ptr(int64(5)), 1}, {"0b", one, ptr("ipfs://b"), ptr(int64(5)), 1}}, "ipfs://b 0b true"},
		{"NULL slot sorts last", []mintRow{{"01", one, ptr("ipfs://slot"), ptr(int64(1)), 1}, {"02", one, ptr("ipfs://null"), nil, 9}}, "ipfs://slot 01 true"},
		{"only NULL slots", []mintRow{{"01", one, ptr("ipfs://x"), nil, 1}, {"02", one, ptr("ipfs://y"), nil, 2}}, "ipfs://y 02 true"},
		{"empty and NULL images are skipped", []mintRow{{"01", one, ptr("ipfs://kept"), ptr(int64(1)), 1}, {"02", one, ptr(""), ptr(int64(2)), 1}, {"03", one, nil, ptr(int64(3)), 1}}, "ipfs://kept 01 true"},
		{"no image at all", []mintRow{{"01", one, ptr(""), ptr(int64(1)), 1}, {"02", one, nil, ptr(int64(2)), 1}}, "none"},
		{"NULL, 0 and 2 quantities are not NFTs", []mintRow{{"01", one, ptr("ipfs://nft"), ptr(int64(1)), 1}, {"02", nil, img, ptr(int64(2)), 1}, {"03", ptr("0"), img, ptr(int64(3)), 1}, {"04", ptr("2"), img, ptr(int64(4)), 1}}, "ipfs://nft 01 true"},
		{"only NULL quantity", []mintRow{{"01", nil, ptr("ipfs://q"), ptr(int64(1)), 1}}, "ipfs://q 01 false"},
		{"CIP-68 222 user token is an NFT", []mintRow{{"000de14001", one, ptr("ipfs://222"), ptr(int64(1)), 1}, {"000643b001", one, ptr("ipfs://ref"), ptr(int64(2)), 1}}, "ipfs://222 000de14001 true"},
		{"CIP-68 333 and 444 are not NFTs", []mintRow{{"0014df1001", one, ptr("ipfs://333"), ptr(int64(3)), 1}, {"001bc28001", one, ptr("ipfs://444"), ptr(int64(2)), 1}}, "ipfs://333 0014df1001 false"},
		{"reference tokens never supply art", []mintRow{{"000643b001", one, ptr("ipfs://ref"), ptr(int64(9)), 1}, {"000643B002", one, ptr("ipfs://REF"), ptr(int64(8)), 1}}, "none"},
		{"newest imaged row is an FT, an older one an NFT", []mintRow{{"01", one, ptr("ipfs://nft"), ptr(int64(1)), 1}, {"02", ptr("1000"), ptr("ipfs://ft"), ptr(int64(2)), 1}}, "ipfs://nft 01 true"},
		{"FT only", []mintRow{{"01", ptr("1000"), ptr("ipfs://ft1"), ptr(int64(1)), 1}, {"02", ptr("1000"), ptr("ipfs://ft2"), ptr(int64(2)), 1}}, "ipfs://ft2 02 false"},
	}
	answers := map[string]string{}
	for i, c := range cases {
		policy := fmt.Sprintf("%056x", 257_100+i)
		insertMintRows(t, db, policy, c.rows)
		old, got := readMint(t, db.Pool, latestMintSingleSortCTE, policy), readMint(t, db.Pool, latestMintCTE, policy)
		if old != c.want || got != c.want {
			t.Fatalf("%s: two lookups %q, single sort %q, want %q", c.name, got, old, c.want)
		}
		answers[policy] = old
	}
	// Then random mixes of all of them.
	random := rand.New(rand.NewPCG(257, 1))
	pick := func(values ...*string) *string { return values[random.IntN(len(values))] }
	kinds := map[string]int{}
	for p := range 300 {
		policy := fmt.Sprintf("%056x", 258_000+p)
		rows := []mintRow{}
		for i := range 1 + random.IntN(12) {
			prefix := *pick(ptr(""), ptr("000643b0"), ptr("000643B0"), ptr("000de140"), ptr("0014df10"), ptr("001bc280"))
			row := mintRow{name: fmt.Sprintf("%s%02x", prefix, i), quantity: pick(one, one, one, nil, ptr("0"), ptr("2"), ptr("1000000")),
				image: pick(ptr("ipfs://a"), ptr("ipfs://b"), ptr(""), nil, ptr("https://c")), fetched: int64(random.IntN(3))}
			if random.IntN(5) > 0 {
				row.slot = ptr(int64(random.IntN(4)))
			}
			rows = append(rows, row)
		}
		insertMintRows(t, db, policy, rows)
		want, got := readMint(t, db.Pool, latestMintSingleSortCTE, policy), readMint(t, db.Pool, latestMintCTE, policy)
		if got != want {
			t.Fatalf("policy %d: two lookups %q, single sort %q", p, got, want)
		}
		answers[policy] = want
		switch {
		case want == "none":
			kinds["none"]++
		case want[len(want)-4:] == "true":
			kinds["nft"]++
		default:
			kinds["token"]++
		}
	}
	if kinds["none"] < 10 || kinds["nft"] < 100 || kinds["token"] < 10 {
		t.Fatal("differential cases missed a branch", kinds)
	}
	// The same answers when both lookups read the index.
	ctx := context.Background()
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = baseline.InstallAssetLatestImageIndex(ctx, conn.Conn())
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan=off; SET LOCAL enable_bitmapscan=off`); err != nil {
			return err
		}
		for policy, want := range answers {
			if got := readMint(t, tx, latestMintCTE, policy); got != want {
				return fmt.Errorf("policy %s through the index: %q, single sort %q", policy, got, want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

type planNode struct {
	Type     string     `json:"Node Type"`
	Index    string     `json:"Index Name"`
	Rows     float64    `json:"Actual Rows"`
	Loops    float64    `json:"Actual Loops"`
	Removed  float64    `json:"Rows Removed by Filter"`
	Hit      int64      `json:"Shared Hit Blocks"`
	Read     int64      `json:"Shared Read Blocks"`
	Children []planNode `json:"Plans"`
}

// mintPlan runs the latest-mint lookup under EXPLAIN ANALYZE and returns its
// index scans, the rows they filtered out, and the buffers the query touched.
func mintPlan(t *testing.T, db *DB, policy string) (scans []planNode, removed float64, buffers int64) {
	t.Helper()
	var raw []byte
	if err := db.Pool.QueryRow(context.Background(), `EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) WITH `+latestMintCTE+` SELECT image,unit,is_nft FROM mint`, policy).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var plan []struct {
		Plan planNode `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &plan); err != nil || len(plan) != 1 {
		t.Fatal(err)
	}
	var walk func(n planNode)
	walk = func(n planNode) {
		// Only the outer NFT-first pick may sort, and only the two lookups' rows.
		if n.Type == "Seq Scan" || n.Type == "Bitmap Heap Scan" || n.Type == "Sort" && (len(n.Children) != 1 || n.Children[0].Rows > 2) {
			t.Fatalf("latest mint scans or sorts the policy:\n%s", raw)
		}
		if n.Type == "Index Scan" {
			if n.Index != baseline.AssetLatestImageIndex {
				t.Fatalf("latest mint read %s:\n%s", n.Index, raw)
			}
			scans = append(scans, n)
			removed += n.Removed
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(plan[0].Plan)
	return scans, removed, plan[0].Plan.Hit + plan[0].Plan.Read
}

// TestLatestMintReadsTheIndexNotThePolicy seeds a 200k-NFT policy (#257). With
// the index, a policy with an NFT costs one probe past its newer tokens, and
// the second lookup never runs. The worst case, a policy with no NFT, reads at
// most its imaged non-NFT rows in the NFT lookup, then one probe.
func TestLatestMintReadsTheIndexNotThePolicy(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 200k assets")
	}
	db := catalogDB(t)
	ctx := context.Background()
	big, ft := fmt.Sprintf("%056x", 0x257b16), fmt.Sprintf("%056x", 0x257f7)
	seedScalePolicy(t, db, big, 200000, 100000)
	// The newest rows of the big policy are tokens, so the NFT lookup must step
	// over them; and a second policy has only fungible tokens.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,image,created_at_slot,fetched_at,body)
 SELECT 'cardano',$1||h,$1,h,'1000','ipfs://ft'||i,300000+i,1,'{}'::jsonb FROM generate_series(1,50) i, LATERAL (SELECT 'f0'||lpad(to_hex(i),6,'0') h) x
 UNION ALL
 SELECT 'cardano',$2||h,$2,h,'1000','ipfs://only'||i,i,1,'{}'::jsonb FROM generate_series(1,5000) i, LATERAL (SELECT lpad(to_hex(i),8,'0') h) x`, big, ft); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `ANALYZE assets`); err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = baseline.InstallAssetLatestImageIndex(ctx, conn.Conn())
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	scans, removed, buffers := mintPlan(t, db, big)
	ran := 0
	for _, s := range scans {
		if s.Loops > 0 {
			ran++
		}
	}
	if len(scans) != 2 || ran != 1 || removed > 50 || buffers > 200 {
		t.Fatalf("mixed policy: %d scans %+v, %v rows filtered, %d buffers", len(scans), scans, removed, buffers)
	}
	if image, unit, err := db.LatestMint(ctx, big); err != nil || image != "ipfs://QmScale200000" || unit != big+"00030d40" {
		t.Fatal(image, unit, err)
	}
	scans, removed, _ = mintPlan(t, db, ft)
	if len(scans) != 2 || scans[0].Loops != 1 || scans[1].Loops != 1 || removed > 5000 {
		t.Fatalf("token-only policy: %d scans, %v rows filtered, more than its 5,000 imaged tokens", len(scans), removed)
	}
	if image, unit, err := db.LatestMint(ctx, ft); err != nil || image != "ipfs://only5000" || unit != "" {
		t.Fatal(image, unit, err)
	}
}
