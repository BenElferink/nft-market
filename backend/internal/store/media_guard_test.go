package store

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const guardGateway = "https://gateway.pinata.cloud/ipfs/"

// #289: listings, offers and sales never store the Pinata gateway form, on the
// insert or on the ON CONFLICT update path. A listing snapshotted while its asset
// was in gateway form used to carry that form into activity and sales.
func TestMarketWritersSwapGatewayMedia(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("f", 56)
	unit := p + "01"
	media := func(cid string) (string, []any) {
		return guardGateway + cid + "/a%20b.png#f", []any{map[string]any{"src": guardGateway + cid + "/a%20b.png#f"}, map[string]any{"src": "https://cdn.example/x.png"}}
	}
	asset := func() Document { return Document{"unit": unit, "policyId": p, "assetName": "01", "quantity": "1"} }
	writers := []struct {
		table string
		write func(cid string) error
	}{
		{"listings", func(cid string) error {
			image, files := media(cid)
			return UpsertListing(ctx, db.Pool, Document{"id": "l1", "chain": "cardano", "venue": "aggro", "asset": asset(), "collectionPolicyId": p, "priceLovelace": "5", "seller": "seller", "name": "n", "image": image, "files": files}, "guard")
		}},
		{"offers", func(cid string) error {
			image, files := media(cid)
			return UpsertOffer(ctx, db.Pool, Document{"id": "o1", "kind": "asset", "policyId": p, "unit": unit, "chain": "cardano", "venue": "aggro", "amountLovelace": "5", "offeror": "offeror", "image": image, "files": files}, "guard")
		}},
		{"sales", func(cid string) error {
			image, files := media(cid)
			return UpsertSale(ctx, db.Pool, Document{"id": "s1", "venue": "aggro", "asset": asset(), "collectionPolicyId": p, "priceLovelace": "5", "soldAtMs": int64(1000), "name": "n", "image": image, "files": files})
		}},
	}
	for _, w := range writers {
		for _, cid := range []string{"QmInsert", "QmConflict"} { // insert, then the ON CONFLICT update
			if err := w.write(cid); err != nil {
				t.Fatal(w.table, cid, err)
			}
			var image, src0, src1, body string
			if err := db.Pool.QueryRow(ctx, `SELECT body->>'image',body->'files'->0->>'src',body->'files'->1->>'src',body::text FROM `+w.table+` WHERE chain='cardano' AND id=$1`, map[string]string{"listings": "l1", "offers": "o1", "sales": "s1"}[w.table]).Scan(&image, &src0, &src1, &body); err != nil {
				t.Fatal(w.table, cid, err)
			}
			want := "ipfs://" + cid + "/a%20b.png#f"
			if image != want || src0 != want || src1 != "https://cdn.example/x.png" || strings.Contains(body, "gateway.pinata.cloud") {
				t.Fatalf("%s %s stored image=%q src0=%q src1=%q", w.table, cid, image, src0, src1)
			}
		}
	}
}

// #289: every INSERT into a table holding catalogue or market media, and every
// UPDATE of assets, is made from a function that applies SwapGatewayMedia, so the
// guarantee doesn't depend on each caller normalizing first.
func TestMediaTableWritersApplyGatewayGuard(t *testing.T) {
	write := regexp.MustCompile(`(?i)(INSERT INTO (assets|listings|offers|sales|activity)\s*\(|UPDATE assets SET)`)
	// Writers that never carry media from an outside source.
	allowed := map[string]string{
		"rehearsal/fixture.go:Seed": "synthetic local fixture",
	}
	found := map[string]bool{}
	for _, dir := range []string{".", "../indexer", "../api", "../rehearsal", "../maintenance", "../../cmd/backend"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, src, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				text := string(src[fset.Position(fn.Pos()).Offset:fset.Position(fn.End()).Offset])
				if !write.MatchString(text) {
					continue
				}
				key := filepath.Base(filepath.Dir(path)) + "/" + filepath.Base(path) + ":" + fn.Name.Name
				if filepath.Dir(path) == "." {
					key = "store/" + filepath.Base(path) + ":" + fn.Name.Name
				}
				found[key] = true
				if _, ok := allowed[key]; ok {
					continue
				}
				if !strings.Contains(text, "SwapGatewayMedia(") {
					t.Errorf("%s writes a media table without SwapGatewayMedia", key)
				}
			}
		}
	}
	for _, key := range []string{"store/catalog.go:UpsertAssetInserted", "store/catalog.go:UpsertListing", "store/catalog.go:UpsertOffer", "store/market_members.go:UpsertSale", "indexer/market.go:PersistEvent", "indexer/history_metadata_repair.go:updateRepairedAsset"} {
		if !found[key] {
			t.Errorf("scan missed %s", key)
		}
	}
	for key := range allowed {
		if !found[key] {
			t.Errorf("stale allowlist entry %s", key)
		}
	}
}
