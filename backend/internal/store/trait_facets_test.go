package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The reference is the query the desk ran per request before the table existed,
// verbatim, over the same browseAssetRows.
const previousDeskFacetsSQL = browseAssetRows + `SELECT DISTINCT jsonb_build_object('trait',t->>'trait','value',t->>'value') AS body
		 FROM rows CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(body->'traits')='array' THEN body->'traits' ELSE '[]'::jsonb END) t
		 WHERE t->>'trait' NOT IN ('Collection','Name','Policy') AND COALESCE(t->>'value','')<>''
		 ORDER BY body`

func previousDeskFacets(t *testing.T, db *DB, policy string) []Document {
	t.Helper()
	pairs, err := db.Documents(context.Background(), previousDeskFacetsSQL, policy)
	if err != nil {
		t.Fatal(err)
	}
	byTrait, facets := map[string]int{}, []Document{}
	for _, pair := range pairs {
		trait := String(pair, "trait")
		index, ok := byTrait[trait]
		if !ok {
			index = len(facets)
			byTrait[trait] = index
			facets = append(facets, Document{"trait": trait, "values": []string{}})
		}
		facets[index]["values"] = append(facets[index]["values"].([]string), String(pair, "value"))
	}
	for _, facet := range facets {
		sort.Strings(facet["values"].([]string))
	}
	sort.Slice(facets, func(i, j int) bool { return String(facets[i], "trait") < String(facets[j], "trait") })
	return facets
}

func facetRows(t *testing.T, db *DB, query, policy string) []string {
	t.Helper()
	rows, err := db.Pool.Query(context.Background(), query, policy)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var trait, value string
		var count int64
		err := row.Scan(&trait, &value, &count)
		return fmt.Sprintf("%q=%q#%d", trait, value, count), err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

const storedPairsForTest = `SELECT trait,value,count FROM collection_trait_facets WHERE chain='cardano' AND policy_id=$1`

// requireFacetParity compares the stored set (pairs and unit counts) and the
// desk's response with the previous per-request aggregation.
func requireFacetParity(t *testing.T, db *DB, policy string) []Document {
	t.Helper()
	want := facetRows(t, db, browseAssetRows+`SELECT t->>'trait',t->>'value',count(DISTINCT unit)
	 FROM rows CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(body->'traits')='array' THEN body->'traits' ELSE '[]'::jsonb END) t
	 WHERE t->>'trait' NOT IN ('Collection','Name','Policy') AND COALESCE(t->>'value','')<>'' GROUP BY 1,2`, policy)
	if got := facetRows(t, db, storedPairsForTest, policy); !slices.Equal(got, want) {
		t.Fatalf("stored facets differ\n got %v\nwant %v", got, want)
	}
	previous := previousDeskFacets(t, db, policy)
	page, err := db.BrowseDesk(context.Background(), policy, BrowseOptions{View: "all", Limit: 5, Traits: []Document{}})
	if err != nil || !reflect.DeepEqual(page["facets"], previous) {
		t.Fatalf("desk facets differ %v\n got %s\nwant %s", err, JSON(page["facets"]), JSON(previous))
	}
	return previous
}

func facetExec(t *testing.T, db *DB, sql string, args ...any) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// traits is raw JSON; "" leaves the key out.
func facetAsset(t *testing.T, db *DB, policy, name, quantity, traits string) {
	t.Helper()
	body := `{}`
	if traits != "" {
		body = `{"traits":` + traits + `}`
	}
	facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body) VALUES('cardano',$1::text||$2::text,$1,$2,$3,$4::jsonb)
	 ON CONFLICT(chain,unit) DO UPDATE SET quantity=EXCLUDED.quantity,body=EXCLUDED.body`, policy, name, quantity, body)
}

func facetListing(t *testing.T, db *DB, id, policy, unit, quantity, traits string) {
	t.Helper()
	body := Document{"id": id, "seller": "seller", "asset": Document{"unit": unit, "assetName": unit[56:], "quantity": quantity}}
	facetExec(t, db, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,body)
	 VALUES('cardano',$1,$2,$3,'seller',5,$4::jsonb||CASE WHEN $5='' THEN '{}'::jsonb ELSE jsonb_build_object('traits',NULLIF($5,'')::jsonb) END)
	 ON CONFLICT(chain,id) DO UPDATE SET body=EXCLUDED.body`, id, policy, unit, JSON(body), traits)
}

