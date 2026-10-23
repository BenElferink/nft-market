package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func marketMembersFixture() Document {
	p, q, pay := strings.Repeat("a", 56), strings.Repeat("b", 56), strings.Repeat("c", 56)
	ref := Document{"txHash": strings.Repeat("d", 64), "index": 3}
	manifest := Document{"version": 1, "orderId": "jpg-v2-swap:" + strings.Repeat("d", 64) + "#3", "network": "mainnet", "profile": "jpg-v2-swap", "source": Document{"ref": ref, "address": "source", "datumHash": strings.Repeat("e", 64), "value": Document{"lovelace": "3000000"}}, "makerAuthority": strings.Repeat("f", 56), "refundAddress": "seller", "offered": []Document{{"unit": p + "01", "quantity": "1"}, {"unit": p + "02", "quantity": "7"}, {"unit": q + "01", "quantity": "1"}}, "obligations": []Document{{"payoutIndex": 0, "address": "seller", "exact": Document{"lovelace": "11000000", "assets": []Document{{"unit": pay, "quantity": "2"}}}, "wildcards": []Document{{"policyId": pay, "quantity": "3"}}}}}
	return Document{"id": "jpg-v2:" + strings.Repeat("d", 64) + "#3", "chain": "cardano", "venue": "jpg-v2", "utxo": ref, "asset": Document{"unit": p + "01", "policyId": p, "assetName": "01", "quantity": "1"}, "collectionPolicyId": p, "seller": "seller", "priceLovelace": "11000000", "listedAtMs": time.Now().UnixMilli(), "name": "Representative", "image": "ipfs://representative", "marketOrder": manifest}
}

func TestMarketOrderMembershipProjectsAllUnitsWithoutInventingNFTSupply(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	d := marketMembersFixture()
	p, q, pay := strings.Repeat("a", 56), strings.Repeat("b", 56), strings.Repeat("c", 56)
	catalogAsset(t, db, p, "01", "1", "Known NFT", "ipfs://known", 1)
	catalogAsset(t, db, p, "02", "100", "Known token", "ipfs://token", 1)
	refresh(t, db, p)
	if err := EnsureCollection(ctx, db.Pool, q); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := UpsertListing(ctx, db.Pool, d, "members"); err != nil {
			t.Fatal(err)
		}
	}
	var books, members int
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM market_order_members)`).Scan(&books, &members); err != nil || books != 1 || members != 5 {
		t.Fatal("replay duplicated the canonical book", books, members, err)
	}
	for _, row := range []struct{ unit, quantity, name string }{{p + "01", "1", "Known NFT"}, {p + "02", "7", "Known token"}, {q + "01", "1", "01"}} {
		page, err := db.AssetPage(ctx, row.unit)
		if err != nil {
			t.Fatal(err)
		}
		l := page["resolved"].(Document)["listing"].(Document)
		asset := l["asset"].(map[string]any)
		if l["id"] != d["id"] || l["projectionId"] != String(d, "id")+":"+row.unit || l["priceScope"] != "order" || String(asset, "unit") != row.unit || String(asset, "quantity") != row.quantity || l["name"] != row.name {
			t.Fatal("focused metadata or raw source quantity lost", l)
		}
	}
	for _, policy := range []string{p, q} {
		page, err := db.BrowseDesk(ctx, policy, BrowseOptions{View: "assets", Limit: 100, Traits: []Document{}})
		if err != nil {
			t.Fatal(err)
		}
		rows := page["listings"].([]Document)
		want := 1
		if policy == q {
			want = 0
		}
		if len(rows) != want {
			t.Fatal("raw one became an NFT without catalog supply", policy, rows)
		}
	}
	wallet, err := db.WalletListings(ctx, "seller", "", nil, nil)
	if err != nil || len(wallet) != 1 {
		t.Fatal("wallet must keep one canonical source", wallet, err)
	}
	feed, err := db.MarketFeedPage(ctx, "listings", FeedPageOptions{Limit: 100})
	if err != nil || len(feed.Items) != 1 || feed.Items[0]["id"] != d["id"] {
		t.Fatal("global feed duplicated source membership", feed, err)
	}
	// Metadata on a different member still finds the same one canonical order.
	catalogAsset(t, db, q, "01", "1", "Second needle", "ipfs://second", 1)
	feed, err = db.MarketFeedPage(ctx, "listings", FeedPageOptions{Query: "Second needle"})
	if err != nil || len(feed.Items) != 1 || feed.Items[0]["id"] != d["id"] {
		t.Fatal("member search missed a nonrepresentative asset", feed, err)
	}
	batch, err := db.ResolveAssets(ctx, []string{p + "02", q + "01"})
	if err != nil || len(batch["listings"].([]Document)) != 2 || String(batch["listings"].([]Document)[0]["asset"].(map[string]any), "quantity") != "7" {
		t.Fatal("batch lost membership/raw quantity", batch, err)
	}
	// Exact empty-name and policy wildcard targets need distinct presentation keys.
	offer := marketMembersFixture()
	offer["id"], offer["kind"], offer["policyId"], offer["assetName"], offer["amountLovelace"], offer["offeror"] = "offer", "asset", pay, "", "11000000", "buyer"
	if err := UpsertOffer(ctx, db.Pool, offer, "members"); err != nil {
		t.Fatal(err)
	}
	page, err := db.AssetPage(ctx, pay)
	if err != nil {
		t.Fatal(err)
	}
	offers := page["catalog"].(Document)["offers"].([]Document)
	if len(offers) != 2 || offers[0]["projectionId"] == offers[1]["projectionId"] || offers[0]["id"] != "offer" || offers[1]["id"] != "offer" {
		t.Fatal("exact and wildcard targets conflated", offers)
	}
	// Source price is not a per-NFT floor/best bid.
	refresh(t, db, p)
	collection, err := db.Collection(ctx, p)
	if err != nil || collection["floorLovelace"] != nil {
		t.Fatal("basket total became per-NFT floor", collection, err)
	}
	if _, err = db.Pool.Exec(ctx, `DELETE FROM listings; DELETE FROM offers`); err != nil {
		t.Fatal(err)
	}
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM market_order_members`).Scan(&members); err != nil || members != 0 {
		t.Fatal("deleted source left searchable membership", members, err)
	}
}

