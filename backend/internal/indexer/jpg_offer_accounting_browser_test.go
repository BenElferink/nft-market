package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

type jpgAccountingBrowserValues struct {
	hash    string
	source  cardano.UTxO
	ask     *cardano.UTxO
	inputs  []cardano.UTxO
	outputs map[uint32]cardano.UTxO
	actor   string
	fee     *big.Int
}

// These are original final browser bodies, independently qualified against the
// pinned program and private validator. No price, asset or funding summary from
// a caller substitutes for the actual ledger inputs and outputs used below.
func jpgAccountingBrowserFixture(t *testing.T, name string) jpgAccountingBrowserValues {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "packages", "tx", "test-fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		CBOR           string         `json:"cbor"`
		OfferRef       cardano.Ref    `json:"offerRef"`
		OwnerSourceRef *cardano.Ref   `json:"ownerSourceRef"`
		ActorAddress   string         `json:"actorAddress"`
		UTxOs          []cardano.UTxO `json:"utxos"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	tx, err := cardano.ParseTransaction(f.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Ledger.AssetMint() != nil {
		t.Fatal("unexpected fixture mint")
	}
	actor, err := cardano.Address(f.ActorAddress, "mainnet", true)
	if err != nil {
		t.Fatal(err)
	}
	values := jpgAccountingBrowserValues{hash: tx.Hash, outputs: map[uint32]cardano.UTxO{}, actor: actor.PaymentKeyHash().String(), fee: tx.Ledger.Fee()}
	refs := map[string]bool{}
	for _, ref := range tx.Ledger.Inputs() {
		refs[ref.String()] = true
	}
	for _, input := range f.UTxOs {
		if refs[input.Ref.String()] {
			values.inputs = append(values.inputs, input)
		}
		if input.Ref == f.OfferRef {
			values.source = input
		}
		if f.OwnerSourceRef != nil && input.Ref == *f.OwnerSourceRef {
			copy := input
			values.ask = &copy
		}
	}
	if len(values.inputs) != len(refs) || values.source.Ref != f.OfferRef || f.OwnerSourceRef != nil && values.ask == nil {
		t.Fatal("missing exact retained source/funding fixture")
	}
	for index, output := range tx.Ledger.Outputs() {
		out := cardano.UTxO{Address: output.Address().String(), Lovelace: output.Amount().String(), Assets: []cardano.Asset{}}
		if assets := output.Assets(); assets != nil {
			for _, policy := range assets.Policies() {
				for _, name := range assets.Assets(policy) {
					out.Assets = append(out.Assets, cardano.Asset{Unit: policy.String() + hex.EncodeToString(name), Quantity: assets.Asset(policy, name).String()})
				}
			}
		}
		if datum := output.Datum(); datum != nil {
			out.DatumType, out.Datum = "inline", hex.EncodeToString(datum.Cbor())
		}
		if hash := output.DatumHash(); hash != nil {
			out.DatumHash = hash.String()
		}
		if output.ScriptRef() != nil {
			t.Fatal("unexpected fixture reference script")
		}
		values.outputs[uint32(index)] = out
	}
	return values
}

func (f jpgAccountingBrowserValues) proof(e *Engine) SpendEvidence {
	if f.ask != nil {
		return e.jpgPairedValueSaleEvidence(*f.ask, f.source, f.actor, f.inputs, f.outputs, f.fee)
	}
	return e.jpgValueOfferSaleEvidence(f.source, 1, 0, f.outputs, f.inputs, f.fee)
}

func TestJPGActualBrowserMinimumFundingRetainsUnpricedAcceptance(t *testing.T) {
	for _, file := range []string{"jpg-wallet-funded-minimum-browser.json", "jpg-paired-funded-minimum-browser.json", "jpg-legacy-marker-browser.json"} {
		t.Run(file, func(t *testing.T) {
			f := jpgAccountingBrowserFixture(t, file)
			proof := f.proof(legacyJPGEngine())
			if proof.Action != "accept-unpriced" || proof.PriceLovelace != "" || len(proof.PriceAssets) != 0 || len(proof.Members) == 0 {
				t.Fatal("qualified raw transfer lost or output padding became a price", proof)
			}
			_, offer, err := cardano.DecodeMarket("jpg-v2", f.source, "mainnet", nil)
			if err != nil {
				t.Fatal(err)
			}
			event := aggregateSpendEvent("fixture", time.Unix(1, 0).Format(time.RFC3339), offer, proof, true)
			if store.String(event, "kind") != "accept" || event["amountLovelace"] != nil || !reflect.DeepEqual(event["members"], proof.Members) || saleFromEvent("fixture", time.Unix(1, 0), event) != nil {
				t.Fatal("unpriced acceptance became cancellation or financial sale", proof, event)
			}
			if f.ask != nil {
				source, _, err := cardano.DecodeMarket("jpg-v2", *f.ask, "mainnet", nil)
				if err != nil {
					t.Fatal(err)
				}
				parsed, err := cardano.ParseJPGPairedSource(*f.ask, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				suppressed := SpendEvidence{Action: "offer-source", OrderID: parsed.Manifest.OrderID}
				if aggregateSpendEvent("fixture", "fixture", source, suppressed, false) != nil {
					t.Fatal("paired waiver became a second action")
				}
			}
			mutations := []string{"unknown-fee", "wrong-fee", "native-diversion", "source-identity"}
			for _, input := range f.inputs {
				if input.Ref != f.source.Ref && (f.ask == nil || input.Ref != f.ask.Ref) && len(input.Assets) > 0 {
					mutations = append(mutations, "maker-balance")
					break
				}
			}
			for _, mutation := range mutations {
				t.Run(mutation, func(t *testing.T) {
					bad := jpgAccountingBrowserFixture(t, file)
					switch mutation {
					case "unknown-fee":
						bad.fee = nil
					case "wrong-fee":
						bad.fee = new(big.Int).Add(bad.fee, big.NewInt(1))
					case "source-identity":
						bad.source.Lovelace = new(big.Int).Add(bad.source.Quantity("lovelace"), big.NewInt(1)).String()
					case "maker-balance":
						// A requested quantity supplied from the maker's pre-existing holdings
						// is not a new acquisition, even at the exact original full address.
						order, err := cardano.ParseJPGValueOffer(bad.source, "mainnet")
						if err != nil {
							t.Fatal(err)
						}
						for i, input := range bad.inputs {
							if input.Ref != bad.source.Ref && (bad.ask == nil || input.Ref != bad.ask.Ref) && len(input.Assets) > 0 {
								bad.inputs[i].Address = order.Manifest.RefundAddress
							}
						}
					case "native-diversion":
						changed := false
						for i, out := range bad.outputs {
							if len(out.Assets) > 0 {
								out.Assets = append([]cardano.Asset{}, out.Assets...)
								out.Assets[0].Quantity = new(big.Int).Add(out.Quantity(out.Assets[0].Unit), big.NewInt(1)).String()
								bad.outputs[i] = out
								changed = true
								break
							}
						}
						if !changed {
							t.Fatal("fixture lacks native recipient")
						}
					}
					if got := bad.proof(legacyJPGEngine()); got.Action != "" {
						t.Fatal("incomplete native/canonical evidence acquired acceptance", mutation, got)
					}
				})
			}
		})
	}
}

func persistJPGAccountingBrowserHistory(t *testing.T, e *Engine, f jpgAccountingBrowserValues) (provider.Match, []provider.Match) {
	t.Helper()
	ctx := context.Background()
	e.Provider.Config.HistorySource, e.Provider.Config.OgmiosURL = "ogmios", "https://ogmios.fixture"
	e.Venues = []Venue{{"jpg-v2", f.source.Address}}
	groups := map[string][]cardano.UTxO{}
	hashes := []string{}
	for _, input := range f.inputs {
		if _, ok := groups[input.TxHash]; !ok {
			hashes = append(hashes, input.TxHash)
		}
		groups[input.TxHash] = append(groups[input.TxHash], input)
	}
	sort.Strings(hashes)
	for index, hash := range hashes {
		inputs := groups[hash]
		maxIndex := uint32(0)
		for _, input := range inputs {
			if input.Index > maxIndex {
				maxIndex = input.Index
			}
		}
		outputs := make([]any, maxIndex+1)
		datums := store.Document{}
		for i := range outputs {
			address, _ := cardano.FromKeys(f.actor, "", "mainnet")
			outputs[i] = cnftHistoryRawOutput(cardano.UTxO{Address: address, Lovelace: "2000000"})
		}
		for _, input := range inputs {
			outputs[input.Index] = cnftHistoryRawOutput(input)
			if input.Datum != nil && input.DatumHash != "" {
				datums[input.DatumHash] = input.Datum
			}
		}
		// A watched sibling retains the exact full creator body, including its
		// ordinary funding output. Selective history never invents missing creators.
		outputs = append(outputs, cnftHistoryRawOutput(f.source))
		datums[f.source.DatumHash] = f.source.Datum
		create := historyRawTx(hash, []any{}, outputs, store.Document{})
		create["datums"] = datums
		persistHistoryFixture(t, e, Block{Height: int64(index + 1), Slot: int64(100000100 + index), Hash: strings.Repeat(string(rune('a'+index)), 64), Transactions: []store.Document{create}})
	}
	sort.Slice(f.inputs, func(i, j int) bool {
		if f.inputs[i].TxHash == f.inputs[j].TxHash {
			return f.inputs[i].Index < f.inputs[j].Index
		}
		return f.inputs[i].TxHash < f.inputs[j].TxHash
	})
	refs, redeemers := []any{}, []any{}
	datums := store.Document{}
	for i, input := range f.inputs {
		refs = append(refs, trHistoryRef(input.Ref))
		if input.Ref == f.source.Ref || f.ask != nil && input.Ref == f.ask.Ref {
			redeemers = append(redeemers, historyBatchRedeemer(i, "d87a80"))
			if input.DatumHash != "" && input.Datum != nil {
				datums[input.DatumHash] = input.Datum
			}
		}
	}
	outputs := []any{}
	for i := range len(f.outputs) {
		out := f.outputs[uint32(i)]
		raw := cnftHistoryRawOutput(out)
		if out.DatumType == "inline" {
			raw["datum"] = out.Datum
		}
		outputs = append(outputs, raw)
	}
	spend := historyRawTx(f.hash, refs, outputs, store.Document{})
	spend["datums"], spend["redeemers"] = datums, redeemers
	spend["requiredExtraSignatories"] = []any{f.actor}
	spend["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number(f.fee.String())}}
	persistHistoryFixture(t, e, Block{Height: int64(len(hashes) + 1), Slot: 100000150, Hash: strings.Repeat("f", 64), Transactions: []store.Document{spend}})
	var source provider.Match
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, f.source.Ref.String()).Scan(&source); err != nil {
		t.Fatal(err)
	}
	produced, err := e.historyMatches(ctx, "*@"+f.hash, nil)
	if err != nil {
		t.Fatal(err)
	}
	return source, produced
}

func TestJPGActualBrowserUnpricedHistoryProcessRollbackReplay(t *testing.T) {
	for _, file := range []string{"jpg-wallet-funded-minimum-browser.json", "jpg-paired-funded-minimum-browser.json", "jpg-legacy-marker-browser.json"} {
		t.Run(file, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			f := jpgAccountingBrowserFixture(t, file)
			source, outputs := persistJPGAccountingBrowserHistory(t, e, f)
			proof, err := e.spendEvidence(ctx, source, "jpg-v2", outputs)
			if err != nil || proof.Action != "accept-unpriced" || proof.PriceLovelace != "" {
				t.Fatal("retained body lost raw acceptance", proof, err)
			}
			if f.ask != nil {
				var ask provider.Match
				if err = e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, f.ask.Ref.String()).Scan(&ask); err != nil {
					t.Fatal(err)
				}
				p, er := e.spendEvidence(ctx, ask, "jpg-v2", outputs)
				if er != nil || p.Action != "offer-source" {
					t.Fatal("paired owner source acquired duplicate/cancel action", p, er)
				}
			}
			for _, mutation := range []string{"unknown-fee", "wrong-fee", "nonempty-mint"} {
				switch mutation {
				case "unknown-fee":
					_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_fee=NULL WHERE transaction_id=$1`, f.hash)
				case "wrong-fee":
					_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_fee=$2 WHERE transaction_id=$1`, f.hash, new(big.Int).Add(f.fee, big.NewInt(1)).String())
				case "nonempty-mint":
					_, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_mint='{"00":"1"}'::jsonb WHERE transaction_id=$1`, f.hash)
				}
				if err != nil {
					t.Fatal(err)
				}
				if bad, er := e.spendEvidence(ctx, source, "jpg-v2", outputs); er != nil || bad.Action != "" {
					t.Fatal("unretained financial/mint evidence acquired action", mutation, bad, er)
				}
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET transaction_fee=$2,transaction_mint='{}'::jsonb WHERE transaction_id=$1`, f.hash, f.fee.String()); err != nil {
					t.Fatal(err)
				}
			}
			tokenRiotHistoryOnlyUpstream(t, e, 100000200)
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.jpg_unpriced_fail_activity() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced unpriced rollback'; END $$; CREATE TRIGGER jpg_unpriced_fail_activity BEFORE INSERT ON activity FOR EACH STATEMENT EXECUTE FUNCTION application.jpg_unpriced_fail_activity()`); err != nil {
				t.Fatal(err)
			}
			work := Work{Kind: "spend-tx", Venue: "jpg-v2", Address: source.Address, TxHash: f.hash, Match: &source}
			if err = e.Process(ctx, claimWork(t, e, work)); err == nil {
				t.Fatal("forced unpriced rollback failed")
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity)+(SELECT count(*) FROM activity_members)+(SELECT count(*) FROM sales)+(SELECT count(*) FROM sale_members)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("partial unpriced action survived rollback", count, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER jpg_unpriced_fail_activity ON activity;DROP FUNCTION application.jpg_unpriced_fail_activity()`); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = e.Process(ctx, claimWork(t, e, work)); err != nil {
					t.Fatal(err)
				}
			}
			var accepts, cancels, sales, members int
			var volume, scope string
			var amountPresent bool
			err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity WHERE kind='accept'),(SELECT count(*) FROM activity WHERE kind IN ('cancel','sale','unlist')),(SELECT count(*) FROM sales),(SELECT count(*) FROM activity_members WHERE role='traded'),COALESCE((SELECT sum(volume_lovelace)::text FROM market_volume_totals),'0'),(SELECT body ? 'amountLovelace' FROM activity WHERE kind='accept'),(SELECT body->>'priceScope' FROM activity WHERE kind='accept')`).Scan(&accepts, &cancels, &sales, &members, &volume, &amountPresent, &scope)
			if err != nil || accepts != 1 || cancels != 0 || sales != 0 || members != len(proof.Members) || volume != "0" || amountPresent || scope != "order" {
				t.Fatal("unpriced fill duplicated, changed kind or acquired financial volume", accepts, cancels, sales, members, volume, amountPresent, scope, err)
			}
		})
	}
}

