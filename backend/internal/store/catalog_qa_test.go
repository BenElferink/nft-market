package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

func catalogDB(t *testing.T) *DB {
	t.Helper()
	db, _ := integrationDB(t)
	return db
}
func catalogAsset(t *testing.T, db *DB, p, name, quantity, display, image string, slot int64) {
	t.Helper()
	if err := UpsertAsset(context.Background(), db.Pool, Document{"unit": p + name, "policyId": p, "assetName": name, "quantity": quantity, "name": display, "image": image, "createdAtSlot": slot, "fetchedAt": int64(1), "complete": true}); err != nil {
		t.Fatal(err)
	}
}
func refresh(t *testing.T, db *DB, p string) {
	t.Helper()
	if err := db.WithTx(context.Background(), func(tx pgx.Tx) error { return RefreshCollection(context.Background(), tx, p) }); err != nil {
		t.Fatal(err)
	}
}

func TestAssetStemMatchesAuditedTitleBoundaryFixtures(t *testing.T) {
	cases := map[string]string{"Clay #12": "Clay", "Cardano Kidz 3D #0008": "Cardano Kidz 3D", "DeathQueensCardsS1#10": "DeathQueensCardsS1", "MedicUkraine2022 #004 NFT": "MedicUkraine2022", "MedicUkraine2022 #013 cNFT": "MedicUkraine2022", "Monster Corp. [#0009]": "Monster Corp.", "Dorian Nakamoto #10/32": "Dorian Nakamoto", "Attack on Vitalik 001.0850": "Attack on Vitalik", "BabyAlien08122": "BabyAlien", "TikiCabales_Scribble_0017": "TikiCabales_Scribble", "HypeVoodoo_5": "HypeVoodoo", "EK BADGE G-01": "EK BADGE G", "Golden bull rider variant1": "Golden bull rider", "#5 Brush World DANTE 6/10": "Brush World DANTE", "PAVIA -218 -178": "PAVIA", "PAVIA 6 17": "PAVIA", "Guns N Roses M249": "Guns N Roses M249", "Cardano Potion 3": "Cardano Potion 3", "D20": "D20", "Golden Season 1": "Golden Season 1", "": "", "Monster #\u00a0123 NFT": "Monster"}
	for input, want := range cases {
		if got := AssetStem(input); got != want {
			t.Errorf("AssetStem(%q)=%q want=%q", input, got, want)
		}
	}
}

