package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func legacyJPGEngine() *Engine {
	return &Engine{Provider: &provider.Client{Config: config.Config{Public: config.Public{Network: "mainnet"}}}, Venues: []Venue{{Venue: "jpg-v2", Address: cardano.LegacyJPGAddress}}}
}

func TestLegacyJPGRetainedBuysReachSaleEvents(t *testing.T) {
	var fixtures []struct {
		Match    provider.Match
		Datum    string
		Produced []provider.Match
	}
	raw, err := os.ReadFile("testdata/legacy-jpg-spends.json")
	if err != nil || json.Unmarshal(raw, &fixtures) != nil {
		t.Fatal("retained spends unavailable", err)
	}
	for i, fixture := range fixtures {
		m := fixture.Match
		m.Datum = fixture.Datum
		e := legacyJPGEngine()
		proof, err := e.spendEvidence(context.Background(), m, "jpg-v2", fixture.Produced)
		if err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			if proof.Action != "" {
				t.Fatal("retained relisting became a sale")
			}
			continue
		}
		listing, _, err := cardano.DecodeMarket("jpg-v2", m.UTxO(), "mainnet", nil)
		if err != nil || listing == nil || proof.Action != "buy" {
			t.Fatal("retained purchase lost", i, proof, err)
		}
		outputs := []TxOutput{}
		for _, row := range fixture.Produced {
			units := []string{}
			for _, asset := range row.UTxO().Assets {
				units = append(units, asset.Unit)
			}
			outputs = append(outputs, TxOutput{Address: row.Address, Lovelace: coins(row.UTxO()), Units: units})
		}
		events := EventsFromSpend(m.Spent.TxHash, time.Unix(0, 0), []store.Document{listing}, nil, nil, nil, outputs, e.Venues, map[string]SpendEvidence{store.String(listing, "id"): proof})
		if len(events) != 1 || store.String(events[0], "kind") != "sale" || store.String(events[0], "amountLovelace") != store.String(listing, "priceLovelace") {
			t.Fatal("payment proof did not reach gross-price sale event", events)
		}
	}
}

func legacyJPGSpend(t *testing.T, price uint64, rate uint64) (*Engine, provider.Match, []provider.Match) {
	t.Helper()
	e := legacyJPGEngine()
	m := marketMatch(t, "41", 0, strings.Repeat("b", 64))
	m.Address = cardano.LegacyJPGAddress
	m.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), price, bytes.Repeat([]byte{0xaa}, 28), []byte{0x41}, bytes.Repeat([]byte{0x33}, 28), rate}})
	m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
	seller, _ := cardano.FromKeys(strings.Repeat("11", 28), "", "mainnet")
	royalty, _ := cardano.FromKeys(strings.Repeat("33", 28), "", "mainnet")
	market, _ := cardano.FromKeys(cardano.LegacyJPGMarketplaceKey, "", "mainnet")
	buyer, _ := cardano.FromKeys(strings.Repeat("22", 28), "", "mainnet")
	p := new(big.Int).SetUint64(price)
	fee := legacyJPGFee(p, big.NewInt(20))
	roy := new(big.Int)
	if rate > 0 {
		roy = legacyJPGFee(p, new(big.Int).SetUint64(rate))
	}
	net := new(big.Int).Sub(new(big.Int).Sub(p, fee), roy)
	// For non-integral fees each validator inequality rounds independently.
	if price == 60000001 && rate == 50 {
		net.SetInt64(55800001)
	}
	out := []provider.Match{taggedMatch(t, m, 0, 0, seller, net.String(), nil), taggedMatch(t, m, 1, 0, market, fee.String(), nil), taggedMatch(t, m, 2, 0, royalty, roy.String(), nil), taggedMatch(t, m, 3, 0, buyer, "2000000", map[string]json.Number{strings.Repeat("aa", 28) + ".41": "1"})}
	return e, m, out
}

