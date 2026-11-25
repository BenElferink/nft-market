package store

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These tests move only their disposable fixture's deadlines; no test sleeps
// through the 30 s reclaim grace.
func utxorpcRequest(p AdmissionPort, owner int) ProviderSessionRequest {
	r := sessionRequest(p, owner, 0)
	r.Port.Provider = "utxorpc"
	return r
}

func expireUTxORPC(t *testing.T, db *DB, p AdmissionPort, ago time.Duration) {
	t.Helper()
	_, err := db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-make_interval(secs=>$4::double precision+2),expires_at=clock_timestamp()-make_interval(secs=>$4::double precision),cooldown_until='epoch' WHERE network=$1 AND provider=$2 AND port_id=$3`, p.Network, p.Provider, p.ID, ago.Seconds())
	if err != nil {
		t.Fatal(err)
	}
}

type reclaimReceipt struct {
	Token               int64
	Owner, Confirmation string
}

func reclaimReceipts(t *testing.T, db *DB, p AdmissionPort) []reclaimReceipt {
	t.Helper()
	rows, err := db.Pool.Query(context.Background(), `SELECT token,owner,confirmation_sha256 FROM provider_session_recoveries WHERE network=$1 AND provider=$2 AND port_id=$3 AND confirming_role='automatic-expiry' ORDER BY token`, p.Network, p.Provider, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []reclaimReceipt
	for rows.Next() {
		var r reclaimReceipt
		if err = rows.Scan(&r.Token, &r.Owner, &r.Confirmation); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	return out
}

func leaseOwner(t *testing.T, db *DB, p AdmissionPort) (string, int64) {
	t.Helper()
	var owner string
	var token int64
	if err := db.Pool.QueryRow(context.Background(), `SELECT lease_owner,lease_token FROM provider_admission_ports WHERE network=$1 AND provider=$2 AND port_id=$3`, p.Network, p.Provider, p.ID).Scan(&owner, &token); err != nil {
		t.Fatal(err)
	}
	return owner, token
}

func TestUTxORPCExpiredOwnerReclaimedAfterGraceAndFenced(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	stale := takeSession(t, db, utxorpcRequest(p, 1))
	successor := utxorpcRequest(p, 2)
	expireUTxORPC(t, db, stale.Port, 29*time.Second)
	if d, err := db.ProviderSession(ctx, "take", successor); err != nil || d.Allowed {
		t.Fatal("expired owner reclaimed inside the 30 s grace", d, err)
	}
	if got := reclaimReceipts(t, db, stale.Port); len(got) != 0 {
		t.Fatal("receipt written inside the grace", got)
	}
	if owner, _ := leaseOwner(t, db, stale.Port); owner != stale.Owner {
		t.Fatal("owner cleared inside the grace", owner)
	}
	expireUTxORPC(t, db, stale.Port, 31*time.Second)
	d, err := db.ProviderSession(ctx, "take", successor)
	if err != nil || !d.Allowed || d.Token != stale.Token+1 {
		t.Fatal("expired owner not reclaimed after the grace", d, err)
	}
	successor.Token = d.Token
	got := reclaimReceipts(t, db, stale.Port)
	if len(got) != 1 || got[0].Token != stale.Token || got[0].Owner != stale.Owner || len(got[0].Confirmation) != 64 || strings.Trim(got[0].Confirmation, "0123456789abcdef") != "" {
		t.Fatal("reclaim receipt differs", got)
	}
	// The stale owner's callbacks are fenced and cannot touch its successor.
	if d, err = db.ProviderSession(ctx, "check", stale); err != nil || d.Allowed {
		t.Fatal("stale owner still usable", d, err)
	}
	if d, err = db.ProviderSession(ctx, "release", stale); err != nil || d.Allowed {
		t.Fatal("stale owner released its successor", d, err)
	}
	if allowed, err := db.RecordProviderStreamFrame(ctx, stale); err != nil || allowed {
		t.Fatal("stale owner recorded a frame", allowed, err)
	}
	if owner, token := leaseOwner(t, db, stale.Port); owner != successor.Owner || token != successor.Token {
		t.Fatal("successor changed by stale callbacks", owner, token)
	}
	if d, err = db.ProviderSession(ctx, "check", successor); err != nil || !d.Allowed {
		t.Fatal("successor invalidated", d, err)
	}
	if d, err = db.ProviderSession(ctx, "release", successor); err != nil || !d.Allowed {
		t.Fatal("successor release failed", d, err)
	}
	// An orderly release is not a reclaim.
	if got = reclaimReceipts(t, db, stale.Port); len(got) != 1 {
		t.Fatal("orderly release wrote a reclaim receipt", got)
	}
}

func TestUTxORPCReclaimStaleReleaseBeforeSuccessor(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	stale := takeSession(t, db, utxorpcRequest(p, 1))
	// The queue head is a different waiter, so the reclaiming taker is not
	// admitted in the same call; the cleared slot must still fence the stale owner.
	head := utxorpcRequest(p, 2)
	if d, err := db.ProviderSession(ctx, "take", head); err != nil || d.Allowed {
		t.Fatal(d, err)
	}
	expireUTxORPC(t, db, stale.Port, 31*time.Second)
	if d, err := db.ProviderSession(ctx, "take", utxorpcRequest(p, 3)); err != nil || d.Allowed {
		t.Fatal("reclaim skipped the fair queue", d, err)
	}
	if owner, _ := leaseOwner(t, db, stale.Port); owner != "" {
		t.Fatal("expired owner not cleared", owner)
	}
	if d, err := db.ProviderSession(ctx, "release", stale); err != nil || d.Allowed {
		t.Fatal("stale owner released a reclaimed slot", d, err)
	}
	if d, err := db.ProviderSession(ctx, "check", stale); err != nil || d.Allowed {
		t.Fatal("stale owner usable after reclaim", d, err)
	}
	d, err := db.ProviderSession(ctx, "take", head)
	if err != nil || !d.Allowed || d.Token != stale.Token+1 {
		t.Fatal("queue head not admitted after reclaim", d, err)
	}
}

func TestUTxORPCReclaimConcurrentTakersReclaimOnce(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	stale := takeSession(t, db, utxorpcRequest(p, 1))
	expireUTxORPC(t, db, stale.Port, 31*time.Second)
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			d, err := db.ProviderSession(ctx, "take", utxorpcRequest(p, 100+i))
			if err != nil {
				t.Error(err)
			}
			if d.Allowed {
				admitted.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if n := admitted.Load(); n != 1 {
		t.Fatal("concurrent takers admitted", n)
	}
	if got := reclaimReceipts(t, db, stale.Port); len(got) != 1 || got[0].Token != stale.Token {
		t.Fatal("concurrent takers reclaimed", got)
	}
	if owner, token := leaseOwner(t, db, stale.Port); owner == "" || owner == stale.Owner || token != stale.Token+1 {
		t.Fatal("no single successor", owner, token)
	}
}

// The boundary is inclusive: expires_at+30 s<=now reclaims. The clock moves on
// between the fixture write and the take, so exactly 30 s is reclaimed, and
// 30 s less a margin smaller than any realistic statement gap is not.
func TestUTxORPCReclaimAtExactlyThirtySeconds(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	stale := takeSession(t, db, utxorpcRequest(p, 1))
	expireUTxORPC(t, db, stale.Port, 30*time.Second-500*time.Millisecond)
	if d, err := db.ProviderSession(ctx, "take", utxorpcRequest(p, 2)); err != nil || d.Allowed {
		t.Fatal("reclaimed before 30 s", d, err)
	}
	expireUTxORPC(t, db, stale.Port, 30*time.Second)
	d, err := db.ProviderSession(ctx, "take", utxorpcRequest(p, 2))
	if err != nil || !d.Allowed || d.Token != stale.Token+1 {
		t.Fatal("not reclaimed at exactly 30 s", d, err)
	}
	if got := reclaimReceipts(t, db, stale.Port); len(got) != 1 || got[0].Token != stale.Token {
		t.Fatal("receipt at 30 s", got)
	}
}

func seedReclaims(t *testing.T, db *DB, p AdmissionPort, from int64, n int, age time.Duration, role string) {
	t.Helper()
	_, err := db.Pool.Exec(context.Background(), `INSERT INTO provider_session_recoveries(network,provider,port_id,token,owner,confirmation_sha256,confirmed_at,confirming_role)
 SELECT $1,$2,$3,$4+g,repeat('f',32),repeat('e',64),clock_timestamp()-make_interval(secs=>$6::double precision),$7 FROM generate_series(0,$5-1) g`,
		p.Network, p.Provider, p.ID, from, n, age.Seconds(), role)
	if err != nil {
		t.Fatal(err)
	}
}

func TestUTxORPCReclaimBudget(t *testing.T) {
	cases := []struct {
		name               string
		hour, day, foreign int
		allowed            bool
	}{
		{"sixth in hour", 5, 0, 0, true},
		{"seventh in hour", 6, 0, 0, false},
		{"other roles do not count", 0, 0, 30, true},
		{"twenty-fourth in day", 5, 18, 0, true},
		{"twenty-fifth in day", 2, 22, 0, false},
		{"older than a day", 0, 0, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db, _, p := admissionFixture(t)
			ctx := context.Background()
			stale := takeSession(t, db, utxorpcRequest(p, 1))
			// Seeded tokens sit far above the live lease's token.
			seedReclaims(t, db, stale.Port, 1000, c.hour, 10*time.Minute, "automatic-expiry")
			seedReclaims(t, db, stale.Port, 2000, c.day, 3*time.Hour, "automatic-expiry")
			seedReclaims(t, db, stale.Port, 3000, c.foreign, time.Minute, "aggro_owner")
			seedReclaims(t, db, stale.Port, 4000, 30, 25*time.Hour, "automatic-expiry")
			before := len(reclaimReceipts(t, db, stale.Port))
			expireUTxORPC(t, db, stale.Port, 31*time.Second)
			d, err := db.ProviderSession(ctx, "take", utxorpcRequest(p, 2))
			if err != nil || d.Allowed != c.allowed {
				t.Fatal("budget decision", d, err)
			}
			after := len(reclaimReceipts(t, db, stale.Port))
			owner, _ := leaseOwner(t, db, stale.Port)
			if c.allowed && (after != before+1 || owner == stale.Owner) {
				t.Fatal("reclaim within budget not recorded", before, after, owner)
			}
			if !c.allowed && (after != before || owner != stale.Owner || d.RetryAfter <= 0) {
				t.Fatal("reclaim over budget", before, after, owner, d)
			}
		})
	}
}

func TestOgmiosExpiredOwnerNotReclaimedByGenericWrapper(t *testing.T) {
	db, _, p := admissionFixture(t)
	ctx := context.Background()
	stale := takeSession(t, db, sessionRequest(p, 1, 0))
	expireUTxORPC(t, db, stale.Port, time.Hour)
	next := sessionRequest(p, 2, 0)
	var allowed bool
	if err := db.Pool.QueryRow(ctx, `SELECT allowed FROM provider_session_admit('take',$1,$2,$3,$4,$5,$6,$7,$8,$9)`, next.Port.Network, next.Port.Provider, next.Port.ID, next.Owner, next.Class, next.Token, next.Wait.Milliseconds(), next.Hold.Milliseconds(), next.Grace.Milliseconds()).Scan(&allowed); err != nil || allowed {
		t.Fatal("generic wrapper reclaimed an expired Ogmios owner", allowed, err)
	}
	if owner, _ := leaseOwner(t, db, stale.Port); owner != stale.Owner {
		t.Fatal("Ogmios owner cleared", owner)
	}
	var n int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recoveries WHERE provider='ogmios'`).Scan(&n); err != nil || n != 0 {
		t.Fatal("Ogmios reclaim receipt", n, err)
	}
}
