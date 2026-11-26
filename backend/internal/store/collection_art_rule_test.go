package store

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// exampleShapedPolicy mirrors the #282 sample: ordinary NFTs, and one fungible
// token that carries the collection's image and is the newest imaged asset.
func exampleShapedPolicy(t *testing.T, db *DB, p string) (nftUnit string) {
	t.Helper()
	for i := 1; i <= 5; i++ {
		catalogAsset(t, db, p, fmt.Sprintf("000de1400%d", i), "1", fmt.Sprintf("Piece #%d", i), fmt.Sprintf("ipfs://nft%d", i), int64(10+i))
	}
	catalogAsset(t, db, p, "0014df10aa", "1000000", "Collection token", "ipfs://token", 99)
	return p + "000de14005"
}

// asPublishedBefore puts the stored collection row in the state rule 1 left it
// in: art taken from the newest imaged asset of any kind, with no unit.
func asPublishedBefore(t *testing.T, db *DB, p, tokenImage string) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), `UPDATE collections SET logo=$2,banner=$2,body=(body-ARRAY['latestMintUnit','logoUnit','bannerUnit','mediaUnitsFor','mediaArtRule'])||jsonb_build_object('logo',$2::text,'banner',$2::text,'latestMintImage',$2::text) WHERE chain='cardano' AND policy_id=$1`, p, tokenImage); err != nil {
		t.Fatal(err)
	}
}

func requireUnitOwnsImage(t *testing.T, db *DB, unit, image string) {
	t.Helper()
	var own string
	if err := db.Pool.QueryRow(context.Background(), `SELECT image FROM assets WHERE unit=$1`, unit).Scan(&own); err != nil || own != image {
		t.Fatalf("unit %q has image %q (%v), want %q", unit, own, err, image)
	}
}

// An NFT policy whose newest imaged asset is a fungible token gets one answer
// everywhere: the newest NFT's image and unit, from the stored row, the desk and
// mint-image alike.
func TestFungibleNewestImagedAssetNeverSuppliesCollectionArt(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("7", 56)
	nft := exampleShapedPolicy(t, db, p)
	refresh(t, db, p)

	stored, err := db.Collection(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"logo", "banner", "latestMintImage"} {
		if String(stored, key) != "ipfs://nft5" {
			t.Fatalf("%s = %q, want the newest NFT's image: %v", key, String(stored, key), stored)
		}
	}
	for _, key := range []string{"logoUnit", "bannerUnit", "latestMintUnit"} {
		if String(stored, key) != nft {
			t.Fatalf("%s = %q, want %q: %v", key, String(stored, key), nft, stored)
		}
	}
	for _, browse := range []bool{false, true} {
		doc := deskFor(t, db, p, browse)
		if doc["latestMintUnit"] != nft || doc["latestMintImage"] != "ipfs://nft5" {
			t.Fatalf("browse=%v desk: %v", browse, doc)
		}
	}
	image, unit, err := db.StoredLatestMint(ctx, p)
	if err != nil || image != "ipfs://nft5" || unit != nft {
		t.Fatalf("mint-image: %q %q %v", image, unit, err)
	}
	requireUnitOwnsImage(t, db, unit, image)

	// A media-only refresh (history commits) agrees with the full one.
	asPublishedBefore(t, db, p, "ipfs://token")
	if err = db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SELECT 1 FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, p); e != nil {
			return e
		}
		return RefreshLockedCollectionMedia(ctx, tx, p, false)
	}); err != nil {
		t.Fatal(err)
	}
	logo, banner, c := mediaUnits(t, db, p)
	if logo != nft || banner != nft || String(c, "latestMintUnit") != nft || String(c, "logo") != "ipfs://nft5" {
		t.Fatalf("media-only refresh: logo=%q banner=%q %v", logo, banner, c)
	}
}

