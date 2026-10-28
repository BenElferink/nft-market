package loadqualification

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// Fixture is a fixed local dataset, never an arbitrary row-count or SQL option.
type Fixture string

const (
	SmokeFixture     Fixture = "smoke"
	VolumeFixture    Fixture = "volume"
	SkewedFixture    Fixture = "skewed"
	MixedFixture     Fixture = "mixed"
	LargeRequests            = 320
	MixedRequests            = 512
	largeTimeout             = 175 * time.Second
	largeHTTPTimeout         = 60 * time.Second
)

type fixtureSpec struct {
	name                          Fixture
	rows, policies, wallets       int
	dominantRows, plannedRequests int
}

func ParseFixture(raw string) (Fixture, error) {
	f := Fixture(raw)
	if _, err := specification(f); err != nil {
		return "", err
	}
	return f, nil
}

func specification(f Fixture) (fixtureSpec, error) {
	switch f {
	case SmokeFixture:
		return fixtureSpec{f, 64, 4, 2, 16, 141}, nil
	case VolumeFixture:
		return fixtureSpec{f, 4096, 64, 64, 64, 237}, nil
	case SkewedFixture:
		return fixtureSpec{f, 4096, 64, 64, 3686, 237}, nil
	case MixedFixture:
		return fixtureSpec{f, 4096, 64, 64, 64, 397}, nil
	default:
		return fixtureSpec{}, errors.New("unknown local fixture")
	}
}

func LimitsForFixture(f Fixture) (Limits, error) {
	if _, err := specification(f); err != nil {
		return Limits{}, err
	}
	l := HardLimits()
	if f != SmokeFixture {
		l.TotalSeconds = int(largeTimeout / time.Second)
		l.HTTPSeconds = int(largeHTTPTimeout / time.Second)
		l.Requests = LargeRequests
	}
	if f == MixedFixture {
		l.TotalSeconds, l.HTTPSeconds, l.Requests = 205, 90, MixedRequests
	}
	return l, nil
}

func (s fixtureSpec) walletsForFixture() ([]string, error) {
	if s.name == SmokeFixture {
		// Preserve the exact original smoke addresses, including stake identity.
		first, err := cardano.FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
		if err != nil {
			return nil, err
		}
		second, err := cardano.FromKeys(strings.Repeat("33", 28), strings.Repeat("44", 28), "mainnet")
		return []string{first, second}, err
	}
	wallets := make([]string, s.wallets)
	for i := range wallets {
		var err error
		wallets[i], err = cardano.FromKeys(fmt.Sprintf("%056x", 1000+i), fmt.Sprintf("%056x", 2000+i), "mainnet")
		if err != nil {
			return nil, err
		}
	}
	return wallets, nil
}

func (s fixtureSpec) number(i int) string {
	if s.name == SmokeFixture {
		return fmt.Sprintf("%03d", i)
	}
	return fmt.Sprintf("%04d", i)
}

func (s fixtureSpec) policyNumber(i int) int {
	if s.name == SkewedFixture {
		if i < s.dominantRows {
			return 100
		}
		return 101 + (i-s.dominantRows)%63
	}
	return 100 + i%s.policies
}

func (s fixtureSpec) venue(i int) string {
	if s.name == SkewedFixture {
		if i < s.dominantRows {
			return "aggro"
		}
		return fixtureVenues[1+(i-s.dominantRows)%3]
	}
	return fixtureVenues[i%len(fixtureVenues)]
}

func (s fixtureSpec) identity(i int, wallets []string) fixtureIdentity {
	policy := fmt.Sprintf("%056x", s.policyNumber(i))
	asset := fmt.Sprintf("%04x", i)
	return fixtureIdentity{ID: "load-" + s.number(i), Venue: s.venue(i), Seller: wallets[i%s.wallets],
		Policy: policy, Unit: policy + asset, AssetName: asset, Quantity: "1", Name: "LoadAsset" + s.number(i), Price: "9007199254740993", OutputIndex: uint32(i)}
}

func (s fixtureSpec) listing(i int, wallets []string) store.Document {
	v := s.identity(i, wallets)
	return store.Document{"id": v.ID, "chain": "cardano", "venue": v.Venue, "name": v.Name, "image": "", "collectionPolicyId": v.Policy, "seller": v.Seller, "priceLovelace": v.Price,
		"asset": store.Document{"unit": v.Unit, "policyId": v.Policy, "assetName": v.AssetName, "quantity": v.Quantity},
		"utxo":  store.Document{"txHash": strings.Repeat("7", 64), "index": v.OutputIndex}, "listedAtMs": int64(1000)}
}

// These are fixed public keyset cursor fixtures, checked by the real parser.
// They are not returned-page continuity or a production snapshot claim.
func (s fixtureSpec) deepCursor(i int) (string, error) {
	var cursor = struct {
		Version int    `json:"v"`
		Kind    string `json:"kind"`
		Chain   string `json:"chain"`
		Venue   string `json:"venue"`
		Query   string `json:"q"`
		From    int64  `json:"from"`
		To      int64  `json:"to"`
		AsOf    int64  `json:"asOf"`
		At      int64  `json:"at"`
		ID      string `json:"id"`
	}{1, "listings", "cardano", "", "", 1000, 2000, 2000, 1000, "load-" + s.number(i)}
	raw, err := json.Marshal(cursor)
	if err != nil {
		return "", errors.New("local cursor unavailable")
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	from, asOf := int64(1000), int64(2000)
	if store.ValidateFeedPage("listings", store.FeedPageOptions{Cursor: encoded, From: &from, AsOf: &asOf, Limit: 4}) != nil {
		return "", errors.New("local cursor rejected")
	}
	return encoded, nil
}
