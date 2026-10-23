package transactions

import (
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// An explicit empty receive selection means ADA-only proceeds for an existing
// Value offer. Keep that operand distinct from an omitted compatibility choice
// when Prepare sends the intent back through JSON.
func (b Build) MarshalJSON() ([]byte, error) {
	type wire Build
	raw, e := json.Marshal(wire(b))
	if e != nil || b.SelectedReceives == nil || len(b.SelectedReceives) != 0 {
		return raw, e
	}
	var fields map[string]json.RawMessage
	if e = json.Unmarshal(raw, &fields); e != nil {
		return nil, e
	}
	fields["selectedReceives"] = json.RawMessage("[]")
	return json.Marshal(fields)
}

// Source selections are transaction operands, not a new payout authority.
// Datum payouts and each unselected source unit remain independently enforced.
func bindCNFTSelection(order *cardano.ForeignOrder, b *Build) error {
	if order.CNFT == nil {
		return nil
	}
	if b.MigrationOrder != nil {
		return errors.New("CNFT trade and recovery cannot carry unrelated Aggro migration operands")
	}
	if len(b.SelectedPayments) != 0 || b.SelectedPaymentUnit != "" {
		return errors.New("CNFT fixed payout Values do not contain wildcard payment choices")
	}
	if b.SelectedReceives != nil && b.Action != "buy" && b.Action != "accept-offer" {
		return errors.New("CNFT source selection applies only to a reviewed trade")
	}
	if len(b.SelectedReceives) > 64 {
		return errors.New("CNFT source selection exceeds its raw asset bound")
	}
	order.CNFT.SelectedReceives = b.SelectedReceives
	return nil
}
