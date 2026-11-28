package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"math/big"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

const cnftHistoryNFT = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa41"
const cnftHistoryOther = "666666666666666666666666666666666666666666666666666666666661"
const cnftHistoryPayment = "7777777777777777777777777777777777777777777777777777777741"

func cnftHistoryConstr(index uint64, fields ...any) any {
	if fields == nil {
		fields = []any{}
	}
	return cbor.Tag{Number: 121 + index, Content: fields}
}
func cnftHistoryBytes(s string) []byte { b, _ := hex.DecodeString(s); return b }
func cnftHistoryValue(coins int64, assets ...cardano.Asset) cardano.CNFTValue {
	v := cardano.CNFTValue{"": big.NewInt(coins)}
	for _, a := range assets {
		v[a.Unit], _ = new(big.Int).SetString(a.Quantity, 10)
	}
	return v
}
func cnftHistoryRawOutput(u cardano.UTxO) store.Document {
	out := historyRawOutput(u.Address, u.Lovelace, "", "", "")
	value := mapOf(out["value"])
	for _, a := range u.Assets {
		if value[a.Unit[:56]] == nil {
			value[a.Unit[:56]] = store.Document{}
		}
		mapOf(value[a.Unit[:56]])[a.Unit[56:]] = json.Number(a.Quantity)
	}
	if u.DatumHash != "" {
		out["datumHash"] = u.DatumHash
	}
	return out
}
func cnftHistoryMint(v cardano.CNFTValue) store.Document {
	out := store.Document{}
	for unit, q := range v {
		if unit != "" && q.Sign() != 0 {
			if out[unit[:56]] == nil {
				out[unit[:56]] = store.Document{}
			}
			mapOf(out[unit[:56]])[unit[56:]] = json.Number(q.String())
		}
	}
	return out
}
func cnftHistoryRaw(t *testing.T, d any) string {
	t.Helper()
	b, err := cardano.Encode(d)
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func cnftHistoryAssetsEqual(value any, want []cardano.Asset) bool {
	var actual []cardano.Asset
	return json.Unmarshal(store.JSON(value), &actual) == nil && reflect.DeepEqual(actual, want)
}

// These are synthetic canonical ledger fixtures. The separate cardano CNFT VM
// suite executes the complete pinned programs; this suite proves SQL retention,
// settlement attribution, accounting, mutation rejection and durable replay.
func cnftHistoryFixture(t *testing.T, e *Engine, scenario string, alter func(store.Document), options ...cnftValueHistoryOptions) (provider.Match, []provider.Match, *cardano.CNFTOrder, *cardano.CNFTPlan) {
	t.Helper()
	ctx := context.Background()
	owner, actor, fee, boostKey := strings.Repeat("11", 28), strings.Repeat("22", 28), strings.Repeat("44", 28), strings.Repeat("55", 28)
	actorAddress, _ := cardano.FromKeys(actor, "", "mainnet")
	profile := "cnft-v3-direct"
	if strings.HasPrefix(scenario, "v1") {
		profile = "cnft-v1"
	}
	if strings.HasPrefix(scenario, "v2") {
		profile = "cnft-v2"
	}
	sourceValue := cnftHistoryValue(2_000_000, cardano.Asset{Unit: cnftHistoryNFT, Quantity: "1"}, cardano.Asset{Unit: cnftHistoryOther, Quantity: "3"})
	if len(options) > 0 && options[0].Single {
		sourceValue = cnftHistoryValue(2_000_000, cardano.Asset{Unit: cnftHistoryNFT, Quantity: "1"})
	}
	action := "buy"
	if scenario == "recovery" {
		action = "cancel"
		actor = owner
		actorAddress, _ = cardano.FromKeys(actor, "", "mainnet")
	}
	var datum any
	if profile != "cnft-v3-direct" {
		flag := uint64(0)
		if strings.HasSuffix(scenario, "true") {
			flag = 1
		}
		datum = cnftHistoryConstr(0, cnftHistoryBytes(owner), big.NewInt(100_000_001), cnftHistoryConstr(flag))
		if profile == "cnft-v2" {
			datum = cnftHistoryConstr(0, cnftHistoryBytes(owner), cnftHistoryBytes(strings.Repeat("33", 28)), cnftHistoryConstr(0, big.NewInt(100_000_001), big.NewInt(20)), cnftHistoryConstr(flag))
		}
	} else {
		sourceValue[boostKey+"434e4654"] = big.NewInt(2)
		wanted := cnftHistoryValue(100_000_001)
		if scenario == "native" {
			wanted = cnftHistoryValue(0, cardano.Asset{Unit: cnftHistoryPayment, Quantity: "9007199254740993"})
		}
		if scenario == "mixed" {
			wanted[cnftHistoryPayment] = big.NewInt(100)
		}
		payouts := []any{cnftHistoryConstr(0, cnftHistoryBytes(owner), cardano.CNFTValueData(wanted))}
		if scenario == "offer" {
			action = "accept"
			sourceValue = cnftHistoryValue(100_000_001, cardano.Asset{Unit: cnftHistoryOther, Quantity: "3"}, cardano.Asset{Unit: boostKey + "434e4654", Quantity: "2"})
			payouts = []any{cnftHistoryConstr(0, cnftHistoryBytes(owner), cardano.CNFTValueData(cnftHistoryValue(0, cardano.Asset{Unit: cnftHistoryNFT, Quantity: "1"}))), cnftHistoryConstr(0, cnftHistoryBytes(fee), cardano.CNFTValueData(cnftHistoryValue(2_000_000)))}
		}
		if len(options) > 0 && options[0].Payouts != nil {
			payouts = options[0].Payouts
		}
		close := cnftHistoryConstr(1)
		if scenario == "expiry" {
			deadline := uint64(100_000_125)
			close = cnftHistoryConstr(0, cnftHistoryConstr(0, cnftHistoryConstr(0, cnftSlotMilliseconds(&deadline)), cnftHistoryConstr(1), cardano.CNFTValueData(cnftHistoryValue(0))))
		}
		if len(options) > 0 && options[0].CloseInfo != nil {
			close = options[0].CloseInfo
			action = options[0].CloseAction
		}
		datum = cnftHistoryConstr(0, cnftHistoryBytes(owner), payouts, close, cnftHistoryBytes(cardano.CNFTActivityName), cnftHistoryBytes(cardano.CNFTActivityPolicy), cnftHistoryBytes("434e4654"), cnftHistoryBytes(boostKey), cnftHistoryBytes(fee))
	}
	coins, assets := cardano.CNFTValueAssets(sourceValue)
	input := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("c", 64), Index: 12}, Address: cnftScriptAddressForIndexer(cardano.CNFTHashes[profile]), Lovelace: coins.String(), Assets: assets, DatumType: "hash"}
	rawDatum := cnftHistoryRaw(t, datum)
	datumHash := blake2b.Sum256(cnftHistoryBytes(rawDatum))
	input.Datum, input.DatumHash = rawDatum, hex.EncodeToString(datumHash[:])
	var plan *cardano.CNFTPlan
	var err error
	lower, upper := uint64(100_000_110), uint64(100_000_125)
	if len(options) > 0 && options[0].Selected != nil {
		if profile == "cnft-v3-direct" {
			plan, err = cardano.PlanCNFTDirectSpend(input, "mainnet", actorAddress, action, cnftHistoryNFT, cnftSlotMilliseconds(&lower), cnftSlotMilliseconds(&upper), options[0].Selected)
		} else {
			plan, err = cardano.PlanCNFTLegacySpend(input, profile, "mainnet", actorAddress, "buy", cnftHistoryNFT, options[0].Selected)
		}
	} else if profile == "cnft-v3-direct" {
		plan, err = cardano.PlanCNFTDirectSpend(input, "mainnet", actorAddress, action, cnftHistoryNFT, cnftSlotMilliseconds(&lower), cnftSlotMilliseconds(&upper))
	} else {
		plan, err = cardano.PlanCNFTLegacySpend(input, profile, "mainnet", actorAddress, "buy", cnftHistoryNFT)
	}
	if err != nil {
		t.Fatal("exact protocol fixture", scenario, err)
	}
	order, err := cardano.DecodeCNFTOrder(input, profile, "mainnet")
	if err != nil || order.RecoveryOnly {
		t.Fatal("order classification", order, err)
	}
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Venues = []Venue{{"cnftio", input.Address}}
	funding := cardano.CNFTValue{}
	cnftAddValue(funding, plan.ExternalFunding)
	if funding[""] == nil {
		funding[""] = new(big.Int)
	}
	funding[""] = new(big.Int).Add(funding[""], big.NewInt(20_000_000))
	fundedCoins, fundedAssets := cardano.CNFTValueAssets(funding)
	createOutputs := []any{}
	for i := range 12 {
		out := historyRawOutput(actorAddress, "2000000", "", "", "")
		if i == 2 {
			out = cnftHistoryRawOutput(cardano.UTxO{Address: actorAddress, Lovelace: fundedCoins.String(), Assets: fundedAssets})
		}
		createOutputs = append(createOutputs, out)
	}
	createOutputs = append(createOutputs, cnftHistoryRawOutput(input))
	createdValue := cardano.CNFTValue{}
	cnftAddValue(createdValue, sourceValue)
	cnftAddValue(createdValue, funding)
	create := historyRawTx(input.TxHash, []any{}, createOutputs, cnftHistoryMint(createdValue))
	create["datums"] = store.Document{input.DatumHash: input.Datum}
	persistHistoryFixture(t, e, Block{Height: 1, Slot: 100_000_100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create}})
	produced := []any{}
	datums := store.Document{}
	for _, out := range plan.Outputs {
		coins, assets := cardano.CNFTValueAssets(out.Value)
		if coins.Cmp(big.NewInt(2_000_000)) < 0 && out.Label != "Exact venue fee" && out.Label != "Exact collection royalties" && out.Label != "Exact seller payout" {
			coins.SetInt64(2_000_000)
		}
		produced = append(produced, cnftHistoryRawOutput(cardano.UTxO{Address: out.Address, Lovelace: coins.String(), Assets: assets, DatumHash: out.DatumHash}))
		if out.DatumCBOR != "" {
			datums[out.DatumHash] = out.DatumCBOR
		}
	}
	produced = append(produced, historyRawOutput(actorAddress, "10000000", "", "", ""))
	consumed := historyRawTx(strings.Repeat("e", 64), []any{trHistoryRef(input.Ref), trHistoryRef(cardano.Ref{TxHash: input.TxHash, Index: 2})}, produced, store.Document{})
	consumed["datums"] = datums
	consumed["requiredExtraSignatories"] = []any{actor}
	consumed["validityInterval"] = store.Document{"invalidBefore": lower, "invalidAfter": upper}
	consumed["redeemers"] = []any{historyBatchRedeemer(1, cnftHistoryRaw(t, plan.Redeemer))}
	minted := cardano.CNFTValue{}
	for _, m := range plan.Mint {
		minted[m.Policy+m.Name] = m.Quantity
		consumed["redeemers"] = append(consumed["redeemers"].([]any), store.Document{"validator": store.Document{"purpose": "mint", "index": 0}, "redeemer": cnftHistoryRaw(t, m.Redeemer)})
	}
	consumed["mint"] = cnftHistoryMint(minted)
	if alter != nil {
		alter(consumed)
	}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 100_000_120, Hash: strings.Repeat("f", 64), Transactions: []store.Document{consumed}})
	rows, err := e.historyMatches(ctx, input.Address, url.Values{"spent": {""}})
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	outputs, err := e.historyMatches(ctx, "*@"+rows[0].Spent.TxHash, url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	return rows[0], outputs, order, plan
}

