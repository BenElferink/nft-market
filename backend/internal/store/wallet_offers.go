package store

import (
	"context"
	"errors"
)

// WalletOffers is bounded indexed discovery. Address hints never grant the
// controlling key or alter the original source, offeror or requested target.
func (db *DB) WalletOffers(ctx context.Context, address string, paymentAddresses, paymentKeys []string) ([]Document, error) {
	if len(paymentAddresses) > 400 || len(paymentKeys) > 200 {
		return nil, errors.New("wallet offer discovery exceeds its safe limit")
	}
	return db.Documents(ctx, `SELECT body FROM offers WHERE chain='cardano' AND (body->>'offeror'=$1 OR body->>'offeror'=ANY($2::text[]) OR (body ? 'marketOrder' AND body->'marketOrder'->>'makerAuthority'=ANY($3::text[]))) ORDER BY id LIMIT 500`, address, paymentAddresses, paymentKeys)
}