// Owner-selected art is never re-derived: logo and banner stay exactly as set,
// and their units still resolve from the NFTs that carry them.
func TestOwnerLockedArtIsUnchangedByNewestNFTRule(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("6", 56)
	nft := exampleShapedPolicy(t, db, p)
	refresh(t, db, p)
	setCollectionMedia(t, db, p, "ipfs://nft2", "ipfs://token", true)
	refresh(t, db, p)
	stored, err := db.Collection(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if String(stored, "logo") != "ipfs://nft2" || String(stored, "banner") != "ipfs://token" {
		t.Fatalf("owner art changed: %v", stored)
	}
	// The owner's logo is an NFT image; the token's banner has no unit; the
	// latest mint is still the newest NFT.
	if String(stored, "logoUnit") != p+"000de14002" {
		t.Fatalf("logoUnit: %v", stored)
	}
	if _, has := stored["bannerUnit"]; has {
		t.Fatalf("token banner got a unit: %v", stored)
	}
	if String(stored, "latestMintUnit") != nft {
		t.Fatalf("latestMintUnit: %v", stored)
	}
	// The dormant-collection pass leaves it alone too, and does not mark it.
	if _, err = db.Pool.Exec(ctx, `UPDATE collections SET body=body-'logoUnit'-'latestMintUnit' WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	if n, err := db.BackfillCollectionArt(ctx, 10); err != nil || n != 0 {
		t.Fatalf("pass touched owner-locked art: %d %v", n, err)
	}
	after, _ := db.Collection(ctx, p)
	if String(after, "logo") != "ipfs://nft2" || String(after, "banner") != "ipfs://token" || after["mediaArtRule"] != nil {
		t.Fatalf("owner art after pass: %v", after)
	}
}

// With no imaged NFT the newest imaged asset keeps supplying art, as before,
// without a unit anywhere (it must never reach the unit route).
func TestPolicyWithoutImagedNFTKeepsTokenArtWithoutUnit(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("5", 56)
	catalogAsset(t, db, p, "0014df1001", "50", "Token", "ipfs://token", 10)
	catalogAsset(t, db, p, "000de14001", "1", "Unimaged NFT", "", 20)
	refresh(t, db, p)
	stored, err := db.Collection(ctx, p)
	if err != nil || String(stored, "logo") != "ipfs://token" || String(stored, "latestMintImage") != "ipfs://token" {
		t.Fatalf("stored: %v %v", stored, err)
	}
	for _, key := range []string{"logoUnit", "bannerUnit", "latestMintUnit"} {
		if _, has := stored[key]; has {
			t.Fatalf("%s sent for token art: %v", key, stored)
		}
	}
	image, unit, err := db.StoredLatestMint(ctx, p)
	if err != nil || image != "ipfs://token" || unit != "" {
		t.Fatalf("mint-image: %q %q %v", image, unit, err)
	}
}

// Dormant collections, whose stored row no refresh has touched since the rule
// changed, are re-derived in bounded passes without any owner credential.
func TestDormantCollectionArtIsRederivedInBoundedPasses(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	var dormant []string
	for _, ch := range []string{"1", "2", "3"} {
		p := strings.Repeat(ch, 56)
		exampleShapedPolicy(t, db, p)
		refresh(t, db, p)
		asPublishedBefore(t, db, p, "ipfs://token")
		dormant = append(dormant, p)
	}
	// Completeness is whatever it was: the pass never marks a collection incomplete
	// or complete. Make one complete so a change either way shows.
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET assets_complete=true,body=body||'{"assetsComplete":true}'::jsonb WHERE policy_id=$1`, dormant[0]); err != nil {
		t.Fatal(err)
	}
	// Token-only policy: visited once, left as it is.
	tokenOnly := strings.Repeat("4", 56)
	catalogAsset(t, db, tokenOnly, "0014df1001", "50", "Token", "ipfs://only", 10)
	refresh(t, db, tokenOnly)
	// Owner-locked art is out of scope.
	locked := strings.Repeat("8", 56)
	exampleShapedPolicy(t, db, locked)
	refresh(t, db, locked)
	setCollectionMedia(t, db, locked, "ipfs://token", "ipfs://token", true)
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET body=body-'latestMintUnit' WHERE policy_id=$1`, locked); err != nil {
		t.Fatal(err)
	}
	// Non-IPFS art is re-derived too, so lists and desk agree: the unit stays absent
	// (nothing to serve through nftcdn) but the image is the newest NFT's.
	https := strings.Repeat("9", 56)
	catalogAsset(t, db, https, "0014df1001", "50", "Token", "https://example.com/token.png", 10)
	catalogAsset(t, db, https, "000de14001", "1", "NFT", "https://example.com/nft.png", 5)
	refresh(t, db, https)
	asPublishedBefore(t, db, https, "https://example.com/token.png")
	// Art an NFT already carries by unit (stored before latestMintUnit existed): the
	// same row under either rule, so it is not queued ahead of the rows that need it.
	served := strings.Repeat("b", 56)
	catalogAsset(t, db, served, "000de14001", "1", "NFT", "ipfs://served", 5)
	refresh(t, db, served)
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET body=body-'latestMintUnit' WHERE policy_id=$1`, served); err != nil {
		t.Fatal(err)
	}
	// Token art that an older NFT also carries (it has both units): served by unit,
	// left as it is. The collection page still shows the newest NFT live.
	shared := strings.Repeat("c", 56)
	exampleShapedPolicy(t, db, shared)
	catalogAsset(t, db, shared, "000de14009", "1", "Late", "ipfs://nft1", 120)
	refresh(t, db, shared)
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET logo='ipfs://nft1',banner='ipfs://nft1',body=(body-'latestMintUnit')||jsonb_build_object('logo','ipfs://nft1','banner','ipfs://nft1','logoUnit',$2::text,'bannerUnit',$2::text) WHERE policy_id=$1`, shared, shared+"000de14001"); err != nil {
		t.Fatal(err)
	}
	// A legacy row with a logo unit and no banner unit: not served by unit.
	half := strings.Repeat("d", 56)
	exampleShapedPolicy(t, db, half)
	refresh(t, db, half)
	asPublishedBefore(t, db, half, "ipfs://token")
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET body=body||jsonb_build_object('logoUnit',$2::text) WHERE policy_id=$1`, half, half+"000de14001"); err != nil {
		t.Fatal(err)
	}
	// No imaged asset at all: nothing to re-derive, never visited.
	empty := strings.Repeat("a", 56)
	catalogAsset(t, db, empty, "000de14001", "1", "Unimaged", "", 5)
	refresh(t, db, empty)

	for i, want := range []int{2, 2, 2, 0} { // 111, 222 | 333, 444 | ddd, 999 | drained
		if n, err := db.BackfillCollectionArt(ctx, 2); err != nil || n != want {
			t.Fatalf("pass %d settled %d, want %d: %v", i+1, n, want, err)
		}
	}
	for _, p := range dormant {
		logo, banner, c := mediaUnits(t, db, p)
		want := p + "000de14005"
		if logo != want || banner != want || String(c, "latestMintUnit") != want || String(c, "logo") != "ipfs://nft5" || String(c, "latestMintImage") != "ipfs://nft5" || c["mediaArtRule"] != float64(collectionArtRule) {
			t.Fatalf("dormant %s not re-derived: %v", p[:3], c)
		}
		wantComplete := p == dormant[0]
		var complete bool
		if err := db.Pool.QueryRow(ctx, `SELECT COALESCE(assets_complete,false) FROM collections WHERE policy_id=$1`, p).Scan(&complete); err != nil || complete != wantComplete || (c["assetsComplete"] == true) != wantComplete {
			t.Fatalf("pass changed completeness of %s: %v %v", p[:3], complete, c)
		}
	}
	c, _ := db.Collection(ctx, tokenOnly)
	if String(c, "logo") != "ipfs://only" || c["logoUnit"] != nil || c["latestMintUnit"] != nil || c["mediaArtRule"] != float64(collectionArtRule) {
		t.Fatalf("token-only policy: %v", c)
	}
	c, _ = db.Collection(ctx, locked)
	if String(c, "logo") != "ipfs://token" || c["mediaArtRule"] != nil || c["latestMintUnit"] != nil {
		t.Fatalf("owner-locked policy visited: %v", c)
	}
	c, _ = db.Collection(ctx, https)
	if String(c, "logo") != "https://example.com/nft.png" || String(c, "latestMintImage") != "https://example.com/nft.png" || String(c, "latestMintUnit") != https+"000de14001" || c["logoUnit"] != nil || c["mediaArtRule"] != float64(collectionArtRule) {
		t.Fatalf("non-IPFS policy: %v", c)
	}
	c, _ = db.Collection(ctx, shared)
	if c["mediaArtRule"] != nil || String(c, "logo") != "ipfs://nft1" || String(c, "logoUnit") != shared+"000de14001" {
		t.Fatalf("row served by both units was queued: %v", c)
	}
	if _, unit, err := db.StoredLatestMint(ctx, shared); err != nil || unit != shared+"000de14009" {
		t.Fatalf("collection page unit for the shared-image row: %q %v", unit, err)
	}
	c, _ = db.Collection(ctx, half)
	if c["mediaArtRule"] != float64(collectionArtRule) || String(c, "logo") != "ipfs://nft5" || String(c, "bannerUnit") != half+"000de14005" || String(c, "logoUnit") != half+"000de14005" {
		t.Fatalf("row with one unit key not re-derived: %v", c)
	}
	c, _ = db.Collection(ctx, served)
	if c["mediaArtRule"] != nil || String(c, "logoUnit") != served+"000de14001" || c["latestMintUnit"] != nil {
		t.Fatalf("row served by unit was queued: %v", c)
	}
	c, _ = db.Collection(ctx, empty)
	if c["mediaArtRule"] != nil {
		t.Fatalf("policy with no imaged asset visited: %v", c)
	}
}

