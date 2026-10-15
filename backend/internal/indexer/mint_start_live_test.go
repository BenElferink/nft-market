package indexer

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// Explicit opt-in, read-only provider verification; never uses wallet keys,
// changes PostgreSQL, creates releases, evaluates, or submits transactions.
func TestReadOnlyMainnetNativeAssetStart(t *testing.T) {
	if os.Getenv("NFT_MARKET_MAINNET_PROVIDER_QA") != "true" {
		t.Skip("read-only live provider check not requested")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := provider.New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: os.Getenv("OGMIOS_URL"), OgmiosKey: os.Getenv("OGMIOS_API_KEY")})
	var genesis store.Document
	if err := c.RPC(ctx, "queryNetwork/genesisConfiguration", store.Document{"era": "shelley"}, &genesis); err != nil || store.Number(genesis, "networkMagic") != 764824073 {
		t.Fatal("mainnet genesis identity failed", err)
	}
	s, err := c.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := nativeAssetStart("mainnet")
	result, err := s.Call(ctx, "findIntersection", store.Document{"points": []any{store.Document{"slot": start.Slot, "id": start.Hash}}})
	if err != nil {
		t.Fatal(err)
	}
	point := mapOf(result["intersection"])
	if store.Number(point, "slot") != start.Slot || store.String(point, "id") != start.Hash {
		t.Fatal("historical checkpoint did not intersect mainnet")
	}
	for i := 0; i < 2; i++ {
		result, err = s.Call(ctx, "nextBlock", store.Document{})
		if err != nil {
			t.Fatal(err)
		}
		if store.String(result, "direction") == "backward" {
			point = mapOf(result["point"])
			if i != 0 || store.Number(point, "slot") != start.Slot || store.String(point, "id") != start.Hash {
				t.Fatal("unexpected provider rollback")
			}
			continue
		}
		block, err := ParseBlock(mapOf(result["block"]))
		if err != nil || block.Height != start.Height+1 || block.Ancestor != start.Hash || store.String(mapOf(result["block"]), "era") != "mary" {
			t.Fatal("first native-token-era successor mismatch", err)
		}
		t.Logf("mainnet native-token history starts at verified height %d / slot %d / block %s", block.Height, block.Slot, block.Hash)
		return
	}
	t.Fatal("provider did not return the first Mary block")
}
