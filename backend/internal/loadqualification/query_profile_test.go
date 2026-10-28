package loadqualification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func traceProfileQuery(p *QueryProfiler, ctx context.Context, sql, tag string, err error) {
	ctx = p.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: sql})
	p.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag(tag), Err: err})
}

func profileRequest(p *QueryProfiler, path string, next http.HandlerFunc) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	p.Handler(next).ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestQueryProfileFixedRoutesAndUnknownRejection(t *testing.T) {
	policy := strings.Repeat("a", 56)
	paths := map[string]string{
		"/listings/page?cursor=private":            "listings-page",
		"/wallet/cardano/listings?address=private": "wallet-listings",
		"/collections":                             "collections",
		"/collections/cardano/" + policy:           "collection",
		"/collections/cardano/" + policy + "/desk": "collection-desk",
		"/assets/cardano/" + policy + "00":         "asset",
		"/sales/page":                              "sales-page",
		"/activity/page":                           "activity-page",
	}
	for path, want := range paths {
		t.Run(want, func(t *testing.T) {
			p := NewQueryProfiler()
			profileRequest(p, path, func(http.ResponseWriter, *http.Request) {})
			s := p.Snapshot()
			if !s.Complete || s.HandlerRequests != 1 || s.SQLFreeRequests != 1 || len(s.Routes) != 1 || s.Routes[0].Route != want {
				t.Fatal("fixed route was not normalized", s)
			}
		})
	}
	for _, path := range []string{"/config", "/chain/context", "/wallet/cardano/holdings", "/sign", "/listings/page/", "/collections/cardano/" + strings.Repeat("A", 56), "/assets/cardano/" + policy + "0", "/assets/cardano/" + strings.Repeat("a", 122), "/collections/cardano/" + policy + "/desk/extra", "/chain/datum/" + strings.Repeat("b", 64), "/chain/transactions/" + strings.Repeat("b", 64), "/listings%2fpage"} {
		t.Run("reject-"+path, func(t *testing.T) {
			p := NewQueryProfiler()
			called := false
			w := profileRequest(p, path, func(http.ResponseWriter, *http.Request) { called = true })
			if called || w.Code != http.StatusBadRequest || p.Snapshot().Complete || p.Snapshot().FailureCode != "unknown_route" {
				t.Fatal("unknown path reached API")
			}
		})
	}
	p := NewQueryProfiler()
	p.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("POST reached API") })).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/listings/page", nil))
	if p.Snapshot().FailureCode != "unknown_route" {
		t.Fatal("unknown method was accepted")
	}
}

type profilePrivateError struct{}

func (profilePrivateError) Error() string { panic("profiler must never stringify query errors") }

type profilePrivateArgument struct{}

func (profilePrivateArgument) MarshalJSON() ([]byte, error) {
	panic("profiler must never serialize arguments")
}

func TestQueryProfileRedactsInputsAndKeepsExactSQLIdentity(t *testing.T) {
	p := NewQueryProfiler()
	secretSQL := "SELECT 'private_sql_literal' /* private_sql_comment */"
	var now = time.Unix(1000, 0)
	p.now = func() time.Time { v := now; now = now.Add(12 * time.Millisecond); return v }
	request := httptest.NewRequest(http.MethodGet, "/listings/page?q=private_query", nil)
	request.Header.Set("Authorization", "Bearer private_token")
	request.Header.Set("Cookie", "private_cookie")
	p.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := p.TraceQueryStart(r.Context(), nil, pgx.TraceQueryStartData{SQL: secretSQL, Args: []any{"private_argument", profilePrivateArgument{}}})
		p.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: profilePrivateError{}})
	})).ServeHTTP(httptest.NewRecorder(), request)
	s := p.Snapshot()
	if !s.Complete || s.QueryErrors != 1 || s.RequestsWithSQL != 1 || s.SQLFreeRequests != 0 || s.QueryEvents != 1 || len(s.Queries) != 1 || s.Queries[0].MissingCommandTags != 1 || s.Queries[0].CommandTagRowsAffectedKnownSubtotal != 0 || *s.Queries[0].P95MS != 12 {
		t.Fatal("error trace accounting differs", s)
	}
	want := sha256.Sum256([]byte(secretSQL))
	if s.Queries[0].SQLSHA256 != hex.EncodeToString(want[:]) {
		t.Fatal("query identity is not exact SQL SHA256")
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "private_") || strings.Contains(string(b), "SELECT") || strings.Contains(string(b), "Bearer") {
		t.Fatal("private trace data escaped")
	}
}