// A policy whose refresh fails is reported and retried, and the others in the
// batch still settle.
func TestArtPassContinuesPastAPolicyThatFails(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	var policies []string
	for _, ch := range []string{"1", "2", "3"} {
		p := strings.Repeat(ch, 56)
		exampleShapedPolicy(t, db, p)
		refresh(t, db, p)
		asPublishedBefore(t, db, p, "ipfs://token")
		policies = append(policies, p)
	}
	// The middle policy cannot be updated.
	if _, err := db.Pool.Exec(ctx, `CREATE FUNCTION refuse_art_update() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
CREATE TRIGGER refuse_art BEFORE UPDATE ON collections FOR EACH ROW WHEN (OLD.policy_id = '`+policies[1]+`') EXECUTE FUNCTION refuse_art_update()`); err != nil {
		t.Fatal(err)
	}
	n, err := db.BackfillCollectionArt(ctx, 10)
	if err == nil || !strings.Contains(err.Error(), policies[1]) || n != 2 {
		t.Fatalf("pass settled %d with error %v, want 2 and the failing policy", n, err)
	}
	for i, p := range policies {
		c, _ := db.Collection(ctx, p)
		settled := c["mediaArtRule"] == float64(collectionArtRule)
		if settled != (i != 1) {
			t.Fatalf("policy %d settled=%v: %v", i, settled, c)
		}
	}
}

