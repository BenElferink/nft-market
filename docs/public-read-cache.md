# Anonymous API read caching

`backend/internal/api/cache-policy.json` is the reviewed anonymous JSON GET allowlist.
The Go binary embeds it; `bun run api:generate` emits the browser transport policy;
gateway implementations must consume those same exact policy bytes.
Changing a route or lifetime requires regenerating the client and reviewing its
handler dependencies, origin behavior and gateway configuration together.

## Freshness and exclusions

Market browse representations have five seconds of shared freshness, as does
`GET /protocol` (see [catalogue API](catalogue-api.md#protocol-overview)); the
protocol handler reads one
broker-maintained rollup row (no scan) and additionally
memoizes it with the `/config` availability value (which, with a live market
and a release set, may call the chain provider, bounded by a 3 s deadline;
undeterminable availability leaves executable venues `pending`) for five
seconds per instance behind a single in-flight read, bounding work for credentialed or cache-bypassing
requests. Tip status is derived per request from the stored observation, so the
memo cannot make a tip look fresher. Tip freshness is the broker's 15 s cadence
plus the cache TTL; liquidity is at most about ten minutes old plus the TTL. The public
mint-image and sitemap metadata routes have 60 seconds. Successful anonymous
responses use `public, max-age=0, s-maxage=N, must-revalidate`; `Date` and `Age`
preserve the original expiry across warm-origin hits. Errors, limiter failures,
canceled loads and response-contract failures are never retained as successful
data.

Reads never fail for a transient reason when a recent good copy exists (#373).
When a reload fails (5xx or 429), when every load slot is busy, or when the
request's own deadline arrives first, the origin answers with the last
successful representation for up to two minutes past its expiry (market routes)
or ten minutes (metadata routes). That copy keeps its original `Date`, `Age` and
`ETag`, so its `Age` already exceeds `s-maxage` and no shared cache stores it.
Only with no such copy does the read answer 503 with `Retry-After: 1`. It never
answers an empty 200. A stale browse row is still never signing authority (see
below).

Cookie or Authorization header presence bypasses both the origin cache and the
gateway cache. The collection `ownership` query parameter bypasses caching even
when empty. Wallet/ownership endpoints, fee quotes and authorization, preparation,
validation, submission, chain queries, release/config, health and
all POST routes remain `no-store`. Read-only batch POST requests retain their
separate admission class and are not cacheable by a shared gateway.

The cache key binds the configured network, protocol/host, exact escaped path,
complete raw query and Origin. Query order and duplicate values are preserved,
so network, venue, asset, filters, time bounds and cursor identities cannot
collapse. Response JSON is projected through the existing contract before
storage; integer strings, native Values and pagination bytes retain their exact
wire representation. CORS admission runs before any cache lookup.

Any deployed shared gateway must use origin cache headers with all query
parameters and Origin in its key, credential-header bypass, disabled negative
caching and zero serve-while-stale. The rebuilt Render ingress and edge-cache
behavior require native qualification; no gateway deployment or direct-origin
restriction is established by these local origin tests.

Public `/media/{id}` and `/ipfs/...` delivery keeps its separately audited
[media policy](media-delivery.md), including successful 300-second caching,
stream/range limits and HTML sandboxing. Those streaming routes do not enter
the JSON cache or generated JSON transport. The gateway must preserve their
origin freshness while retaining credential-header bypass and uncached errors;
it must not apply a market JSON TTL override to media.

## Browser and signing boundary

The generated API transport uses normal HTTP caching for anonymous allowlisted
GETs with `credentials: omit`. Critical paths force `no-store`, including when a
caller supplies `force-cache` or a Next revalidation option. Explicit anonymous
`no-store`, `reload` or `no-cache` requests are honored. The legacy `next` option
remains accepted for source compatibility but is not forwarded: a persistent
Next stale-on-error cache could extend these hard freshness bounds.

Storefront loaders wait for request-time `connection()`, then use this transport.
React cache only shares the current render. There is no extra warm SSR feed or
persistent collection/mint-image cache extending the origin/CDN age. The
homepage still excludes the removed live listings and recent sales feeds.

Displayed listings can change during the five-second browse window. Final
preparation, current inputs/ownership, registry/config, prices, fees, evaluation
and submission remain fresh through their existing checks. A stale price or
spent/replaced input is rejected before unsafe signing; a cached browse row is
never signing authority.

## Bounds, validators and observations

Each origin instance retains at most 4,096 entries and 64 MiB total, with a 1 MiB
per-entry bound including a compressed copy. At most 64 distinct loads run at
once, each bounded to 20 s (inside the API's 25 s request deadline). Excess
distinct work answers from a stale copy, or waits up to 5 s for a free slot and
then returns an uncached 503 with Retry-After. A canceled first
reader does not cancel other waiters. When all waiters leave, the shared bounded
load is canceled rather than retained to keep a request-billed instance warm.
All entries expire locally; deployment/instance shutdown discards them safely.

Responses support weak semantic ETags, conditional 304 reads and gzip when it
reduces the body. Encoding does not alter the semantic validator. Repeated Cache-Control, Pragma,
If-None-Match and Accept-Encoding fields are read as complete lists. Origin and
Accept-Encoding are represented in Vary. Non-200 responses have no cache ETag.

`Server.PublicReadCacheStats()` exposes aggregate hits, misses, coalesced reads,
bypasses, saturation rejections, loads/load time, entries, bytes, flights and
stale answers. An
active instance writes at most one aggregate log per minute on a cached request;
there is no background warmup timer, cache-key logging or custom telemetry
service. Native ingress request/hit/latency evidence must separately establish
gateway behavior. Neither local counters nor configured cache settings prove a
production hit rate.

## Local verification

Focused Go race tests cover hard expiry/Age, validators and compression, exact
key separation, credential/live-ownership/critical route exclusions, error/panic
recovery, canceled waiters, memory/flight limits, stale-on-error answers and
their window, deadline answers and exact integer strings.
PostgreSQL-backed pagination checks compare anonymous and private uncached
listings/sales bytes through the final cursor. Existing live ownership and spent
reference tests ensure fresh chain checks remain independent of browse caching.
Transport/catalog tests cover critical-cache overrides, outage propagation and
bounded mint-image fanout; builder regression coverage rejects changed prices.

`TestReadCacheLocalSQLTrafficMix` runs 100 requests against each of two finite
local PostgreSQL fixture mixes: 80 popular/20 unique and 20 popular/80 unique,
with four popular keys. It reports observed origin hits and latency. It does not
supply a 95% hit-rate assumption, CDN measurement, 10k-user capacity or target
qualification. Run with the repository's guarded disposable loopback test
PostgreSQL database and the pinned Go toolchain:

```sh
go -C backend test -race ./internal/api -run 'TestReadCache|TestFeedPagesHTTPContractAndScopeBinding|TestLiveOwnershipReadOverridesCachedAuthorityWithoutMutatingIt|TestReferenceQueriesUseCurrentNodeAndNormalizeHashCase' -count=1 -v
bun run test packages/api/src/transport.test.ts apps/web/src/lib/catalog-loaders.test.ts packages/tx/src/build-tx.test.ts
```