func TestQueryProfileCachedAndCoalescedRequestsAreNotSQLExecutions(t *testing.T) {
	p := NewQueryProfiler()
	profileRequest(p, "/listings/page?q=first", func(_ http.ResponseWriter, r *http.Request) {
		traceProfileQuery(p, r.Context(), "SELECT listing", "SELECT 4", nil)
		traceProfileQuery(p, r.Context(), "SELECT count", "SELECT 1", nil)
	})
	for i := 0; i < 3; i++ {
		profileRequest(p, "/listings/page?q=first", func(http.ResponseWriter, *http.Request) {})
	}
	s := p.Snapshot()
	if !s.Complete || s.HandlerRequests != 4 || s.CompletedRequests != 4 || s.QueryStarts != 2 || s.QueryEvents != 2 || s.RequestsWithSQL != 1 || s.SQLFreeRequests != 3 || s.Routes[0].RequestsWithSQL != 1 || s.Routes[0].SQLFreeRequests != 3 {
		t.Fatal("request or no-SQL counts became database executions", s)
	}
}

func TestQueryProfilePoolIdentityIsSeparateEvenDuringLazyRequestConnect(t *testing.T) {
	p := NewQueryProfiler()
	traceProfileQuery(p, poolIdentityContext(context.Background()), "SELECT current_database(),current_user", "SELECT 1", nil)
	profileRequest(p, "/collections", func(_ http.ResponseWriter, r *http.Request) {
		traceProfileQuery(p, poolIdentityContext(r.Context()), "SELECT current_database(),current_user", "SELECT 1", nil)
	})
	s := p.Snapshot()
	if !s.Complete || s.QueryEvents != 2 || s.PoolIdentityQueries != 2 || s.SQLFreeRequests != 1 || s.RequestsWithSQL != 0 || len(s.Queries) != 1 || s.Queries[0].Route != poolIdentityRoute || s.Queries[0].Count != 2 || s.Queries[0].CommandTagRowsAffectedKnownSubtotal != 2 {
		t.Fatal("internal connection probe contaminated API SQL", s)
	}
	// The identical SQL text has no special authority without the private marker.
	p = NewQueryProfiler()
	profileRequest(p, "/collections", func(_ http.ResponseWriter, r *http.Request) {
		traceProfileQuery(p, r.Context(), "SELECT current_database(),current_user", "SELECT 1", nil)
	})
	if s = p.Snapshot(); !s.Complete || s.PoolIdentityQueries != 0 || s.RequestsWithSQL != 1 || s.Queries[0].Route != "collections" {
		t.Fatal("SQL text was used to infer internal identity authority")
	}
}

func TestQueryProfileHandlerMustFinishBeforeComplete(t *testing.T) {
	p := NewQueryProfiler()
	profileRequest(p, "/listings/page", func(http.ResponseWriter, *http.Request) {
		s := p.Snapshot()
		if s.Complete || s.InFlightRequests != 1 || s.CompletedRequests != 0 || s.SQLFreeRequests != 0 {
			t.Fatal("active handler was called SQL-free/completed")
		}
	})
	if s := p.Snapshot(); !s.Complete || s.InFlightRequests != 0 || s.CompletedRequests != 1 || s.SQLFreeRequests != 1 {
		t.Fatal("finished SQL-free handler was not accounted")
	}
}

