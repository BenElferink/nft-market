package transactions

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/puddle/v2"
)

// A fresh connection pool and service represent process-local state loss. The
// provider and signing key remain deterministic local fixtures, not live KMS.
func TestHolderAuthorizationUnknownRestartRecoversDurableIdentityWithoutSigner(t *testing.T) {
	f, signer := boundaryAuthorizedFixture(t)
	ctx := context.Background()
	f.provider.submitError = errors.New("fixture provider response lost after acceptance")
	_, err := f.service.Submit(ctx, f.request)
	var pending *PendingSubmissionError
	if !errors.As(err, &pending) || pending.Hash != f.request.BodyHash {
		t.Fatal("unknown dispatch lost body identity", err)
	}
	var wire, witness string
	if err = f.service.Loyalty.DB.Pool.QueryRow(ctx, `SELECT signed_cbor,authorization_witness FROM fee_authorizations WHERE network='mainnet' AND body_hash=$1`, f.request.BodyHash).Scan(&wire, &witness); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, config.Config{DatabaseURL: os.Getenv("TEST_DATABASE_URL")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restarted := f.service
	loyalty := *f.service.Loyalty
	loyalty.DB = db
	restarted.Loyalty = &loyalty
	restarted.Signer = nil
	f.provider.rows = nil // Already consumed inputs cannot be used to build again.
	_, err = restarted.Submit(ctx, f.request)
	if !errors.As(err, &pending) || pending.Hash != f.request.BodyHash || signer.calls != 1 || f.provider.submissions != 1 {
		t.Fatal("restart resigned, redispatched or lost pending identity", err, signer.calls, f.provider.submissions)
	}
	var afterWire, afterWitness string
	var candidates, authorizations int
	if err = db.Pool.QueryRow(ctx, `SELECT signed_cbor,authorization_witness,(SELECT count(*) FROM loyalty_candidates WHERE body_hash=$1),(SELECT count(*) FROM fee_authorizations WHERE body_hash=$1) FROM fee_authorizations WHERE network='mainnet' AND body_hash=$1`, f.request.BodyHash).Scan(&afterWire, &afterWitness, &candidates, &authorizations); err != nil {
		t.Fatal(err)
	}
	if wire != afterWire || witness != afterWitness || candidates != 1 || authorizations != 1 {
		t.Fatal("restart changed durable bytes or duplicated attribution", candidates, authorizations)
	}
	tx, err := cardano.ParseTransaction(afterWire)
	if err != nil || tx.Hash != f.request.BodyHash || len(tx.Ledger.Witnesses().Vkey()) != 2 {
		t.Fatal("durable signed artifact was not preserved", err)
	}
}

func TestHolderAuthorizationDependencyFailuresNeverDispatch(t *testing.T) {
	for _, mode := range []string{"signer-disabled", "database-unavailable", "quote-expired", "provider-unavailable"} {
		t.Run(mode, func(t *testing.T) {
			f, signer := boundaryAuthorizedFixture(t)
			ctx := context.Background()
			if _, err := f.service.Validate(ctx, f.request); err != nil {
				t.Fatal("valid baseline failed before dependency interruption", err)
			}
			providerFailure := errors.New("fixture provider unavailable")
			switch mode {
			case "signer-disabled":
				f.service.Signer = nil
			case "database-unavailable":
				db, err := store.Open(ctx, config.Config{DatabaseURL: os.Getenv("TEST_DATABASE_URL")})
				if err != nil {
					t.Fatal(err)
				}
				db.Close()
				loyalty := *f.service.Loyalty
				loyalty.DB = db
				f.service.Loyalty = &loyalty
			case "quote-expired":
				if _, err := f.service.Loyalty.DB.Pool.Exec(ctx, `UPDATE loyalty_quotes SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, f.request.FeeQuoteID); err != nil {
					t.Fatal(err)
				}
			case "provider-unavailable":
				f.service.Provider = &recoveryUnavailableProvider{privateProvider: f.provider, failure: providerFailure}
			}
			_, err := f.service.Submit(ctx, f.request)
			if err == nil {
				t.Fatal("unavailable dependency accepted submission")
			}
			switch mode {
			case "signer-disabled":
				// This boundary currently exposes no typed signer-unavailable error.
				if !strings.Contains(err.Error(), "release-pinned fee signer unavailable") {
					t.Fatal("request failed before testing the disabled signer", err)
				}
			case "database-unavailable":
				if !errors.Is(err, puddle.ErrClosedPool) {
					t.Fatal("request did not reach the unavailable database", err)
				}
			case "quote-expired":
				if !errors.Is(err, loyalty.ErrInvalid) {
					t.Fatal("request failed for a cause other than quote expiry", err)
				}
			case "provider-unavailable":
				if !errors.Is(err, providerFailure) {
					t.Fatal("request did not reach the unavailable provider", err)
				}
			}
			if signer.calls != 0 || f.provider.submissions != 0 {
				t.Fatal("dependency failure reached signing or dispatch", signer.calls, f.provider.submissions)
			}
		})
	}
}

func TestHolderAuthorizationRevokedDuringSigningPreservesArtifactWithoutDispatch(t *testing.T) {
	for _, mode := range []string{"quote-expired", "rollback-suspended"} {
		t.Run(mode, func(t *testing.T) {
			f, signer := boundaryAuthorizedFixture(t)
			ctx := context.Background()
			signer.before = func() error {
				if mode == "quote-expired" {
					_, err := f.service.Loyalty.DB.Pool.Exec(ctx, `UPDATE loyalty_quotes SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, f.request.FeeQuoteID)
					return err
				}
				_, err := f.service.Loyalty.DB.Pool.Exec(ctx, `SELECT suspend_loyalty_program('mainnet')`)
				return err
			}
			if _, err := f.service.Submit(ctx, f.request); err == nil {
				t.Fatal("revoked quote dispatched after signing")
			}
			if signer.calls != 1 || f.provider.submissions != 0 {
				t.Fatal("post-signing invalidation did not fence provider dispatch", signer.calls, f.provider.submissions)
			}
			var state, wire string
			var candidates int
			if err := f.service.Loyalty.DB.Pool.QueryRow(ctx, `SELECT state,signed_cbor,(SELECT count(*) FROM loyalty_candidates WHERE body_hash=$1 AND status='pending') FROM fee_authorizations WHERE network='mainnet' AND body_hash=$1`, f.request.BodyHash).Scan(&state, &wire, &candidates); err != nil {
				t.Fatal(err)
			}
			tx, err := cardano.ParseTransaction(wire)
			if err != nil || state != "authorized" || candidates != 1 || tx.Hash != f.request.BodyHash {
				t.Fatal("post-signing invalidation erased pending attribution or signed artifact", state, candidates, err)
			}
			_, err = f.service.Submit(ctx, f.request)
			var pending *PendingSubmissionError
			if !errors.As(err, &pending) || pending.Hash != f.request.BodyHash || signer.calls != 1 || f.provider.submissions != 0 {
				t.Fatal("retry lost original authority or signed/dispatched a replacement", err, signer.calls, f.provider.submissions)
			}
		})
	}
}

type recoveryUnavailableProvider struct {
	*privateProvider
	failure error
}

func (p *recoveryUnavailableProvider) Resolve(context.Context, []cardano.Ref) ([]cardano.UTxO, error) {
	return nil, p.failure
}
