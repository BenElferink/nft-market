package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// reservedConnection mirrors the broker's single reserved lease connection.
func reservedConnection(t *testing.T, db *DB) *pgxpool.Pool {
	t.Helper()
	cfg := db.Pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 1
	// The same server-side bounds as the production reserved connection.
	params := map[string]string{}
	for k, v := range cfg.ConnConfig.RuntimeParams {
		params[k] = v
	}
	params["application_name"] = "aggro:worker-lease"
	params["lock_timeout"] = "5s"
	params["statement_timeout"] = "8s"
	cfg.ConnConfig.RuntimeParams = params
	reserved, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reserved.Close)
	return reserved
}

// saturate holds every free shared-pool connection until the test ends.
func saturate(t *testing.T, db *DB) {
	t.Helper()
	ctx := context.Background()
	for {
		bctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		tx, err := db.Pool.Begin(bctx)
		cancel()
		if err != nil {
			break
		}
		t.Cleanup(func() { tx.Rollback(ctx) })
	}
	if db.Pool.Stat().IdleConns() != 0 || db.Pool.Stat().TotalConns() != db.Pool.Config().MaxConns {
		t.Fatalf("shared pool not saturated: %+v", db.Pool.Stat())
	}
}

func within(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

// #334: on 26 Nov slow pipeline commits held every shared-pool connection, the
// Ogmios ownership check timed out under its 2 s bound, and the fenced session
// opened a budget-charged recovery episode. Ogmios admission must run on the
// reserved connection while UTxO RPC/Kupo admission stays on the shared pool.
func TestOgmiosAdmissionUsesReservedConnectionUnderPoolSaturation(t *testing.T) {
	db, _, p := admissionFixture(t)
	reserved := reservedConnection(t, db)
	saturate(t, db)
	r := sessionRequest(p, 1, 0)

	ctx, cancel := within(300 * time.Millisecond)
	_, err := db.ProviderSession(ctx, "take", r)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("without a reserved connection Ogmios admission should starve: %v", err)
	}

	db.LeasePool = reserved
	ctx, cancel = within(2 * time.Second)
	defer cancel()
	d, err := db.ProviderSession(ctx, "take", r)
	if err != nil || !d.Allowed {
		t.Fatalf("take starved despite the reserved connection: %+v %v", d, err)
	}
	r.Token = d.Token
	if d, err = db.ProviderSession(ctx, "check", r); err != nil || !d.Allowed {
		t.Fatalf("check starved despite the reserved connection: %+v %v", d, err)
	}
	if err = db.RecordProviderMetric(ctx, r.Port, "call", 1); err != nil {
		t.Fatalf("ogmios call metric starved: %v", err)
	}
	if err = db.ProviderSessionOutcome(ctx, r, "ready"); err != nil {
		t.Fatalf("ogmios outcome starved: %v", err)
	}
	if d, err = db.ProviderSession(ctx, "release", r); err != nil || !d.Allowed {
		t.Fatalf("release starved despite the reserved connection: %+v %v", d, err)
	}
	if err = db.ProviderCooldown(ctx, r.Port, 30*time.Second); err != nil {
		t.Fatalf("ogmios cooldown starved: %v", err)
	}

	// High-rate Kupo/UTxO RPC admission keeps using the shared pool, so it
	// cannot queue source-lease renewal on the single reserved connection.
	kctx, kcancel := within(300 * time.Millisecond)
	defer kcancel()
	if _, err = db.ReserveProviderRequest(kctx, AdmissionPort{Network: "mainnet", Provider: "kupo", ID: p.ID}, 0, 5); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("kupo admission moved off the shared pool: %v", err)
	}
	u := r
	u.Port.Provider, u.Token = "utxorpc", 0
	uctx, ucancel := within(300 * time.Millisecond)
	defer ucancel()
	if _, err = db.ProviderSession(uctx, "take", u); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("utxorpc admission moved off the shared pool: %v", err)
	}
}

// An Ogmios statement canceled mid-flight on the reserved connection can make
// pgx discard that connection. Source-lease renewal, which has no shared-pool
// fallback, must still succeed within its attempt timeout.
func TestLeaseRenewSurvivesCanceledOgmiosStatementOnReservedConnection(t *testing.T) {
	db, _, p := admissionFixture(t)
	bg := context.Background()
	lease, err := db.AcquireWorkerLease(bg, "chain-source:mainnet", "owner", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	r := takeSession(t, db, sessionRequest(p, 1, 0))
	if d, err := db.ProviderSession(bg, "release", r); err != nil || !d.Allowed {
		t.Fatal("fixture release", d, err)
	}
	r.Owner, r.Token = sessionRequest(p, 2, 0).Owner, 0

	// Hold the Ogmios port row so the next admission statement blocks in SQL.
	holder, err := db.Pool.Begin(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(bg)
	if _, err := holder.Exec(bg, `SELECT 1 FROM provider_admission_ports WHERE network=$1 AND provider='ogmios' AND port_id=$2 FOR UPDATE`, p.Network, p.ID); err != nil {
		t.Fatal(err)
	}
	db.LeasePool = reservedConnection(t, db)
	saturate(t, db)

	ctx, cancel := within(300 * time.Millisecond)
	_, err = db.ProviderSession(ctx, "take", r)
	cancel()
	if err == nil {
		t.Fatal("blocked Ogmios take was not canceled")
	}
	if err := holder.Rollback(bg); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		t.Fatal(err)
	}

	started := time.Now()
	rctx, rcancel := within(10 * time.Second) // sourceLeaseRenewAttemptTimeout
	defer rcancel()
	if err := lease.Renew(rctx, time.Minute); err != nil {
		t.Fatalf("renewal failed after a canceled Ogmios statement: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("renewal waited %v behind the canceled statement", elapsed)
	}
	t.Logf("renewal after canceled Ogmios statement took %v; reserved connection dials so far: %d", time.Since(started), db.LeasePool.Stat().NewConnsCount())
	// And Ogmios admission itself recovers on the same reserved connection
	// once the fixture release's reconnect grace has passed.
	actx, acancel := within(5 * time.Second)
	defer acancel()
	for {
		d, err := db.ProviderSession(actx, "take", r)
		if err != nil {
			t.Fatalf("Ogmios admission did not recover on the reserved connection: %v", err)
		}
		if d.Allowed {
			break
		}
		time.Sleep(d.RetryAfter)
	}
}