func TestTraitFacetsMatchPreviousDistinctOnFixtures(t *testing.T) {
	long := strings.Repeat("x", 9000) // beyond any btree key
	pair := func(value string) string { return `[{"trait":"T","value":` + value + `}]` }
	for _, c := range []struct {
		name, asset, quantity, traits string
		listings                      []string // traits of plain listings of the same unit
		listingOnly                   bool
		empty                         bool
	}{
		{name: "string", traits: pair(`"Red"`)},
		{name: "integer", traits: pair(`9007199254740993`)},
		{name: "decimal keeps its scale", traits: pair(`5.10`)},
		{name: "boolean", traits: pair(`false`)},
		{name: "array value keeps nulls", traits: pair(`[1,null,"a"]`)},
		{name: "object value loses nulls", traits: pair(`{"a":null,"b":1}`)},
		{name: "null value", traits: pair(`null`), empty: true},
		{name: "empty value", traits: pair(`""`), empty: true},
		{name: "space value", traits: pair(`" "`)},
		{name: "long value", traits: pair(`"` + long + `"`)},
		{name: "long trait", traits: `[{"trait":"` + long + `","value":"v"}]`},
		{name: "empty trait", traits: `[{"trait":"","value":"v"}]`},
		{name: "numeric trait", traits: `[{"trait":7,"value":"v"}]`},
		{name: "reserved traits", traits: `[{"trait":"Collection","value":"a"},{"trait":"Name","value":"b"},{"trait":"Policy","value":"c"}]`, empty: true},
		{name: "missing trait", traits: `[{"value":"v"},{"trait":null,"value":"v"}]`, empty: true},
		{name: "non-object members", traits: `["x",1,null,[1]]`, empty: true},
		{name: "repeated in one asset", traits: `[{"trait":"T","value":"a"},{"trait":"T","value":"a"}]`},
		{name: "many values", traits: `[{"trait":"T","value":"b"},{"trait":"T","value":"B"},{"trait":"T","value":"é"},{"trait":"t","value":"a"}]`},
		{name: "object traits", traits: `{"T":"v"}`, empty: true},
		{name: "string traits hide the listing", traits: `"T"`, listings: []string{pair(`"stale"`)}, empty: true},
		{name: "empty traits hide the listing", traits: `[]`, listings: []string{pair(`"stale"`)}, empty: true},
		{name: "asset beats listing", traits: pair(`"current"`), listings: []string{pair(`"stale"`), pair(`"older"`)}},
		{name: "absent uses every listing", listings: []string{pair(`"a"`), pair(`"b"`), pair(`"a"`)}},
		{name: "null uses listing", traits: `null`, listings: []string{pair(`{"a":null}`)}},
		{name: "absent with non-array listing", listings: []string{`{"T":"v"}`, `null`, ""}, empty: true},
		{name: "listing only", listingOnly: true, listings: []string{pair(`{"a":null}`), pair(`"b"`)}},
		{name: "listing only coin", quantity: "2", listingOnly: true, listings: []string{pair(`"v"`)}, empty: true},
		{name: "coin", quantity: "2", traits: pair(`"v"`), empty: true},
		{name: "reference token", asset: "000643B001", traits: pair(`"v"`), empty: true},
		{name: "fungible token", asset: "0014df1001", traits: pair(`"v"`), empty: true},
		{name: "rich fungible token", asset: "001bc28001", traits: pair(`"v"`), empty: true},
		{name: "user token", asset: "000de14001", traits: pair(`"v"`)},
		{name: "empty collection", asset: "-", empty: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, p := catalogDB(t), strings.Repeat("a", 56)
			name, quantity := c.asset, c.quantity
			if name == "" {
				name = "01"
			}
			if quantity == "" {
				quantity = "1"
			}
			if err := EnsureCollection(context.Background(), db.Pool, p); err != nil {
				t.Fatal(err)
			}
			if !c.listingOnly && name != "-" {
				facetAsset(t, db, p, name, quantity, c.traits)
			}
			for i, traits := range c.listings {
				facetListing(t, db, fmt.Sprint("l", i), p, p+name, quantity, traits)
			}
			refresh(t, db, p)
			if got := requireFacetParity(t, db, p); (len(got) == 0) != c.empty {
				t.Fatalf("fixture did not exercise its case: %s", JSON(got))
			}
		})
	}
}

