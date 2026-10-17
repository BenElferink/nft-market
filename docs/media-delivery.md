# NFT media delivery

Valid IPFS media loads through one public API request:
`GET /ipfs/{CID}/{encoded path}?filename=...`. The API tries
`moccasin-impressive-constrictor-229.mypinata.cloud` first, using its backend-only
Gateway Key, then `gateway.pinata.cloud` without credentials. Ordinary HTTPS,
Arweave and approved private owner uploads retain their sources. Existing stored
metadata and API media fields remain compatible; no database migration is needed.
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
provider credentials private. Sandboxed HTML's opaque `Origin: null` is admitted
only for valid GET/HEAD IPFS media; it does not grant access to other API routes.

The storefront CSP permits images/media from the configured API origin (including
loopback in development) and frames only from self and that API origin. Existing
owner media locks and near-viewport mint-metadata lookup remain separate from
image loading. Known latest-mint artwork continues to flow directly in desk data.

## API bounds and failure behavior

The route accepts a valid CIDv0 or canonical base32 CIDv1, safe encoded path
segments and one optional nonempty `filename` query. Arbitrary URLs, gateway
selection, client tokens, traversal, encoded separators and control characters
are rejected. The upstream hosts are fixed; redirects are not followed. Browser
headers, cookies and credentials are not forwarded. Only the dedicated request
receives `x-pinata-gateway-token`.

Each replica permits 16 upstream transfers and 64 waiting requests, with
context-aware queue cancellation and 600 requests/minute per client IP. The
existing API request deadline is 25 seconds; private and public attempts have
8-second and 15-second budgets. The endpoint supports GET/HEAD and a single byte
range, with a 64 MiB total-object/response limit. It streams with bounded buffers;
it does not download whole objects into memory or resize images. HEAD responses
omit unproven zero content lengths reported by upstream gateways; positive
representation lengths are retained.

Failures before response headers/body commit can advance to public Pinata,
including 429, 403, network errors, redirects, invalid MIME/length and early body
failures. A missing Gateway Key skips the private attempt. After streaming starts,
a truncation or timeout aborts the transfer; bytes from different providers are
never combined. The browser then handles the failed media request. A syntactically
valid upstream-unsatisfied range can end in a generic gateway failure; malformed
or multipart ranges return 416 locally.

Successful responses use `Cache-Control: public, max-age=300` and always vary by
Origin, allowing browser/intermediary reuse. Errors are generic and not cached.
Both providers are Pinata; this does not provide independent outage protection or
guarantee a speed gain. Public gateways and Pinata's free allowance remain best
effort. Streaming also consumes the existing GKE API's bandwidth and resources.

## Configuration and rollout

Vercel still needs only `NEXT_PUBLIC_API_URL` and `NEXT_PUBLIC_NETWORK`. Never put
the Gateway Key in a `NEXT_PUBLIC_` variable, browser URL, repository file or public
config response. Set optional `PINATA_GATEWAY_TOKEN` in the backend operator env
file; the Secret loader scopes it only to `public/backend-api`, not indexers or
migration jobs. Use a Pinata Gateway Key, never an account API JWT.

Under Pinata **Access Controls → Gateway Keys**, create the key on the existing
free account. Host Origin/IP grants are unnecessary for backend key access and
must not remain as alternative access paths when key-only delivery is intended.
Pinata lists free access controls with 10GB monthly bandwidth and 10,000 requests;
verify [current pricing](https://pinata.cloud/pricing) before account changes. Keep
the account free: no upgrades, paid overages, automatic pinning or new storage.

Retired `MEDIA_GATEWAYS` and `MEDIA_DELIVERY_*` settings remain unsupported.
The fixed NFT preview-origin policy is described in [GKE operations](gke.md). Apply the API image
and its narrowly scoped Secret update before the storefront rollout, preserving
contract release, trading state, indexers and database. The general Secret loader
can roll other workloads; use a reviewed API-only rollout for an existing cluster.
No schema migration or new infrastructure is required.

## Verification

Cover CID/path/query parity, fixed targets, key confinement, private-first success,
public failover and both-fail responses; include HEAD/ranges, MIME/HTML sandbox,
redirects, limits, queued cancellation and post-header truncation. Verify no-Origin
and allowed-Origin cache headers, opaque HTML media access, and rejected origins
on other routes. Test Secret scoping and unchanged public config.

Browser checks cover one API source with no direct Pinata requests or tokens,
SSR/no-JavaScript delivery, skeletons, cached/prehydration failures, explicit
keyboard retry, stock failures, gallery/source races, audio/video states and
HTML/file previews. Check collection/activity/wallet/listing siblings and
320/768/1440 layouts for clipping and nested controls. A mocked browser response
does not establish live provider availability or production deployment.

Verify an unpinned CID with only the upstream key header, then verify the deployed
API's successful bytes and final storefront commit. Measure API latency, media
request start and completion separately; compare equivalent cache/network/viewport
conditions. Do not infer performance improvement from fixture tests. Record work
history and measurements in Linear.

`node scripts/benchmark-media.mjs /path/to/samples.json > /tmp/media.csv` can measure
sequential direct downloads with discarded bytes. Samples contain an `id` and an
`original` HTTPS URL. Use returned cache evidence; a fast error is not a successful
image, and an immediate repeat does not by itself prove a cache hit. Record work
history and real measurements in Linear.