func TestLegacyJPGPaymentBoundaries(t *testing.T) {
	for _, scenario := range []string{"zero-royalty", "fractional-fee", "fractional-seller-underpaid", "fractional-market-underpaid", "fractional-royalty-underpaid", "minimum-fees", "cancel", "redeemer-fields", "underpaid-seller", "unused-zero-royalty-allowance", "underpaid-market", "underpaid-royalty", "relock", "wrong-buyer", "wrong-nft", "wrong-network", "unapproved", "unknown-script", "duplicate-output", "wrong-output-transaction", "royalty-is-seller", "royalty-is-market", "shared-payment-underpaid", "seller-is-market", "all-recipients-shared", "market-shared-underpaid", "invalid-spend-hash", "unconfirmed-spend"} {
		t.Run(scenario, func(t *testing.T) {
			price, rate := uint64(60000000), uint64(50)
			if scenario == "zero-royalty" || scenario == "unused-zero-royalty-allowance" {
				rate = 0
			}
			if strings.HasPrefix(scenario, "fractional-") {
				price = 60000001
			}
			if scenario == "minimum-fees" {
				price = 10000001
				rate = 1
			}
			e, m, out := legacyJPGSpend(t, price, rate)
			want := true
			changeDatum := func(royalty []byte) {
				m.Datum = cborHex(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), price, bytes.Repeat([]byte{0xaa}, 28), []byte{0x41}, royalty, rate}})
			}
			switch scenario {
			case "zero-royalty", "fractional-fee", "minimum-fees":
			case "fractional-seller-underpaid":
				out[0].Value.Coins = "55800000"
				want = false
			case "fractional-market-underpaid":
				out[1].Value.Coins = "1200000"
				want = false
			case "fractional-royalty-underpaid":
				out[2].Value.Coins = "3000000"
				want = false
			case "cancel":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 122, Content: []any{}})
				want = false
			case "redeemer-fields":
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(1)}})
				want = false
			case "underpaid-seller", "unused-zero-royalty-allowance":
				v := coins(out[0].UTxO())
				out[0].Value.Coins = json.Number(v.Sub(v, big.NewInt(1)).String())
				want = false
			case "underpaid-market":
				out[1].Value.Coins = "1199999"
				want = false
			case "underpaid-royalty":
				out[2].Value.Coins = "2999999"
				want = false
			case "relock":
				out[3].Address = cardano.LegacyJPGAddress
				want = false
			case "wrong-buyer":
				out[3].Address = out[0].Address
				want = false
			case "wrong-nft":
				out[3].Value.Assets = map[string]json.Number{strings.Repeat("bb", 28) + ".41": "1"}
				want = false
			case "wrong-network":
				out[1].Address, _ = cardano.FromKeys(cardano.LegacyJPGMarketplaceKey, "", "preprod")
				want = false
			case "unapproved":
				e.Venues = nil
				want = false
			case "unknown-script":
				m.Address = "unknown"
				m.Spent.Redeemer = cborHex(t, cbor.Tag{Number: 121, Content: []any{}})
				want = false
			case "duplicate-output":
				out = append(out, out[0])
				want = false
			case "wrong-output-transaction":
				out[0].TxHash = strings.Repeat("c", 64)
				want = false
			case "invalid-spend-hash":
				m.Spent.TxHash = "invalid"
				want = false
			case "unconfirmed-spend":
				m.Spent.Slot = 0
				want = false
			case "royalty-is-seller", "shared-payment-underpaid":
				changeDatum(bytes.Repeat([]byte{0x11}, 28))
				out[2].Address = out[0].Address
				if scenario == "shared-payment-underpaid" {
					out[2].Value.Coins = "0"
					want = false
				}
			case "royalty-is-market":
				key, _ := cardano.Bytes(cardano.LegacyJPGMarketplaceKey)
				changeDatum(key)
				out[2].Address = out[1].Address
			case "seller-is-market", "all-recipients-shared", "market-shared-underpaid":
				key, _ := cardano.Bytes(cardano.LegacyJPGMarketplaceKey)
				data, _ := cardano.Datum(m.Datum)
				_, fields, _ := cardano.Constr(data)
				fields[0] = key
				out[0].Address = out[1].Address
				if scenario != "seller-is-market" {
					fields[4] = key
					out[2].Address = out[1].Address
				}
				m.Datum = cborHex(t, cbor.Tag{Number: 121, Content: fields})
				if scenario == "market-shared-underpaid" {
					out[1].Value.Coins = "0"
					out[2].Value.Coins = "0"
					want = false
				}
			}
			// Synthetic V1 contexts must retain the original hash-datum form.
			m.DatumType = "hash"
			raw, err := hex.DecodeString(m.Datum.(string))
			if err != nil {
				t.Fatal(err)
			}
			sum := blake2b.Sum256(raw)
			m.DatumHash = hex.EncodeToString(sum[:])
			proof, err := e.spendEvidence(context.Background(), m, "jpg-v2", out)
			if err != nil || (proof.Action == "buy") != want {
				t.Fatal("incorrect legacy settlement", scenario, proof, err)
			}
		})
	}
}

func TestLegacyJPGFeeRationalMinima(t *testing.T) {
	for _, tc := range []struct{ price, rate, want int64 }{{50000000, 20, 1000000}, {50000001, 20, 1000001}, {60000001, 50, 3000001}, {10000001, 1, 1000000}} {
		if got := legacyJPGFee(big.NewInt(tc.price), big.NewInt(tc.rate)); got.Cmp(big.NewInt(tc.want)) != 0 {
			t.Fatalf("fee(%d,%d)=%s want%d", tc.price, tc.rate, got, tc.want)
		}
	}
}
