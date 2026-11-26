package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// deskOracle is the pre-keyset desk (browseAssetRows, its filters and ORDER BY)
// with the intended order changes: a missing or empty name sorts as the hex asset
// name in both streams, names
// compare on their first 256 characters, and name DESC reverses its whole key.
func deskOracle(t *testing.T, db *DB, policy string, o BrowseOptions) []Document {
	t.Helper()
	name := `left(lower(COALESCE(NULLIF(body->>'name',''),substr(unit,57))),256)`
	order := `listed DESC,price ASC,` + name + `,unit,body->>'id'`
	switch {
	case o.Sort == "name" && o.Direction == "desc":
		order = name + ` DESC,unit DESC,body->>'id' DESC`
	case o.Sort == "name":
		order = name + `,unit,body->>'id'`
	case o.Direction == "desc":
		order = `listed DESC,price DESC,` + name + `,unit,body->>'id'`
	}
	rows, err := db.Documents(context.Background(), browseAssetRows+`SELECT body FROM rows
		 WHERE ($2='' OR strpos(lower(body->>'name'),$2)>0 OR strpos(lower(body->>'venue'),$2)>0
		 OR strpos(lower(asset_name),$2)>0 OR strpos(unit,$2)>0)
		 AND ($3='' OR body->>'venue'=$3 OR ($3 IN ('jpg-v2','jpg-v3') AND body->>'venue' IN ('jpg-v2','jpg-v3'))) AND ($4::jsonb='[]'::jsonb OR COALESCE(body->'traits','[]'::jsonb) @> $4::jsonb)
		 ORDER BY `+order, policy, o.Query, o.Venue, JSON(o.Traits))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// deskEdgeFixture has every kind of desk row: unlisted NFTs with duplicate,
// empty, missing and mixed-case names; CIP-68 reference and user tokens and a
// fungible token; plain listings that pass and fail the listed predicate, tie on
// price, share a unit or are priced in native assets; listing-only units with
// and without a name; and a market order offering two of the policy's NFTs.
func deskEdgeFixture(t *testing.T, db *DB) string {
	t.Helper()
	ctx := context.Background()
	p := strings.Repeat("7", 56)
	units := []string{}
	for i := range 40 {
		name := fmt.Sprintf("%02x", i+16)
		asset := Document{"unit": p + name, "quantity": "1", "image": "ipfs://img" + name, "traits": []Document{{"trait": "Rank", "value": []string{"Common", "Rare", "Epic"}[i%3]}}}
		switch {
		case i%5 == 0:
			asset["name"] = "Same"
		case i%7 == 0:
			asset["name"] = ""
		case i%11 == 0:
		case i%2 == 0:
			asset["name"] = fmt.Sprintf("Alpha %02d", i)
		default:
			asset["name"] = fmt.Sprintf("alpha %02d", i)
		}
		if i == 13 {
			asset["traits"] = nil
		}
		if err := UpsertAsset(ctx, db.Pool, asset); err != nil {
			t.Fatal(err)
		}
		units = append(units, p+name)
	}
	// Two names past any btree entry size that differ only after 256 characters:
	// the index must still accept them, and they tie on the name key.
	long := deskLongText()
	for j, suffix := range []string{"b", "a"} {
		if err := UpsertAsset(ctx, db.Pool, Document{"unit": p + fmt.Sprintf("%02x", 0x60+j), "quantity": "1", "name": "Long " + long[:300] + suffix + long[300:]}); err != nil {
			t.Fatal("long name", err)
		}
	}
	for _, extra := range []Document{
		{"unit": p + "000643b0aa", "quantity": "1", "name": "Reference"},
		{"unit": p + "000de140aa", "quantity": "1", "name": "User token"},
		{"unit": p + "0014df10bb", "quantity": "1", "name": "Fungible"},
		{"unit": p + "ee", "quantity": "9", "name": "Many"},
	} {
		if err := UpsertAsset(ctx, db.Pool, extra); err != nil {
			t.Fatal(err)
		}
	}
	listing := func(id, unit, venue, price, seller string, extra Document) {
		t.Helper()
		l := Document{"id": id, "chain": "cardano", "venue": venue, "utxo": Document{"txHash": strings.Repeat("e", 64), "index": len(id)},
			"asset": Document{"unit": unit, "policyId": p, "assetName": unit[56:], "quantity": "1"}, "collectionPolicyId": p,
			"priceLovelace": price, "seller": seller, "name": "listing name", "traits": []Document{{"trait": "Rank", "value": "Listed"}}}
		for k, v := range extra {
			l[k] = v
		}
		if err := UpsertListing(ctx, db.Pool, l, "edge"); err != nil {
			t.Fatal(err)
		}
	}
	listing("ask-1", units[1], "aggro", "3000000", "seller", nil)
	listing("ask-4a", units[4], "jpg-v2", "2000000", "seller", nil)
	listing("ask-4b", units[4], "aggro", "2000000", "seller", nil)
	listing("ask-6", units[6], "jpg-v3", "2000000", "seller", nil)
	listing("unlisted-9", units[9], "aggro", "5000000", "", nil)
	listing("unpriced-16", units[16], "aggro", "0", "", nil)
	listing("native-25", units[25], "aggro", "0", "seller", Document{"nativePrice": Document{"unit": strings.Repeat("c", 56), "quantity": "5"}})
	listing("ghost", p+"ff01", "aggro", "4000000", "seller", Document{"name": "Ghost"})
	listing("nameless", p+"ff02", "jpg-v2", "1000000", "seller", Document{"name": nil})
	ref := Document{"txHash": strings.Repeat("d", 64), "index": 7}
	manifest := Document{"version": 1, "orderId": "jpg-v2-swap:" + strings.Repeat("d", 64) + "#7", "network": "mainnet", "profile": "jpg-v2-swap",
		"source": Document{"ref": ref, "address": "source", "datumHash": strings.Repeat("e", 64), "value": Document{"lovelace": "3000000"}}, "makerAuthority": strings.Repeat("f", 56), "refundAddress": "seller",
		"offered":     []Document{{"unit": units[30], "quantity": "1"}, {"unit": units[31], "quantity": "1"}, {"unit": strings.Repeat("b", 56) + "01", "quantity": "1"}},
		"obligations": []Document{{"payoutIndex": 0, "address": "seller", "exact": Document{"lovelace": "9000000"}}}}
	order := Document{"id": "jpg-v2:" + strings.Repeat("d", 64) + "#7", "chain": "cardano", "venue": "jpg-v2", "utxo": ref,
		"asset": Document{"unit": units[30], "policyId": p, "assetName": units[30][56:], "quantity": "1"}, "collectionPolicyId": p, "seller": "seller",
		"priceLovelace": "9000000", "name": "Bundle", "marketOrder": manifest}
	if err := UpsertListing(ctx, db.Pool, order, "edge"); err != nil {
		t.Fatal(err)
	}
	refresh(t, db, p)
	return p
}

// deskLongText is incompressible text longer than any btree entry.
func deskLongText() string {
	random := rand.New(rand.NewSource(267))
	long := make([]byte, 8000)
	for i := range long {
		long[i] = "0123456789abcdef"[random.Intn(16)]
	}
	return string(long)
}

// deskPages concatenates the desk's keyset pages and checks each page's shape.
func deskPages(t *testing.T, db *DB, policy string, o BrowseOptions) []Document {
	t.Helper()
	all := []Document{}
	for range 1000 {
		page, err := db.BrowseDesk(context.Background(), policy, o)
		if err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
		rows := page["listings"].([]Document)
		all = append(all, rows...)
		next, more := page["nextAssetCursor"].(string)
		if more != (page["hasMoreAssets"] == true) {
			t.Fatalf("cursor %q disagrees with hasMoreAssets %v", next, page["hasMoreAssets"])
		}
		if !more {
			return all
		}
		if len(rows) != o.Limit {
			t.Fatalf("short page %d of %d before the end", len(rows), o.Limit)
		}
		o.Cursor = next
	}
	t.Fatal("desk cursor never ended")
	return nil
}

func TestBrowseDeskKeysetPagesEqualTheWholeOrderedDesk(t *testing.T) {
	db := catalogDB(t)
	p := deskEdgeFixture(t, db)
	filters := []BrowseOptions{
		{},
		{Query: "alpha"},
		{Query: "ag"}, // every unlisted NFT matches through its 'aggro' venue
		{Query: "1f"},
		{Query: "same"},
		{Venue: "aggro"},
		{Venue: "jpg-v2"},
		{Traits: []Document{{"trait": "Rank", "value": "Rare"}}},
		{Query: "alpha", Traits: []Document{{"trait": "Rank", "value": "Epic"}}},
		{Query: deskLongText()[5000:5020]}, // past the 256 characters the order uses
	}
	for _, sort := range []string{"price", "name"} {
		for _, dir := range []string{"asc", "desc"} {
			for _, f := range filters {
				o := f
				o.View, o.Sort, o.Direction = "assets", sort, dir
				if o.Traits == nil {
					o.Traits = []Document{}
				}
				want := deskOracle(t, db, p, o)
				if len(want) == 0 && f.Venue == "" {
					t.Fatalf("empty oracle for %+v", o)
				}
				for _, limit := range []int{1, 2, 7, 50} {
					o.Limit = limit
					got := deskPages(t, db, p, o)
					if g, w := string(JSON(got)), string(JSON(want)); g != w {
						t.Fatalf("%s %s %+v limit %d:\n got %s\nwant %s", sort, dir, f, limit, ids(got), ids(want))
					}
				}
				// Legacy offset pages read the same order.
				o.Limit, o.Cursor = 7, ""
				for offset := 0; offset < len(want)+7; offset += 7 {
					o.Offset = offset
					page, err := db.BrowseDesk(context.Background(), p, o)
					if err != nil {
						t.Fatal(err)
					}
					end := min(offset+7, len(want))
					if g, w := string(JSON(page["listings"])), string(JSON(want[min(offset, end):end])); g != w || page["hasMoreAssets"] != (end < len(want)) {
						t.Fatalf("offset %d %s %s %+v:\n got %s\nwant %s", offset, sort, dir, f, ids(page["listings"].([]Document)), ids(want[min(offset, end):end]))
					}
				}
			}
		}
	}
	// The whole desk lists every row once: 42 NFTs and the user token, an extra
	// row for the unit with two asks, and the two listing-only units.
	all := deskPages(t, db, p, BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 5, Traits: []Document{}})
	if len(all) != 46 {
		t.Fatalf("rows %d: %s", len(all), ids(all))
	}
}

