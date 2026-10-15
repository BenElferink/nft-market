package transactions

import (
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
)

func TestSettlementMinimumMatchesActualBrowserOutputEncoding(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/parity/settlement-minimums.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Address           string
		Role              byte
		Lovelace, Minimum string
	}
	if err = json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	c := &check{protocol: provider.Protocol{CoinsPerUtxoByte: "4310"}}
	for _, v := range vectors {
		actual, err := c.minimumTagged(v.Address, mustAmount(v.Lovelace), v.Role)
		if err != nil || actual.String() != v.Minimum {
			t.Fatalf("SDK minimum differs for role %d: actual=%v expected=%s err=%v", v.Role, actual, v.Minimum, err)
		}
	}
	// A royalty that fit the old flat tag is too small for the nested reference.
	c.s = Service{Network: "mainnet"}
	record := &cardano.Registry{Owner: strings.Repeat("11", 28), Stake: strings.Repeat("22", 28), RoyaltyBPS: 500}
	minimum, err := c.minimumTagged(vectors[4].Address, big.NewInt(1500000), 1)
	if err != nil {
		t.Fatal(err)
	}
	price := new(big.Int).Mul(new(big.Int).Sub(minimum, big.NewInt(1)), big.NewInt(20))
	if c.fillable(price, record, vectors[4].Address, big.NewInt(2000000), 0) == nil {
		t.Fatal("accepted unfillable royalty below the real SDK minimum")
	}
	price.Add(price, big.NewInt(20))
	if err = c.fillable(price, record, vectors[4].Address, big.NewInt(2000000), 0); err != nil {
		t.Fatalf("rejected exact minimum royalty: %v", err)
	}
}