func TestJPGExactLegacyMarkerPreservesFinancialNetProof(t *testing.T) {
	f := jpgAccountingBrowserFixture(t, "jpg-legacy-marker-browser.json")
	// This focused ledger-value variant makes the original datum pay the exact
	// 2ADA native output deposit. It does not grant a padding offset: the taker's
	// stronger net ADA proof must now independently cover the nominal proceeds.
	raw, err := cardano.AuthenticatedDatum(f.source)
	if err != nil {
		t.Fatal(err)
	}
	_, fields, ok := cardano.Constr(raw)
	if !ok {
		t.Fatal("legacy datum")
	}
	rows := fields[1].([]any)
	_, target, ok := cardano.Constr(rows[len(rows)-1])
	if !ok {
		t.Fatal("legacy target")
	}
	unit := f.ask.Assets[0].Unit
	policy, _ := hex.DecodeString(unit[:56])
	name, _ := hex.DecodeString(unit[56:])
	con := func(fields ...any) any { return cbor.Tag{Number: 121, Content: fields} }
	rows[len(rows)-1] = con(target[0], map[any]any{cbor.ByteString(policy): con(uint64(0), map[any]any{cbor.ByteString(name): uint64(1)}), cbor.ByteString(""): con(uint64(0), map[any]any{cbor.ByteString(""): uint64(2000000)})})
	f.source = legacySettlementRebind(t, f.source, con(fields[0], rows))
	f.source.Lovelace = new(big.Int).Add(f.source.Quantity("lovelace"), big.NewInt(2000000)).String()
	for i, input := range f.inputs {
		if input.Ref == f.source.Ref {
			f.inputs[i] = f.source
		}
	}
	change := uint32(len(f.outputs) - 1)
	out := f.outputs[change]
	a, e := cardano.Address(out.Address, "mainnet", true)
	if e != nil || a.PaymentKeyHash().String() != f.actor || !ordinaryValueOutput(out) {
		t.Fatal("fixture no longer has ordinary final actor change")
	}
	out.Lovelace = new(big.Int).Add(out.Quantity("lovelace"), big.NewInt(2000000)).String()
	f.outputs[change] = out
	proof := f.proof(legacyJPGEngine())
	if proof.Action != "accept" || proof.PriceLovelace != "9500000" || len(proof.Members) != 1 || proof.Members[0].Quantity != "1" {
		t.Fatal("exact legacy marker or independently covered financial net lost", proof)
	}
	// A matching inline marker under a different original pair is not ordinary
	// change, even if its physical 2ADA and recipient remain unchanged.
	found := false
	for i, out := range f.outputs {
		if out.DatumType == "inline" {
			tag, err := cardano.JPGV2PairProceedsTag(cardano.Ref{TxHash: strings.Repeat("e1", 32)}, f.source.Ref)
			if err != nil {
				t.Fatal(err)
			}
			f.outputs[i] = legacySettlementRebind(t, out, tag)
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing original marker")
	}
	if got := f.proof(legacyJPGEngine()); got.Action != "accept-unpriced" || got.PriceLovelace != "" {
		t.Fatal("unbound marker acquired financial credit", got)
	}
}
