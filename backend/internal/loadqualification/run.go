package loadqualification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type fixtureIdentity struct {
	ID, Venue, Seller, Policy, Unit, AssetName, Quantity, Name, Price string
	OutputIndex                                                       uint32
}
type request struct {
	path       string
	credential int
	wallet     bool
	expected   []fixtureIdentity
	mixed      *mixedRequest
}

var fixtureVenues = []string{"aggro", "jpg-v2", "jpg-v3", "cnftio"}

func feed(q string) string { return "/listings/page?limit=4&asOf=2000&q=" + url.QueryEscape(q) }

type phaseSpec struct {
	name     string
	requests []request
}

func phases(wallets []string) []phaseSpec {
	spec, _ := specification(SmokeFixture)
	out, _ := fixturePhases(spec, wallets)
	return out
}

func fixturePhases(spec fixtureSpec, wallets []string) ([]phaseSpec, error) {
	if len(wallets) != spec.wallets {
		return nil, errors.New("local wallet fixture differs")
	}
	out := []phaseSpec{}
	add := func(name string, n int, fn func(int) request) {
		v := phaseSpec{name, nil}
		for i := 0; i < n; i++ {
			v.requests = append(v.requests, fn(i))
		}
		out = append(out, v)
	}
	search := func(i int) request {
		return request{path: feed("LoadAsset" + spec.number(i)), expected: []fixtureIdentity{spec.identity(i, wallets)}}
	}
	add("first-origin-request", 1, func(int) request { return search(0) })
	add("popular-warmup", 4, func(i int) request { return search(i) })
	add("popular-cacheable", 64, func(i int) request { return search(i % 4) })
	add("unique-cacheable", 32, func(i int) request { return search(i + 16) })
	add("private-cache-bypass", 16, func(i int) request { v := search(i%4 + 4); v.credential = i%2 + 1; return v })
	add("wallet-specific", 8, func(i int) request {
		wallet := i % spec.wallets
		if spec.name != SmokeFixture {
			wallet = (i * 9) % spec.wallets
		}
		v := request{path: "/wallet/cardano/listings?address=" + url.QueryEscape(wallets[wallet]), wallet: true}
		for j := wallet; j < spec.rows; j += spec.wallets {
			v.expected = append(v.expected, spec.identity(j, wallets))
		}
		return v
	})
	add("venue-mix", 16, func(i int) request {
		venue := fixtureVenues[i%4]
		v := request{path: "/listings/page?limit=4&asOf=2000&venue=" + venue}
		for j := 0; j < spec.rows && len(v.expected) < 4; j++ {
			actual := spec.venue(j)
			if actual == venue || ((venue == "jpg-v2" || venue == "jpg-v3") && (actual == "jpg-v2" || actual == "jpg-v3")) {
				v.expected = append(v.expected, spec.identity(j, wallets))
			}
		}
		return v
	})
	if spec.name == SmokeFixture {
		return out, nil
	}
	for i := 0; i < 32; i++ {
		position := spec.rows/2 + i*48
		if i == 31 {
			position = spec.rows - 5
		}
		cursor, err := spec.deepCursor(position)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			out = append(out, phaseSpec{name: "deep-cursor"})
		}
		v := request{path: "/listings/page?limit=4&from=1000&asOf=2000&cursor=" + url.QueryEscape(cursor)}
		for j := position + 1; j <= position+4; j++ {
			v.expected = append(v.expected, spec.identity(j, wallets))
		}
		out[len(out)-1].requests = append(out[len(out)-1].requests, v)
	}
	add("sparse-tail", 32, func(i int) request {
		if i%2 == 0 {
			return search(spec.rows - 1 - i/2)
		}
		return request{path: feed("NoLoadFixture" + spec.number(i)), expected: []fixtureIdentity{}}
	})
	add("policy-selectors", 32, func(i int) request {
		policy := 100 + i
		v := request{path: feed(fmt.Sprintf("%056x", policy)), expected: []fixtureIdentity{}}
		for j := 0; j < spec.rows && len(v.expected) < 4; j++ {
			if spec.policyNumber(j) == policy {
				v.expected = append(v.expected, spec.identity(j, wallets))
			}
		}
		return v
	})
	return out, nil
}

