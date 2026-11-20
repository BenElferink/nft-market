# NFT media delivery

Valid IPFS media loads through one public API request:
`GET /ipfs/{CID}/{encoded path}?filename=...`. The API uses only the free public
`gateway.pinata.cloud` gateway, without credentials. Ordinary HTTPS,
Arweave and approved private owner uploads retain their sources. Existing stored
metadata and API media fields remain compatible; safe stored URLs from the retired
dedicated gateway normalize to public delivery. No database migration is needed.
Arbitrary Next.js optimization stays disabled.

## Browser behavior

Every image has its API `src` in the initial server HTML. Cards, logos and gallery
thumbnails use native lazy loading; detail artwork uses eager loading and high
fetch priority. The browser controls request scheduling and cache reuse. Pending
images show a decorative skeleton after hydration; already-loaded images remain
visible. Sources are discoverable with JavaScript disabled. There is no client
provider queue, gateway switching, probe, background retry or timeout.

A failed API image request shows local token, logo or banner artwork. Hydration
also recovers failures that occurred before handlers attached. Detail views keep
keyboard-usable Retry media and Open original actions; retry repeats the same
API URL. Cards and thumbnails contain no nested controls. Source changes and
retries isolate late events. Failed stock artwork hides without another retry.

Audio/video use one API URL, native metadata preload and explicit retry after a
terminal error. Non-image thumbnails remain stock previews with a type badge.
HTML uses a sandboxed iframe; files and models expose a single API file link.
HTML scripts/styles/fonts and relative IPFS assets can use the same bounded
endpoint. The sandbox permits scripts but never same-origin privileges. Proxy
responses enforce CSP and nosniff, strip cookies and provider headers, and keep
requests credential-free. Sandboxed HTML's opaque `Origin: null` is admitted
only for valid GET/HEAD IPFS media; it does not grant access to other API routes.

The storefront CSP permits images/media from the configured API origin (including
loopback in development) and frames only from self and that API origin. Existing
owner media locks and near-viewport mint-metadata lookup remain separate from
image loading. Known latest-mint artwork continues to flow directly in desk data.

## API bounds and failure behavior

The route accepts a valid CIDv0 or canonical base32 CIDv1, safe encoded path
segments and one optional nonempty `filename` query. Arbitrary URLs, gateway
selection, client tokens, traversal, encoded separators and control characters
are rejected. The upstream host is fixed; redirects are not followed. Browser
headers, cookies and credentials are not forwarded.

Each replica permits 16 upstream transfers and 64 waiting requests, with
context-aware queue cancellation and 600 requests/minute per client IP. The
existing API request deadline is 25 seconds; the single public request has a
15-second budget. The endpoint supports GET/HEAD and a single byte
range, with a 64 MiB total-object/response limit. It streams with bounded buffers;
it does not download whole objects into memory or resize images. HEAD responses
omit unproven zero content lengths reported by upstream gateways; positive
representation lengths are retained.

Upstream failures before response headers/body commit return a generic 502,
including 429, 403, network errors, redirects, invalid MIME/length and early body
failures. There is no provider fallback or automatic retry. After streaming starts,
a truncation or timeout aborts the transfer. The browser then handles the failed
media request. A syntactically valid upstream-unsatisfied range can end in a
generic gateway failure; malformed or multipart ranges return 416 locally.

Successful 200/206 GET and HEAD responses use
`Cache-Control: public, max-age=31536000, immutable` and always vary by Origin.
A CID fixes the bytes behind each path, and the validated `filename` query is
part of the URL, so each URL maps to one representation that browsers and
intermediaries may reuse for a year without revalidation. Upstream cache
directives and `Content-Disposition` are not forwarded. The proxy does not hash
bytes against the CID, so a wrong upstream 200 stays in a browser cache until
eviction or a hard reload. Errors,
rejected ranges and admission/rate-limit failures are generic and use
`no-store`. A stream aborted after headers ends with a connection error, which
caches do not store as a complete response.
Public gateway availability remains best effort. Streaming also consumes the
API service's bandwidth and resources.

## Configuration and rollout

Vercel still needs only `NEXT_PUBLIC_API_URL` and `NEXT_PUBLIC_NETWORK`. No Pinata
account, dedicated gateway or Gateway Key is required. `PINATA_GATEWAY_TOKEN` is
retired: remove it from the operator env file before running the Secret loader.
The loader rejects that setting and explicitly removes existing copies from
backend Kubernetes Secrets before rolling workloads. Backend media delivery also
ignores any stale process environment value.

Retired `MEDIA_GATEWAYS` and `MEDIA_DELIVERY_*` settings remain unsupported.
The fixed NFT preview-origin policy is described in [Render operations](render-runtime.md).
Deploy the public-only API image and remove `PINATA_GATEWAY_TOKEN` from
`public/backend-api` as part of a reviewed API-only rollout for an existing cluster.
The general Secret loader can roll other workloads. Preserve contract release,
trading state, indexers and database. No storefront rollout, schema migration or
new infrastructure is required for the API upstream change; shared URL defaults
are included in the next storefront build.

## Verification

Cover CID/path/query parity, public-only targets, credential-free success and
sanitized failures without retry; include HEAD/ranges, MIME/HTML sandbox,
redirects, limits, queued cancellation and post-header truncation. Verify
immutable success headers with and without Origin, `no-store` on every error,
opaque HTML media access, and rejected origins on other routes. Test retired-key rejection/removal and unchanged public config.

Browser checks cover one API source with no direct Pinata requests or tokens,
SSR/no-JavaScript delivery, skeletons, cached/prehydration failures, explicit
keyboard retry, stock failures, gallery/source races, audio/video states and
HTML/file previews. Check collection/activity/wallet/listing siblings and
320/768/1440 layouts for clipping and nested controls. A mocked browser response
does not establish live provider availability or production deployment.

Verify an unpinned CID through the public gateway without credentials, then verify
the deployed API's successful bytes and final storefront commit. Measure API
latency, media request start and completion separately; compare equivalent cache/network/viewport
conditions. Do not infer performance improvement from fixture tests. Record work
history and measurements in Linear.

`node scripts/benchmark-media.mjs /path/to/samples.json > /tmp/media.csv` can measure
sequential direct downloads with discarded bytes. Samples contain an `id` and an
`original` HTTPS URL. Use returned cache evidence; a fast error is not a successful
image, and an immediate repeat does not by itself prove a cache hit. Record work
history and real measurements in Linear.

To compare the `/ipfs` path with nftcdn.io on real catalogue assets, build a sample from
the public API and run the benchmark; both scripts only issue GET requests.
`node scripts/nftcdn-sample.mjs /path/to/samples.json` writes public metadata and CIP-14
fingerprints (add `--policy <id>` to cover missing categories such as CIP-68).
`NFTCDN_KEY="$(security find-generic-password -s nftcdn-aggro-mainnet -w)" NFTCDN_SUBDOMAIN=aggro node scripts/benchmark-nftcdn.mjs /path/to/samples.json /path/to/results.csv`
reads the base64 signing key only from the environment, signs URLs in memory and never
prints or stores keys, `tk` values or signed URLs. `--baseline-only` measures just the
API path and needs no key. The benchmark and the sampler both cap API requests at 300 per
minute (at most 8 in flight for the benchmark, 4 for the sampler). The benchmark records
connection setup per request, shuffles variant order with a printed `--seed`, and reports
latency with and without setup.
Keep samples and results outside the repository and record findings in Linear.