func TestCNFTHistoricalSalesSQLAndIdempotentReadModels(t *testing.T) {
	for _, scenario := range []string{"v1-false", "v1-true", "v2-false", "v2-true", "direct", "native", "mixed", "offer", "expiry"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			source, outputs, order, _ := cnftHistoryFixture(t, e, scenario, nil)
			proof, err := e.spendEvidence(ctx, source, "cnftio", outputs)
			want := "buy"
			if scenario == "offer" {
				want = "accept"
			}
			if err != nil || proof.Action != want || proof.Unit != cnftHistoryNFT || proof.PriceLovelace != order.Price.String() || !reflect.DeepEqual(proof.PriceAssets, order.PriceAssets) {
				t.Fatal("exact retained CNFT settlement", proof, order, err)
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100_000_200)
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, Work{Kind: "spend-tx", Venue: "cnftio", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source})); err != nil {
					t.Fatal(err)
				}
				var sales, events int
				var volume string
				if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind IN ('sale','accept')),COALESCE((SELECT volume_lovelace::text FROM market_volume_totals WHERE policy_id=$1),'0')`, cnftHistoryNFT[:56]).Scan(&sales, &events, &volume); err != nil || sales != 1 || events != 1 || volume != order.Price.String() {
					t.Fatal("CNFT SQL attribution or replay duplicated", sales, events, volume, proof, err)
				}
				page, err := e.DB.AssetPage(ctx, cnftHistoryNFT)
				if err != nil {
					t.Fatal(err)
				}
				readSales, _ := mapOf(page["catalog"])["sales"].([]store.Document)
				if len(readSales) != 1 || readSales[0]["priceLovelace"] != order.Price.String() || mapOf(page["resolved"])["listed"] != false {
					t.Fatal("CNFT asset read model", page)
				}
				if len(order.PriceAssets) > 0 && !cnftHistoryAssetsEqual(readSales[0]["priceAssets"], order.PriceAssets) {
					t.Fatal("CNFT native consideration lost/converted", readSales)
				}
				activity, err := e.DB.Activity(ctx, cnftHistoryNFT[:56], cnftHistoryNFT)
				if err != nil {
					t.Fatal(err)
				}
				confirmed := 0
				for _, event := range activity {
					if event["kind"] == "sale" || event["kind"] == "accept" {
						confirmed++
						if event["amountLovelace"] != order.Price.String() || event["txHash"] != source.Spent.TxHash || len(order.PriceAssets) > 0 && !cnftHistoryAssetsEqual(event["amountAssets"], order.PriceAssets) {
							t.Fatal("CNFT activity read model", event)
						}
					}
				}
				if confirmed != 1 {
					t.Fatal("CNFT activity duplicate", activity)
				}
			}
		})
	}
}

func TestCNFTHistoricalSettlementRejectsAlteredLedgerValueAndBranch(t *testing.T) {
	cases := map[string]struct {
		scenario string
		mutate   func(store.Document)
	}{
		"wrong-buy-constructor": {"direct", func(raw store.Document) { raw["redeemers"].([]any)[0] = historyBatchRedeemer(1, "d87980") }},
		"wrong-unlocker": {"direct", func(raw store.Document) {
			raw["redeemers"].([]any)[0] = historyBatchRedeemer(1, cnftHistoryRaw(t, cnftHistoryConstr(1, []any{})))
		}},
		"missing-actor":  {"direct", func(raw store.Document) { delete(raw, "requiredExtraSignatories") }},
		"owner-as-actor": {"direct", func(raw store.Document) { raw["requiredExtraSignatories"] = []any{strings.Repeat("11", 28)} }},
		"extra-actor": {"direct", func(raw store.Document) {
			raw["requiredExtraSignatories"] = []any{strings.Repeat("22", 28), strings.Repeat("33", 28)}
		}},
		"extra-script": {"direct", func(raw store.Document) {
			raw["redeemers"] = append(raw["redeemers"].([]any), historyBatchRedeemer(0, "d87980"))
		}},
		"reference-input": {"direct", func(raw store.Document) {
			raw["references"] = []any{trHistoryRef(cardano.Ref{TxHash: strings.Repeat("9", 64)})}
		}},
		"missing-activity-mint": {"direct", func(raw store.Document) { raw["mint"] = nil; raw["redeemers"] = raw["redeemers"].([]any)[:1] }},
		"activity-quantity": {"direct", func(raw store.Document) {
			mapOf(mapOf(raw["mint"])[cardano.CNFTActivityPolicy])[cardano.CNFTActivityName] = json.Number("2")
		}},
		"activity-burn-redeemer": {"direct", func(raw store.Document) {
			raw["redeemers"].([]any)[1] = store.Document{"validator": store.Document{"purpose": "mint", "index": 0}, "redeemer": "d87a80"}
		}},
		"missing-exchanger-preimages": {"direct", func(raw store.Document) { raw["datums"] = store.Document{} }},
		"wrong-escrow-address": {"direct", func(raw store.Document) {
			for _, o := range raw["outputs"].([]any) {
				out := mapOf(o)
				if out["address"] == cnftScriptAddressForIndexer(cardano.CNFTExchangerHash) {
					out["address"] = historyAddress(t, "9")
					break
				}
			}
		}},
		"escrow-quantity": {"direct", func(raw store.Document) {
			for _, o := range raw["outputs"].([]any) {
				out := mapOf(o)
				if out["address"] == cnftScriptAddressForIndexer(cardano.CNFTExchangerHash) {
					mapOf(mapOf(out["value"])[cardano.CNFTActivityPolicy])[cardano.CNFTActivityName] = json.Number("1")
					break
				}
			}
		}},
		"recipient-value": {"mixed", func(raw store.Document) {
			out := mapOf(raw["outputs"].([]any)[0])
			mapOf(mapOf(out["value"])[cnftHistoryPayment[:56]])[cnftHistoryPayment[56:]] = json.Number("99")
		}},
		"source-residual": {"direct", func(raw store.Document) {
			for _, o := range raw["outputs"].([]any) {
				out := mapOf(o)
				value := mapOf(out["value"])
				if value[cnftHistoryOther[:56]] != nil {
					mapOf(value[cnftHistoryOther[:56]])[cnftHistoryOther[56:]] = json.Number("2")
					break
				}
			}
		}},
		"source-boost": {"direct", func(raw store.Document) {
			for _, o := range raw["outputs"].([]any) {
				out := mapOf(o)
				value := mapOf(out["value"])
				p := strings.Repeat("55", 28)
				if value[p] != nil {
					mapOf(value[p])["434e4654"] = json.Number("1")
					break
				}
			}
		}},
		"wrong-nft-recipient": {"direct", func(raw store.Document) {
			for _, o := range raw["outputs"].([]any) {
				out := mapOf(o)
				if mapOf(out["value"])[cnftHistoryNFT[:56]] != nil {
					out["address"] = historyAddress(t, "9")
					break
				}
			}
		}},
		"offer-nft-diverted": {"offer", func(raw store.Document) {
			for _, o := range raw["outputs"].([]any) {
				out := mapOf(o)
				if mapOf(out["value"])[cnftHistoryNFT[:56]] != nil {
					out["address"] = historyAddress(t, "9")
					break
				}
			}
		}},
		"legacy-prefix-reordered": {"v2-true", func(raw store.Document) { out := raw["outputs"].([]any); out[0], out[1] = out[1], out[0] }},
		"legacy-topup": {"v2-true", func(raw store.Document) {
			out := mapOf(raw["outputs"].([]any)[0])
			mapOf(mapOf(out["value"])["ada"])["lovelace"] = json.Number("100000000")
		}},
		"expired-buy-interval": {"expiry", func(raw store.Document) {
			raw["validityInterval"] = store.Document{"invalidBefore": int64(100_000_110), "invalidAfter": int64(100_000_126)}
		}},
		"missing-expiry-upper": {"expiry", func(raw store.Document) {
			raw["validityInterval"] = store.Document{"invalidBefore": int64(100_000_110)}
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			source, outputs, _, _ := cnftHistoryFixture(t, e, c.scenario, c.mutate)
			proof, err := e.spendEvidence(context.Background(), source, "cnftio", outputs)
			if err != nil || proof.Action != "" {
				t.Fatal("altered canonical evidence classified as sale", proof, err)
			}
		})
	}
}

func TestCNFTHistoricalEvidenceMissingRowsNeverUsesCurrentState(t *testing.T) {
	for _, mutation := range []string{"mint-null", "redeemers-null", "validity-null", "actors-null", "source-preimage-missing", "source-original-mutated", "output-created-mutated", "source-created-mutated", "mint-pointer-mutated", "failed-ledger", "noncanonical-quantity"} {
		t.Run(mutation, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			source, outputs, _, _ := cnftHistoryFixture(t, e, "direct", nil)
			query := ""
			args := []any{source.Spent.TxHash}
			switch mutation {
			case "mint-null":
				query = `UPDATE chain_history_transactions SET transaction_mint=NULL WHERE transaction_id=$1`
			case "redeemers-null":
				query = `UPDATE chain_history_transactions SET minting_redeemers=NULL WHERE transaction_id=$1`
			case "validity-null":
				query = `UPDATE chain_history_transactions SET validity_interval=NULL WHERE transaction_id=$1`
			case "actors-null":
				query = `UPDATE chain_history_transactions SET required_extra_signatories=NULL WHERE transaction_id=$1`
			case "source-preimage-missing":
				query = `DELETE FROM chain_history_datums WHERE hash=$1`
				args = []any{source.DatumHash}
			case "source-original-mutated":
				query = `UPDATE chain_history_datums SET cbor='d87980' WHERE hash=$1`
				args = []any{source.DatumHash}
			case "output-created-mutated":
				outputs[0].Created = &provider.Point{Slot: source.Spent.Slot + 1, Hash: source.Spent.Hash}
			case "source-created-mutated":
				source.Created = &provider.Point{Slot: source.Created.Slot + 1, Hash: source.Created.Hash}
			case "mint-pointer-mutated":
				query = `UPDATE chain_history_transactions SET minting_redeemers='{"01":"d87980"}' WHERE transaction_id=$1`
			case "failed-ledger":
				query = `UPDATE chain_history_transactions SET spends_inputs=false WHERE transaction_id=$1`
			case "noncanonical-quantity":
				query = `UPDATE chain_history_transactions SET transaction_mint=jsonb_build_object($2::text,'010') WHERE transaction_id=$1`
				args = append(args, cardano.CNFTActivityPolicy+cardano.CNFTActivityName)
			}
			if query != "" {
				if _, err := e.DB.Pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			proof, err := e.spendEvidence(ctx, source, "cnftio", outputs)
			wantsRetry := mutation == "source-preimage-missing" || mutation == "source-original-mutated"
			if (err != nil) != wantsRetry || proof.Action != "" {
				t.Fatal("missing canonical evidence fabricated a sale or lost retry", proof, err)
			}
		})
	}
}

func TestCNFTHistoricalProjectionRollbackAndRetry(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	source, _, _, _ := cnftHistoryFixture(t, e, "mixed", nil)
	tokenRiotHistoryOnlyUpstream(t, e, 100_000_200)
	if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.cnft_fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'CNFT forced projection rollback'; END $$; CREATE TRIGGER cnft_fail_sale BEFORE INSERT ON sales FOR EACH STATEMENT EXECUTE FUNCTION application.cnft_fail_sale()`); err != nil {
		t.Fatal(err)
	}
	job := claimWork(t, e, Work{Kind: "spend-tx", Venue: "cnftio", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source})
	if err := e.Process(ctx, job); err == nil {
		t.Fatal("forced SQL rollback succeeded")
	}
	var count int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial CNFT accounting escaped rollback", count, err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `DROP TRIGGER cnft_fail_sale ON sales; DROP FUNCTION application.cnft_fail_sale()`); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, job); err != nil {
		t.Fatal("durable CNFT retry", err)
	}
}