func TestTraitFacetsIgnoreMarketOrderProjections(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p, q := strings.Repeat("a", 56), strings.Repeat("b", 56)
	order := marketMembersFixture()
	order["traits"] = []Document{{"trait": "T", "value": "order body"}}
	if err := UpsertListing(ctx, db.Pool, order, "members"); err != nil {
		t.Fatal(err)
	}
	facetAsset(t, db, p, "01", "1", "")
	facetAsset(t, db, q, "01", "1", `[{"trait":"T","value":"asset"}]`)
	refresh(t, db, p)
	refresh(t, db, q)
	if got := requireFacetParity(t, db, p); len(got) != 0 {
		t.Fatal("order body became a facet", got)
	}
	if got := requireFacetParity(t, db, q); len(got) != 1 {
		t.Fatal("member's own traits lost", got)
	}
}

// Random histories of additions, changes, removals and burns: after each
// refresh the incrementally written set equals the previous aggregation.
func TestTraitFacetsMatchPreviousDistinctRandomized(t *testing.T) {
	db := catalogDB(t)
	p, other := strings.Repeat("a", 56), strings.Repeat("b", 56)
	rng := rand.New(rand.NewSource(445))
	values := []string{`"a"`, `"b"`, `"B"`, `""`, `1`, `1.0`, `true`, `null`, `{"x":null,"y":2}`, `[null]`}
	names := []string{"T", "t", "U", "Name", ""}
	traits := func() string {
		switch rng.Intn(9) {
		case 0:
			return ""
		case 1:
			return "null"
		case 2:
			return `{}`
		case 3:
			return `[]`
		}
		items := make([]string, 1+rng.Intn(4))
		for i := range items {
			items[i] = fmt.Sprintf(`{"trait":%q,"value":%s}`, names[rng.Intn(len(names))], values[rng.Intn(len(values))])
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	facetAsset(t, db, other, "01", "1", `[{"trait":"Other","value":"kept"}]`)
	refresh(t, db, other)
	nonEmpty := 0
	for round := 0; round < 150; round++ {
		for n := 1 + rng.Intn(6); n > 0; n-- {
			name := fmt.Sprintf("%02x", rng.Intn(14))
			id := fmt.Sprint("l", rng.Intn(16))
			switch rng.Intn(8) {
			case 0:
				facetExec(t, db, `DELETE FROM assets WHERE unit=$1`, p+name)
			case 1:
				facetExec(t, db, `DELETE FROM listings WHERE id=$1`, id)
			case 2, 3:
				facetExec(t, db, `DELETE FROM listings WHERE id=$1`, id)
				facetListing(t, db, id, p, p+name, []string{"1", "1", "2"}[rng.Intn(3)], traits())
			default:
				facetAsset(t, db, p, name, []string{"1", "1", "1", "2"}[rng.Intn(4)], traits())
			}
		}
		refresh(t, db, p)
		if len(requireFacetParity(t, db, p)) > 0 {
			nonEmpty++
		}
	}
	if nonEmpty < 75 {
		t.Fatal("random fixture barely produced facets", nonEmpty)
	}
	requireFacetParity(t, db, other)
}

func TestTraitFacetsFollowChangedAndRemovedTraits(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetAsset(t, db, p, "01", "1", `[{"trait":"Hat","value":"Cap"},{"trait":"Eyes","value":"Blue"}]`)
	facetAsset(t, db, p, "02", "1", `[{"trait":"Hat","value":"Cap"}]`)
	refresh(t, db, p)
	requireFacetParity(t, db, p)
	for _, step := range []struct {
		sql  string
		want int
	}{
		{`UPDATE assets SET body='{"traits":[{"trait":"Hat","value":"Crown"}]}' WHERE asset_name='01'`, 1},
		{`UPDATE assets SET body=body-'traits' WHERE asset_name='01'`, 1},
		{`DELETE FROM assets WHERE asset_name='02'`, 0},
	} {
		facetExec(t, db, step.sql)
		refresh(t, db, p)
		if got := requireFacetParity(t, db, p); len(got) != step.want {
			t.Fatal(step.sql, got)
		}
	}
	// Computed and empty keeps its marker, so it is not treated as pending.
	var marked bool
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM collection_trait_facet_sets WHERE policy_id=$1)`, p).Scan(&marked); err != nil || !marked {
		t.Fatal("empty set has no marker", err)
	}
	facetAsset(t, db, p, "03", "1", `[{"trait":"Late","value":"v"}]`)
	page, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 5, Traits: []Document{}})
	if err != nil || len(page["facets"].([]Document)) != 0 {
		t.Fatal("computed empty set was aggregated per request", err)
	}
}

func TestTraitFacetsDeskReadsOnlyTheTable(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetAsset(t, db, p, "01", "1", `[{"trait":"T","value":"stored"}]`)
	refresh(t, db, p)
	facetAsset(t, db, p, "01", "1", `[{"trait":"T","value":"not refreshed"}]`)
	page, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 5, Traits: []Document{}})
	if err != nil || string(JSON(page["facets"])) != `[{"trait":"T","values":["stored"]}]` {
		t.Fatal("desk aggregated per request", JSON(page["facets"]), err)
	}
	rows, err := db.Pool.Query(ctx, "EXPLAIN "+storedTraitFacetsSQL, p)
	if err != nil {
		t.Fatal(err)
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	plan := strings.Join(lines, "\n")
	for _, banned := range []string{" on assets", " on listings", "Aggregate", "jsonb_array_elements"} {
		if strings.Contains(plan, banned) {
			t.Fatalf("facet read still has %q:\n%s", banned, plan)
		}
	}
}

func TestTraitFacetsBeforeBackfill(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	if err := EnsureCollection(ctx, db.Pool, p); err != nil {
		t.Fatal(err)
	}
	facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
	 SELECT 'cardano',$1::text||lpad(to_hex(i),8,'0'),$1,lpad(to_hex(i),8,'0'),'1',jsonb_build_object('traits',jsonb_build_array(jsonb_build_object('trait','Rank','value',(i%3)::text)))
	 FROM generate_series(1,$2::int) i`, p, liveTraitFacetLimit)
	desk := func() []Document {
		t.Helper()
		page, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 5, Traits: []Document{}})
		if err != nil {
			t.Fatal(err)
		}
		return page["facets"].([]Document)
	}
	if got, want := desk(), previousDeskFacets(t, db, p); !reflect.DeepEqual(got, want) || len(got) != 1 {
		t.Fatal("collection at the limit lost its filters before backfill", got)
	}
	facetListing(t, db, "over", p, p+"00000001", "1", "")
	if got := desk(); len(got) != 0 {
		t.Fatal("collection over the limit was aggregated per request", got)
	}
	if err := db.WithTx(ctx, func(tx pgx.Tx) error { return RefreshLockedTraitFacets(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	if got, want := desk(), previousDeskFacets(t, db, p); !reflect.DeepEqual(got, want) || len(got) != 1 {
		t.Fatal("backfilled large collection has no filters", got)
	}
}

func TestTraitFacetsRefreshIsAtomicForReaders(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetAsset(t, db, p, "01", "1", `[{"trait":"T","value":"old"},{"trait":"Same","value":"s"}]`)
	refresh(t, db, p)
	before := facetRows(t, db, storedPairsForTest, p)
	for _, commit := range []bool{false, true} {
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `UPDATE assets SET body='{"traits":[{"trait":"T","value":"new"},{"trait":"Same","value":"s"}]}' WHERE unit=$1`, p+"01"); err != nil {
			t.Fatal(err)
		}
		if err := RefreshCollection(ctx, tx, p); err != nil {
			t.Fatal(err)
		}
		if got := facetRows(t, db, storedPairsForTest, p); !slices.Equal(got, before) {
			t.Fatal("reader saw an uncommitted set", got)
		}
		if !commit {
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			if got := facetRows(t, db, storedPairsForTest, p); !slices.Equal(got, before) {
				t.Fatal("rollback left a partial set", got)
			}
			continue
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := requireFacetParity(t, db, p); !strings.Contains(string(JSON(got)), "new") || strings.Contains(string(JSON(got)), "old") {
		t.Fatal("commit left a mixed set", got)
	}
}

func TestTraitFacetsSerializeConcurrentRefreshes(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetAsset(t, db, p, "01", "1", `[{"trait":"T","value":"a"}]`)
	refresh(t, db, p)
	first, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Rollback(ctx)
	if _, err := first.Exec(ctx, `UPDATE assets SET body='{"traits":[{"trait":"T","value":"b"}]}' WHERE unit=$1`, p+"01"); err != nil {
		t.Fatal(err)
	}
	if err := RefreshCollection(ctx, first, p); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- db.WithTx(ctx, func(tx pgx.Tx) error { return RefreshCollection(ctx, tx, p) })
	}()
	deadline := time.Now().Add(10 * time.Second)
	for waiting := false; !waiting; {
		if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("second refresh did not wait for the collection lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	requireFacetParity(t, db, p) // counts and pairs: no duplicate from the waiter
}

func TestTraitFacetsUnchangedRefreshRewritesNothing(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetAsset(t, db, p, "01", "1", `[{"trait":"A","value":"1"},{"trait":"B","value":"2"}]`)
	refresh(t, db, p)
	versions := func() string {
		t.Helper()
		var out string
		if err := db.Pool.QueryRow(ctx, `SELECT string_agg(trait||':'||count||':'||xmin::text,',' ORDER BY trait) FROM collection_trait_facets WHERE policy_id=$1`, p).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := versions()
	refresh(t, db, p)
	if after := versions(); after != before {
		t.Fatal("unchanged refresh rewrote rows", before, after)
	}
}

// Plans that go quadratic, or read other policies' listings, on a large table.
func TestTraitFacetsRefreshPlanStaysLinear(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	if err := EnsureCollection(ctx, db.Pool, p); err != nil {
		t.Fatal(err)
	}
	facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
	 SELECT 'cardano',$1::text||lpad(to_hex(i),8,'0'),$1,lpad(to_hex(i),8,'0'),'1',jsonb_build_object('traits',jsonb_build_array(jsonb_build_object('trait','Serial','value',i::text)))
	 FROM generate_series(1,6000) i`, p)
	facetExec(t, db, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,body)
	 SELECT 'cardano','other:'||i,repeat('b',56),repeat('b',56)||lpad(to_hex(i),8,'0'),'s',5,'{}' FROM generate_series(1,12000) i`)
	refresh(t, db, p)
	facetExec(t, db, `ANALYZE assets`)
	facetExec(t, db, `ANALYZE listings`)
	facetExec(t, db, `ANALYZE collection_trait_facets`)
	facetExec(t, db, `UPDATE assets SET body=jsonb_set(body,'{traits,0,value}',to_jsonb('changed '||asset_name))`)
	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		var plan string
		err := db.WithTx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode="+mode); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "PREPARE facet_plan(text) AS "+refreshTraitFacetsSQL); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, "EXPLAIN EXECUTE facet_plan('"+p+"')")
			if err != nil {
				return err
			}
			lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			plan = strings.Join(lines, "\n")
			_, err = tx.Exec(ctx, "DEALLOCATE facet_plan")
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, banned := range []string{"ctid = ANY", "Join Filter: (stale.ctid", "Seq Scan on listings l "} {
			if strings.Contains(plan, banned) {
				t.Fatalf("%s plan has %q:\n%s", mode, banned, plan)
			}
		}
	}
	refresh(t, db, p)
	requireFacetParity(t, db, p)
}

func TestTraitFacetsBoundAbusiveSets(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	if err := EnsureCollection(ctx, db.Pool, p); err != nil {
		t.Fatal(err)
	}
	// One megabyte per value: 15 fit the byte bound, 17 do not.
	add := func(from, to int) {
		facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
		 SELECT 'cardano',$1::text||lpad(i::text,4,'0'),$1,lpad(i::text,4,'0'),'1',jsonb_build_object('traits',jsonb_build_array(jsonb_build_object('trait','T','value',i::text||repeat('x',1<<20))))
		 FROM generate_series($2::int,$3::int) i`, p, from, to)
	}
	desk := func() []Document {
		t.Helper()
		page, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 1, Traits: []Document{}})
		if err != nil {
			t.Fatal(err)
		}
		return page["facets"].([]Document)
	}
	add(1, 15)
	refresh(t, db, p)
	if got := desk(); len(got) != 1 || len(got[0]["values"].([]string)) != 15 {
		t.Fatal("set inside the bound was dropped")
	}
	add(16, 17)
	refresh(t, db, p)
	if got, rows := desk(), facetRows(t, db, storedPairsForTest, p); len(got) != 0 || len(rows) != 0 {
		t.Fatal("set over the bound was kept")
	}
	facetExec(t, db, `DELETE FROM collection_trait_facet_sets WHERE policy_id=$1`, p)
	if got := desk(); len(got) != 0 {
		t.Fatal("unbackfilled fallback ignores the bound")
	}
}

// A statement cached while the new tables were empty keeps its generic plan as
// they grow, so the facet statements must never be prepared.
func TestTraitFacetsStatementsAreNeverCached(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetAsset(t, db, p, "01", "1", `[{"trait":"T","value":"v"}]`)
	facetExec(t, db, `ANALYZE collection_trait_facets`)
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			conn.Release()
		}
	}()
	for range 8 {
		if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error { return RefreshCollection(ctx, tx, p) }); err != nil {
			t.Fatal(err)
		}
	}
	var cached int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM pg_prepared_statements WHERE statement LIKE '%collection_trait'||'_facet%'`, pgx.QueryExecModeExec).Scan(&cached); err != nil || cached != 0 {
		t.Fatal("refresh statement was cached", cached, err)
	}
	conn.Release()
	released = true
	for range 8 {
		if _, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 1, Traits: []Document{}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range db.Pool.AcquireAllIdle(ctx) {
		err := c.QueryRow(ctx, `SELECT count(*) FROM pg_prepared_statements WHERE statement LIKE '%collection_trait'||'_facet%'`, pgx.QueryExecModeExec).Scan(&cached)
		c.Release()
		if err != nil || cached != 0 {
			t.Fatal("desk statement was cached", cached, err)
		}
	}
}

// Without its OFFSET 0 the second branch reads every policy's listings.
func TestTraitFacetsListingFallbackProbesByUnit(t *testing.T) {
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
	 SELECT 'cardano',$1::text||lpad(to_hex(i),8,'0'),$1,lpad(to_hex(i),8,'0'),'1','{}' FROM generate_series(1,2000) i`, p)
	facetExec(t, db, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,body)
	 SELECT 'cardano','other:'||i,repeat('b',56),repeat('b',56)||lpad(to_hex(i),8,'0'),'s',5,'{}' FROM generate_series(1,12000) i`)
	facetExec(t, db, `ANALYZE assets`)
	facetExec(t, db, `ANALYZE listings`)
	var plan string
	err := db.WithTx(ctx, func(tx pgx.Tx) error {
		// A plain join could then only hash every policy's listings.
		if _, err := tx.Exec(ctx, "SET LOCAL enable_nestloop=off"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "EXPLAIN "+collectionTraitPairsSQL, pgx.QueryExecModeExec, p)
		if err != nil {
			return err
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		plan = strings.Join(lines, "\n")
		return err
	})
	if err != nil || strings.Contains(plan, "Seq Scan on listings") {
		t.Fatalf("listing fallback scans other policies %v\n%s", err, plan)
	}
}

func TestTraitFacetsBoundPairsNamesAndEscapedBytes(t *testing.T) {
	for _, c := range []struct {
		name          string
		pairs         int
		trait, value  string
		expectedPairs int
	}{
		{"pairs at the bound", maxTraitFacetPairs, `'T'`, `i::text`, maxTraitFacetPairs},
		{"pairs over the bound", maxTraitFacetPairs + 1, `'T'`, `i::text`, 0},
		{"names at the bound", maxTraitFacetNames, `i::text`, `'v'`, maxTraitFacetNames},
		{"names over the bound", maxTraitFacetNames + 1, `i::text`, `'v'`, 0},
		// 3 MiB of text, 18 MiB as encoded.
		{"escaped bytes over the bound", 3, `'T'`, `i::text||repeat('<',1<<20)`, 0},
		{"separator bytes over the bound", 3, `'T'`, `i::text||repeat(U&'\2028',1<<20)`, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
			facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
			 SELECT 'cardano',$1::text||lpad(g::text,8,'0'),$1,lpad(g::text,8,'0'),'1',jsonb_build_object('traits',jsonb_agg(jsonb_build_object('trait',`+c.trait+`,'value',`+c.value+`)))
			 FROM (SELECT i,i/1000 AS g FROM generate_series(1,$2::int) i) s GROUP BY g`, p, c.pairs)
			refresh(t, db, p)
			var stored int
			if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM collection_trait_facets WHERE policy_id=$1`, p).Scan(&stored); err != nil || stored != c.expectedPairs {
				t.Fatal("bound", stored, err)
			}
		})
	}
}

// The measure the bound uses is what encoding/json writes.
func TestTraitFacetsEncodedBytesMatchEncoder(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	for _, v := range []string{"", "plain", `"quoted"\`, "<>&", "tab\tnewline\n\x01\x1f", "é✓😀", "\u2028\u2029", "a<b&c>d\u2028"} {
		var got int
		if err := db.Pool.QueryRow(ctx, `SELECT `+encodedBytesSQL("$1::text"), v).Scan(&got); err != nil || got != len(JSON(v)) {
			t.Fatalf("%q: sql %d, encoder %d, %v", v, got, len(JSON(v)), err)
		}
	}
}

// Two analysed rows and no asset statistics plan the delete as a sequential
// scan per change. It must run before the insert, or it reads every new tuple.
func TestTraitFacetsFirstFillWithTinyAnalysedTable(t *testing.T) {
	const pairs = 6000
	db, ctx, p := catalogDB(t), context.Background(), strings.Repeat("a", 56)
	facetExec(t, db, `ALTER TABLE assets SET (autovacuum_enabled=false)`)
	facetExec(t, db, `ALTER TABLE collection_trait_facets SET (autovacuum_enabled=false)`)
	facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
	 SELECT 'cardano',repeat('b',56)||lpad(i::text,8,'0'),repeat('b',56),lpad(i::text,8,'0'),'1','{}' FROM generate_series(1,$1::int) i`, pairs)
	facetExec(t, db, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
	 SELECT 'cardano',$1::text||lpad(i::text,8,'0'),$1,lpad(i::text,8,'0'),'1',jsonb_build_object('traits',jsonb_build_array(jsonb_build_object('trait','Serial','value',i::text)))
	 FROM generate_series(1,$2::int) i`, p, pairs)
	facetExec(t, db, `INSERT INTO collection_trait_facets VALUES('cardano','other','T','a',1),('cardano','other','T','b',1)`)
	facetExec(t, db, `VACUUM (ANALYZE) collection_trait_facets`)

	var raw []byte
	if err := db.Pool.QueryRow(ctx, "EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) "+refreshTraitFacetsSQL, pgx.QueryExecModeExec, p).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var explained []map[string]any
	if err := json.Unmarshal(raw, &explained); err != nil {
		t.Fatal(err)
	}
	var deleteHits float64 = -1
	var walk func(node map[string]any)
	walk = func(node map[string]any) {
		if node["Subplan Name"] == "CTE removed" {
			deleteHits, _ = node["Shared Hit Blocks"].(float64)
		}
		children, _ := node["Plans"].([]any)
		for _, child := range children {
			if plan, ok := child.(map[string]any); ok {
				walk(plan)
			}
		}
	}
	plan, _ := explained[0]["Plan"].(map[string]any)
	walk(plan)
	// Linear is about one block per change; quadratic is one per change per new page.
	if deleteHits < 0 || deleteHits > 5*pairs {
		t.Fatalf("delete read %v blocks for %d changes", deleteHits, pairs)
	}
	var stored int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM collection_trait_facets WHERE policy_id=$1`, p).Scan(&stored); err != nil || stored != pairs {
		t.Fatal("first fill", stored, err)
	}
}