func TestMarketOrderAccountingOneTotalSurvivesCorrectionRollbackAndCleanup(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p, q := strings.Repeat("a", 56), strings.Repeat("b", 56)
	for _, policy := range []string{p, q} {
		catalogAsset(t, db, policy, "01", "1", "Known", "", 1)
		refresh(t, db, policy)
	}
	sale := Document{"id": "aggregate", "asset": Document{"unit": p + "01", "quantity": "3"}, "priceScope": "order", "orderId": "source", "members": []Document{{"unit": p + "01", "quantity": "3"}, {"unit": q + "01", "quantity": "18446744073709551615"}}, "collectionPolicyId": "", "priceLovelace": "9007199254740993", "soldAtMs": time.Now().UnixMilli()}
	for range 2 {
		if err := UpsertSale(ctx, db.Pool, sale); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	var total, unallocated string
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT COALESCE(sum(volume_lovelace),0)::text FROM market_volume_totals),(SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id='')`).Scan(&count, &total, &unallocated); err != nil || count != 1 || total != "9007199254740993" || total != unallocated {
		t.Fatal("cross-policy total multiplied/allocated", count, total, unallocated, err)
	}
	if err := db.RefreshHome(ctx); err != nil {
		t.Fatal(err)
	}
	home, err := db.Home(ctx)
	if err != nil || home["volume24hLovelace"] != total || len(home["topSold"].(map[string]any)["1"].([]any)) != 0 {
		t.Fatal("order became per-NFT TopSold", home, err)
	}
	if err := db.WithTx(ctx, func(tx pgx.Tx) error {
		sale["priceLovelace"] = "4"
		if err := UpsertSale(ctx, tx, sale); err != nil {
			return err
		}
		return errors.New("rollback")
	}); err == nil {
		t.Fatal("forced rollback did not fail")
	}
	if err := db.Pool.QueryRow(ctx, `SELECT price_lovelace FROM sales`).Scan(&total); err != nil || total != "9007199254740993" {
		t.Fatal("aborted correction escaped rollback", total, err)
	}
	sale["priceLovelace"], sale["collectionPolicyId"], sale["members"] = "13", p, []Document{{"unit": p + "01", "quantity": "3"}}
	if err := UpsertSale(ctx, db.Pool, sale); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT COALESCE(sum(volume_lovelace),0)::text FROM market_volume_totals),(SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=''),(SELECT count(*) FROM sale_members)`).Scan(&total, &unallocated, &count); err != nil || total != "13" || unallocated != "0" || count != 1 {
		t.Fatal("correction left stale volume/membership", total, unallocated, count, err)
	}
	if _, err := db.Pool.Exec(ctx, `TRUNCATE sales`); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sale_members)+(SELECT count(*) FROM market_volume_totals)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("truncate left members/volume", count, err)
	}
}

