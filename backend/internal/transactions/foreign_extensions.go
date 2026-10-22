package transactions

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// A Wayup owner may be a stake key. This authority is deliberately scoped to
// its deployed cancel branch; stake keys never become wallet funding keys.
func (c *check) walletControlsForeignOwner(order *cardano.ForeignOrder) bool {
	if order.Wayup == nil {
		return c.walletKeys[order.Owner]
	}
	for _, address := range append([]string{c.r.Wallet.ChangeAddress}, c.r.Wallet.Addresses...) {
		if _, err := cardano.WayupCancellationAuthority(order.Wayup, address); err == nil {
			return true
		}
	}
	return false
}
func (c *check) requireForeignOwner(order *cardano.ForeignOrder) error {
	if order.Wayup == nil {
		return c.requireSigner(order.Owner)
	}
	if err := c.walletRole(order.Owner); err != nil {
		return err
	}
	if !c.walletControlsForeignOwner(order) {
		return errors.New("wallet does not control the Wayup cancellation key")
	}
	for _, signer := range c.tx.Ledger.RequiredSigners() {
		if signer.String() == order.Owner {
			c.required[order.Owner] = true
			return nil
		}
	}
	return errors.New("Wayup cancellation signer is missing")
}
func migrationOwner(order *cardano.ForeignOrder, wallet Wallet, network string) string {
	if order.Wayup != nil {
		key, _ := paymentKey(wallet.ChangeAddress, network)
		return key
	}
	return order.Owner
}

// V1 context translation rejects inline datums and reference inputs anywhere
// in the body. One operation signer/order also prevents accidental co-spending.
func (c *check) legacyContext(source cardano.UTxO, order *cardano.ForeignOrder) error {
	if order.FliprNative != nil {
		return c.fliprNativeContext(source, order)
	}
	if order.CNFT != nil {
		return c.cnftContext(source, order)
	}
	if isJabLegacyOrder(order) {
		return c.jabLegacyContext(source, order)
	}
	if order.Legacy == nil || order.Profile.Language != "PlutusV1" || source.DatumType != "hash" {
		return errors.New("legacy recovery requires its hash-datum V1 output")
	}
	signer := order.Owner
	if c.legacySettlement != nil && c.legacySettlement.Source == source.Ref {
		signer = c.legacySettlement.Signer
	}
	if len(c.tx.Ledger.ReferenceInputs()) != 0 || len(c.tx.Ledger.RequiredSigners()) != 1 || c.tx.Ledger.RequiredSigners()[0].String() != signer {
		return errors.New("legacy operation requires exactly its operation signer and no reference inputs")
	}
	for _, input := range c.inputs {
		if input.DatumType == "inline" {
			return errors.New("inline input datums are incompatible with legacy recovery")
		}
		if input.Ref != source.Ref {
			if _, err := paymentKey(input.Address, c.s.Network); err != nil {
				return errors.New("legacy recovery requires a single script input")
			}
			if input.Datum != nil && input.Datum != "" || input.DatumHash != "" || input.ReferenceScript != nil {
				return errors.New("legacy wallet funding must be ordinary and have no datum or script")
			}
		}
	}
	for _, out := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		if out.Datum() != nil {
			return errors.New("inline output datums are incompatible with legacy recovery")
		}
	}
	if order.Legacy.Profile == "cnft-v2" {
		found := false
		for _, input := range c.inputs {
			if input.Ref == source.Ref {
				continue
			}
			key, err := paymentKey(input.Address, c.s.Network)
			if err == nil && key == order.Owner {
				found = true
			}
		}
		if !found {
			return errors.New("CNFT v2 recovery requires an ordinary owner payment input")
		}
	}
	return nil
}

func foreignPaymentOwnerAddress(order *cardano.ForeignOrder, wallet Wallet, network string) (string, error) {
	for _, address := range append([]string{wallet.ChangeAddress}, wallet.Addresses...) {
		key, err := paymentKey(address, network)
		if err == nil && key == order.Owner {
			return address, nil
		}
	}
	return "", errors.New("connected wallet does not control the foreign owner payment key")
}
