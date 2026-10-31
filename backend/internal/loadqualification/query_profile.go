package loadqualification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	profileMaxKeys     = 64
	profileMaxEvents   = 4096
	profileMaxRequests = 4096
	profileMaxSQLBytes = 64 * 1024
	poolIdentityRoute  = "pool-identity"
	queryProfileScope  = "point-in-time local aggro_api pool trace accounting; SHA256 of exact SQL, no SQL text/arguments/errors; pgx Query/QueryRow/Exec lifecycle client elapsed through completion or row consumption, including network, excluding pool acquisition; not server execution time or SQL wait attribution; SQL-free requests are not cache-hit proof; internal pool-identity queries are separate from handler SQL; key/event/sample limits bound recorded evidence, not query execution"
)

type QueryProfileLimits struct {
	DistinctKeys int `json:"distinctKeys"`
	QueryEvents  int `json:"queryEvents"`
	Requests     int `json:"requests"`
	SQLBytes     int `json:"sqlBytes"`
}

type QueryProfileRoute struct {
	Route             string `json:"route"`
	HandlerRequests   int    `json:"handlerRequests"`
	CompletedRequests int    `json:"completedRequests"`
	RequestsWithSQL   int    `json:"requestsWithSql"`
	SQLFreeRequests   int    `json:"sqlFreeRequests"`
}

type QueryProfileSummary struct {
	Route                               string   `json:"route"`
	SQLSHA256                           string   `json:"sqlSha256"`
	Count                               int      `json:"count"`
	Errors                              int      `json:"errors"`
	CommandTagRowsAffectedKnownSubtotal int64    `json:"commandTagRowsAffectedKnownSubtotal"`
	MissingCommandTags                  int      `json:"missingCommandTags"`
	P50MS                               *float64 `json:"p50Ms"`
	P95MS                               *float64 `json:"p95Ms"`
	MaxMS                               *float64 `json:"maxMs"`
	TotalMS                             *float64 `json:"totalMs"`
}

// The zero value is intentionally uninstrumented/unavailable. Complete is a
// bounded trace-accounting property, never an API, SLO or target qualification.
type QueryProfileEvidence struct {
	Scope               string                `json:"scope"`
	Instrumented        bool                  `json:"instrumented"`
	Complete            bool                  `json:"complete"`
	FailureCode         string                `json:"failureCode,omitempty"`
	Limits              QueryProfileLimits    `json:"limits"`
	HandlerRequests     int                   `json:"handlerRequests"`
	CompletedRequests   int                   `json:"completedRequests"`
	RequestsWithSQL     int                   `json:"requestsWithSql"`
	SQLFreeRequests     int                   `json:"sqlFreeRequests"`
	InFlightRequests    int                   `json:"inFlightRequests"`
	QueryStarts         int                   `json:"queryStarts"`
	QueryEvents         int                   `json:"queryEvents"`
	QueryErrors         int                   `json:"queryErrors"`
	InFlightQueries     int                   `json:"inFlightQueries"`
	PoolIdentityQueries int                   `json:"poolIdentityQueries"`
	Routes              []QueryProfileRoute   `json:"routes"`
	Queries             []QueryProfileSummary `json:"queries"`
}

type profileRequestKey struct{}
type profileQueryKey struct{}
type profilePoolKey struct{}

type profiledRequest struct {
	owner     *QueryProfiler
	route     string
	completed bool
	queries   int
}

type profileKey struct{ route, hash string }
type profiledQuery struct {
	owner    *QueryProfiler
	conn     *pgx.Conn
	key      profileKey
	started  time.Time
	finished bool
	accepted bool
}

type queryAggregate struct {
	count, errors, missingTags int
	rows                       int64
	samples                    []float64
}

// QueryProfiler keeps at most one timing sample per accepted event. There is no
// dropped-sample estimator: the total retained sample count cannot exceed4096.
// It never retains SQL, arguments, command-tag text, request data or errors.
type QueryProfiler struct {
	mu                     sync.Mutex
	now                    func() time.Time
	failure                string
	requests               []*profiledRequest
	queries                map[profileKey]*queryAggregate
	starts, events, errors int
	inFlight, poolQueries  int
}

var _ pgx.QueryTracer = (*QueryProfiler)(nil)

func NewQueryProfiler() *QueryProfiler {
	return &QueryProfiler{now: time.Now, queries: make(map[profileKey]*queryAggregate)}
}

func (p *QueryProfiler) rejectLocked(code string) {
	if p.failure == "" {
		p.failure = code
	}
}