func TestMarketOrderMembershipMigrationKeepsServiceRoleBoundaries(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	created := []string{}
	for _, role := range []string{"aggro_api", "aggro_indexer"} {
		var exists bool
		if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_roles WHERE rolname=$1)`, role).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			if _, err := db.Pool.Exec(ctx, "CREATE ROLE "+role+" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE"); err != nil {
				t.Fatal(err)
			}
			created = append(created, role)
		}
	}
	t.Cleanup(func() {
		db.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
		for _, role := range created {
			if _, err := db.Pool.Exec(ctx, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		}
	})
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, `SET ROLE aggro_indexer`); err != nil {
		t.Fatal(err)
	}
	if err = UpsertListing(ctx, conn, marketMembersFixture(), "role"); err != nil {
		t.Fatal("indexer membership trigger denied", err)
	}
	if _, err = conn.Exec(ctx, `RESET ROLE; SET ROLE aggro_api`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM market_listing_assets`).Scan(&count); err != nil || count != 3 {
		t.Fatal("API cannot read security-invoker projections", count, err)
	}
	_, denied := conn.Exec(ctx, `DELETE FROM market_order_members`)
	if _, err = conn.Exec(ctx, `RESET ROLE`); err != nil {
		t.Fatal(err)
	}
	var pgerr *pgconn.PgError
	if !errors.As(denied, &pgerr) || pgerr.Code != "42501" {
		t.Fatal("API can mutate memberships", denied)
	}
}

