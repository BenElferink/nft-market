package store

import (
	"context"
	"sort"
	"testing"
	"time"
)

// seedScalePolicy writes a Hosky-sized policy in bulk: n NFTs, every 100th one
// listed, plus noise policies so the table and its indexes are not one policy.
func seedScalePolicy(t *testing.T, db *DB, p string, n, noise int) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,fetched_at,created_at_slot,name,image,collection_stem,body)
 SELECT 'cardano',$1||h,$1,h,'1',true,i,i,'Scale #'||i,'ipfs://QmScale'||i,'Scale',
  jsonb_build_object('unit',$1||h,'policyId',$1,'assetName',h,'quantity','1','name','Scale #'||i,'image','ipfs://QmScale'||i,'complete',true,
   'description','A synthetic asset','files',jsonb_build_array(jsonb_build_object('src','ipfs://QmScale'||i,'mediaType','image/png')),
   'traits',jsonb_build_array(jsonb_build_object('trait','Background','value',(ARRAY['Blue','Red','Green','Gold'])[1+i%4]),
    jsonb_build_object('trait','Rank','value',CASE WHEN i%1000=7 THEN 'Rare' ELSE 'Common' END)))
 FROM generate_series(1,$2::int) i, LATERAL (SELECT lpad(to_hex(i),8,'0') h) x`, p, n); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,fetched_at,created_at_slot,name,image,collection_stem,body)
 SELECT 'cardano',q||h,q,h,'1',true,i,i,'Noise #'||i,'','Noise',jsonb_build_object('unit',q||h,'policyId',q,'assetName',h,'quantity','1','name','Noise #'||i,
  'traits',jsonb_build_array(jsonb_build_object('trait','Background','value','Blue'))) FROM generate_series(1,$1::int) i,
 LATERAL (SELECT lpad(to_hex(i%40),56,'c') q, lpad(to_hex(i),8,'0') h) x`, noise); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,run_id,body)
 SELECT 'cardano','scale-'||i,$1,$1||h,'seller',(1000000+(i*7919)%5000000)::numeric,i,'scale',
  jsonb_build_object('id','scale-'||i,'chain','cardano','venue',CASE WHEN i%300=0 THEN 'jpg-v2' ELSE 'aggro' END,
   'asset',jsonb_build_object('unit',$1||h,'policyId',$1,'assetName',h,'quantity','1'),'collectionPolicyId',$1,
   'priceLovelace',(1000000+(i*7919)%5000000)::text,'seller','seller','utxo',jsonb_build_object('txHash',repeat('e',64),'index',i))
 FROM generate_series(100,$2::int,100) i, LATERAL (SELECT lpad(to_hex(i),8,'0') h) x`, p, n); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `ANALYZE assets; ANALYZE listings; ANALYZE market_order_members`); err != nil {
		t.Fatal(err)
	}
	refresh(t, db, p)
}

func timeDesk(t *testing.T, db *DB, p string, o BrowseOptions, runs int) (Document, time.Duration) {
	t.Helper()
	var out Document
	took := make([]time.Duration, 0, runs)
	for range runs {
		start := time.Now()
		page, err := db.BrowseDesk(context.Background(), p, o)
		took = append(took, time.Since(start))
		if err != nil {
			t.Logf("%+v: %v after %s", o, err, took[len(took)-1].Round(time.Millisecond))
			return Document{"listings": []Document{}}, took[len(took)-1]
		}
		out = page
	}
	sort.Slice(took, func(i, j int) bool { return took[i] < took[j] })
	return out, took[len(took)*95/100]
}