func TestQueryProfilePoolWrapperRejectsUnsafeTargetsBeforeAnyQuery(t *testing.T) {
	for _, raw := range []string{"postgresql://secret:never-log@cloud.example/prod", "postgresql://aggro_rehearsal_admin@127.0.0.1:55690/postgres?sslmode=disable", "postgresql://aggro_rehearsal_admin@127.0.0.1:5432/postgres?sslmode=disable&host=cloud.example"} {
		p := NewQueryProfiler()
		pool, err := localPoolWithTracer(context.Background(), raw, "aggro_api", 2, p)
		if pool != nil || err == nil || strings.Contains(err.Error(), raw) || strings.Contains(err.Error(), "never-log") || p.Snapshot().QueryStarts != 0 {
			t.Fatal("traced pool did not preserve disposable-target guard")
		}
	}
	p := NewQueryProfiler()
	pool, err := localPoolWithTracer(context.Background(), "postgresql://aggro_rehearsal_admin@127.0.0.1:5432/postgres?sslmode=disable", "aggro_migrator", 1, p)
	if pool != nil || err == nil || p.Snapshot().QueryStarts != 0 {
		t.Fatal("non-API pool accepted local API instrumentation")
	}
}

func TestQueryProfileAsyncCacheContextPreservesAttribution(t *testing.T) {
	p := NewQueryProfiler()
	var load context.Context
	profileRequest(p, "/listings/page", func(_ http.ResponseWriter, r *http.Request) {
		load = context.WithoutCancel(r.Context())
	})
	if p.Snapshot().SQLFreeRequests != 1 {
		t.Fatal("request initially ran SQL")
	}
	ctx := p.TraceQueryStart(load, nil, pgx.TraceQueryStartData{SQL: "SELECT detached cache load"})
	s := p.Snapshot()
	if s.Complete || s.InFlightQueries != 1 || s.RequestsWithSQL != 1 || s.SQLFreeRequests != 0 || s.Queries[0].P95MS != nil || s.Queries[0].TotalMS != nil {
		t.Fatal("unfinished row-consumption lifecycle was timed as complete", s)
	}
	p.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 4")})
	if s = p.Snapshot(); !s.Complete || s.QueryEvents != 1 || s.InFlightQueries != 0 || s.Queries[0].P95MS == nil || s.Routes[0].SQLFreeRequests != 0 {
		t.Fatal("async request lineage was lost", s)
	}
}

func TestQueryProfileUnknownAndUnfinishedEvidenceNeverCompletes(t *testing.T) {
	if (QueryProfileEvidence{}).Instrumented || (QueryProfileEvidence{}).Complete {
		t.Fatal("zero value minted profiling evidence")
	}
	if s := NewQueryProfiler().Snapshot(); s.Complete || s.HandlerRequests != 0 || s.QueryEvents != 0 {
		t.Fatal("missing request evidence completed")
	}
	p := NewQueryProfiler()
	profileRequest(p, "/listings/page", func(_ http.ResponseWriter, r *http.Request) {
		p.TraceQueryStart(r.Context(), nil, pgx.TraceQueryStartData{SQL: "SELECT not-consumed"})
	})
	if s := p.Snapshot(); s.Complete || s.InFlightQueries != 1 || s.QueryEvents != 0 || s.Queries[0].P95MS != nil {
		t.Fatal("missing query end completed", s)
	}
	for _, kind := range []string{"missing-context", "missing-start", "duplicate-end", "foreign-profiler", "wrong-connection", "missing-tag"} {
		t.Run(kind, func(t *testing.T) {
			p := NewQueryProfiler()
			profileRequest(p, "/listings/page", func(_ http.ResponseWriter, r *http.Request) {
				ctx := r.Context()
				switch kind {
				case "missing-context":
					traceProfileQuery(p, context.Background(), "SELECT unscoped", "SELECT 1", nil)
				case "missing-start":
					p.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{})
				case "foreign-profiler":
					q := NewQueryProfiler()
					ctx = q.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT foreign"})
					p.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{})
				case "duplicate-end":
					ctx = p.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT once"})
					for i := 0; i < 2; i++ {
						p.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")})
					}
				case "wrong-connection":
					ctx = p.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: "SELECT once"})
					p.TraceQueryEnd(ctx, &pgx.Conn{}, pgx.TraceQueryEndData{})
				case "missing-tag":
					traceProfileQuery(p, ctx, "SELECT unknown rows", "", nil)
				}
			})
			if s := p.Snapshot(); s.Complete || s.FailureCode == "" {
				t.Fatal("invalid lifecycle/context completed", s)
			}
		})
	}
}

