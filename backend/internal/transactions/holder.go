package transactions

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
)

// bindHolderInputs only trusts evidence returned by the private quote owner.
// References do not imply a ledger signature, so holder keys must appear in the
// required-signers body as well as in the eventual wallet witness set.
func (c *check) bindHolderInputs(q loyalty.ValidatedQuote) error {
	if len(q.HolderEvidence) > 2 {
		return errors.New("too many holder categories")
	}
	seen := map[string]bool{}
	for _, e := range q.HolderEvidence {
		if seen[e.CategoryID] || !cardano.Policy.MatchString(e.PolicyID) || len(e.Unit) < 56 || e.Unit[:56] != e.PolicyID {
			return errors.New("invalid holder evidence")
		}
		seen[e.CategoryID] = true
		u, referenced := c.reference[e.OutRef.String()]
		if !referenced {
			u = c.inputs[e.OutRef.String()]
		}
		key, err := paymentKey(u.Address, c.s.Network)
		if err != nil || u.Address != e.HolderAddress || key != e.HolderPaymentKey || u.Quantity(e.Unit).String() != "1" || (u.Datum != nil && u.Datum != "") || u.DatumHash != "" || u.ReferenceScript != nil {
			return errors.New("holder evidence changed; refresh quote and review")
		}
		for _, in := range c.tx.Ledger.Collateral() {
			if ref(in) == e.OutRef {
				return errors.New("holder evidence cannot be collateral")
			}
		}
		if _, minted := mintAssets(c.tx.Ledger)[e.Unit]; minted {
			return errors.New("holder NFT cannot be minted or burned")
		}
		c.walletKeys[key] = true
		if c.legacySettlement != nil {
			if referenced {
				return errors.New("legacy holder evidence must be consumed without references")
			}
			if err = c.walletRole(key); err != nil {
				return err
			}
			// The ordinary consumed input requires this actual wallet witness.
			// Adding it to required_signers would change the legacy V1 context.
			c.required[key] = true
		} else if err = c.requireSigner(key); err != nil {
			return err
		}
		if referenced {
			c.usedReferences[e.OutRef.String()] = true
		} else if !q.ActiveChangeControl || q.ActiveChangePaymentKey == "" {
			return errors.New("holder funding requires verified active change payment control")
		}
	}
	return nil
}

// checkHolderRetention runs after settlement claims so a qualifying NFT cannot
// be reused as seller/royalty/refund/NFT settlement, a listing or a transfer.
func (c *check) checkHolderRetention(q loyalty.ValidatedQuote) error {
	for _, e := range q.HolderEvidence {
		if _, referenced := c.reference[e.OutRef.String()]; referenced {
			continue
		}
		found := false
		for i, out := range c.tx.Ledger.Outputs() {
			n := assets(out)[e.Unit]
			if n == nil || n.Sign() == 0 {
				continue
			}
			address, err := cardano.OutputAddress(out)
			if err != nil {
				return err
			}
			if found || n.String() != "1" || c.usedOutputs[i] || address != c.r.Wallet.ChangeAddress || out.Datum() != nil || out.DatumHash() != nil || out.ScriptRef() != nil {
				return errors.New("holder NFT must return in ordinary verified wallet change")
			}
			found = true
		}
		if !found {
			return errors.New("transaction does not retain qualifying holder NFT")
		}
		active, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
		if err != nil || active != q.ActiveChangePaymentKey {
			return errors.New("holder return payment context differs from proof")
		}
	}
	return nil
}