func TestCNFTHistoryRetentionAtomicRollbackAndNoBackfill(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	source, _, _, _ := cnftHistoryFixture(t, e, "direct", nil)
	var minted, redeemers, bounds json.RawMessage
	if err := e.DB.Pool.QueryRow(ctx, `SELECT transaction_mint,minting_redeemers,validity_interval FROM chain_history_transactions WHERE transaction_id=$1`, source.Spent.TxHash).Scan(&minted, &redeemers, &bounds); err != nil || len(minted) == 0 || len(redeemers) == 0 || len(bounds) == 0 {
		t.Fatal("canonical value evidence not retained", string(minted), string(redeemers), string(bounds), err)
	}
	var dependencies, preimages int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_outputs WHERE address=$1),(SELECT count(*) FROM chain_history_datums WHERE hash IN (SELECT body->>'datum_hash' FROM chain_history_outputs WHERE address=$1))`, cnftScriptAddressForIndexer(cardano.CNFTExchangerHash)).Scan(&dependencies, &preimages); err != nil || dependencies != 2 || preimages != 2 {
		t.Fatal("Exchanger protocol dependencies omitted", dependencies, preimages, err)
	}
	// Unavailable historical evidence remains NULL; no live inference/backfill.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_mint=NULL,minting_redeemers=NULL,validity_interval=NULL WHERE transaction_id=$1`, source.Spent.TxHash); err != nil {
		t.Fatal(err)
	}
	var unavailable bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT transaction_mint IS NULL AND minting_redeemers IS NULL AND validity_interval IS NULL FROM chain_history_transactions WHERE transaction_id=$1`, source.Spent.TxHash).Scan(&unavailable); err != nil || !unavailable {
		t.Fatal("old historical evidence silently backfilled", unavailable, err)
	}
	crash := errors.New("forced historical retention rollback")
	raw := historyRawTx(strings.Repeat("9", 64), []any{}, []any{historyRawOutput(source.Address, "2000000", cnftHistoryNFT, "1", "")}, store.Document{cnftHistoryNFT[:56]: store.Document{cnftHistoryNFT[56:]: "1"}})
	raw["validityInterval"] = store.Document{"invalidAfter": int64(100_000_300)}
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := e.persistHistoryBlock(ctx, tx, Block{Height: 3, Slot: 100_000_250, Hash: strings.Repeat("8", 64), Transactions: []store.Document{raw}}); err != nil {
			return err
		}
		return crash
	})
	if !errors.Is(err, crash) {
		t.Fatal(err)
	}
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_transactions WHERE transaction_id=$1)+(SELECT count(*) FROM chain_history_outputs WHERE transaction_id=$1)`, strings.Repeat("9", 64)).Scan(&count); err != nil || count != 0 {
		t.Fatal("rolled-back history evidence survived", count, err)
	}
	var quantity string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT quantity::text FROM chain_history_assets WHERE unit=$1`, cnftHistoryNFT).Scan(&quantity); err != nil || quantity != "1" {
		t.Fatal("rolled-back Value retention changed supply", quantity, err)
	}
	failed := historyRawTx(strings.Repeat("7", 64), []any{}, []any{historyRawOutput(source.Address, "2000000", cnftHistoryNFT, "99", "")}, store.Document{cnftHistoryNFT[:56]: store.Document{cnftHistoryNFT[56:]: "99"}})
	failed["spends"] = "collaterals"
	failed["collaterals"] = []any{}
	failed["collateralReturn"] = historyRawOutput(source.Address, "2000000", "", "", "")
	failed["validityInterval"] = store.Document{"invalidAfter": int64(100_000_400)}
	failed["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "mint", "index": 0}, "redeemer": "d87980"}}
	persistHistoryFixture(t, e, Block{Height: 3, Slot: 100_000_300, Hash: strings.Repeat("6", 64), Transactions: []store.Document{failed}})
	if err = e.DB.Pool.QueryRow(ctx, `SELECT NOT spends_inputs AND transaction_mint IS NULL AND minting_redeemers IS NULL AND validity_interval IS NULL FROM chain_history_transactions WHERE transaction_id=$1`, strings.Repeat("7", 64)).Scan(&unavailable); err != nil || !unavailable {
		t.Fatal("phase-2 failure retained ordinary sale evidence", unavailable, err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT quantity::text FROM chain_history_assets WHERE unit=$1`, cnftHistoryNFT).Scan(&quantity); err != nil || quantity != "1" {
		t.Fatal("failed Value retention changed supply", quantity, err)
	}
}