func TestQueryProfileBoundedExactQuantilesAndRows(t *testing.T) {
	p := NewQueryProfiler()
	now := time.Unix(0, 0)
	p.now = func() time.Time { return now }
	profileRequest(p, "/sales/page", func(_ http.ResponseWriter, r *http.Request) {
		for i := 1; i <= 20; i++ {
			ctx := p.TraceQueryStart(r.Context(), nil, pgx.TraceQueryStartData{SQL: "SELECT sales"})
			now = now.Add(time.Duration(i) * time.Millisecond)
			p.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 3")})
		}
	})
	s := p.Snapshot()
	q := s.Queries[0]
	if !s.Complete || q.Count != 20 || *q.P50MS != 10 || *q.P95MS != 19 || *q.MaxMS != 20 || *q.TotalMS != 210 || q.CommandTagRowsAffectedKnownSubtotal != 60 || q.MissingCommandTags != 0 {
		t.Fatal("lifecycle quantiles or row subtotal differ", q)
	}
	// Snapshot pointers/slices cannot mutate the recorder's aggregates.
	*q.P95MS = 999
	s.Queries[0].Count = 999
	s.Routes[0].HandlerRequests = 999
	if q2 := p.Snapshot().Queries[0]; q2.Count != 20 || *q2.P95MS != 19 {
		t.Fatal("snapshot retained mutable recorder references")
	}
}

func TestQueryProfileKeyEventAndRequestLimitsFailClosed(t *testing.T) {
	for _, kind := range []string{"keys", "events", "requests"} {
		t.Run(kind, func(t *testing.T) {
			p := NewQueryProfiler()
			if kind == "requests" {
				for i := 0; i <= profileMaxRequests; i++ {
					profileRequest(p, "/listings/page", func(http.ResponseWriter, *http.Request) {})
				}
			} else {
				profileRequest(p, "/listings/page", func(_ http.ResponseWriter, r *http.Request) {
					max := profileMaxEvents
					if kind == "keys" {
						max = profileMaxKeys
					}
					for i := 0; i <= max; i++ {
						sql := "SELECT same"
						if kind == "keys" {
							sql = fmt.Sprintf("SELECT %d", i)
						}
						traceProfileQuery(p, r.Context(), sql, "SELECT 1", nil)
					}
				})
			}
			s := p.Snapshot()
			if s.Complete || s.FailureCode == "" || s.QueryStarts > profileMaxEvents || len(s.Queries) > profileMaxKeys || s.HandlerRequests > profileMaxRequests {
				t.Fatal("profile overflow escaped hard bound", s)
			}
			samples := 0
			for _, q := range p.queries {
				samples += len(q.samples)
			}
			if samples > profileMaxEvents {
				t.Fatal("timing samples exceeded event budget")
			}
		})
	}
}