// poolIdentityContext is used only around the fixed local AfterConnect role admission
// operations. In particular, a lazy connection's request context must not make that
// internal SQL look like a relational API execution.
func poolIdentityContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, profilePoolKey{}, true)
}

func profileRoute(r *http.Request) (string, bool) {
	if r == nil || r.URL == nil || r.Method != http.MethodGet || len(r.URL.Path) > 256 || r.URL.RawPath != "" {
		return "", false
	}
	switch r.URL.Path {
	case "/listings/page":
		return "listings-page", true
	case "/wallet/cardano/listings":
		return "wallet-listings", true
	case "/collections":
		return "collections", true
	case "/sales/page":
		return "sales-page", true
	case "/activity/page":
		return "activity-page", true
	}
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) == 4 && parts[0] == "" {
		switch {
		case parts[1] == "collections" && parts[2] == "cardano" && profileHex(parts[3], 56, 56):
			return "collection", true
		case parts[1] == "assets" && parts[2] == "cardano" && profileHex(parts[3], 56, 120):
			return "asset", true
		}
	}
	if len(parts) == 5 && parts[0] == "" && parts[1] == "collections" && parts[2] == "cardano" && profileHex(parts[3], 56, 56) && parts[4] == "desk" {
		return "collection-desk", true
	}
	return "", false
}

func profileHex(s string, min, max int) bool {
	if len(s) < min || len(s) > max || len(s)%2 != 0 {
		return false
	}
	for _, b := range []byte(s) {
		if (b < '0' || b > '9') && (b < 'a' || b > 'f') {
			return false
		}
	}
	return true
}

// Handler rejects unknown methods/path families before calling the actual API.
// It reads no headers, arguments, raw query, request bodies or response bodies.
func (p *QueryProfiler) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, ok := profileRoute(r)
		p.mu.Lock()
		if !ok || next == nil || len(p.requests) >= profileMaxRequests {
			code := "unknown_route"
			if next == nil {
				code = "missing_handler"
			} else if len(p.requests) >= profileMaxRequests {
				code = "request_limit"
			}
			p.rejectLocked(code)
			p.mu.Unlock()
			http.Error(w, "local query profile rejected request", http.StatusBadRequest)
			return
		}
		state := &profiledRequest{owner: p, route: route}
		p.requests = append(p.requests, state)
		p.mu.Unlock()
		defer func() {
			caught := recover()
			p.mu.Lock()
			state.completed = true
			if caught != nil {
				p.rejectLocked("handler_panic")
			}
			p.mu.Unlock()
			if caught != nil {
				panic(caught)
			}
		}()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), profileRequestKey{}, state)))
	})
}

func (p *QueryProfiler) TraceQueryStart(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	started := p.now()
	event := &profiledQuery{owner: p, conn: conn, started: started}
	if ctx == nil {
		ctx = context.Background()
	}
	request, _ := ctx.Value(profileRequestKey{}).(*profiledRequest)
	internal, _ := ctx.Value(profilePoolKey{}).(bool)
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.starts >= profileMaxEvents:
		p.rejectLocked("query_event_limit")
	case len(data.SQL) == 0 || len(data.SQL) > profileMaxSQLBytes:
		p.rejectLocked("query_identity_rejected")
	case !internal && (request == nil || request.owner != p):
		p.rejectLocked("missing_request_context")
	default:
		route := poolIdentityRoute
		if !internal {
			route = request.route
		}
		sum := sha256.Sum256([]byte(data.SQL))
		key := profileKey{route: route, hash: hex.EncodeToString(sum[:])}
		if p.queries[key] == nil {
			if len(p.queries) >= profileMaxKeys {
				p.rejectLocked("query_key_limit")
				return context.WithValue(ctx, profileQueryKey{}, event)
			}
			p.queries[key] = &queryAggregate{}
		}
		event.key, event.accepted = key, true
		p.starts++
		p.inFlight++
		if internal {
			p.poolQueries++
		} else {
			request.queries++
		}
	}
	return context.WithValue(ctx, profileQueryKey{}, event)
}

