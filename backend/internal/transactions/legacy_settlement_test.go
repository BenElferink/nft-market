package transactions

import (
	"context"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/registry"
)

func TestLegacySettlementContextUsesOperationAuthority(t *testing.T) {
	f := newFixture(t)
	payer, _ := paymentKey(f.wallet, "mainnet")
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32)}, Address: foreignTestAddress(t, strings.Repeat("33", 28)), Lovelace: "2000000", DatumType: "hash", DatumHash: strings.Repeat("aa", 32)}
	owner := strings.Repeat("77", 28)
	order := &cardano.ForeignOrder{Owner: owner, Profile: registry.MarketProfile{Language: "PlutusV1"}, Legacy: &cardano.LegacyMarketDatum{Profile: "jpg-legacy-buysell"}}
	for _, tc := range []struct {
		name   string
		keys   []string
		extra  cardano.UTxO
		inline bool
		ok     bool
	}{
		{name: "purchase payer", keys: []string{payer}, ok: true},
		{name: "original seller cannot replace payer", keys: []string{owner}},
		{name: "extra body authority", keys: []string{payer, owner}},
		{name: "ordinary HD funding", keys: []string{payer}, extra: cardano.UTxO{Address: f.wallet}, ok: true},
		{name: "hashed wallet funding", keys: []string{payer}, extra: cardano.UTxO{Address: f.wallet, DatumType: "hash", DatumHash: strings.Repeat("bb", 32)}},
		{name: "inline wallet funding", keys: []string{payer}, extra: cardano.UTxO{Address: f.wallet, DatumType: "inline", Datum: "00"}},
		{name: "extra script source", keys: []string{payer}, extra: cardano.UTxO{Address: source.Address}},
		{name: "inline output", keys: []string{payer}, inline: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := [][]byte{}
			for _, key := range tc.keys {
				keys = append(keys, decodeHex(t, key))
			}
			var datum any
			if tc.inline {
				datum = constr(2)
			}
			body := map[uint64]any{0: []any{txInput(t, source.Ref)}, 1: []any{output(t, f.wallet, 3_000_000, "", 0, datum)}, 2: uint64(200000), 3: uint64(1000), 8: uint64(800), 14: keys}
			tx, err := cardano.ParseTransaction(hex.EncodeToString(enc(t, []any{body, map[uint64]any{}, true, nil})))
			if err != nil {
				t.Fatal(err)
			}
			c := &check{s: f.service, tx: tx, inputs: map[string]cardano.UTxO{source.Ref.String(): source}, legacySettlement: &legacySettlementContext{Source: source.Ref, Signer: payer}}
			if tc.extra.Address != "" {
				tc.extra.Ref = cardano.Ref{TxHash: strings.Repeat("dd", 32)}
				c.inputs[tc.extra.Ref.String()] = tc.extra
			}
			if err := c.legacyContext(source, order); (err == nil) != tc.ok {
				t.Fatal("unexpected legacy authority/context decision", err)
			}
		})
	}
}

func TestLegacyRedeemerRequiresExactShape(t *testing.T) {
	f := newFixture(t)
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32)}}
	for _, profile := range []string{"jpg-legacy-buysell", "genesis-v3", "jpg-legacy-offers"} {
		p, _ := registry.MarketProfileByID(profile)
		branch := uint64(0)
		if profile == "jpg-legacy-offers" {
			branch = 1
		}
		for _, tc := range []struct {
			name string
			data any
			ok   bool
		}{{"exact", constr(branch), true}, {"extra field", constr(branch, uint64(0)), false}, {"wrong branch", constr(1 - branch), false}} {
			t.Run(profile+"/"+tc.name, func(t *testing.T) {
				body := map[uint64]any{0: []any{txInput(t, source.Ref)}, 1: []any{output(t, f.wallet, 3_000_000, "", 0, nil)}, 2: uint64(200000), 3: uint64(1000), 8: uint64(800)}
				tx, err := cardano.ParseTransaction(hex.EncodeToString(enc(t, []any{body, map[uint64]any{5: []any{[]any{uint64(0), uint64(0), tc.data, []any{uint64(1000), uint64(5000)}}}}, true, nil})))
				if err != nil {
					t.Fatal(err)
				}
				c := &check{tx: tx}
				order := &cardano.ForeignOrder{Profile: p, Legacy: &cardano.LegacyMarketDatum{Profile: profile}}
				if err := c.foreignRedeemer(source, order, "buy", 0); (err == nil) != tc.ok {
					t.Fatal("unexpected redeemer decision", err)
				}
			})
		}
	}
}

func TestFeeReceiptsRemainValueButCannotAuthorizeNFTs(t *testing.T) {
	f := newFixture(t)
	f.service.Release.ServiceFeeVersion = "holder-v1"
	f.service.Release.FeeAuthorizationKeyHash = strings.Repeat("ab", 28)
	receipt, err := cardano.NewLegacyFeeReceipt(f.service.Release.FeeAuthorizationKeyHash, cardano.Ref{TxHash: strings.Repeat("cd", 32)})
	if err != nil {
		t.Fatal(err)
	}
	if !f.service.isFeeReceiptPolicy(receipt.Policy) || f.service.isFeeReceiptPolicy(strings.Repeat("aa", 28)) {
		t.Fatal("receipt policy identity differs from pinned key")
	}
	u := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32)}, Address: f.wallet, Lovelace: "3000000", Assets: []cardano.Asset{{Unit: receipt.Unit, Quantity: "1"}}}
	key, _ := paymentKey(f.wallet, "mainnet")
	c := &check{s: f.service, inputs: map[string]cardano.UTxO{u.Ref.String(): u}, walletKeys: map[string]bool{key: true}}
	if _, err := c.walletNFT(receipt.Unit); err == nil {
		t.Fatal("receipt accepted as offer target NFT")
	}
	if inputAssets(u)[receipt.Unit].Cmp(big.NewInt(1)) != 0 {
		t.Fatal("receipt removed from conserved wallet value")
	}
	// Encoding this unit as a list target must fail before registry resolution.
	c.r.Intent.Build = &Build{Action: "list", Items: []Item{{Unit: receipt.Unit, Quantity: "1", Price: "5000000"}}}
	if err := c.settlement(context.Background()); err == nil || !strings.Contains(err.Error(), "listing unit") {
		t.Fatal("receipt listing reached registry resolution", err)
	}
}