func TestQueryProfileDurationRowsAndSQLBounds(t *testing.T) {
	for _, kind := range []string{"backwards-clock", "row-overflow", "empty-sql", "large-sql", "tag-overflow", "tag-negative", "tag-missing-rows"} {
		t.Run(kind, func(t *testing.T) {
			p := NewQueryProfiler()
			profileRequest(p, "/listings/page", func(_ http.ResponseWriter, r *http.Request) {
				switch kind {
				case "backwards-clock":
					now := time.Unix(1000, 0)
					p.now = func() time.Time { v := now; now = now.Add(-time.Second); return v }
					traceProfileQuery(p, r.Context(), "SELECT reversed", "SELECT 1", nil)
				case "row-overflow":
					traceProfileQuery(p, r.Context(), "SELECT count", fmt.Sprint("SELECT ", int64(math.MaxInt64)), nil)
					traceProfileQuery(p, r.Context(), "SELECT count", "SELECT 1", nil)
				case "empty-sql":
					traceProfileQuery(p, r.Context(), "", "SELECT 1", nil)
				case "large-sql":
					traceProfileQuery(p, r.Context(), strings.Repeat("x", profileMaxSQLBytes+1), "SELECT 1", nil)
				case "tag-overflow":
					traceProfileQuery(p, r.Context(), "SELECT count", "SELECT 18446744073709551616", nil)
				case "tag-negative":
					traceProfileQuery(p, r.Context(), "SELECT count", "SELECT -1", nil)
				case "tag-missing-rows":
					traceProfileQuery(p, r.Context(), "SELECT count", "SELECT", nil)
				}
			})
			if s := p.Snapshot(); s.Complete || s.FailureCode == "" {
				t.Fatal("invalid/unknown query measurement became complete")
			}
		})
	}
	p := NewQueryProfiler()
	profileRequest(p, "/listings/page", func(_ http.ResponseWriter, r *http.Request) {
		traceProfileQuery(p, r.Context(), strings.Repeat("x", profileMaxSQLBytes), "SELECT 0", nil)
	})
	if s := p.Snapshot(); !s.Complete || s.Queries[0].CommandTagRowsAffectedKnownSubtotal != 0 || s.Queries[0].MissingCommandTags != 0 {
		t.Fatal("known zero or exact SQL identity bound rejected")
	}
}

func TestQueryProfileConcurrentHandlersQueriesAndSnapshots(t *testing.T) {
	p := NewQueryProfiler()
	var wg sync.WaitGroup
	for i := 0; i < 80; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			profileRequest(p, "/listings/page", func(_ http.ResponseWriter, r *http.Request) {
				for j := 0; j < 3; j++ {
					traceProfileQuery(p, r.Context(), fmt.Sprintf("SELECT %d", j), "SELECT 4", nil)
				}
			})
			p.Snapshot()
		}(i)
	}
	wg.Wait()
	s := p.Snapshot()
	if !s.Complete || s.HandlerRequests != 80 || s.RequestsWithSQL != 80 || s.QueryEvents != 240 || s.InFlightQueries != 0 || len(s.Queries) != 3 {
		t.Fatal("concurrent profile lost accounting", s)
	}
	for _, q := range s.Queries {
		if q.Count != 80 || q.Errors != 0 || q.CommandTagRowsAffectedKnownSubtotal != 320 || q.P50MS == nil || q.P95MS == nil || q.MaxMS == nil || q.TotalMS == nil || !finiteNonnegative(*q.TotalMS) || *q.P50MS > *q.P95MS || *q.P95MS > *q.MaxMS || *q.MaxMS > *q.TotalMS {
			t.Fatal("concurrent profile samples differ", q)
		}
	}
}

func TestQueryProfilePanicAndNilHandlerNeverComplete(t *testing.T) {
	p := NewQueryProfiler()
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("middleware swallowed handler panic")
			}
		}()
		profileRequest(p, "/listings/page", func(http.ResponseWriter, *http.Request) { panic("private_handler_error") })
	}()
	if s := p.Snapshot(); s.Complete || s.FailureCode != "handler_panic" || s.InFlightRequests != 0 {
		t.Fatal("handler panic claimed complete accounting")
	}
	p = NewQueryProfiler()
	p.Handler(nil).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/listings/page", nil))
	if p.Snapshot().FailureCode != "missing_handler" {
		t.Fatal("nil handler accepted")
	}
}