func ids(rows []Document) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = String(r, "id") + "/" + String(r, "name")
	}
	return strings.Join(out, " ")
}

func TestBrowseDeskCursorIsBoundToItsQuery(t *testing.T) {
	db := catalogDB(t)
	p := deskEdgeFixture(t, db)
	o := BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 3, Traits: []Document{}}
	page, err := db.BrowseDesk(context.Background(), p, o)
	if err != nil {
		t.Fatal(err)
	}
	cursor := page["nextAssetCursor"].(string)
	o.Cursor = cursor
	if ValidateDeskCursor(p, o) != nil {
		t.Fatal("own cursor rejected")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(cursor)
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	reencode := func(change func(map[string]any)) string {
		copy := map[string]any{}
		for k, v := range fields {
			copy[k] = v
		}
		change(copy)
		b, _ := json.Marshal(copy)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	for name, c := range map[string]BrowseOptions{
		"other sort":      {Sort: "name", Direction: "asc", Cursor: cursor},
		"other direction": {Sort: "price", Direction: "desc", Cursor: cursor},
		"other search":    {Sort: "price", Direction: "asc", Query: "alpha", Cursor: cursor},
		"other venue":     {Sort: "price", Direction: "asc", Venue: "aggro", Cursor: cursor},
		"other traits":    {Sort: "price", Direction: "asc", Traits: []Document{{"trait": "Rank", "value": "Rare"}}, Cursor: cursor},
		"garbage":         {Sort: "price", Direction: "asc", Cursor: "not-a-cursor!"},
		"padded":          {Sort: "price", Direction: "asc", Cursor: cursor + "="},
		"bad price":       {Sort: "price", Direction: "asc", Cursor: reencode(func(m map[string]any) { m["p"] = "1e9" })},
		"bad asset":       {Sort: "price", Direction: "asc", Cursor: reencode(func(m map[string]any) { m["a"] = "zz" })},
		"unknown field":   {Sort: "price", Direction: "asc", Cursor: reencode(func(m map[string]any) { m["x"] = 1 })},
		"future version":  {Sort: "price", Direction: "asc", Cursor: reencode(func(m map[string]any) { m["v"] = 2 })},
		"other policy":    {Sort: "price", Direction: "asc", Cursor: cursor, Policy: "x"},
	} {
		policy := p
		if c.Policy == "x" {
			policy = strings.Repeat("8", 56)
		}
		if err := ValidateDeskCursor(policy, c); !errors.Is(err, ErrDeskCursor) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
	// Traits are a set: their order does not change the cursor's scope.
	a := BrowseOptions{Traits: []Document{{"trait": "A", "value": "1"}, {"trait": "B", "value": "2"}}}
	b := BrowseOptions{Traits: []Document{{"trait": "B", "value": "2"}, {"trait": "A", "value": "1"}}}
	if deskScope(p, a) != deskScope(p, b) {
		t.Fatal("trait order changes the cursor scope")
	}
}

func TestBrowseDeskListsAMislabelledListingsAssetOnce(t *testing.T) {
	db := catalogDB(t)
	p := deskEdgeFixture(t, db)
	unit := p + fmt.Sprintf("%02x", 38+16)
	// A plain listing whose collection is not its unit's policy: the asset shows
	// as unlisted, neither twice nor missing.
	l := Document{"id": "mislabelled", "chain": "cardano", "venue": "aggro", "utxo": Document{"txHash": strings.Repeat("a", 64), "index": 1},
		"asset": Document{"unit": unit, "policyId": p, "assetName": unit[56:], "quantity": "1"}, "collectionPolicyId": strings.Repeat("8", 56), "priceLovelace": "1000000", "seller": "seller"}
	if err := UpsertListing(context.Background(), db.Pool, l, "edge"); err != nil {
		t.Fatal(err)
	}
	all := deskPages(t, db, p, BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 4, Traits: []Document{}})
	seen := 0
	for _, row := range all {
		if asset, _ := row["asset"].(map[string]any); String(asset, "unit") == unit {
			seen++
		}
	}
	if seen != 1 || len(all) != 46 {
		t.Fatalf("unit listed %d times in %d rows", seen, len(all))
	}
}

// TestBrowseDeskPagesAHugeCollectionByIndex seeds about 200k NFTs (#267). The
// plan must read the keyset index, never scan or sort the policy, and keyset
// pages must cross from listings into unlisted NFTs without a gap or a repeat.
// AGGRO_DESK_SCALE=1 also asserts the 300 ms p95 budget of a cursor page.
func TestBrowseDeskPagesAHugeCollectionByIndex(t *testing.T) {
	if testing.Short() {
		t.Skip("seeds 200k assets")
	}
	db := catalogDB(t)
	p := strings.Repeat("5", 56)
	seedScalePolicy(t, db, p, 200000, 100000)
	ctx := context.Background()
	o := BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{}}
	seen, pages := map[string]bool{}, 0
	var listed, unlisted int
	for pages < 50 {
		page, err := db.BrowseDesk(ctx, p, o)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page["listings"].([]Document) {
			id := String(row, "id")
			if seen[id] {
				t.Fatalf("page %d repeats %s", pages, id)
			}
			seen[id] = true
			if String(row, "seller") != "" {
				if unlisted > 0 {
					t.Fatalf("listing %s after an unlisted NFT", id)
				}
				listed++
			} else {
				unlisted++
			}
		}
		pages++
		o.Cursor = page["nextAssetCursor"].(string)
	}
	if listed != 2000 || unlisted != 50*48-2000 {
		t.Fatalf("listed %d unlisted %d over %d pages", listed, unlisted, pages)
	}
	// The plans of a first page, an unlisted page, and a name-desc page.
	unlistedCursor := o.Cursor
	for name, plan := range map[string]BrowseOptions{
		"first":     {View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{}},
		"unlisted":  {View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{}, Cursor: unlistedCursor},
		"name desc": {View: "assets", Sort: "name", Direction: "desc", Limit: 48, Traits: []Document{}},
	} {
		text := explainDesk(t, db, p, plan)
		if !strings.Contains(text, "assets_desk_name") || strings.Contains(text, "Seq Scan on assets") || strings.Contains(text, "Bitmap Heap Scan on assets") {
			t.Fatalf("%s plan does not page by the index:\n%s", name, text)
		}
	}
	// Whatever plan PostgreSQL picks, a page must stay O(page) in the unlisted
	// stream: a generic plan built for an average policy once hash-joined or
	// join-filtered a huge collection's assets against its listings (12 s with a
	// trait filter). The desk asks for custom plans, but the shape must hold either way.
	shapes := map[string]BrowseOptions{
		"first":     {View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{}},
		"unlisted":  {View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{}, Cursor: unlistedCursor},
		"name desc": {View: "assets", Sort: "name", Direction: "desc", Limit: 48, Traits: []Document{}},
		"trait":     {View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{{"trait": "Rank", "value": "Rare"}}},
		"search":    {View: "assets", Sort: "price", Direction: "asc", Limit: 48, Query: "scale #1999", Traits: []Document{}},
		"venue":     {View: "assets", Sort: "price", Direction: "asc", Limit: 48, Venue: "jpg-v2", Traits: []Document{}},
	}
	for name, shape := range shapes {
		for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
			if filtered := deskJoinFiltered(t, db, p, shape, mode); filtered > 100000 {
				t.Errorf("%s (%s) join-filtered %.0f rows", name, mode, filtered)
			}
		}
	}
	if testing.Verbose() || deskTimed() {
		for _, c := range []struct {
			name string
			o    BrowseOptions
		}{
			{"all/price/asc first page", BrowseOptions{View: "all", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{}}},
			{"assets/price/asc unlisted page", BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{}, Cursor: unlistedCursor}},
			{"assets/price/asc offset 9600", BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 48, Offset: 9600, Traits: []Document{}}},
			{"assets/price/desc first page", BrowseOptions{View: "assets", Sort: "price", Direction: "desc", Limit: 48, Traits: []Document{}}},
			{"assets/name/asc first page", BrowseOptions{View: "assets", Sort: "name", Direction: "asc", Limit: 48, Traits: []Document{}}},
			{"assets/name/desc first page", BrowseOptions{View: "assets", Sort: "name", Direction: "desc", Limit: 48, Traits: []Document{}}},
			{"assets/search 'scale #1999'", BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 48, Query: "scale #1999", Traits: []Document{}}},
			{"assets/trait Rank=Rare", BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 48, Traits: []Document{{"trait": "Rank", "value": "Rare"}}}},
			{"assets/venue jpg-v2", BrowseOptions{View: "assets", Sort: "price", Direction: "asc", Limit: 48, Venue: "jpg-v2", Traits: []Document{}}},
		} {
			page, p95 := timeDesk(t, db, p, c.o, 20)
			t.Logf("%-32s p95 %8s rows %d more %v", c.name, p95.Round(time.Millisecond), len(page["listings"].([]Document)), page["hasMoreAssets"])
			// Legacy offset pages read offset+limit rows: they serve storefront
			// builds from before cursors and are logged, not budgeted.
			if deskTimed() && c.o.Offset == 0 && p95 > 300*time.Millisecond {
				t.Errorf("%s p95 %s over the 300 ms budget", c.name, p95)
			}
		}
	}
}

