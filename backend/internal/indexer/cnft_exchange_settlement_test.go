package indexer

import (
	"context"
	"encoding/hex"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"net/url"
	"strings"
	"testing"
)

func cnftExchangeHistoryFixture(t *testing.T, e *Engine, same bool) ([]provider.Match, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	actor := strings.Repeat("22", 28)
	address, _ := cardano.FromKeys(actor, "", "mainnet")
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	script := cnftScriptAddressForIndexer(cardano.CNFTExchangerHash)
	e.Venues = []Venue{{"cnftio", script}}
	source := func(index uint32, d any, value cardano.CNFTValue) cardano.UTxO {
		raw := cnftHistoryRaw(t, d)
		hash := blake2b.Sum256(cnftHistoryBytes(raw))
		coins, assets := cardano.CNFTValueAssets(value)
		return cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("c", 64), Index: index}, Address: script, Lovelace: coins.String(), Assets: assets, DatumType: "hash", DatumHash: hex.EncodeToString(hash[:]), Datum: raw}
	}
	counter := source(0, cnftHistoryConstr(1, cnftHistoryConstr(0, big.NewInt(10), cnftHistoryBytes(cardano.CNFTActivityPolicy), cnftHistoryBytes(cardano.CNFTActivityName))), cnftHistoryValue(5000000, cardano.Asset{Unit: cardano.CNFTCounterUnit, Quantity: "1"}, cardano.Asset{Unit: cardano.CNFTRewardUnit, Quantity: "100"}, cardano.Asset{Unit: cnftHistoryOther, Quantity: "7"}))
	sources := []cardano.UTxO{counter}
	escrows := []cardano.UTxO{}
	for i := 0; i < 2; i++ {
		owner := strings.Repeat("11", 28)
		if i == 1 && !same {
			owner = strings.Repeat("33", 28)
		}
		u := source(uint32(i+1), cnftHistoryConstr(0, cnftHistoryConstr(0, cnftHistoryBytes(owner))), cnftHistoryValue(3000000, cardano.Asset{Unit: cardano.CNFTActivityPolicy + cardano.CNFTActivityName, Quantity: "3"}, cardano.Asset{Unit: cardano.CNFTRewardUnit, Quantity: "4"}, cardano.Asset{Unit: cnftHistoryOther, Quantity: "2"}))
		escrows = append(escrows, u)
		sources = append(sources, u)
	}
	plan, err := cardano.PlanCNFTExchange(counter, escrows, "mainnet", address)
	if err != nil {
		t.Fatal(err)
	}
	original := []any{}
	originalDatums := store.Document{}
	total := cardano.CNFTValue{}
	for _, u := range sources {
		original = append(original, cnftHistoryRawOutput(u))
		originalDatums[u.DatumHash] = u.Datum
		v, _ := cardano.CNFTSourceValue(u)
		cnftAddValue(total, v)
	}
	original = append(original, historyRawOutput(address, "20000000", "", "", ""))
	create := historyRawTx(counter.TxHash, []any{}, original, cnftHistoryMint(total))
	create["datums"] = originalDatums
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100000100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	produced := []any{}
	datums := store.Document{}
	for _, out := range plan.Outputs {
		coins, assets := cardano.CNFTValueAssets(out.Value)
		produced = append(produced, cnftHistoryRawOutput(cardano.UTxO{Address: out.Address, Lovelace: coins.String(), Assets: assets, DatumHash: out.DatumHash}))
		if out.DatumCBOR != "" {
			datums[out.DatumHash] = out.DatumCBOR
		}
	}
	produced = append(produced, historyRawOutput(address, "10000000", "", "", ""))
	inputs := []any{}
	redeemers := []any{}
	for i, u := range sources {
		inputs = append(inputs, trHistoryRef(u.Ref))
		redeemers = append(redeemers, historyBatchRedeemer(i, cnftHistoryRaw(t, plan.Redeemer)))
	}
	inputs = append(inputs, trHistoryRef(cardano.Ref{TxHash: counter.TxHash, Index: 3}))
	mints := cardano.CNFTValue{}
	for _, m := range plan.Mint {
		mints[m.Policy+m.Name] = m.Quantity
		redeemers = append(redeemers, store.Document{"validator": store.Document{"purpose": "mint", "index": 0}, "redeemer": cnftHistoryRaw(t, m.Redeemer)})
	}
	spend := historyRawTx(strings.Repeat("e", 64), inputs, produced, cnftHistoryMint(mints))
	spend["datums"] = datums
	spend["redeemers"] = redeemers
	spend["requiredExtraSignatories"] = []any{actor}
	spend["validityInterval"] = store.Document{"invalidBefore": uint64(100000110), "invalidAfter": uint64(100000125)}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 100000120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{spend}})
	rows, err := e.historyMatches(ctx, script, url.Values{"spent": {""}})
	if err != nil || len(rows) != 3 {
		t.Fatal(rows, err)
	}
	outputs, err := e.historyMatches(ctx, "*@"+strings.Repeat("e", 64), url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	return rows, outputs
}
func TestCNFTActivityRedemptionHistoryCanonicalNoSale(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(map[bool]string{false: "mixed-owners", true: "same-owner"}[same], func(t *testing.T) {
			e := integrationEngine(t)
			sources, outputs := cnftExchangeHistoryFixture(t, e, same)
			ctx := context.Background()
			for _, m := range sources {
				if m.Index == 0 {
					continue
				}
				proof, err := e.spendEvidence(ctx, m, "cnftio", outputs)
				if err != nil || proof.Action != "redeem-activity" || proof.OrderID == "" || proof.PriceLovelace != "0" || len(proof.PriceAssets) != 1 || proof.PriceAssets[0].Quantity != "3" || len(proof.Members) != 0 {
					t.Fatal("Activity redemption lost or became commercial", proof, err)
				}
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			for range 2 {
				source := sources[0]
				if err := e.Process(ctx, claimWork(t, e, Work{Kind: "spend-tx", Venue: "cnftio", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source})); err != nil {
					t.Fatal(err)
				}
			}
			var sales, events int
			var volume string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind='redeem-activity'),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0')`).Scan(&sales, &events, &volume); err != nil || sales != 0 || events != 2 || volume != "0" {
				t.Fatal("redemption replay lost per-source rewards or fabricated sales", sales, events, volume, err)
			}
		})
	}
}