// A collection a writer holds locked is skipped, never waited for, and is picked
// up by the next pass once the writer commits.
func TestArtPassSkipsRowsLockedByAWriter(t *testing.T) {
	db := catalogDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var policies []string
	for _, ch := range []string{"1", "2"} {
		p := strings.Repeat(ch, 56)
		exampleShapedPolicy(t, db, p)
		refresh(t, db, p)
		asPublishedBefore(t, db, p, "ipfs://token")
		policies = append(policies, p)
	}
	writer, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback(ctx)
	if _, err = writer.Exec(ctx, `SELECT 1 FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policies[0]); err != nil {
		t.Fatal(err)
	}
	if n, err := db.BackfillCollectionArt(ctx, 10); err != nil || n != 1 {
		t.Fatalf("pass with one row locked settled %d: %v", n, err)
	}
	if c, _ := db.Collection(ctx, policies[0]); c["mediaArtRule"] != nil || String(c, "logo") != "ipfs://token" {
		t.Fatalf("locked row touched: %v", c)
	}
	if err = writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if n, err := db.BackfillCollectionArt(ctx, 10); err != nil || n != 1 {
		t.Fatalf("pass after commit settled %d: %v", n, err)
	}
	if c, _ := db.Collection(ctx, policies[0]); String(c, "logo") != "ipfs://nft5" || c["mediaArtRule"] != float64(collectionArtRule) {
		t.Fatalf("row not settled after the writer: %v", c)
	}
}

// The chosen row equals a plain model of the rule over random fixtures: the
// newest imaged non-reference NFT, else the newest imaged non-reference asset;
// newest by slot (NULL last), then fetched_at, then asset name.
func TestLatestMintRowMatchesModelOverRandomPolicies(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	random := rand.New(rand.NewPCG(282, 1))
	pick := func(values ...string) string { return values[random.IntN(len(values))] }
	outer, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Rollback(ctx)
	type asset struct {
		unit, name, image string
		qty               *string
		slot              *int64
		fetched           int
	}
	nft := func(a asset) bool {
		prefix := strings.ToLower(a.name)
		prefix = prefix[:min(8, len(prefix))]
		return a.qty != nil && *a.qty == "1" && prefix != "000643b0" && prefix != "0014df10" && prefix != "001bc280"
	}
	newer := func(a, b asset) int { // negative when a ranks ahead of b
		if x, y := nft(a), nft(b); x != y {
			if x {
				return -1
			}
			return 1
		}
		switch {
		case a.slot == nil && b.slot != nil:
			return 1
		case a.slot != nil && b.slot == nil:
			return -1
		case a.slot != nil && *a.slot != *b.slot:
			return cmp.Compare(*b.slot, *a.slot)
		}
		if a.fetched != b.fetched {
			return cmp.Compare(b.fetched, a.fetched)
		}
		return cmp.Compare(b.name, a.name)
	}
	agreed, withToken := 0, 0
	for i := range 400 {
		policy := fmt.Sprintf("%056x", i+1)
		var assets []asset
		for n := range random.IntN(7) {
			a := asset{name: pick("000643b0", "000643B0", "000de140", "000DE140", "0014df10", "001bc280", "", "ab") + fmt.Sprintf("%04x", n), image: pick("", "ipfs://a", "ipfs://b", "ipfs://c", "ipfs://d")}
			a.unit = policy + a.name
			if random.IntN(12) != 0 {
				q := pick("1", "1", "1", "2", "0")
				a.qty = &q
			}
			if random.IntN(6) != 0 {
				s := int64(random.IntN(4))
				a.slot = &s
			}
			a.fetched = random.IntN(2)
			assets = append(assets, a)
			if _, err = outer.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,fetched_at,created_at_slot,image,body) VALUES('cardano',$1,$2,$3,$4,$5,$6,$7,'{}')`, a.unit, policy, a.name, a.qty, a.fetched, a.slot, a.image); err != nil {
				t.Fatal(err)
			}
		}
		var candidates []asset
		for _, a := range assets {
			if a.image != "" && !strings.HasPrefix(strings.ToLower(a.name), "000643b0") {
				candidates = append(candidates, a)
			}
		}
		slices.SortFunc(candidates, newer)
		want := latestMint{}
		if len(candidates) > 0 {
			want = latestMint{image: candidates[0].image, unit: candidates[0].unit, nft: nft(candidates[0])}
			if nft(candidates[0]) {
				for _, c := range candidates {
					if !nft(c) && c.slot != nil && candidates[0].slot != nil && *c.slot > *candidates[0].slot {
						withToken++
						break
					}
				}
			}
		}
		got, err := latestMintRow(ctx, outer, policy)
		if err != nil || got != want {
			t.Fatalf("policy %d: got %+v (%v), want %+v from %+v", i, got, err, want, assets)
		}
		agreed++
	}
	if agreed != 400 || withToken < 10 {
		t.Fatal("model cases missed the newer-token branch", agreed, withToken)
	}
}
