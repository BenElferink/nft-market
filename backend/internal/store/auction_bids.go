package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
)

const AuctionBidPageSize = 32

var ErrAuctionBidCursor = errors.New("invalid auction bid cursor")

type auctionBidCursor struct {
	Amount string `json:"amount"`
	ID     string `json:"id"`
}

func readAuctionBidCursor(raw string) (auctionBidCursor, error) {
	var c auctionBidCursor
	if raw == "" {
		return c, nil
	}
	if len(raw) > 512 {
		return c, ErrAuctionBidCursor
	}
	b, e := base64.RawURLEncoding.DecodeString(raw)
	if e != nil || json.Unmarshal(b, &c) != nil {
		return c, ErrAuctionBidCursor
	}
	q, ok := new(big.Int).SetString(c.Amount, 10)
	if !ok || q.Sign() <= 0 || !q.IsUint64() || q.String() != c.Amount || !strings.HasPrefix(c.ID, "cnft-v3-escrow:") || len(c.ID) > 160 {
		return c, ErrAuctionBidCursor
	}
	return c, nil
}
func (db *DB) AuctionListing(ctx context.Context, id string) (Document, error) {
	return db.Document(ctx, `SELECT body FROM listings WHERE chain='cardano' AND id=$1 AND body->>'marketProfile'='cnft-v3-auction'`, id)
}

// Membership provides the selective unit lookup. Cursor progress is based on
// indexed candidates, including rows later filtered by fresh ledger checks.
func (db *DB) AuctionBidCandidates(ctx context.Context, unit, unlocker, witness, cursor string) ([]Document, string, bool, error) {
	if !marketNativeUnit.MatchString(unit) || len(unit) < 56 {
		return nil, "", false, errors.New("invalid auction target")
	}
	after, e := readAuctionBidCursor(cursor)
	if e != nil {
		return nil, "", false, e
	}
	amount := after.Amount
	if amount == "" {
		amount = "0"
	}
	rows, e := db.Documents(ctx, `SELECT o.body FROM market_order_members m JOIN offers o ON o.chain=m.chain AND o.id=m.document_id
 WHERE m.chain='cardano' AND m.document_kind='offers' AND m.role='requested' AND m.payout_index=0 AND m.unit=$1
 AND o.body->>'marketProfile'='cnft-v3-escrow' AND o.body->'auctionBid'->>'unlockingValidatorHash'=$2 AND o.body->'auctionBid'->>'witnessPolicy'=$3
 AND o.amount_lovelace ~ '^[1-9][0-9]{0,19}$' AND o.amount_lovelace::numeric<=18446744073709551615
 AND ($4='' OR o.amount_lovelace::numeric<$5::numeric OR (o.amount_lovelace::numeric=$5::numeric AND o.id>$4))
 ORDER BY o.amount_lovelace::numeric DESC,o.id ASC LIMIT $6`, unit, unlocker, witness, after.ID, amount, AuctionBidPageSize+1)
	if e != nil {
		return nil, "", false, e
	}
	more := len(rows) > AuctionBidPageSize
	if !more {
		return rows, "", false, nil
	}
	rows = rows[:AuctionBidPageSize]
	last := rows[len(rows)-1]
	raw, e := json.Marshal(auctionBidCursor{Amount: String(last, "amountLovelace"), ID: String(last, "id")})
	if e != nil {
		return nil, "", false, e
	}
	return rows, base64.RawURLEncoding.EncodeToString(raw), true, nil
}