func TestCollectionAggregatesCIPIdentitiesNFTCountsMediaAndMintDates(t *testing.T) {
	db := catalogDB(t)
	p := strings.Repeat("a", 56)
	for _, row := range []struct {
		name, qty, display, image string
		slot                      int64
	}{{"000643b001", "1", "Reference should not rename", "ipfs://reference", 4492805}, {"000de14001", "1", "Clay #1", "ipfs://user", 4492800}, {"0014df1001", "7", "Clay #2", "ipfs://fungible", 4492801}, {"02", "1", "Clay #3", "ipfs://latest", 4492803}, {"03", "9", "Clay #4", "", 4492799}, {"04", "0", "Burned #1", "", 4492802}} {
		catalogAsset(t, db, p, row.name, row.qty, row.display, row.image, row.slot)
	}
	refresh(t, db, p)
	doc, err := db.Collection(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if Number(doc, "assetCount") != 3 || Number(doc, "nftCount") != 2 || Number(doc, "onChainAssetCount") != 5 || String(doc, "metadataStandard") != "cip-68" || String(doc, "title") != "Clay" || String(doc, "logo") != "ipfs://latest" || String(doc, "banner") != "ipfs://latest" || String(doc, "latestMintImage") != "ipfs://latest" {
		t.Fatalf("incorrect CIP catalog aggregate: %+v", doc)
	}
	if String(doc, "firstMintAt") != "2020-07-29T21:44:31.000Z" || String(doc, "lastMintAt") != "2020-07-29T21:44:56.000Z" {
		t.Fatalf("wrong mainnet era date mapping: %+v", doc)
	}
	var first, last *string
	var assets, nfts, raw int
	if err = db.Pool.QueryRow(context.Background(), "SELECT first_mint_at,last_mint_at,asset_count,nft_count,on_chain_asset_count FROM collections WHERE policy_id=$1", p).Scan(&first, &last, &assets, &nfts, &raw); err != nil {
		t.Fatal(err)
	}
	if first == nil || last == nil || *first != String(doc, "firstMintAt") || *last != String(doc, "lastMintAt") || assets != 3 || nfts != 2 || raw != 5 {
		t.Errorf("derived columns disagree with public body: first=%v last=%v counts=%d/%d/%d", first, last, assets, nfts, raw)
	}
	var stem string
	if err = db.Pool.QueryRow(context.Background(), "SELECT collection_stem FROM assets WHERE unit=$1", p+"02").Scan(&stem); err != nil || stem != "Clay" {
		t.Fatalf("asset display stem not stored: %q %v", stem, err)
	}
	catalogAsset(t, db, p, "02", "0", "Clay #3", "", 4492803)
	refresh(t, db, p)
	doc, err = db.Collection(context.Background(), p)
	if err != nil || Number(doc, "assetCount") != 2 || Number(doc, "nftCount") != 1 || Number(doc, "onChainAssetCount") != 4 {
		t.Fatalf("burn did not update live counts: %+v %v", doc, err)
	}
}

func TestDerivedCollectionPreservesOwnerLocksAndHandlesMissingOrConflictingNames(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "1", "Clay #1", "ipfs://first", 4492800)
	catalogAsset(t, db, p, "02", "1", "", "", 4492801)
	refresh(t, db, p)
	doc, err := db.Collection(ctx, p)
	if err != nil || String(doc, "title") != "Clay" {
		t.Fatalf("blank display name blocked shared title: %v %v", doc, err)
	}
	catalogAsset(t, db, p, "02", "1", "Other #2", "ipfs://new", 4492801)
	refresh(t, db, p)
	doc, err = db.Collection(ctx, p)
	if err != nil || String(doc, "title") != "Policy aaaaaaaa" {
		t.Fatalf("conflicting stems not reset to policy title: %v %v", doc, err)
	}
	if _, err = db.Pool.Exec(ctx, "UPDATE collections SET title_owner_set=true,media_owner_set=true,title='Owner title',logo='https://api.aggro.pro/media/owner',banner='https://api.aggro.pro/media/banner',body=body||jsonb_build_object('title','Owner title','logo','https://api.aggro.pro/media/owner','banner','https://api.aggro.pro/media/banner') WHERE policy_id=$1", p); err != nil {
		t.Fatal(err)
	}
	catalogAsset(t, db, p, "03", "1", "Newest #3", "ipfs://newest", 4492802)
	refresh(t, db, p)
	doc, err = db.Collection(ctx, p)
	if err != nil || String(doc, "title") != "Owner title" || String(doc, "logo") != "https://api.aggro.pro/media/owner" || String(doc, "banner") != "https://api.aggro.pro/media/banner" || String(doc, "latestMintImage") != "ipfs://newest" {
		t.Fatalf("derived refresh overwrote owner settings: %+v %v", doc, err)
	}
}

func TestConcurrentDerivedRefreshesIncludeEveryCommittedAsset(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	if err := EnsureCollection(ctx, db.Pool, p); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, name := range []string{"01", "02"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			err := db.WithTx(ctx, func(tx pgx.Tx) error {
				if err := UpsertAsset(ctx, tx, Document{"unit": p + name, "quantity": "1", "name": "Clay #" + name, "image": "", "createdAtSlot": int64(4492800)}); err != nil {
					return err
				}
				return RefreshCollection(ctx, tx, p)
			})
			if err != nil {
				t.Error(err)
			}
		}(name)
	}
	wg.Wait()
	doc, err := db.Collection(ctx, p)
	if err != nil || Number(doc, "nftCount") != 2 || Number(doc, "assetCount") != 2 || String(doc, "title") != "Clay" {
		t.Fatalf("concurrent refresh lost committed data: %+v %v", doc, err)
	}
}

