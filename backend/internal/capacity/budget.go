package capacity

import (
	"context"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func SQLBudgetCheck(db *store.DB, b config.DatabaseRoleBudget, target Target) BudgetCheck {
	return func(ctx context.Context, desired Profile, q Qualification) error {
		if db == nil || b.InstanceConnectionName != target.SQLConnectionName || !desired.Valid() || q.Profile != desired || q.TargetFingerprint != target.Fingerprint() || q.SourceRevision != target.SourceRevision || !sha256RE.MatchString(q.ReceiptSHA256) || !q.ConnectionBudgetOK || q.MaxConnections < 1 || q.MaxConnections > 100000 {
			return errors.New("requested SQL profile capacity is unqualified")
		}
		if err := b.ValidateActualMaxConnections(int(q.MaxConnections)); err != nil {
			return err
		}
		// A receipt's future-tier capacity is separate from the current live
		// authenticated observation; both are mandatory.
		e, err := db.VerifyCapacity(ctx)
		if err != nil {
			return err
		}
		if e.ObservedAt.IsZero() || time.Since(e.ObservedAt) > 10*time.Second {
			return errors.New("current SQL budget observation is stale")
		}
		return b.ValidateActualMaxConnections(e.ActualMaxConnections)
	}
}
