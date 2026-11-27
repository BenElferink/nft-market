package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AdmissionPort is private backend state. ID is an opaque SHA256 digest of the
// configured port, shared across consumers; it must never contain credentials.
type AdmissionPort struct{ Network, Provider, ID string }
type AdmissionDecision struct {
	Allowed    bool
	RetryAfter time.Duration
}
type ProviderSessionRequest struct {
	Port              AdmissionPort
	Owner             string
	Class             int16
	Token             int64
	Wait, Hold, Grace time.Duration
	// Slots > 1 selects the paid-plan Ogmios routine with that many concurrent
	// connections (#365); Slot is the one a take granted. Zero keeps the
	// single-owner Free routine.
	Slots, Slot int16
}

// Flexible reports whether this is a multi-connection Ogmios request.
func (r ProviderSessionRequest) Flexible() bool { return r.Port.Provider == "ogmios" && r.Slots > 1 }

type ProviderSessionDecision struct {
	AdmissionDecision
	Token      int64
	UsableFor  time.Duration
	Recovering bool
	Slot       int16
}

var ErrProviderSessionOutcomeStale = errors.New("provider session outcome lost ownership")
var ErrProviderSessionOutcomeInvalid = errors.New("invalid provider session outcome")

// ogmiosPool is where Ogmios session admission runs: take, check, release,
// cancel, outcome and its per-call metric. Every Ogmios protocol call checks
// ownership under a 2 s client bound; queued behind slow pipeline
// transactions on the shared Pool, that check fails, fences a healthy
// session as possibly half-open and opens a budget-charged recovery
// episode (#334). The broker's reserved lease connection keeps these short
// statements off the shared Pool. Other workloads have no reserved
// connection and keep using Pool. UTxO RPC, Kupo and stream-frame statements
// stay on Pool: they are high-rate and would queue lease renewal.
func (db *DB) ogmiosPool(provider string) *pgxpool.Pool {
	if provider == "ogmios" && db.LeasePool != nil {
		return db.LeasePool
	}
	return db.Pool
}

func (db *DB) ReserveProviderRequest(ctx context.Context, p AdmissionPort, class int16, limit int) (AdmissionDecision, error) {
	var d AdmissionDecision
	var ms int
	err := db.Pool.QueryRow(ctx, `SELECT allowed,retry_after_ms FROM provider_request_reserve($1,$2,$3,$4,$5)`, p.Network, p.Provider, p.ID, class, limit).Scan(&d.Allowed, &ms)
	d.RetryAfter = time.Duration(ms) * time.Millisecond
	return d, err
}