func explainDesk(t *testing.T, db *DB, policy string, o BrowseOptions) string {
	t.Helper()
	cursor, err := decodeDeskCursor(policy, o)
	if err != nil {
		t.Fatal(err)
	}
	sql, args := deskAssetsQuery(policy, o, cursor)
	rows, err := db.Pool.Query(context.Background(), "EXPLAIN "+sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan := []string{}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	return strings.Join(plan, "\n")
}

// deskJoinFiltered runs a page's exact statement prepared under plan_cache_mode
// and totals the rows its join filters discard, over all loops.
func deskJoinFiltered(t *testing.T, db *DB, policy string, o BrowseOptions, mode string) float64 {
	t.Helper()
	ctx := context.Background()
	cursor, err := decodeDeskCursor(policy, o)
	if err != nil {
		t.Fatal(err)
	}
	sql, args := deskAssetsQuery(policy, o, cursor)
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	literals := make([]string, len(args))
	for i, a := range args {
		switch v := a.(type) {
		case string:
			literals[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
		case bool:
			literals[i] = fmt.Sprint(v)
		default:
			t.Fatalf("argument %T", a)
		}
	}
	defer conn.Exec(ctx, "DEALLOCATE desk_plan; RESET plan_cache_mode")
	if _, err = conn.Exec(ctx, "SET plan_cache_mode="+mode+"; PREPARE desk_plan AS "+sql); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err = conn.QueryRow(ctx, "EXPLAIN (ANALYZE, TIMING OFF, FORMAT JSON) EXECUTE desk_plan("+strings.Join(literals, ",")+")", pgx.QueryExecModeSimpleProtocol).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var plans []struct{ Plan map[string]any }
	if err = json.Unmarshal(raw, &plans); err != nil || len(plans) != 1 {
		t.Fatal("unreadable plan", err)
	}
	total := 0.0
	var walk func(map[string]any)
	walk = func(node map[string]any) {
		removed, _ := node["Rows Removed by Join Filter"].(float64)
		loops, _ := node["Actual Loops"].(float64)
		total += removed * loops
		children, _ := node["Plans"].([]any)
		for _, child := range children {
			if plan, ok := child.(map[string]any); ok {
				walk(plan)
			}
		}
	}
	walk(plans[0].Plan)
	return total
}

func TestDeskCursorRoundTripsExtremeKeys(t *testing.T) {
	o := BrowseOptions{Sort: "name", Direction: "desc", Query: "q", Traits: []Document{}}
	p := strings.Repeat("a", 56)
	for _, c := range []deskCursor{
		{Name: strings.Repeat("<", 256), Asset: strings.Repeat("ff", 64), ID: strings.Repeat("x", 600), Price: "123456789012345678901234567890123456789.5"},
		{Name: strings.Repeat("ä", 256), Asset: "", ID: "asset:" + p, Price: "NaN", Listed: true},
		{Name: "", Asset: "00", ID: "i", Price: "-Infinity"},
	} {
		c.Version, c.Sort, c.Dir, c.Scope = 1, o.Sort, o.Direction, deskScope(p, o)
		o.Cursor = encodeDeskCursor(c)
		if got, err := decodeDeskCursor(p, o); err != nil || *got != c {
			t.Fatalf("cursor for %q does not round-trip: %v", c.Price, err)
		}
	}
}

func deskTimed() bool { return os.Getenv("AGGRO_DESK_SCALE") == "1" }