func TestTopSoldUsesHighestSalePerUnitWithinEachWindow(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "1", "Clay #1", "", 4492800)
	refresh(t, db, p)
	now := time.Now().UTC()
	for _, sale := range []struct {
		id, name, price string
		age             time.Duration
	}{{"recent-a", "01", "10", time.Hour}, {"high-a", "01", "9007199254740993", 3 * 24 * time.Hour}, {"older-a", "01", "9007199254740994", 40 * 24 * time.Hour}, {"recent-b", "02", "100", time.Hour}, {"ancient-c", "03", "5", 400 * 24 * time.Hour}} {
		at := now.Add(-sale.age)
		body := Document{"id": sale.id, "chain": "cardano", "venue": "aggro", "asset": Document{"unit": p + sale.name, "policyId": p, "assetName": sale.name, "quantity": "1"}, "name": sale.name, "image": "", "collectionPolicyId": p, "priceLovelace": sale.price, "soldAt": at.Format(time.RFC3339Nano)}
		if _, err := db.Pool.Exec(ctx, "INSERT INTO sales(chain,id,collection_policy_id,unit,price_lovelace,sold_at_ms,body) VALUES('cardano',$1,$2,$3,$4,$5,$6::jsonb)", sale.id, p, p+sale.name, sale.price, at.UnixMilli(), JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.RefreshHome(ctx); err != nil {
		t.Fatal(err)
	}
	home, err := db.Home(ctx)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(home)
	var wire struct {
		TopSold        map[string][]Document `json:"topSold"`
		TopCollections map[string][]Document `json:"topCollections"`
		Volume24       string                `json:"volume24hLovelace"`
		LastSaleAt     int64                 `json:"lastSaleAt"`
	}
	if err = json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	for days, want := range map[string][]string{"1": {"recent-b", "recent-a"}, "7": {"high-a", "recent-b"}, "30": {"high-a", "recent-b"}, "90": {"older-a", "recent-b"}, "0": {"older-a", "recent-b", "ancient-c"}} {
		rows := wire.TopSold[days]
		if len(rows) != len(want) {
			t.Errorf("window %s rows=%v", days, rows)
			continue
		}
		for i, id := range want {
			if String(rows[i], "id") != id {
				t.Errorf("window %s position %d got=%s want=%s", days, i, String(rows[i], "id"), id)
			}
		}
	}
	if wire.LastSaleAt < now.Add(-2*time.Hour).UnixMilli() || len(wire.TopCollections["0"]) != 1 || Number(wire.TopCollections["0"][0], "salesCount") != 5 {
		t.Fatalf("all-time window or last sale wrong: %s", encoded)
	}
	if wire.Volume24 != "110" || String(wire.TopSold["7"][0], "priceLovelace") != "9007199254740993" || Number(wire.TopCollections["7"][0], "salesCount") != 3 {
		t.Fatalf("rollup amounts/counts changed: %s", encoded)
	}
}

func TestCreationSlotIsPreservedWhenMetadataRefreshMovesUTxO(t *testing.T) {
	db := catalogDB(t)
	p := strings.Repeat("a", 56)
	name := hex.EncodeToString([]byte("Clay"))
	catalogAsset(t, db, p, name, "1", "Clay #1", "", 4492800)
	catalogAsset(t, db, p, name, "1", "Clay #1", "", 4493800)
	refresh(t, db, p)
	doc, err := db.Collection(context.Background(), p)
	if err != nil || String(doc, "firstMintAt") != "2020-07-29T21:44:51.000Z" || String(doc, "lastMintAt") != "2020-07-29T21:44:51.000Z" {
		t.Fatalf("metadata refresh changed mint origin: %+v %v", doc, err)
	}
}

func TestCollectionCommonWordsAreConservative(t *testing.T) {
	for _, row := range []struct{ first, last, want string }{
		{"Berry Alba", "Berry Zebra", "Berry"},
		{"Berry Alba", "Berry Albatross", "Berry"},
		{"Blue Berry Alba", "Blue Berry Zebra", "Blue Berry"},
		{"Berry_Alba", "Berry_Zebra", "Berry"},
		{"Berry", "Berry Blue", ""},
		{"Berry", "BerryBlue", ""},
		{"Berry Alba", "Berry_Zebra", ""},
		{"Apple", "Applet", ""},
		{"Red Berry", "Blue Berry", ""},
		{"NFT Alba", "NFT Zebra", ""},
		{"12 Alba", "12 Zebra", ""},
		{"A Alba", "A Zebra", ""},
		{"Étoile Rouge", "Étoile Verte", "Étoile"},
		{"星空 赤", "星空 青", ""},
		{"星空の猫 赤", "星空の猫 青", "星空の猫"},
		{"", "Berry Alba", ""},
		{"ChilledKong", "ChilledKong8888", "ChilledKong"},
		{"Ada Realm Plot x:-1 y:5", "Ada Realm Plot x:9 y:-1", "Ada Realm Plot"},
		{"HOSKY C(ash Grab)NFT 1", "HOSKY C(ash Grab)NFT 99", "HOSKY C(ash Grab)NFT"},
		{"HOSKY C(ash Grab)NFT 2282", "HOSKY C(ash Grab)NFT 2999", "HOSKY C(ash Grab)NFT"},
		{"Kong1", "Kong9", "Kong"},
		{"Kong", "Kongz 1", ""},
		{"Berry 1", "Berry_9", ""},
		{"Plot x:1", "Plot x:9", "Plot"},
		{"Plot x:10", "Plot x:19", "Plot"},
		{"Area51 Alien", "Area51 Base", "Area51"},
		{"D20", "D6", ""},
		{"Kong 1", "Promo", ""},
		{"Kong1", "Kong19", "Kong"},
		{"Area51", "Area519", "Area"},
		{"Tile row:1", "Tile row:9", "Tile"},
		{"Tile #1", "Tile #9", "Tile"},
		{"Web3Kitty", "Web3Kitty 12", ""},
		{"Area51", "Area51 Base", ""},
		{"Area51 Alien", "Area51Base", ""},
		{"CryptoD20 Red", "CryptoD20Blue", ""},
		{"Part I: Co", "Part I: Zeta", "Part I"},
		{"Gen 2: Co", "Gen 2: Zeta", "Gen 2"},
		{"Cat Is: 1", "Cat Is: 9", "Cat Is"},
		{"Cats – Red", "Cats – Blue", "Cats"},
		{"Cats — Red", "Cats — Blue", "Cats"},
		{"Cats • Red", "Cats • Blue", "Cats"},
		{"Cats · Red", "Cats · Blue", "Cats"},
		{"Cats ｜ Red", "Cats ｜ Blue", "Cats"},
		{"Cats \"Red\"", "Cats \"Blue\"", "Cats"},
		{"Cats 'Red'", "Cats 'Blue'", "Cats"},
		{"Cats “Red”", "Cats “Blue”", "Cats"},
		{"Cats ! 1", "Cats ! 9", "Cats"},
		{"Cats $ 1", "Cats $ 9", "Cats"},
		{"Cats № 1", "Cats № 9", "Cats"},
		{"Ada Realm Plot x:-27 y:75", "Ada Realm Plot x:-1 y:5", "Ada Realm Plot"},
		{"Ada Realm Plot x:-27 y:75", "Ada Realm Plot x:-27 y:9", "Ada Realm Plot"},
		{"Plot x: -1", "Plot x: -9", "Plot"},
		{"Plot (x:1)", "Plot (x:9)", "Plot"},
		{"Plot ID: #A1", "Plot ID: #B2", "Plot"},
		{"HOSKY C(ash Grab)NFT 1", "HOSKY C(ash Grab)NFT 9", "HOSKY C(ash Grab)NFT"},
		{"Plot (Red) 1", "Plot (Red) 9", "Plot (Red)"},
		{"Dragon Ball Z: Goku", "Dragon Ball Z: Vegeta", "Dragon Ball Z"},
		{"Mega Man X: Zero", "Mega Man X: Sigma", "Mega Man X"},
		{"Project X: Alpha", "Project X: Beta", "Project X"},
		{"Generation Y: Red", "Generation Y: Blue", "Generation Y"},
		{"Team No: Alpha", "Team No: Beta", "Team No"},
		{"Cardano ID: Alpha", "Cardano ID: Beta", "Cardano ID"},
		{"Gen X: 12", "Gen X: 99", "Gen X"},
		{"Grid X:1 Y:2", "Grid X:3 Y:9", "Grid"},
		// archived NFT-492: a stray edition letter or label cut directly before digits.
		{"Karavahana p2", "Karavahana p7", "Karavahana"}, // real asset names (3db92e8f)
		{"DPGenesis D1", "DPGenesis D9", "DPGenesis"},    // real: "DPGenesis D1 03116" (164da077)
		// Real names from the public API (policy prefix in the archived NFT-492 manifest).
		{"spacecoins ODYSSEY v1", "spacecoins ODYSSEY v10", "spacecoins ODYSSEY"},                                      // 0815a731
		{"Facing Infinity V1 [Bokeh-Vision]", "Facing Infinity V3 [Bokeh-Vision]", "Facing Infinity"},                  // 17ca7d51
		{"VR Party Season Pass B2236", "VR Party Season Pass B2284", "VR Party Season Pass"},                           // 2649cb2c
		{"Karavahana p10", "Karavahana p9", "Karavahana"},                                                              // 342155f7
		{"NOIRBLOCK#A", "NOIRBLOCK#A104", "NOIRBLOCK"},                                                                 // 40a16dae
		{"Skull-Jammiez V1", "Skull-Jammiez V7 [Bokeh-Vision]", "Skull-Jammiez"},                                       // 4323bc00
		{"“Painfully Beautiful” (1 of 19)", "“Painfully Beautiful” (Original)", "Painfully Beautiful"},                 // 456e0de4
		{"Thai Smile Elephant C1001", "Thai Smile Elephant C1140", "Thai Smile Elephant"},                              // 514b951c
		{"Title certificate N27C1 - Pablo van Vinci", "Title certificate N7C1 - Pablo van Vinci", "Title certificate"}, // 59200521
		{"King Charles S", "King Charles S1", "King Charles"},                                                          // 7fef75a0
		{"Eudaimonia W1001", "Eudaimonia W1048", "Eudaimonia"},                                                         // 8f43df9d
		{"SparKs No1", "SparKs No2", "SparKs"},                                                                         // 95ae5f80
		{"aeoniumsky TM", "aeoniumsky TM17", "aeoniumsky TM"},                                                          // 13e22a7a stays
		{"spacecoins ODYSSEY v1", "spacecoins ODYSSEY v9", "spacecoins ODYSSEY"},
		{"Facing Infinity V1", "Facing Infinity V30", "Facing Infinity"},
		{"NOIRBLOCK#A1", "NOIRBLOCK#A9", "NOIRBLOCK"},
		{"Skull-Jammiez V1", "Skull-Jammiez V9", "Skull-Jammiez"},
		{"King Charles S1", "King Charles S99", "King Charles"},
		{"SparKs No1", "SparKs No9", "SparKs"},
		{"SparKs Nr1", "SparKs Nr9", "SparKs"},
		{"Plot Row1", "Plot Row9", "Plot"},
		{"X A1", "X A9", ""},
		{"“Painfully Beautiful", "“Painfully Beauty", "Painfully"},
		{"“Painfully Beautiful 1", "“Painfully Beautiful 9", "Painfully Beautiful"},
		{"“Quoted” Cats 1", "“Quoted” Cats 9", "“Quoted” Cats"},
		{"Cardi-B1", "Cardi-B9", "Cardi-B"},
		{"He's1", "He's9", "He's"},
		{"D.O.C1", "D.O.C9", "D.O.C"},
		{"Dragon Ball Z 1", "Dragon Ball Z 9", "Dragon Ball Z"},
		{"Convict Kitty1", "Convict Kitty9", "Convict Kitty"},
		{"Set free1", "Set free9", "Set free"},
	} {
		if got := commonCollectionStem(row.first, row.last); got != row.want {
			t.Errorf("commonCollectionStem(%q,%q)=%q want %q", row.first, row.last, got, row.want)
		}
	}
}

func TestCollectionSharedWordsRefreshNewAssetsBurnsAndOwnerTitle(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := "b863bc7369f46136ac1048adb2fa7dae3af944c3bbb2be2f216a8d4f"
	check := func(want string) {
		t.Helper()
		refresh(t, db, p)
		doc, err := db.Collection(ctx, p)
		if err != nil || String(doc, "title") != want {
			t.Fatalf("collection title=%v want %q (%v)", doc, want, err)
		}
	}
	catalogAsset(t, db, p, "01", "1", "Berry Alba", "", 4492800)
	check("Berry Alba") // Preserve the existing singleton metadata name.
	catalogAsset(t, db, p, "02", "1", "Berry Amethyst", "", 4492801)
	catalogAsset(t, db, p, "03", "1", "Berry Aquamarine", "", 4492802)
	catalogAsset(t, db, p, "04", "1", "", "", 4492803)
	catalogAsset(t, db, p, "000643b001", "1", "Reference unrelated", "", 4492804)
	check("Berry")
	catalogAsset(t, db, p, "05", "1", "Other Name", "", 4492805)
	check("Policy b863bc73")
	catalogAsset(t, db, p, "05", "0", "Other Name", "", 4492805)
	check("Berry")
	// A substring-only middle row must defeat an otherwise plausible title.
	catalogAsset(t, db, p, "06", "1", "BerryXYZ", "", 4492806)
	check("Policy b863bc73")
	if _, err := db.Pool.Exec(ctx, "UPDATE collections SET title_owner_set=true,title='Chosen title' WHERE policy_id=$1", p); err != nil {
		t.Fatal(err)
	}
	catalogAsset(t, db, p, "07", "1", "Unrelated", "", 4492807)
	check("Chosen title")
}

// archived NFT-440: names reported on aggro.pro, end to end through UpsertAsset
// (AssetStem) and the collection refresh.
func TestCollectionTitlesForReportedCollections(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	for _, row := range []struct {
		policy string
		names  []string
		want   string
	}{
		{"c56d4cceb8a8550534968e1bf165137ca41e908d2d780cc1402079bd", []string{"ChilledKong", "ChilledKong1000", "ChilledKong8888", "ChilledKong2"}, "ChilledKong"},
		{"b5240b3ae40bca2cc56b0fdfd7553724ccd18c56a98937d6b6f76265", []string{"Ada Realm Plot x:-27 y:75", "Ada Realm Plot x:9 y:-1", "Ada Realm Plot x:-1 y:5"}, "Ada Realm Plot"},
		{"a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1", []string{"HOSKY C(ash Grab)NFT 2282", "HOSKY C(ash Grab)NFT 17", "HOSKY C(ash Grab)NFT 9031"}, "HOSKY C(ash Grab)NFT"},
		{"a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2", []string{"Lonely Piece"}, "Lonely Piece"},
		{"a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3", []string{"Kong 1", "Promo"}, "Policy a3a3a3a3"},
	} {
		for i, name := range row.names {
			catalogAsset(t, db, row.policy, fmt.Sprintf("%02x", i+1), "1", name, "", int64(4492800+i))
		}
		// A CIP-68 reference token never takes part in the title.
		catalogAsset(t, db, row.policy, "000643b0ff", "1", "Reference unrelated", "", 4492900)
		refresh(t, db, row.policy)
		doc, err := db.Collection(ctx, row.policy)
		if err != nil || String(doc, "title") != row.want {
			t.Errorf("%s title=%q want %q (%v)", row.policy[:8], String(doc, "title"), row.want, err)
		}
	}
}

// A derived title never ends in an unbalanced or non-word rune and is a
// word-bounded prefix of every stem in the sorted range.
func TestCommonCollectionStemProperties(t *testing.T) {
	pieces := []string{"Cats", "Kong", "Plot", "Ada", "Realm", "x:", "y:", "ID:", "#", "-", "1", "9", "27", "A", "b", " ", " ", "(", ")", "[", "]", "\"", "'", "–", "•", "!", "$", "№", ":", "_", "Web3", "é", "ñ"}
	seed := uint64(88172645463325252)
	next := func(n int) int {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return int(seed % uint64(n))
	}
	stem := func() string {
		var b strings.Builder
		for i, n := 0, 1+next(7); i < n; i++ {
			b.WriteString(pieces[next(len(pieces))])
		}
		return strings.Join(strings.Fields(b.String()), " ")
	}
	for i := 0; i < 200000; i++ {
		var stems []string
		for j, n := 0, 2+next(3); j < n; j++ {
			stems = append(stems, stem())
		}
		first, last := stems[0], stems[0]
		for _, s := range stems {
			first, last = min(first, s), max(last, s)
		}
		title := commonCollectionStem(first, last)
		if title == "" {
			continue
		}
		if first == last {
			continue
		}
		end, _ := utf8.DecodeLastRuneInString(title)
		if !stemWordRune(end) {
			opener, ok := closingBracket[end]
			if !ok || strings.Count(title, string(opener)) < strings.Count(title, string(end)) {
				t.Fatalf("%q,%q -> %q ends in a non-word or unbalanced rune", first, last, title)
			}
		}
		for _, s := range []string{first, last} {
			if !strings.HasPrefix(s, title) {
				t.Fatalf("%q,%q -> %q is not a prefix of %q", first, last, title, s)
			}
			rest, _ := utf8.DecodeRuneInString(s[len(title):])
			if rest != utf8.RuneError && (unicode.IsLetter(rest) || unicode.IsMark(rest)) {
				t.Fatalf("%q,%q -> %q cuts inside a word of %q", first, last, title, s)
			}
		}
	}
}

// A word-valued "Title L: Word" never loses its label L.
func TestWordValuedLabelIsKept(t *testing.T) {
	for _, label := range []string{"X", "Y", "Z", "x", "y", "ID", "id", "No", "Nr", "Num", "Lat", "Lon", "Lng", "Row", "Col", "I", "Q"} {
		for _, words := range [][2]string{{"Alpha", "Beta"}, {"Goku", "Vegeta"}, {"Red", "Blue"}} {
			first, last := "Title "+label+": "+words[0], "Title "+label+": "+words[1]
			if first > last {
				first, last = last, first
			}
			if got, want := commonCollectionStem(first, last), "Title "+label; got != want {
				t.Errorf("commonCollectionStem(%q,%q)=%q want %q", first, last, got, want)
			}
		}
	}
}

func TestDeriveCollectionTitleMatchesRefreshRules(t *testing.T) {
	p := "c56d4cceb8a8550534968e1bf165137ca41e908d2d780cc1402079bd"
	for _, row := range []struct {
		stems      int
		stem, a, b string
		want       string
	}{
		{1, "Solo", "Solo", "Solo", "Solo"},
		{2, "Kong", "ChilledKong", "ChilledKong8888", "ChilledKong"},
		{2, "", "Kong 1", "Promo", "Policy c56d4cce"},
		{0, "", "", "", "Policy c56d4cce"},
	} {
		if got := DeriveCollectionTitle(p, row.stems, row.stem, row.a, row.b); got != row.want {
			t.Errorf("DeriveCollectionTitle(%d,%q,%q,%q)=%q want %q", row.stems, row.stem, row.a, row.b, got, row.want)
		}
	}
}