// ReserveFlexibleProviderRequest is ReserveProviderRequest on Demeter's Flexible
// plan (#365): up to twenty Kupo or UTxO RPC requests per second per port, in
// the paid plan's own window table. Only a client configured with
// PROVIDER_PLAN=flexible calls it.
func (db *DB) ReserveFlexibleProviderRequest(ctx context.Context, p AdmissionPort, class int16, limit int) (AdmissionDecision, error) {
	var d AdmissionDecision
	var ms int
	err := db.Pool.QueryRow(ctx, `SELECT allowed,retry_after_ms FROM provider_request_reserve_flexible($1,$2,$3,$4,$5)`, p.Network, p.Provider, p.ID, class, limit).Scan(&d.Allowed, &ms)
	d.RetryAfter = time.Duration(ms) * time.Millisecond
	return d, err
}
func (db *DB) ProviderSession(ctx context.Context, action string, r ProviderSessionRequest) (ProviderSessionDecision, error) {
	var d ProviderSessionDecision
	var usable, retry int
	args := []any{action, r.Port.Network, r.Port.Provider, r.Port.ID, r.Owner, r.Class, r.Token, r.Wait.Milliseconds(), r.Hold.Milliseconds(), r.Grace.Milliseconds()}
	var err error
	if r.Flexible() {
		if action == "cancel" {
			// Flexible takes never queue a waiter, so there is nothing to cancel.
			d.Allowed = true
			return d, nil
		}
		err = db.ogmiosPool(r.Port.Provider).QueryRow(ctx, `SELECT allowed,slot,token,usable_ms,retry_after_ms FROM provider_ogmios_flexible_admit($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			action, r.Port.Network, r.Port.Provider, r.Port.ID, r.Slots, r.Slot, r.Owner, r.Class, r.Token, r.Hold.Milliseconds(), r.Grace.Milliseconds()).Scan(&d.Allowed, &d.Slot, &d.Token, &usable, &retry)
	} else if r.Port.Provider == "ogmios" {
		err = db.ogmiosPool(r.Port.Provider).QueryRow(ctx, `SELECT allowed,token,usable_ms,retry_after_ms,recovery FROM provider_ogmios_session_admit($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, args...).Scan(&d.Allowed, &d.Token, &usable, &retry, &d.Recovering)
	} else {
		err = db.Pool.QueryRow(ctx, `SELECT allowed,token,usable_ms,retry_after_ms FROM provider_session_admit($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, args...).Scan(&d.Allowed, &d.Token, &usable, &retry)
	}
	d.UsableFor = time.Duration(usable) * time.Millisecond
	d.RetryAfter = time.Duration(retry) * time.Millisecond
	return d, err
}

// ProviderSessionOutcome records a fixed, token-fenced lifecycle observation.
// Ready means the caller proved the same candidate's network identity; it never
// claims that a predecessor's remote peer or accounting has terminated.
func (db *DB) ProviderSessionOutcome(ctx context.Context, r ProviderSessionRequest, kind string) error {
	if r.Port.Provider != "ogmios" {
		return ErrProviderSessionOutcomeInvalid
	}
	if r.Flexible() {
		// The paid plan keeps no recovery episodes: a failed or abandoned slot
		// is free again after its usable deadline and grace.
		return nil
	}
	switch kind {
	case "ready", "throttled", "transport", "auth", "protocol", "release_failed", "close_failed":
	default:
		return ErrProviderSessionOutcomeInvalid
	}
	var allowed bool
	if err := db.ogmiosPool(r.Port.Provider).QueryRow(ctx, `SELECT provider_ogmios_session_outcome($1,$2,$3,$4,$5,$6)`, r.Port.Network, r.Port.Provider, r.Port.ID, r.Owner, r.Token, kind).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return ErrProviderSessionOutcomeStale
	}
	return nil
}

// RecordProviderStreamFrame checks the exact UTxORPC owner/token and records
// both frame counters in one SQL statement. The check holds the port row lock
// through both writes; a statement error rolls both metrics back together.
func (db *DB) RecordProviderStreamFrame(ctx context.Context, r ProviderSessionRequest) (bool, error) {
	if r.Port.Provider != "utxorpc" {
		return false, errors.New("stream frame requires UTxORPC admission")
	}
	var allowed bool
	err := db.Pool.QueryRow(ctx, `WITH checked AS MATERIALIZED (
 SELECT allowed FROM operations.provider_session_admit('check',$1,$2,$3,$4,$5,$6,$7,$8,$9)
), recorded AS MATERIALIZED (
 SELECT operations.provider_admission_record($1,$2,$3,'stream_event',1),
        operations.provider_admission_record($1,$2,$3,'message',1)
 FROM checked WHERE allowed
) SELECT EXISTS(SELECT FROM recorded)`, r.Port.Network, r.Port.Provider, r.Port.ID, r.Owner,
		r.Class, r.Token, r.Wait.Milliseconds(), r.Hold.Milliseconds(), r.Grace.Milliseconds()).Scan(&allowed)
	return allowed, err
}

func (db *DB) RecordProviderMetric(ctx context.Context, p AdmissionPort, kind string, count int) error {
	_, err := db.ogmiosPool(p.Provider).Exec(ctx, `SELECT provider_admission_record($1,$2,$3,$4,$5)`, p.Network, p.Provider, p.ID, kind, count)
	return err
}
func (db *DB) ProviderCooldown(ctx context.Context, p AdmissionPort, d time.Duration) error {
	_, err := db.ogmiosPool(p.Provider).Exec(ctx, `SELECT provider_admission_cooldown($1,$2,$3,$4)`, p.Network, p.Provider, p.ID, d.Milliseconds())
	return err
}

// ConfirmProviderSessionTerminated is an owner-only recovery operation. Runtime
// database roles cannot execute it. The operator must first prove physical peer
// termination and save a reviewed receipt whose SHA256 is recorded atomically.
// Expiry alone, an empty SQL queue, or a process-local timeout is not that proof.
func (db *DB) ConfirmProviderSessionTerminated(ctx context.Context, p AdmissionPort, owner string, token int64, confirmationSHA256 string) (bool, error) {
	var recovered bool
	err := db.Pool.QueryRow(ctx, `SELECT provider_session_confirm_terminated($1,$2,$3,$4,$5,true,$6)`, p.Network, p.Provider, p.ID, owner, token, confirmationSHA256).Scan(&recovered)
	return recovered, err
}
