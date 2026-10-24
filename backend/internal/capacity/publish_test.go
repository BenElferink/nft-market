package capacity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func publicationFixture(now time.Time) Publication {
	target, o, c := fixture(now)
	sha := strings.Repeat("e", 64)
	return Publication{Target: target, ReceiptSHA256: sha, Cost: c.Cost, Qualifications: c.Qualifications, Signals: o.Metrics, Provenance: SignalProvenance{sha, sha, sha, sha}}
}

func TestPublicationRequiresProvenanceForKnownFalseAndRejectsTargetAmbiguity(t *testing.T) {
	now := time.Now().UTC()
	p := publicationFixture(now)
	if _, err := ParsePublication(marshal(p), p.Target, now); err != nil {
		t.Fatal(err)
	}
	p.Provenance.ProviderReceiptSHA256 = ""
	if _, err := ParsePublication(marshal(p), p.Target, now); err == nil {
		t.Fatal("known healthy provider accepted without receipt")
	}
	p.Signals.ProviderBottleneck = nil
	if _, err := ParsePublication(marshal(p), p.Target, now); err != nil {
		t.Fatal("explicit unknown should remain publishable", err)
	}
	if _, err := ParsePublication(append(marshal(p), []byte(` {"armed":true}`)...), p.Target, now); err == nil {
		t.Fatal("trailing target accepted")
	}
	other := p.Target
	other.WorkerUID = "different-resource"
	if _, err := ParsePublication(marshal(p), other, now); err == nil {
		t.Fatal("wrong target publication accepted")
	}
}

func TestOwnerPublicationCASIdempotencyAndDisarmedDefaults(t *testing.T) {
	db := capacityDB(t)
	ctx := context.Background()
	p := publicationFixture(time.Now().UTC())
	journal := Journal{Pool: db.Pool}
	v, err := journal.Publish(ctx, p)
	if err != nil || v != 1 {
		t.Fatal(v, err)
	}
	v, err = journal.Publish(ctx, p)
	if err != nil || v != 1 {
		t.Fatal("exact retry did not recover", v, err)
	}
	p.Cost.Components["api"] = 1
	if _, err = journal.Publish(ctx, p); !errors.Is(err, ErrConflict) {
		t.Fatal("changed payload reused version", err)
	}
	p.ExpectedVersion = 1
	v, err = journal.Publish(ctx, p)
	if err != nil || v != 2 {
		t.Fatal(v, err)
	}
	var armed, dry bool
	if err = db.Pool.QueryRow(ctx, `SELECT armed,dry_run FROM capacity_controls`).Scan(&armed, &dry); err != nil || armed || !dry {
		t.Fatal("publisher armed controller", armed, dry, err)
	}
	pc := db.Pool.Config().Copy()
	pc.ConnConfig.User = "aggro_capacity_controller"
	pc.MaxConns = 2
	runtime, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	p.ExpectedVersion = 2
	if _, err = (Journal{Pool: runtime}).Publish(ctx, p); err == nil {
		t.Fatal("runtime published its own evidence")
	}
}