func (p *QueryProfiler) TraceQueryEnd(ctx context.Context, conn *pgx.Conn, data pgx.TraceQueryEndData) {
	finished := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	var event *profiledQuery
	if ctx != nil {
		event, _ = ctx.Value(profileQueryKey{}).(*profiledQuery)
	}
	if event == nil || event.owner != p || event.conn != conn {
		p.rejectLocked("missing_query_start")
		return
	}
	if !event.accepted {
		return // The start already recorded the fixed rejection code.
	}
	if event.finished {
		p.rejectLocked("duplicate_query_end")
		return
	}
	event.finished = true
	p.inFlight--
	p.events++
	q := p.queries[event.key]
	q.count++
	if data.Err != nil {
		p.errors++
		q.errors++
	}
	if data.CommandTag.String() == "" {
		q.missingTags++
		if data.Err == nil {
			p.rejectLocked("missing_command_tag")
		}
	} else {
		rows, ok := profileCommandRows(data.CommandTag.String())
		if !ok || rows > math.MaxInt64-q.rows {
			p.rejectLocked("command_rows_invalid")
		} else {
			q.rows += rows
		}
	}
	elapsed := finished.Sub(event.started)
	ms := float64(elapsed) / float64(time.Millisecond)
	if elapsed < 0 || !finiteNonnegative(ms) {
		p.rejectLocked("query_duration_invalid")
		return
	}
	q.samples = append(q.samples, ms)
}

// pgx.RowsAffected parses trailing digits without detecting integer overflow.
// Parse the native tag's row-bearing suffix with an explicit int64 bound. Tags
// without a row suffix (BEGIN, SET, etc.) have the same known-zero semantics as
// pgx. No command-tag text is retained or exported.
func profileCommandRows(tag string) (int64, bool) {
	if len(tag) == 0 || len(tag) > 128 {
		return 0, false
	}
	last := tag[strings.LastIndexByte(tag, ' ')+1:]
	rowCommand := false
	for _, name := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "MERGE", "MOVE", "FETCH", "COPY"} {
		if tag == name || strings.HasPrefix(tag, name+" ") {
			rowCommand = true
			break
		}
	}
	if !rowCommand {
		return 0, true
	}
	if len(last) == 0 {
		return 0, false
	}
	for _, b := range []byte(last) {
		if b < '0' || b > '9' {
			return 0, false
		}
	}
	rows, err := strconv.ParseInt(last, 10, 64)
	return rows, err == nil
}

func (p *QueryProfiler) Snapshot() QueryProfileEvidence {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := QueryProfileEvidence{Scope: queryProfileScope, Instrumented: true, FailureCode: p.failure,
		Limits:          QueryProfileLimits{profileMaxKeys, profileMaxEvents, profileMaxRequests, profileMaxSQLBytes},
		HandlerRequests: len(p.requests), QueryStarts: p.starts, QueryEvents: p.events, QueryErrors: p.errors,
		InFlightQueries: p.inFlight, PoolIdentityQueries: p.poolQueries, Routes: []QueryProfileRoute{}, Queries: []QueryProfileSummary{}}
	routes := map[string]*QueryProfileRoute{}
	for _, request := range p.requests {
		if routes[request.route] == nil {
			routes[request.route] = &QueryProfileRoute{Route: request.route}
		}
		route := routes[request.route]
		route.HandlerRequests++
		if !request.completed {
			continue
		}
		out.CompletedRequests++
		route.CompletedRequests++
		if request.queries == 0 {
			out.SQLFreeRequests++
			route.SQLFreeRequests++
		} else {
			out.RequestsWithSQL++
			route.RequestsWithSQL++
		}
	}
	for _, route := range routes {
		out.Routes = append(out.Routes, *route)
	}
	sort.Slice(out.Routes, func(i, j int) bool { return out.Routes[i].Route < out.Routes[j].Route })
	for key, q := range p.queries {
		item := QueryProfileSummary{Route: key.route, SQLSHA256: key.hash, Count: q.count, Errors: q.errors, CommandTagRowsAffectedKnownSubtotal: q.rows, MissingCommandTags: q.missingTags,
			P50MS: percentile(q.samples, .50), P95MS: percentile(q.samples, .95)}
		if len(q.samples) != 0 {
			var total, max float64
			for _, ms := range q.samples {
				total += ms
				if ms > max {
					max = ms
				}
			}
			item.MaxMS, item.TotalMS = &max, &total
		}
		out.Queries = append(out.Queries, item)
	}
	sort.Slice(out.Queries, func(i, j int) bool {
		if out.Queries[i].Route != out.Queries[j].Route {
			return out.Queries[i].Route < out.Queries[j].Route
		}
		return out.Queries[i].SQLSHA256 < out.Queries[j].SQLSHA256
	})
	out.InFlightRequests = out.HandlerRequests - out.CompletedRequests
	out.Complete = out.FailureCode == "" && out.CompletedRequests > 0 && out.InFlightRequests == 0 && out.InFlightQueries == 0 && out.QueryStarts == out.QueryEvents
	return out
}