func TestMarketOrderMembershipLookupsKeepUnitIndexes(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("a", 56)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,body)
 SELECT 'cardano','indexed-'||i,$1,$1||lpad(to_hex(i),8,'0'),'seller',1,
 jsonb_build_object('marketOrder',jsonb_build_object('orderId','jpg-v2-swap:'||md5(i::text)||md5(i::text)||'#0','offered',jsonb_build_array(jsonb_build_object('unit',$1||lpad(to_hex(i),8,'0'),'quantity','1')),'obligations','[]'::jsonb))
 FROM generate_series(1,6000) i`, p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO offers(chain,id,policy_id,unit,kind,body)
 SELECT chain,id,collection_policy_id,unit,'asset',jsonb_build_object('marketOrder',jsonb_build_object('orderId',body->'marketOrder'->>'orderId','offered','[]'::jsonb,
 'obligations',jsonb_build_array(jsonb_build_object('payoutIndex',0,'exact',jsonb_build_object('assets',jsonb_build_array(jsonb_build_object('unit',unit,'quantity','1'))))))) FROM listings`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO sales(chain,id,collection_policy_id,unit,price_lovelace,body)
 SELECT chain,id,collection_policy_id,unit,'1',jsonb_build_object('priceScope','order','members',jsonb_build_array(jsonb_build_object('unit',unit,'quantity','1'))) FROM listings`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `ANALYZE listings; ANALYZE offers; ANALYZE sales; ANALYZE market_order_members; ANALYZE sale_members`); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ view, index string }{{"market_listing_assets", "market_order_members_unit"}, {"market_offer_targets", "market_order_members_unit"}, {"market_sale_assets", "sale_members_unit"}} {
		var plan string
		if err := db.Pool.QueryRow(ctx, `EXPLAIN (FORMAT JSON) SELECT body FROM `+row.view+` WHERE chain='cardano' AND unit=$1`, p+"00000157").Scan(&plan); err != nil || !strings.Contains(plan, row.index) {
			t.Fatalf("%s lost its selective member lookup: %s %v", row.view, plan, err)
		}
	}
}

func TestMarketOrderMembershipSeparatesSourceAndRequestedQuantityBounds(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	d := marketMembersFixture()
	m := d["marketOrder"].(Document)
	row := m["obligations"].([]Document)[0]
	requested := row["exact"].(Document)["assets"].([]Document)[0]
	requested["quantity"] = "4722366482869645213440"
	if err := UpsertListing(ctx, db.Pool, d, "bounds"); err != nil {
		t.Fatal("recipient aggregate rejected by membership index", err)
	}
	var quantity string
	if err := db.Pool.QueryRow(ctx, `SELECT quantity FROM market_order_members WHERE role='requested'`).Scan(&quantity); err != nil || quantity != "4722366482869645213440" {
		t.Fatal("recipient aggregate lost precision", quantity, err)
	}
	m["offered"].([]Document)[0]["quantity"] = "18446744073709551616"
	if err := UpsertListing(ctx, db.Pool, d, "bounds"); err == nil {
		t.Fatal("recipient bound widened a source quantity")
	}
	if err := db.Pool.QueryRow(ctx, `SELECT quantity FROM market_order_members WHERE role='offered' AND unit=$1`, strings.Repeat("a", 56)+"01").Scan(&quantity); err != nil || quantity != "1" {
		t.Fatal("failed correction erased old source membership", quantity, err)
	}
	m["offered"].([]Document)[0]["quantity"] = "1"
	requested["quantity"] = "4722366482869645213441"
	if err := UpsertListing(ctx, db.Pool, d, "bounds"); err == nil {
		t.Fatal("requested membership exceeded bounded output sums")
	}
	requested["quantity"] = "4722366482869645213440"
	if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,kind,body) VALUES('cardano','requested',$1,'list',jsonb_build_object('marketOrder',$2::jsonb))`, strings.Repeat("a", 56), JSON(m)); err != nil {
		t.Fatal("historical requested aggregate rejected", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,kind,body) VALUES('cardano','invalid',$1,'sale',jsonb_build_object('members',jsonb_build_array(jsonb_build_object('unit',$1||'01','quantity','4722366482869645213441'))))`, strings.Repeat("a", 56)); err == nil {
		t.Fatal("traded activity aggregate exceeded its bound")
	}
	if err := UpsertSale(ctx, db.Pool, Document{"id": "invalid", "asset": Document{"unit": strings.Repeat("a", 56) + "01"}, "collectionPolicyId": "", "priceLovelace": "1", "members": []Document{{"unit": strings.Repeat("a", 56) + "01", "quantity": "4722366482869645213441"}}}); err == nil {
		t.Fatal("sale aggregate exceeded its bound")
	}
	// Requested targets may span multiple physical wallet outputs. Their traded
	// membership is an aggregate; the original offered source remains Word64.
	unit := strings.Repeat("a", 56) + "01"
	if err := UpsertSale(ctx, db.Pool, Document{"id": "aggregate-target", "asset": Document{"unit": unit}, "collectionPolicyId": "", "priceLovelace": "1", "members": []Document{{"unit": unit, "quantity": "4722366482869645213440"}}}); err != nil {
		t.Fatal("bounded traded aggregate rejected", err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT quantity FROM sale_members WHERE sale_id='aggregate-target'`).Scan(&quantity); err != nil || quantity != "4722366482869645213440" {
		t.Fatal("traded aggregate lost precision", quantity, err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,kind,body) VALUES('cardano','aggregate-target',$1,'accept',jsonb_build_object('members',jsonb_build_array(jsonb_build_object('unit',$1||'01','quantity','4722366482869645213440'))))`, strings.Repeat("a", 56)); err != nil {
		t.Fatal("bounded activity aggregate rejected", err)
	}
}
