package catalogueguard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/benelferink/nft-market/backend/internal/testdb"
)

func day(c Counts, d string, col, assets, hist, zero int64) Counts {
	c.Day, c.Collections, c.AssetRows, c.HistoryRows, c.HistoryZero = d, col, assets, hist, zero
	return c
}

func hasReason(c Counts, reason string) bool {
	for _, a := range c.Alerts {
		if strings.HasPrefix(a, reason+":") {
			return true
		}
	}
	return false
}

func TestEvaluate(t *testing.T) {
	prev := day(Counts{}, "2026-11-25", 100, 1000, 5000, 10)
	for _, tc := range []struct {
		name   string
		cur    Counts
		reason string
	}{
		{"normal growth", day(Counts{}, "2026-11-26", 103, 1200, 5400, 10), ""},
		{"unchanged", day(Counts{}, "2026-11-26", 100, 1000, 5000, 10), ""},
		{"collection lost", day(Counts{}, "2026-11-26", 99, 1000, 5000, 10), ReasonCollections},
		{"history rows lost", day(Counts{}, "2026-11-26", 100, 1000, 4999, 10), ReasonHistory},
		{"burns explain the drop", day(Counts{}, "2026-11-26", 100, 995, 5000, 15), ""},
		{"drop beyond burns", day(Counts{}, "2026-11-26", 100, 990, 5000, 13), ReasonAssets},
		{"a lost 10k collection is never slack", day(Counts{}, "2026-11-26", 100, 0, 5000, 10), ReasonAssets},
	} {
		got := Evaluate(&prev, tc.cur)
		if tc.reason == "" && len(got.Alerts) != 0 || tc.reason != "" && !hasReason(got, tc.reason) {
			t.Fatalf("%s: alerts %v", tc.name, got.Alerts)
		}
	}
	if got := Evaluate(nil, day(Counts{}, "2026-11-26", 1, 1, 1, 0)); len(got.Alerts) != 0 {
		t.Fatalf("first run only records: %v", got.Alerts)
	}
}

func TestEvaluateAtTipNamesItsOwnReason(t *testing.T) {
	prev := day(Counts{}, "2026-11-25", 100, 1000, 5000, 0)
	cur := day(Counts{AtTip: true}, "2026-11-26", 100, 900, 5000, 0)
	if got := Evaluate(&prev, cur); !hasReason(got, ReasonAssetsAtTip) || hasReason(got, ReasonAssets) {
		t.Fatalf("alerts %v", got.Alerts)
	}
}

// A burn lands in the ledger on day 1; projection deletes the asset on day 2.
func TestEvaluateCarriesAllowanceAcrossDays(t *testing.T) {
	d0 := day(Counts{}, "2026-11-24", 100, 1000, 5000, 0)
	d1 := Evaluate(&d0, day(Counts{}, "2026-11-25", 100, 1000, 5000, 5))
	if len(d1.Alerts) != 0 || len(d1.Credits) != 1 || d1.Credits[0].Amount != 5 {
		t.Fatalf("day 1: %+v", d1)
	}
	d2 := Evaluate(&d1, day(Counts{}, "2026-11-26", 100, 995, 5000, 5))
	if len(d2.Alerts) != 0 || len(d2.Credits) != 0 {
		t.Fatalf("day 2: %+v", d2)
	}
	if again := Evaluate(&d2, day(Counts{}, "2026-11-27", 100, 994, 5000, 5)); !hasReason(again, ReasonAssets) {
		t.Fatalf("allowance must be spent: %v", again.Alerts)
	}
}

func TestEvaluateAllowanceExpires(t *testing.T) {
	d0 := day(Counts{}, "2026-11-10", 100, 1000, 5000, 0)
	d1 := Evaluate(&d0, day(Counts{}, "2026-11-11", 100, 1000, 5000, 5))
	d2 := Evaluate(&d1, day(Counts{}, "2026-11-19", 100, 1000, 5000, 5)) // 8 days on
	if len(d2.Credits) != 0 {
		t.Fatalf("credit must expire: %+v", d2.Credits)
	}
	if got := Evaluate(&d2, day(Counts{}, "2026-11-20", 100, 995, 5000, 5)); !hasReason(got, ReasonAssets) {
		t.Fatalf("expired allowance must not cover: %v", got.Alerts)
	}
}

type fakeObjects struct {
	data map[string][]byte
	put  map[string][]byte
	fail error
}