// A new literal-loopback listener is the only HTTP destination. Environment
// proxies, redirects, DNS aliases and automatic decompression are disabled.
func localHTTPClient(address string) *http.Client {
	tr := &http.Transport{Proxy: nil, DisableCompression: true, MaxConnsPerHost: Concurrency, MaxIdleConnsPerHost: Concurrency, MaxIdleConns: Concurrency, IdleConnTimeout: 3 * time.Second, ResponseHeaderTimeout: RequestTimeout, MaxResponseHeaderBytes: 8192}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != address {
			return nil, errors.New("HTTP target differs from local fixture")
		}
		host, _, err := net.SplitHostPort(addr)
		if err != nil || host != "127.0.0.1" {
			return nil, errors.New("nonloopback HTTP target")
		}
		return (&net.Dialer{Timeout: RequestTimeout}).DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: tr, Timeout: RequestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type traffic struct {
	client  *http.Client
	base    string
	used    atomic.Int32
	maximum int32
}
type result struct {
	status  int
	bytes   int64
	ms      float64
	valid   bool
	cursor  *string
	updated bool
}

func (t *traffic) take() bool {
	limit := t.maximum
	if limit == 0 {
		limit = MaxRequests
	}
	if limit != MaxRequests && limit != LargeRequests && limit != MixedRequests {
		return false
	}
	for {
		n := t.used.Load()
		if n >= limit {
			return false
		}
		if t.used.CompareAndSwap(n, n+1) {
			return true
		}
	}
}
func (t *traffic) one(ctx context.Context, v request) (out result) {
	if len(v.path) > RequestBytes || !strings.HasPrefix(v.path, "/") || strings.HasPrefix(v.path, "//") || !t.take() {
		return out
	}
	started := time.Now()
	defer func() { out.ms = float64(time.Since(started)) / float64(time.Millisecond) }()
	req, err := http.NewRequestWithContext(ctx, "GET", t.base+v.path, nil)
	if err != nil {
		return out
	}
	req.Header.Set("Accept-Encoding", "identity")
	if v.credential == 1 {
		req.Header.Set("Authorization", "Bearer local-fixture-only")
	}
	if v.credential == 2 {
		req.Header.Set("Cookie", "local_fixture=1")
	}
	response, err := t.client.Do(req)
	if err != nil {
		return out
	}
	defer response.Body.Close()
	out.status = response.StatusCode
	body, err := io.ReadAll(io.LimitReader(response.Body, ResponseBytes+1))
	out.bytes = int64(len(body))
	if err != nil || len(body) > ResponseBytes || response.StatusCode != 200 {
		return out
	}
	if (v.credential != 0 || v.wallet) && response.Header.Get("Cache-Control") != "no-store" {
		return out
	}
	if v.mixed != nil {
		out.valid, out.cursor, out.updated = validateMixedResponse(body, *v.mixed)
		return out
	}
	var items []json.RawMessage
	if v.wallet {
		err = json.Unmarshal(body, &items)
	} else {
		var page struct {
			Items []json.RawMessage `json:"items"`
		}
		err = json.Unmarshal(body, &page)
		items = page.Items
	}
	if err != nil || items == nil || v.expected == nil || len(items) != len(v.expected) {
		return out
	}
	// Each exact query has independently known ordered rows, venue and wallet.
	for i, raw := range items {
		if !listingMatches(raw, v.expected[i]) {
			return out
		}
	}
	out.valid = true
	return out
}

func listingMatches(raw json.RawMessage, want fixtureIdentity) bool {
	var item struct {
		ID     string  `json:"id"`
		Price  string  `json:"priceLovelace"`
		Venue  string  `json:"venue"`
		Seller string  `json:"seller"`
		Chain  string  `json:"chain"`
		Policy string  `json:"collectionPolicyId"`
		Name   string  `json:"name"`
		Image  *string `json:"image"`
		Asset  struct {
			Unit     string `json:"unit"`
			Policy   string `json:"policyId"`
			Name     string `json:"assetName"`
			Quantity string `json:"quantity"`
		} `json:"asset"`
		Output struct {
			Hash  string  `json:"txHash"`
			Index *uint32 `json:"index"`
		} `json:"utxo"`
	}
	return json.Unmarshal(raw, &item) == nil && item.ID == want.ID && item.Price == want.Price && item.Venue == want.Venue && item.Seller == want.Seller && item.Chain == "cardano" && item.Policy == want.Policy && item.Name == want.Name && item.Image != nil && *item.Image == "" && item.Asset.Unit == want.Unit && item.Asset.Policy == want.Policy && item.Asset.Name == want.AssetName && item.Asset.Quantity == want.Quantity && item.Output.Hash == strings.Repeat("7", 64) && item.Output.Index != nil && *item.Output.Index == want.OutputIndex
}
func cacheDelta(a, b api.PublicReadCacheStats) api.PublicReadCacheStats {
	return api.PublicReadCacheStats{Hits: b.Hits - a.Hits, Misses: b.Misses - a.Misses, Coalesced: b.Coalesced - a.Coalesced, Bypasses: b.Bypasses - a.Bypasses, Rejected: b.Rejected - a.Rejected, Loads: b.Loads - a.Loads, LoadMilliseconds: b.LoadMilliseconds - a.LoadMilliseconds, Entries: b.Entries, Bytes: b.Bytes, InFlight: b.InFlight}
}
func (t *traffic) phase(ctx context.Context, s *api.Server, name string, requests []request) Phase {
	p := Phase{Name: name, Planned: len(requests), Status: map[int]int{}}
	before := s.PublicReadCacheStats()
	started := time.Now()
	keys := map[string]bool{}
	for _, v := range requests {
		sum := sha256.Sum256([]byte(v.path))
		keys[hex.EncodeToString(sum[:])] = true
	}
	p.DistinctKeys = len(keys)
	jobs := make(chan request)
	results := make(chan result, len(requests))
	var wg sync.WaitGroup
	for i := 0; i < Concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for v := range jobs {
				results <- t.one(ctx, v)
			}
		}()
	}