func TestCNFTHistoricalRecoveryNeverCountsAsSale(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	source, outputs, _, _ := cnftHistoryFixture(t, e, "recovery", nil)
	proof, err := e.spendEvidence(ctx, source, "cnftio", outputs)
	if err != nil || proof.Action != "" {
		t.Fatal("owner recovery became a sale", proof, err)
	}
	tokenRiotHistoryOnlyUpstream(t, e, 100_000_200)
	if err = e.Process(ctx, claimWork(t, e, Work{Kind: "spend-tx", Venue: "cnftio", Address: source.Address, TxHash: source.Spent.TxHash, Match: &source})); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales)+(SELECT count(*) FROM activity WHERE kind IN ('sale','accept'))+(SELECT count(*) FROM market_volume_totals WHERE volume_lovelace>0)`).Scan(&count); err != nil || count != 0 {
		t.Fatal("CNFT owner recovery polluted sales/volume", count, err)
	}
}

// Mainnet legacy buys carry no required signer, pay base addresses in their own
// order and spend buyer outputs that history never retained.
func TestCNFTLegacyBuyAsSubmittedOnMainnet(t *testing.T) {
	for _, scenario := range []string{"v1-false", "v1-true", "v2-false", "v2-true"} {
		for _, variant := range []string{"", "-unpaid", "-cancel"} {
			short, cancel := variant == "-unpaid", variant == "-cancel"
			t.Run(scenario+variant, func(t *testing.T) {
				e := integrationEngine(t)
				source, outputs, order, _ := cnftHistoryFixture(t, e, scenario, func(consumed store.Document) {
					consumed["requiredExtraSignatories"] = []any{}
					consumed["inputs"] = append(consumed["inputs"].([]any), trHistoryRef(cardano.Ref{TxHash: strings.Repeat("f", 64), Index: 0}))
					produced := consumed["outputs"].([]any)
					slices.Reverse(produced)
					for _, row := range produced {
						out := row.(store.Document)
						key, err := hex.DecodeString(cnftKey(out["address"].(string)))
						if err != nil || len(key) != 28 {
							continue
						}
						address, err := common.NewAddressFromParts(common.AddressTypeKeyKey, common.AddressNetworkMainnet, key, key)
						if err != nil {
							t.Fatal(err)
						}
						out["address"] = address.String()
					}
					consumed["redeemers"] = []any{historyBatchRedeemer(1, "d87a80")} // as mainnet wallets encode a buy
					if cancel {                                                      // a real unlist spends with constructor zero
						consumed["redeemers"] = []any{historyBatchRedeemer(1, cnftHistoryRaw(t, cnftHistoryConstr(0)))}
					}
					if short {
						for _, row := range produced {
							value := mapOf(mapOf(row.(store.Document)["value"])["ada"])
							value["lovelace"] = json.Number("1000000")
						}
					}
				}, cnftValueHistoryOptions{Single: true})
				proof, err := e.spendEvidence(context.Background(), source, "cnftio", outputs)
				if err != nil {
					t.Fatal(err)
				}
				if (short || cancel) && proof.Action != "" || !short && !cancel && (proof.Action != "buy" || proof.Unit != cnftHistoryNFT || proof.PriceLovelace != order.Price.String()) {
					t.Fatal("legacy buy recognition", proof)
				}
				if short {
					return
				}
				// A spend recorded as an unlist before #413 becomes one sale, once.
				ctx := context.Background()
				listing, _, err := e.decoded(ctx, source, "cnftio")
				if err != nil {
					t.Fatal(err)
				}
				listing["postedAt"] = listing["listedAt"]
				away := []TxOutput{}
				for _, m := range outputs {
					u := m.UTxO()
					for _, a := range u.Assets {
						away = append(away, TxOutput{u.Address, big.NewInt(0), []string{a.Unit}})
					}
				}
				for _, event := range EventsFromSpend(source.Spent.TxHash, SlotTime(source.Spent.Slot, "mainnet"), []store.Document{listing}, nil, nil, nil, away, e.Watch()) {
					if err = PersistEvent(ctx, e.DB.Pool, event); err != nil {
						t.Fatal(err)
					}
				}
				wanted, unlisted := []int{1, 0}, 0
				if cancel {
					wanted, unlisted = []int{0, 0}, 1
				}
				for _, want := range wanted {
					n, err := e.RepairCNFTSales(ctx)
					var sales, unlists int
					if err == nil {
						err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM sales),(SELECT count(*) FROM activity WHERE kind='unlist')`).Scan(&sales, &unlists)
					}
					if err != nil || n != want || sales != 1-unlisted || unlists != unlisted {
						t.Fatal("repair", n, want, sales, unlists, err)
					}
				}
			})
		}
	}
}
