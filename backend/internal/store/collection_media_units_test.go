package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func setCollectionMedia(t *testing.T, db *DB, p, logo, banner string, owner bool) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), `UPDATE collections SET logo=$2,banner=$3,media_owner_set=$4,body=body||jsonb_build_object('logo',$2::text,'banner',$3::text) WHERE chain='cardano' AND policy_id=$1`, p, logo, banner, owner); err != nil {
		t.Fatal(err)
	}
}

func refreshUnits(t *testing.T, db *DB, p string) {
	t.Helper()
	ctx := context.Background()
	if err := db.WithTx(ctx, func(tx pgx.Tx) error { return RefreshCollectionMediaUnits(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
}

func mediaUnits(t *testing.T, db *DB, p string) (string, string, Document) {
	t.Helper()
	c, err := db.Collection(context.Background(), p)
	if err != nil || c == nil {
		t.Fatalf("collection: %v %v", c, err)
	}
	return String(c, "logoUnit"), String(c, "bannerUnit"), c
}

func TestCollectionMediaUnitsResolveBothStoredFormsAndSkipOtherMedia(t *testing.T) {
	db := catalogDB(t)
	p := strings.Repeat("d", 56)
	// Same art in the new and the legacy stored form; the newer mint wins the order.
	catalogAsset(t, db, p, "000de14001", "1", "Old", "https://gateway.pinata.cloud/ipfs/bafylogo/a%20b.png", 10)
	catalogAsset(t, db, p, "000de14002", "1", "New", "ipfs://bafylogo/a%20b.png", 20)
	// A reference token and a fungible carrying the same image never supply a unit.
	catalogAsset(t, db, p, "000643b003", "1", "Ref", "ipfs://bafybanner", 90)
	catalogAsset(t, db, p, "000de14004", "5", "Fungible", "ipfs://bafybanner", 95)
	catalogAsset(t, db, p, "000de14005", "1", "Banner", "https://gateway.pinata.cloud/ipfs/bafybanner", 5)
	refresh(t, db, p)

	// Owner-locked IPFS logo (new form) and banner (value in new form, asset in legacy form).
	setCollectionMedia(t, db, p, "ipfs://bafylogo/a%20b.png", "ipfs://bafybanner", true)
	refreshUnits(t, db, p)
	logo, banner, _ := mediaUnits(t, db, p)
	if logo != p+"000de14002" || banner != p+"000de14005" {
		t.Fatalf("new-form logo/banner: %q %q", logo, banner)
	}
	// A legacy-form value matches the ipfs:// stored asset too.
	setCollectionMedia(t, db, p, "https://gateway.pinata.cloud/ipfs/bafylogo/a%20b.png", "", true)
	refreshUnits(t, db, p)
	logo, _, c := mediaUnits(t, db, p)
	if logo != p+"000de14002" {
		t.Fatalf("legacy-form logo: %q", logo)
	}
	if _, has := c["bannerUnit"]; has {
		t.Fatalf("stale banner key kept: %v", c)
	}

	// /media/ uploads, other https and an IPFS value no NFT carries get no key.
	for _, v := range []string{"https://api.aggro.pro/media/abc", "https://example.com/logo.png", "ipfs://bafynomatch", ""} {
		setCollectionMedia(t, db, p, v, v, true)
		refreshUnits(t, db, p)
		_, _, c = mediaUnits(t, db, p)
		if _, has := c["logoUnit"]; has {
			t.Fatalf("%q produced a logo key: %v", v, c)
		}
		if _, has := c["bannerUnit"]; has {
			t.Fatalf("%q produced a banner key: %v", v, c)
		}
	}
}

func TestDerivedCollectionArtGetsLatestMintUnit(t *testing.T) {
	db := catalogDB(t)
	p := strings.Repeat("e", 56)
	catalogAsset(t, db, p, "000de14001", "1", "A", "ipfs://bafyold", 10)
	catalogAsset(t, db, p, "000de14002", "1", "B", "https://gateway.pinata.cloud/ipfs/bafynew", 20)
	refresh(t, db, p)
	logo, banner, c := mediaUnits(t, db, p)
	want := p + "000de14002"
	if String(c, "latestMintUnit") != want || logo != want || banner != want {
		t.Fatalf("derived art units: logo=%q banner=%q latest=%q", logo, banner, String(c, "latestMintUnit"))
	}
	// An owner switching to https art removes the keys on the next refresh.
	setCollectionMedia(t, db, p, "https://example.com/logo.png", "https://example.com/banner.png", true)
	refresh(t, db, p)
	_, _, c = mediaUnits(t, db, p)
	if _, has := c["logoUnit"]; has {
		t.Fatalf("logo key survived https logo: %v", c)
	}
	if _, has := c["bannerUnit"]; has {
		t.Fatalf("banner key survived https banner: %v", c)
	}
}

func TestMediaOnlyRefreshKeepsUnitsInStep(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("d", 56)
	catalogAsset(t, db, p, "000de14001", "1", "A", "ipfs://bafyfirst", 10)
	refresh(t, db, p)
	catalogAsset(t, db, p, "000de14002", "1", "B", "ipfs://bafysecond", 20)
	if err := db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, p); err != nil {
			return err
		}
		return RefreshLockedCollectionMedia(ctx, tx, p, false)
	}); err != nil {
		t.Fatal(err)
	}
	logo, banner, c := mediaUnits(t, db, p)
	want := p + "000de14002"
	if String(c, "latestMintUnit") != want || logo != want || banner != want {
		t.Fatalf("media-only refresh units: logo=%q banner=%q latest=%q", logo, banner, String(c, "latestMintUnit"))
	}
}