func (f *fakeObjects) PutBytes(_ context.Context, key string, body []byte, _ string) (objectstore.Locator, error) {
	if f.fail != nil {
		return objectstore.Locator{}, f.fail
	}
	f.put[key] = body
	f.data[key] = body
	return objectstore.Locator{}, nil
}
func (f *fakeObjects) ReadCurrent(_ context.Context, key string, _ int64) ([]byte, error) {
	if b, ok := f.data[key]; ok {
		return b, nil
	}
	return nil, objectstore.ErrNotFound
}

func harness() (*fakeObjects, Input, func(context.Context) ([]string, error)) {
	in := Input{RunID: "run-2", Day: "2026-11-26", Now: time.Date(2026, 11, 26, 3, 0, 0, 0, time.UTC), ManifestKey: "database/2026-11-26/run-2/manifest.json"}
	recent := func(context.Context) ([]string, error) {
		return []string{"database/2026-11-25/run-1/manifest.json"}, nil
	}
	return &fakeObjects{data: map[string][]byte{}, put: map[string][]byte{}}, in, recent
}

func measureOf(c Counts, err error) func(context.Context) (Counts, error) {
	return func(context.Context) (Counts, error) { return c, err }
}

func TestRunRecordsFirstDayAndThenComparesIt(t *testing.T) {
	objects, in, recent := harness()
	first := Run(context.Background(), objects, in, func(context.Context) ([]string, error) { return nil, nil }, measureOf(day(Counts{}, "", 100, 1000, 5000, 0), nil))
	if len(first.Alerts) != 0 || objects.put["database/2026-11-26/run-2/"+CountsName] == nil {
		t.Fatalf("first run must record: %+v", first)
	}
	objects.data["database/2026-11-25/run-1/"+CountsName] = objects.put["database/2026-11-26/run-2/"+CountsName]
	delete(objects.data, "database/2026-11-26/run-2/"+CountsName)
	got := Run(context.Background(), objects, in, recent, measureOf(day(Counts{}, "", 99, 1000, 5000, 0), nil))
	if !hasReason(got, ReasonCollections) {
		t.Fatalf("drop must alert: %+v", got)
	}
}

func TestRunMeasurementFailuresAreAlertsNeverPasses(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		reason string
	}{"timeout": {context.DeadlineExceeded, ReasonCountTimeout}, "other": {errors.New("boom"), ReasonCountFailed}} {
		objects, in, recent := harness()
		got := Run(context.Background(), objects, in, recent, measureOf(Counts{}, tc.err))
		if len(got.Alerts) != 1 || got.Alerts[0] != tc.reason || len(objects.put) != 0 {
			t.Fatalf("%s: %+v", name, got)
		}
	}
}

func TestRunRecordFailureAlerts(t *testing.T) {
	objects, in, recent := harness()
	objects.fail = errors.New("s3 down")
	got := Run(context.Background(), objects, in, recent, measureOf(day(Counts{}, "", 1, 1, 1, 0), nil))
	if len(got.Alerts) == 0 || got.Alerts[len(got.Alerts)-1] != ReasonStoreFailed {
		t.Fatalf("%+v", got)
	}
}

func TestRunRetryOfSameRunReportsSameVerdict(t *testing.T) {
	objects, in, recent := harness()
	Run(context.Background(), objects, in, recent, measureOf(day(Counts{}, "", 1, 1, 1, 0), nil))
	again := Run(context.Background(), objects, in, recent, func(context.Context) (Counts, error) {
		t.Fatal("a recorded run is not measured again")
		return Counts{}, nil
	})
	if again.RunID != "run-2" {
		t.Fatalf("%+v", again)
	}
}

func TestMeasureCountsCatalogueAndCursor(t *testing.T) {
	pool := testdb.Open(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO catalogue.collections(chain,policy_id,body) VALUES('cardano','aa','{}'),('cardano','bb','{}')`,
		`INSERT INTO catalogue.assets(chain,unit,policy_id,body) VALUES('cardano','aa01','aa','{}')`,
		`INSERT INTO catalogue.chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) VALUES('aa01','aa',1,1,1),('aa02','aa',0,1,2),('bb01','bb',1,1,3)`,
		`INSERT INTO operations.chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',10,100000,'h','w',99000,1)`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Measure(ctx, pool)
	if err != nil || got.Collections != 2 || got.AssetRows != 1 || got.HistoryRows != 3 || got.HistoryZero != 1 || got.CoveredSlot != 99000 || got.CursorSlot != 100000 || !got.AtTip {
		t.Fatalf("%+v %v", got, err)
	}
}
