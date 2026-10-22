package transactions

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func jabLegacyRuntimeSource(t *testing.T, owner string, nonstandard bool) cardano.UTxO {
	t.Helper()
	a, err := cardano.JabAddressFromBech32(owner)
	if err != nil {
		t.Fatal(err)
	}
	address, err := cardano.JabAddressData(a)
	if err != nil {
		t.Fatal(err)
	}
	var price any = uint64(100_000_000)
	asset := constr(0, decodeHex(t, strings.Repeat("33", 28)), []byte{0x44})
	if nonstandard {
		price = int64(-1)
		asset = constr(0, []byte{0x01}, []byte{})
	}
	datum := constr(0, address, price, asset, constr(1))
	raw := enc(t, datum)
	hash := blake2b.Sum256(raw)
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32)}, Address: foreignTestAddress(t, cardano.JabLegacyHash), Lovelace: "2000000", Assets: []cardano.Asset{{Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}}, DatumType: "hash", Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:])}
	if nonstandard {
		source.Assets = append(source.Assets, cardano.Asset{Unit: strings.Repeat("55", 28) + "12", Quantity: "17"})
	}
	return source
}
func jabLegacyRuntimeOutput(t *testing.T, p foreignOutput) any {
	t.Helper()
	multi := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
	for unit, q := range p.Assets {
		policy, name := cbor.ByteString(string(decodeHex(t, unit[:56]))), cbor.ByteString(string(decodeHex(t, unit[56:])))
		if multi[policy] == nil {
			multi[policy] = map[cbor.ByteString]*big.Int{}
		}
		multi[policy][name] = q
	}
	var value any = p.Coins.Uint64()
	if len(multi) > 0 {
		value = []any{value, multi}
	}
	return []any{addressBytes(t, p.Address), value}
}
func jabLegacyRuntimeCheck(t *testing.T, buy bool, nonstandard bool) (*check, cardano.UTxO, *cardano.ForeignOrder, []any, map[uint64]any, map[uint64]any) {
	t.Helper()
	f := newFixture(t)
	seller, _ := cardano.FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
	if !buy {
		seller = f.wallet
	}
	source := jabLegacyRuntimeSource(t, seller, nonstandard)
	order, err := cardano.ParseJabLegacyOrder(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	action := "unlist"
	if buy {
		action = "buy"
	}
	order.RecoveryAddress = seller
	plan, err := planForeignJabLegacy(source, order, action, f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	outputs := []any{}
	for _, p := range plan.Outputs {
		outputs = append(outputs, jabLegacyRuntimeOutput(t, p))
	}
	payer, _ := paymentKey(f.wallet, "mainnet")
	request := Request{Wallet: Wallet{ChangeAddress: f.wallet}, Intent: Intent{Build: &Build{Action: action, Listings: []Listing{{UTxO: source.Ref, Venue: "jamonbread", MarketProfile: "jab-legacy", MarketAddress: source.Address}}}}}
	body := map[uint64]any{0: []any{txInput(t, source.Ref)}, 1: outputs, 2: uint64(200000), 3: uint64(1000), 8: uint64(800), 14: [][]byte{decodeHex(t, payer)}}
	witnesses := map[uint64]any{}
	c := &check{s: f.service, r: request, inputs: map[string]cardano.UTxO{source.Ref.String(): source}, walletKeys: map[string]bool{payer: true}, usedOutputs: map[int]bool{}, summary: newAmounts(), serviceAmount: big.NewInt(5_000_000)}
	if buy {
		c.s.Release.FeeAuthorizationKeyHash = strings.Repeat("79", 28)
		c.s.Release.ServiceFeeVersion = "holder-v1"
		receipt, err := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, source.Ref)
		if err != nil {
			t.Fatal(err)
		}
		p, n := cbor.ByteString(string(decodeHex(t, receipt.Policy))), cbor.ByteString(string(decodeHex(t, receipt.Unit[56:])))
		body[9] = map[cbor.ByteString]any{p: map[cbor.ByteString]any{n: uint64(1)}}
		witnesses[1] = []any{cbor.RawMessage(decodeHex(t, receipt.CBOR))}
		delivery := plan.Outputs[len(plan.Outputs)-1]
		delivery.Assets[receipt.Unit] = big.NewInt(1)
		outputs[len(outputs)-1] = jabLegacyRuntimeOutput(t, delivery)
		outputs = append(outputs, output(t, c.s.Release.ServiceAddress, 5_000_000, "", 0, nil))
		body[1] = outputs
		c.legacySettlement = &legacySettlementContext{Source: source.Ref, Signer: payer, Receipt: receipt}
	}
	jabLegacyRuntimeRefresh(t, c, body, witnesses)
	return c, source, order, outputs, body, witnesses
}
func jabLegacyRuntimeRefresh(t *testing.T, c *check, body, witnesses map[uint64]any) {
	t.Helper()
	tx, err := cardano.ParseTransaction(hex.EncodeToString(enc(t, []any{body, witnesses, true, nil})))
	if err != nil {
		t.Fatal(err)
	}
	c.tx = tx
}

func TestJabLegacyRuntimePlanPreservesCombinedSellerAndNonstandardRecovery(t *testing.T) {
	for _, buy := range []bool{false, true} {
		for _, nonstandard := range []bool{false, true} {
			if buy && nonstandard {
				continue
			}
			c, source, order, _, _, _ := jabLegacyRuntimeCheck(t, buy, nonstandard)
			action := "unlist"
			if buy {
				action = "buy"
			}
			plan, err := planForeignJabLegacy(source, order, action, c.r.Wallet.ChangeAddress, c.s.Provider.(*privateProvider).protocol)
			if err != nil {
				t.Fatal(err)
			}
			if !buy {
				if len(plan.Outputs) != 1 || plan.Outputs[0].Coins.String() != source.Lovelace || !equalAssets(plan.Outputs[0].Assets, inputAssets(source)) {
					t.Fatal("recovery failed to preserve complete live Value")
				}
			} else {
				if plan.Terms.Seller != "98000000" || plan.Terms.VenueFee != "2000000" || plan.Terms.Deposit != "2000000" || plan.Outputs[0].Coins.String() != "100000000" {
					t.Fatal("escrow/proceeds not combined", plan.Terms)
				}
				presentation := foreignPresentation(action, c.r.Wallet.ChangeAddress, plan)
				var seller, escrow string
				for _, payout := range presentation {
					if payout.Label == "Seller" {
						seller = payout.Lovelace
					}
					if payout.Label == "Source escrow returned to owner" {
						escrow = payout.Lovelace
					}
				}
				if seller != "98000000" || escrow != "2000000" {
					t.Fatal("review must separate proceeds from the combined ledger escrow refund", presentation)
				}
				for _, payout := range plan.Outputs {
					if payout.Label == "Source escrow returned to owner" {
						t.Fatal("JOB escrow split into another output")
					}
				}
			}
			if err = c.jabLegacyContext(source, order); err != nil {
				t.Fatal(err)
			}
		}
	}
}
func TestJabLegacyRuntimeRejectsExtraAuthorityDatumsAndSplitPayouts(t *testing.T) {
	for _, name := range []string{"extra body signer", "pubkey hash datum", "pubkey inline datum", "second seller output", "different full seller address", "missing receipt", "wrong receipt source", "receipt separated from NFT", "source collateral", "second script input"} {
		t.Run(name, func(t *testing.T) {
			c, source, order, outputs, body, witnesses := jabLegacyRuntimeCheck(t, true, false)
			switch name {
			case "extra body signer":
				body[14] = [][]byte{decodeHex(t, c.legacySettlement.Signer), decodeHex(t, strings.Repeat("77", 28))}
			case "pubkey hash datum":
				o := output(t, c.s.Release.ServiceAddress, 5_000_000, "", 0, nil)
				o[2] = []any{uint64(0), decodeHex(t, strings.Repeat("11", 32))}
				outputs[len(outputs)-1] = o
			case "pubkey inline datum":
				outputs[len(outputs)-1] = output(t, c.s.Release.ServiceAddress, 5_000_000, "", 0, constr(2))
			case "second seller output":
				outputs = append(outputs, output(t, order.Seller, 2_000_000, "", 0, nil))
			case "different full seller address":
				seller, _ := cardano.FromKeys(order.Owner, strings.Repeat("55", 28), "mainnet")
				outputs[0] = output(t, seller, 100_000_000, "", 0, nil)
			case "missing receipt":
				delete(body, 9)
			case "wrong receipt source":
				wrong, _ := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, cardano.Ref{TxHash: strings.Repeat("dd", 32)})
				c.legacySettlement.Receipt = wrong
			case "receipt separated from NFT":
				receipt := c.legacySettlement.Receipt
				for i, out := range c.tx.Ledger.Outputs() {
					if assets(out)[receipt.Unit] != nil {
						outputs[i] = output(t, c.r.Wallet.ChangeAddress, 2_000_000, order.Policy+order.Name, 1, nil)
					}
				}
				outputs = append(outputs, output(t, c.r.Wallet.ChangeAddress, 2_000_000, receipt.Unit, 1, nil))
			case "source collateral":
				body[13] = []any{txInput(t, source.Ref)}
			case "second script input":
				other := source
				other.Ref = cardano.Ref{TxHash: strings.Repeat("dd", 32)}
				c.inputs[other.Ref.String()] = other
			}
			body[1] = outputs
			jabLegacyRuntimeRefresh(t, c, body, witnesses)
			if err := c.jabLegacyContext(source, order); err == nil {
				t.Fatal("unsafe final composition accepted")
			}
		})
	}
}
func TestJabLegacyUntaggedServiceRequiresPrivateSourceBoundReceipt(t *testing.T) {
	c, _, _, _, _, _ := jabLegacyRuntimeCheck(t, true, false)
	out := c.tx.Ledger.Outputs()[len(c.tx.Ledger.Outputs())-1]
	if !c.jabLegacyServiceTag(out) {
		t.Fatal("authenticated JOB service context not recognized")
	}
	for _, name := range []string{"missing private context", "different profile", "different source", "wrong receipt", "missing mint", "datum marker", "ordinary unrelated output"} {
		t.Run(name, func(t *testing.T) {
			d, s, _, outputs, b, w := jabLegacyRuntimeCheck(t, true, false)
			switch name {
			case "missing private context":
				d.legacySettlement = nil
			case "different profile":
				d.r.Intent.Build.Listings[0].MarketProfile = "jpg-legacy-buysell"
			case "different source":
				d.r.Intent.Build.Listings[0].UTxO = cardano.Ref{TxHash: strings.Repeat("dd", 32)}
			case "wrong receipt":
				d.legacySettlement.Receipt, _ = cardano.NewLegacyFeeReceipt(d.s.Release.FeeAuthorizationKeyHash, cardano.Ref{TxHash: strings.Repeat("dd", 32)})
			case "missing mint":
				delete(b, 9)
			case "datum marker":
				outputs[len(outputs)-1] = output(t, d.s.Release.ServiceAddress, 5_000_000, "", 0, constr(2))
				b[1] = outputs
			case "ordinary unrelated output":
				outputs[len(outputs)-1] = output(t, d.r.Wallet.ChangeAddress, 5_000_000, "", 0, nil)
				b[1] = outputs
			}
			jabLegacyRuntimeRefresh(t, d, b, w)
			if d.jabLegacyServiceTag(d.tx.Ledger.Outputs()[len(d.tx.Ledger.Outputs())-1]) {
				t.Fatal("untagged exception escaped its exact private JOB context", s.Ref)
			}
		})
	}
	// The policy matcher does not validate the quote amount: the ordinary
	// expectedOutput path performs that exact amount/recipient/asset comparison.
	c.serviceAmount = big.NewInt(4_000_000)
	if err := c.expectedOutput(c.s.Release.ServiceAddress, c.serviceAmount, map[string]*big.Int{}, c.jabLegacyServiceTag); err == nil {
		t.Fatal("changed service amount accepted")
	}
}