func TestCollectionOfferActivityCarriesCollectionLogoUnit(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("f", 56)
	catalogAsset(t, db, p, "000de14001", "1", "A", "ipfs://bafyact", 10)
	refresh(t, db, p)
	setCollectionMedia(t, db, p, "ipfs://bafyact", "", true)
	refreshUnits(t, db, p)
	d := Document{"id": "offer", "kind": "bid", "venue": "aggro", "atMs": 100, "policyId": p, "unit": "", "offerKind": "collection", "amountLovelace": "1000000"}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano','offer',$1,'',100,'bid',$2::jsonb)`, p, JSON(d)); err != nil {
		t.Fatal(err)
	}
	page, err := db.ActivityPage(ctx, ActivityPageOptions{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("page: %+v %v", page, err)
	}
	if r := page.Items[0]; r["collectionLogo"] != "ipfs://bafyact" || r["collectionLogoUnit"] != p+"000de14001" {
		t.Fatalf("row without logo unit: %v", r)
	}
	// No unit: the key is absent, never null or empty.
	setCollectionMedia(t, db, p, "https://example.com/l.png", "", true)
	refreshUnits(t, db, p)
	page, err = db.ActivityPage(ctx, ActivityPageOptions{Limit: 10})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("page: %+v %v", page, err)
	}
	if _, has := page.Items[0]["collectionLogoUnit"]; has {
		t.Fatalf("absent unit present: %v", page.Items[0])
	}
}

func TestBackfillCollectionMediaUnitsIsBoundedAndIdempotent(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	policies := make([]string, 5)
	for i := range policies {
		p := strings.Repeat(fmt.Sprintf("%x", i+1), 56)
		policies[i] = p
		catalogAsset(t, db, p, "000de14001", "1", "A", fmt.Sprintf("ipfs://bafyback%d", i), 10)
		refresh(t, db, p)
		// A dormant collection from before archived NFT-429: owner IPFS logo, no keys.
		setCollectionMedia(t, db, p, fmt.Sprintf("https://gateway.pinata.cloud/ipfs/bafyback%d", i), "", true)
		if _, err := db.Pool.Exec(ctx, `UPDATE collections SET body=body-ARRAY['logoUnit','bannerUnit','mediaUnitsFor'] WHERE policy_id=$1`, p); err != nil {
			t.Fatal(err)
		}
	}
	// One whose IPFS logo matches no NFT settles once, with a marker and no key.
	other := strings.Repeat("9", 56)
	catalogAsset(t, db, other, "000de14001", "1", "A", "ipfs://x", 10)
	refresh(t, db, other)
	setCollectionMedia(t, db, other, "ipfs://nomatch", "", true)
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET body=body-'mediaUnitsFor' WHERE policy_id=$1`, other); err != nil {
		t.Fatal(err)
	}
	// Non-object bodies sort first and must neither grow nor poison the batch.
	for i, body := range []string{`[]`, `"x"`} {
		p := "0" + strings.Repeat(fmt.Sprint(i), 55)
		catalogAsset(t, db, p, "000de14001", "1", "A", "ipfs://bafyodd", 10)
		refresh(t, db, p)
		if _, err := db.Pool.Exec(ctx, `UPDATE collections SET logo='ipfs://bafyodd',body=$2::jsonb WHERE policy_id=$1`, p, body); err != nil {
			t.Fatal(err)
		}
		defer func(p, body string) {
			var got string
			if err := db.Pool.QueryRow(ctx, `SELECT body::text FROM collections WHERE policy_id=$1`, p).Scan(&got); err != nil || got != body {
				t.Errorf("non-object body changed: %q %v", got, err)
			}
		}(p, body)
	}
	total := 0
	for pass := 0; pass < 10; pass++ {
		n, err := db.BackfillCollectionMediaUnits(ctx, 2)
		if err != nil || n > 2 {
			t.Fatalf("pass %d: %d %v", pass, n, err)
		}
		total += n
		if n == 0 {
			break
		}
	}
	if total != 6 {
		t.Fatalf("settled %d collections, want 6", total)
	}
	for i, p := range policies {
		if logo, _, _ := mediaUnits(t, db, p); logo != p+"000de14001" {
			t.Fatalf("collection %d logoUnit=%q", i, logo)
		}
	}
	if _, _, c := mediaUnits(t, db, other); c["logoUnit"] != nil {
		t.Fatalf("unmatched logo got a key: %v", c)
	}
	// Idempotent: nothing left, nothing changes.
	before, _ := db.Collection(ctx, policies[0])
	n, err := db.BackfillCollectionMediaUnits(ctx, 50)
	after, _ := db.Collection(ctx, policies[0])
	if err != nil || n != 0 || fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatalf("second pass: %d %v", n, err)
	}
	// A changed logo makes the collection stale again; the new value matches no NFT here.
	setCollectionMedia(t, db, policies[0], "ipfs://bafyback1", "", true)
	if n, err = db.BackfillCollectionMediaUnits(ctx, 50); err != nil || n != 1 {
		t.Fatalf("changed logo pass: %d %v", n, err)
	}
	if _, _, c := mediaUnits(t, db, policies[0]); c["logoUnit"] != nil {
		t.Fatalf("stale unit kept: %v", c)
	}
}