dispatch:
	for _, v := range requests {
		select {
		case jobs <- v:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	close(results)
	values := []float64{}
	for r := range results {
		p.Attempted++
		p.Status[r.status]++
		p.ResponseBytes += r.bytes
		if !r.valid {
			p.Errors++
		}
		values = append(values, r.ms)
	}
	p.P50MS = percentile(values, .50)
	p.P95MS = percentile(values, .95)
	p.ElapsedMS = float64(time.Since(started)) / float64(time.Millisecond)
	p.Cache = cacheDelta(before, s.PublicReadCacheStats())
	success := p.Attempted == p.Planned && p.Errors == 0 && p.Status[200] == p.Attempted
	if success && p.Cache.Hits == uint64(p.Attempted) {
		p.CachedOnlyP95MS = p.P95MS
	}
	if success && (p.Cache.Misses == uint64(p.Attempted) || p.Cache.Bypasses == uint64(p.Attempted)) {
		p.UncachedOnlyP95MS = p.P95MS
	}
	if name == "popular-cacheable" && p.Attempted > 0 {
		v := float64(p.Cache.Hits) / float64(p.Attempted)
		p.PopularHitFraction = &v
	}
	return p
}
func assess(phases []Phase) map[string]string {
	out := map[string]string{"cachedP95": "unmeasured", "uncachedP95": "unmeasured", "popularCacheHitFraction": "unmeasured", "preparationP95": "unmeasured", "cloudRunColdStart": "unmeasured"}
	for _, p := range phases {
		if p.Name == "popular-cacheable" {
			if p.CachedOnlyP95MS != nil {
				out["cachedP95"] = "pass-local-only"
				if *p.CachedOnlyP95MS > 300 {
					out["cachedP95"] = "fail-local"
				}
			}
			if p.PopularHitFraction != nil {
				out["popularCacheHitFraction"] = "pass-local-only"
				if *p.PopularHitFraction < .95 {
					out["popularCacheHitFraction"] = "fail-local"
				}
			}
		}
		if p.Name == "unique-cacheable" && p.UncachedOnlyP95MS != nil {
			out["uncachedP95"] = "pass-local-only"
			if *p.UncachedOnlyP95MS > 1000 {
				out["uncachedP95"] = "fail-local"
			}
		}
	}
	return out
}

func queueWork(ctx context.Context, q queue.Queue) (int, error) {
	for i := 0; i < QueueJobs; i++ {
		j, err := q.Claim(ctx, "local-load-qualification")
		if err != nil || j == nil {
			return i, errors.New("local queue claim failed")
		}
		if err = q.Commit(ctx, j, func(pgx.Tx) error { return nil }); err != nil {
			return i, err
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-ctx.Done():
			return i + 1, ctx.Err()
		}
	}
	return QueueJobs, nil
}

func Run(parent context.Context, raw string) (r Report) {
	return RunFixture(parent, raw, SmokeFixture)
}

func RunFixture(parent context.Context, raw string, name Fixture) (r Report) {
	r = Report{SchemaVersion: 1, Kind: "local-sql-api-load-smoke", StartedAt: time.Now().UTC(), Build: BuildInfo(), Limits: HardLimits(), FixtureScope: "fixed synthetic local dataset; not production/full-index size, Cloud Run or Cloud SQL hardware", MissingMetrics: MissingMetrics(), LocalSLO: map[string]string{}, LocalSQL: sqlScope()}
	defer func() { r.CompletedAt = time.Now().UTC() }()
	fail := func(code string) Report { r.FailureCode = code; return r }
	spec, err := specification(name)
	if err != nil {
		return fail("unknown_fixture")
	}
	r.FixtureName = name
	r.Dataset = datasetPlan(spec)
	if name == MixedFixture {
		value := newMixedEvidence()
		r.Mixed = &value
	}
	r.Limits, _ = LimitsForFixture(name)
	ctx, cancel := context.WithTimeout(parent, time.Duration(r.Limits.TotalSeconds)*time.Second)
	defer cancel()
	if _, err := rehearsal.LocalURL(raw); err != nil {
		return fail("unsafe_database_url")
	}
	if err := rehearsal.Bootstrap(ctx, raw); err != nil {
		return fail("fresh_cluster_bootstrap_failed")
	}
	owner, err := localPool(ctx, raw, "aggro_migrator", 1)
	if err != nil {
		return fail("migration_pool_failed")
	}
	defer owner.Close()
	if err = rehearsal.SeedThrough029(ctx, owner); err != nil {
		return fail("original_fixture_failed")
	}
	if _, err = (&store.DB{Pool: owner}).Migrate(ctx); err != nil {
		return fail("additive_migrations_failed")
	}
	wallets, err := seedFixtureRows(ctx, owner, spec)
	if err != nil {
		return fail("browse_fixture_failed")
	}
	var mixed *mixedFixture
	if name == MixedFixture {
		mixed, err = seedMixedFixture(ctx, owner, spec, wallets)
		if err != nil {
			return fail("mixed_fixture_failed")
		}
		r.Mixed = &mixed.evidence
	}
	workload, err := fixturePhases(spec, wallets)
	if err != nil {
		return fail("fixed_workload_failed")
	}
	r.Dataset, r.LocalSQL, err = collectLocalEvidence(ctx, owner, spec, wallets)
	if err != nil {
		return fail("local_sql_evidence_failed")
	}
	if err = owner.QueryRow(ctx, `SELECT version(),current_setting('max_connections')::integer`).Scan(&r.PostgreSQLVersion, &r.SQLMaxConnections); err != nil {
		return fail("local_sql_inventory_failed")
	}
	if err = verifyOriginalClaimGuards(ctx, owner); err != nil {
		return fail("original_claim_guards_failed")
	}
	r.OriginalClaimGuardsTested = true
	r.Migrations, err = rehearsal.Inventory()
	if err != nil {
		return fail("migration_inventory_failed")
	}
	before, err := rehearsal.Capture(ctx, owner)
	if err != nil {
		return fail("fixture_digest_failed")
	}
	before.Invariants["claimsAndWindows"], err = originalQueueDigest(ctx, owner)
	if err != nil {
		return fail("original_claim_digest_failed")
	}
	r.FixtureSHA256, r.FixtureRows, err = fixtureDigest(before)
	if err != nil {
		return fail("fixture_digest_failed")
	}
	var profiler *QueryProfiler
	var apiPool *pgxpool.Pool
	if mixed != nil {
		profiler = NewQueryProfiler()
		apiPool, err = localPoolWithTracer(ctx, raw, "aggro_api", 2, profiler)
	} else {
		apiPool, err = localPool(ctx, raw, "aggro_api", 2)
	}
	if err != nil {
		return fail("api_pool_failed")
	}
	defer func() {
		apiPool.Close()
		if profiler != nil {
			r.ActualAPISQLProfile = profiler.Snapshot()
		}
	}()
	jobPool, err := localPool(ctx, raw, "aggro_indexer", 1)
	if err != nil {
		return fail("queue_pool_failed")
	}
	defer jobPool.Close()
	q := queue.Queue{DB: &store.DB{Pool: jobPool}}
	r.Queue.Scope = "eight local synthetic projection jobs; no chain ingestion, ledger acknowledgement or target queue-freshness claim"
	for i := 0; i < QueueJobs; i++ {
		key := fmt.Sprintf("local-load-%d", i)
		payload := store.Document{"localFixture": true}
		if mixed != nil {
			payload["mixedIndex"] = i
		}
		ok, e := queue.Enqueue(ctx, jobPool, "local-load-qualification", payload, key, 0)
		if e != nil || !ok {
			return fail("queue_fixture_failed")
		}
		r.Queue.Enqueued++
		ok, e = queue.Enqueue(ctx, jobPool, "local-load-qualification", payload, key, 0)
		if e != nil || ok {
			return fail("queue_deduplication_failed")
		}
		r.Queue.PendingDuplicatesRejected++
	}
	r.Queue.Before, err = q.Metrics(ctx, []string{"local-load-qualification"})
	if err != nil {
		return fail("queue_metrics_failed")
	}
	s := &api.Server{DB: &store.DB{Pool: apiPool}, Config: config.Config{Public: config.Public{Network: "mainnet"}}}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return fail("local_listener_failed")
	}
	var handler http.Handler = s.Handler()
	if profiler != nil {
		handler = profiler.Handler(handler)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 3 * time.Second, MaxHeaderBytes: 8192}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()
	defer func() { server.Close(); <-serverDone }()
	client := localHTTPClient(listener.Addr().String())
	defer client.CloseIdleConnections()
	t := &traffic{client: client, base: "http://" + listener.Addr().String(), maximum: int32(r.Limits.Requests)}
	httpCtx, stopHTTP := context.WithTimeout(ctx, time.Duration(r.Limits.HTTPSeconds)*time.Second)
	defer stopHTTP()
	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	type work struct {
		n   int
		err error
	}
	done := make(chan work, 1)
	startMixed := make(chan struct{})
	go func() {
		if mixed != nil {
			select {
			case <-startMixed:
			case <-workerCtx.Done():
				done <- work{0, workerCtx.Err()}
				return
			}
			n, e := mixed.queueWork(workerCtx, q)
			done <- work{n, e}
			return
		}
		n, e := queueWork(workerCtx, q)
		done <- work{n, e}
	}()
	stat := apiPool.Stat()
	valid := true
	for _, p := range workload {
		v := t.phase(httpCtx, s, p.name, p.requests)
		r.Phases = append(r.Phases, v)
		if v.Errors != 0 || v.Attempted != v.Planned {
			valid = false
			break
		}
		if (p.name == "private-cache-bypass" || p.name == "wallet-specific") && v.Cache.Bypasses != uint64(v.Attempted) {
			valid = false
			break
		}
	}
	if valid && mixed != nil {
		if err = mixed.archive.probe(ctx, &mixed.evidence.Archive); err != nil {
			valid = false
		}
		for _, p := range mixed.collectionPhases() {
			if !valid {
				break
			}
			v := t.phase(httpCtx, s, p.name, p.requests)
			r.Phases = append(r.Phases, v)
			valid = v.Errors == 0 && v.Attempted == v.Planned
		}
		for _, kind := range []string{"sales", "activity"} {
			if !valid {
				break
			}
			v := mixed.historyPhase(httpCtx, t, s, kind)
			r.Phases = append(r.Phases, v)
			valid = v.Errors == 0 && v.Attempted == v.Planned
		}
		if valid {
			v := mixed.freshnessPhase(httpCtx, t, s, startMixed)
			r.Phases = append(r.Phases, v)
			valid = v.Errors == 0 && v.Attempted == v.Planned && mixed.evidence.Indexing.FreshReadPassed
		}
	}
	if !valid {
		stopWorker()
	}
	w := <-done
	r.Queue.Completed = w.n
	if w.err != nil {
		return fail("local_queue_work_failed")
	}
	end := apiPool.Stat()
	r.Pool = PoolEvidence{end.MaxConns(), end.AcquireCount() - stat.AcquireCount(), end.EmptyAcquireCount() - stat.EmptyAcquireCount(), float64(end.AcquireDuration()-stat.AcquireDuration()) / float64(time.Millisecond), "Go API pool acquisition counters only; not PostgreSQL waits or SQL delay attribution"}
	r.Queue.After, err = q.Metrics(ctx, []string{"local-load-qualification"})
	if err != nil {
		return fail("queue_metrics_failed")
	}
	var completed int
	attemptOne := QueueJobs
	if mixed != nil {
		attemptOne = QueueJobs - 1
	}
	if err = owner.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue='local-load-qualification' AND finished_at IS NOT NULL AND attempts=1 AND locked_until IS NULL`).Scan(&completed); err != nil || completed != attemptOne {
		return fail("queue_completion_invariant_failed")
	}
	if mixed != nil {
		if !valid || mixed.restoreOwned(ctx) != nil {
			return fail("mixed_workload_or_restore_failed")
		}
		trace := profiler.Snapshot()
		if !trace.Complete || trace.HandlerRequests != 397 || trace.CompletedRequests != 397 || trace.InFlightQueries != 0 || trace.InFlightRequests != 0 || s.PublicReadCacheStats().InFlight != 0 {
			return fail("mixed_api_sql_trace_incomplete")
		}
	}
	after, err := rehearsal.Capture(ctx, owner)
	if err != nil {
		return fail("post_smoke_digest_failed")
	}
	after.Invariants["claimsAndWindows"], err = originalQueueDigest(ctx, owner)
	if err != nil {
		return fail("original_claim_digest_failed")
	}
	r.EconomicInvariantsUnchanged = economicEqual(before, after)
	if mixed != nil {
		mixed.evidence.Indexing.OriginalRowsUnchanged = mixedSnapshotEqual(before, after)
		if !mixed.evidence.Indexing.OriginalRowsUnchanged {
			return fail("mixed_full_state_changed")
		}
	}
	if !r.EconomicInvariantsUnchanged {
		return fail("economic_state_changed")
	}
	r.LocalSLO = assess(r.Phases)
	if !valid {
		return fail("http_workload_failed")
	}
	r.LocalExecutionPassed = true
	return r
}
