package transactions

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"golang.org/x/crypto/blake2b"
)

func TestCNFTConfirmationSeparatesProceedsFromEscrowAndFunding(t *testing.T) {
	owner := strings.Repeat("11", 28)
	unit := strings.Repeat("aa", 28) + "41"
	incidental := strings.Repeat("66", 28) + "61"
	ownerBytes, _ := hex.DecodeString(owner)
	activityPolicy, _ := hex.DecodeString(cardano.CNFTActivityPolicy)
	activityName, _ := hex.DecodeString(cardano.CNFTActivityName)
	for _, tc := range []struct {
		name, profile, action, coins string
		datum                        any
		assets                       []cardano.Asset
	}{
		{"legacy escrow refund", "cnft-v1", "buy", "3000000", constr(0, ownerBytes, uint64(100_000_000), constr(1)), []cardano.Asset{{Unit: unit, Quantity: "1"}}},
		{"legacy separate escrow", "cnft-v1", "buy", "3000000", constr(0, ownerBytes, uint64(100_000_000), constr(0)), []cardano.Asset{{Unit: unit, Quantity: "1"}}},
		{"direct owner aliases residual", "cnft-v3-direct", "buy", "3000000", constr(0, ownerBytes, []any{constr(0, ownerBytes, cardano.CNFTValueData(cardano.CNFTValue{"": big.NewInt(100_000_000)}))}, constr(1), activityName, activityPolicy, []byte("CNFT"), bytes.Repeat([]byte{0x55}, 28), bytes.Repeat([]byte{0x44}, 28)), []cardano.Asset{{Unit: unit, Quantity: "1"}, {Unit: incidental, Quantity: "7"}}},
		{"direct offer economic credit", "cnft-v3-direct", "accept-offer", "100000000", constr(0, ownerBytes, []any{constr(0, ownerBytes, cardano.CNFTValueData(cardano.CNFTValue{unit: big.NewInt(1)})), constr(0, bytes.Repeat([]byte{0x44}, 28), cardano.CNFTValueData(cardano.CNFTValue{"": big.NewInt(2_000_000)}))}, constr(1), activityName, activityPolicy, []byte("CNFT"), bytes.Repeat([]byte{0x55}, 28), bytes.Repeat([]byte{0x44}, 28)), []cardano.Asset{{Unit: incidental, Quantity: "7"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			raw := enc(t, tc.datum)
			hash := blake2b.Sum256(raw)
			u := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32)}, Address: foreignTestAddress(t, cardano.CNFTHashes[tc.profile]), Lovelace: tc.coins, Assets: tc.assets, Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:]), DatumType: "hash"}
			order, err := cardano.DecodeForeignOrder(u, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			plan, err := planForeignCNFT(u, order, tc.action, unit, f.wallet, f.provider.protocol)
			if err != nil {
				t.Fatal(err)
			}
			shown := foreignPresentation(tc.action, f.wallet, plan)
			// Preparation crosses JSON before final validation; empty native
			// asset slices must retain the exact same confirmation semantics.
			wire, err := json.Marshal(shown)
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(wire, &shown); err != nil {
				t.Fatal(err)
			}
			c := &check{r: Request{Intent: Intent{Payouts: shown, Build: &Build{Action: tc.action}}}, summary: newAmounts()}
			if err = c.foreignConfirmation(foreignPresentation(tc.action, f.wallet, plan), false); err != nil {
				t.Fatal("prepared rows changed across JSON", err)
			}
			c.summary.Seller.Set(mustAmount(plan.Terms.Seller))
			c.summary.Royalty.Set(mustAmount(plan.Terms.Royalty))
			c.summary.VenueFee.Set(mustAmount(plan.Terms.VenueFee))
			c.summary.NFTDeposit.Set(plan.NFTDeposit)
			if err = c.confirmation(); err != nil {
				t.Fatal("valid source-derived confirmation rejected", err, shown)
			}
			if tc.action == "buy" {
				debits, ledger := new(big.Int), new(big.Int)
				for _, row := range shown {
					if row.Side == "debit" {
						debits.Add(debits, mustAmount(row.Lovelace))
					}
				}
				for _, out := range plan.Outputs {
					ledger.Add(ledger, out.Coins)
				}
				ledger.Sub(ledger, mustAmount(u.Lovelace))
				if debits.Cmp(ledger) != 0 {
					t.Fatal("wallet funding was omitted or source escrow counted twice", debits, ledger, shown)
				}
			}
			for i := range shown {
				if shown[i].Label == "Seller" {
					shown[i].Lovelace = new(big.Int).Add(mustAmount(shown[i].Lovelace), big.NewInt(1)).String()
					break
				}
			}
			if c.confirmation() == nil || c.foreignConfirmation(foreignPresentation(tc.action, f.wallet, plan), false) == nil {
				t.Fatal("altered economic proceeds survived confirmation")
			}
		})
	}
}
