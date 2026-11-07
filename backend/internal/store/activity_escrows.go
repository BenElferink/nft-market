package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

const ActivityEscrowPageSize = 32

var ErrActivityEscrowCursor = errors.New("invalid Activity escrow cursor")

func activityEscrowCursor(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if len(raw) > 512 {
		return "", ErrActivityEscrowCursor
	}
	decoded, e := base64.RawURLEncoding.DecodeString(raw)
	var id string
	if e != nil || json.Unmarshal(decoded, &id) != nil || !strings.HasPrefix(id, "cnft-v3-exchanger:") || len(id) > 160 {
		return "", ErrActivityEscrowCursor
	}
	return id, nil
}
func (db *DB) ActivityEscrow(ctx context.Context, id string) (Document, error) {
	return db.Document(ctx, `SELECT body FROM offers WHERE chain='cardano' AND id=$1 AND body->>'marketProfile'='cnft-v3-exchanger'`, id)
}

// Keep the default-collation primary-key range and keyset cursor. The next
// alphabetic prefix is an upper bound under both C and en_US.utf8; a punctuation
// sentinel (":" -> ";") is not. The exact byte-prefix predicate excludes
// neighboring profile names within that range without a collation/index change.
func (db *DB) ActivityEscrowCandidates(ctx context.Context, cursor string) ([]Document, string, bool, error) {
	after, e := activityEscrowCursor(cursor)
	if e != nil {
		return nil, "", false, e
	}
	rows, e := db.Documents(ctx, `SELECT body FROM offers WHERE chain='cardano' AND id>=$1 AND id<$2 AND id>$3 AND starts_with(id,$1) ORDER BY id LIMIT $4`, "cnft-v3-exchanger:", "cnft-v3-exchanges", after, ActivityEscrowPageSize+1)
	if e != nil {
		return nil, "", false, e
	}
	more := len(rows) > ActivityEscrowPageSize
	if !more {
		return rows, "", false, nil
	}
	rows = rows[:ActivityEscrowPageSize]
	raw, e := json.Marshal(String(rows[len(rows)-1], "id"))
	if e != nil {
		return nil, "", false, e
	}
	return rows, base64.RawURLEncoding.EncodeToString(raw), true, nil
}
