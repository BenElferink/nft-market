package transactions

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
)

type tokenRiotWireInput struct {
	cardano.Ref
	Address, Lovelace, DatumType, DatumCbor, DatumHash string
	Assets                                             []cardano.Asset
}

func (u tokenRiotWireInput) utxo() cardano.UTxO {
	return cardano.UTxO{Ref: u.Ref, Address: u.Address, Lovelace: u.Lovelace, Assets: u.Assets, DatumType: u.DatumType, Datum: u.DatumCbor, DatumHash: u.DatumHash}
}
func tokenRiotInputs(t *testing.T) (cardano.UTxO, cardano.UTxO) {
	t.Helper()
	raw, err := os.ReadFile("../cardano/testdata/tokenriot-mainnet.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Configuration tokenRiotWireInput
		Witnesses     []struct{ Input tokenRiotWireInput }
	}
	if err = json.Unmarshal(raw, &fixture); err != nil || len(fixture.Witnesses) == 0 {
		t.Fatal(err)
	}
	return fixture.Witnesses[0].Input.utxo(), fixture.Configuration.utxo()
}
func TestTokenRiotLiveConfigurationAndCanonicalSettlement(t *testing.T) {
	f := newFixture(t)
	source, config := tokenRiotInputs(t)
	f.provider.rows = append(f.provider.rows, config)
	validity := cardano.TokenRiotValidity{From: big.NewInt(1800000000000), Until: big.NewInt(1800000300000)}
	for _, scenario := range []string{"current", "missing", "duplicate", "wrong-quantity", "wrong-script", "wrong-datum"} {
		t.Run(scenario, func(t *testing.T) {
			rows := append([]cardano.UTxO(nil), f.provider.rows...)
			current := config
			switch scenario {
			case "missing":
				rows = rows[:len(rows)-1]
			case "duplicate":
				copy := config
				copy.Index++
				rows = append(rows, copy)
			case "wrong-quantity":
				current.Assets = []cardano.Asset{{Unit: cardano.TokenRiotConfigUnit, Quantity: "2"}}
				rows[len(rows)-1] = current
			case "wrong-script":
				current.Address = f.wallet
				rows[len(rows)-1] = current
			case "wrong-datum":
				current.DatumHash = strings.Repeat("0", 64)
				rows[len(rows)-1] = current
			}
			providerCopy := *f.provider
			providerCopy.rows = rows
			service := f.service
			service.Provider = &providerCopy
			live, err := tokenRiotLivePlan(context.Background(), service, source, "buy", f.wallet, validity)
			if scenario != "current" {
				if err == nil {
					t.Fatal("accepted invalid config", scenario)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			order, err := cardano.DecodeForeignOrder(source, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			order.TokenRiotPlan = live
			plan, err := planForeign(source, order, "buy", "", f.wallet, f.provider.protocol)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Terms.Deposit != source.Lovelace || plan.Terms.Escrow != source.Lovelace || plan.Terms.Seller != order.Price.String() || plan.NFTDeposit.Cmp(source.Quantity("lovelace")) < 0 {
				t.Fatal("source escrow or exact seller price changed", plan.Terms)
			}
			if plan.Outputs[len(plan.Outputs)-1].Label != "ADA with your NFT" || len(plan.Terms.Payouts) != len(plan.Outputs)-1 || planPrice(plan).Cmp(order.Price) <= 0 {
				t.Fatal("incomplete prepared outputs", plan.Terms)
			}
		})
	}
	// The datum fixes the full owner address, including its original stake key.
	order, err := cardano.DecodeForeignOrder(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	ownerChange, _ := cardano.FromKeys(order.Owner, strings.Repeat("77", 28), "mainnet")
	remove, err := cardano.TokenRiotPlanRemove(source, ownerChange, validity, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	order.TokenRiotPlan = remove
	plan, err := planForeign(source, order, "unlist", "", ownerChange, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Outputs[0].Address != order.Seller || plan.Outputs[0].Address == ownerChange || plan.Refund.String() != source.Lovelace {
		t.Fatal("recovery diverted original owner value", plan.Outputs)
	}
	if foreignPresentation("unlist", ownerChange, plan)[0].Address != order.Seller {
		t.Fatal("confirmation showed a different refund recipient")
	}
}
func TestTokenRiotExactSellerMinimumCannotBeToppedUp(t *testing.T) {
	f := newFixture(t)
	source, config := tokenRiotInputs(t)
	f.provider.rows = append(f.provider.rows, config)
	raw, err := cardano.Datum(source.Datum)
	if err != nil {
		t.Fatal(err)
	}
	_, fields, _ := cardano.Constr(raw)
	_, price, _ := cardano.Constr(fields[1])
	price[2] = uint64(1)
	fields[1] = cbor.Tag{Number: 121, Content: price}
	encoded, err := cardano.Encode(cbor.Tag{Number: 121, Content: fields})
	if err != nil {
		t.Fatal(err)
	}
	source.Datum = hex.EncodeToString(encoded)
	source.DatumHash = ""
	validity := cardano.TokenRiotValidity{From: big.NewInt(1800000000000), Until: big.NewInt(1800000300000)}
	order, err := cardano.DecodeForeignOrder(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	order.TokenRiotPlan, err = tokenRiotLivePlan(context.Background(), f.service, source, "buy", f.wallet, validity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = planForeign(source, order, "buy", "", f.wallet, f.provider.protocol); err == nil {
		t.Fatal("silently increased an equality-constrained seller price")
	}
}
func TestTokenRiotLedgerSlotValidity(t *testing.T) {
	got, err := tokenRiotBodyValidity(4492800, 4493100)
	if err != nil || got.From.String() != "1596059091000" || got.Until.String() != "1596059391000" {
		t.Fatal(got, err)
	}
	for _, bounds := range [][2]uint64{{0, 100}, {4492800, 4492800}, {4492900, 4492800}, {4492800, ^uint64(0)}} {
		if _, err = tokenRiotBodyValidity(bounds[0], bounds[1]); err == nil {
			t.Fatal("accepted invalid validity", bounds)
		}
	}
}
