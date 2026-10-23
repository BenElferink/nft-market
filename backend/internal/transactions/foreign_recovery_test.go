package transactions

import (
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"strings"
	"testing"
)

func TestRecoveryOnlyOrderCannotBecomeAFreePurchaseOrMigration(t *testing.T) {
	f := newFixture(t)
	u, _ := foreignTestJPG(t, false)
	u.Assets = append(u.Assets, cardano.Asset{Unit: strings.Repeat("cc", 28) + "42", Quantity: "500"})
	o, err := cardano.DecodeForeignRecovery(u, "mainnet")
	if err != nil || !o.RecoveryOnly {
		t.Fatal(o, err)
	}
	for _, action := range []string{"buy", "migrate", "accept-offer"} {
		if recoveryAction(o, action) == nil {
			t.Fatal("recovery authority was transferred to", action)
		}
		if _, err = planForeign(u, o, action, "", f.wallet, f.provider.protocol); err == nil {
			t.Fatal("zero-price recovery became", action)
		}
	}
	plan, err := planForeign(u, o, "unlist", "", f.wallet, f.provider.protocol)
	if err != nil || len(plan.Outputs) != 1 || plan.Outputs[0].Address != o.Seller || len(plan.Outputs[0].Assets) != len(u.Assets) || plan.Refund.Cmp(u.Quantity("lovelace")) < 0 {
		t.Fatal("incomplete owner Value refund", plan, err)
	}
	for _, a := range u.Assets {
		if plan.Outputs[0].Assets[a.Unit].String() != a.Quantity {
			t.Fatal("recovered native quantity changed")
		}
	}
	shown := foreignPresentation("unlist", f.wallet, plan)
	if len(shown) == 0 || len(shown[0].Assets) != len(u.Assets) {
		t.Fatal("confirmation omitted native recovery value", shown)
	}
	changed := shown
	changed[0].Assets = changed[0].Assets[:1]
	c := &check{r: Request{Intent: Intent{Payouts: changed}}}
	if c.foreignConfirmation(foreignPresentation("unlist", f.wallet, plan), false) == nil {
		t.Fatal("omitted recovery asset disclosure accepted")
	}
}
