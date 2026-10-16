# NFT media delivery

NFT originals stay on IPFS. The Go API may add signed `MediaDelivery` descriptors
beside original image, logo, banner and gallery-file fields. The browser uses
384/1024-pixel WebP previews from a Cloudflare Worker, then bounded direct
gateway fallback. No NFT image bucket, pinning node, reindex or schema migration
is required. Existing owner-uploaded collection media remains a separate private
GCS workflow.

## Configuration and signing

Backend configuration is disabled safely unless all three settings are present:

- `MEDIA_DELIVERY_ORIGIN`: the HTTPS Worker origin, initially a `workers.dev` URL.
- `MEDIA_DELIVERY_KEY_ID`: the current signing-key identifier.
- `MEDIA_DELIVERY_SIGNING_KEY`: a base64url-encoded random key of at least 32 bytes.

The optional backend `MEDIA_GATEWAYS` is a JSON array of enabled public HTTPS
path-gateway bases ending in `/ipfs/`. Only include providers whose hotlink access,
limits and retrieval behavior have been checked. The default is
`https://gateway.pinata.cloud/ipfs/`. `/config` publishes this list; Vercel still
needs only the network and public API URL. Do not publish signing keys there.

The API signs server-derived, validated content references only. Original fields
remain unchanged; optional `imageDelivery`, `logoDelivery`, `bannerDelivery` and
file `delivery` descriptors contain `small` and `large` URLs. Collection responses
include a known latest-mint preview when available to avoid another browser
lookup. Missing descriptors remain compatible with direct delivery.

Tokens bind version, key identifier, expiry, CID and encoded path using
HMAC-SHA256. CIDv0 and lowercase base32 CIDv1 are supported; unsafe paths and
content-changing query parameters are not eligible for signing. A `filename`
query does not change content identity. Token lifetime is 30 days, rounded by UTC
day; retain old verification keys until every old token expires. The Worker
verifies authorization even when a transformed response is cached.

## Worker and cost boundaries

See the [Worker setup](../apps/media-worker/README.md) for secrets and deployment.
Use **Workers Free and Images Free**, without automatic upgrade. Cloudflare's
edge cache is disposable delivery infrastructure; it is not a durable image
archive or a replacement for the creator keeping IPFS content available.

The Worker fetches only the fixed Pinata origin, forwards no browser credentials,
and refuses upstream redirects. The Images binding transforms bounded input into
WebP for supporting browsers. Other clients and unsupported/oversized inputs
fall back to the original. Successful cache entries use content, preset, pipeline
version and format; signature rotation does not fragment image cache identity.
Errors and fallback redirects are not cached as successful images.

Images Free includes 5,000 unique transformations per month: approximately 2,500
sources if both presets are requested. Cached variants may continue after the
allowance while new variants fail. Workers Free has 100,000 requests per day shared
with other account workloads. These are provider limits, not guaranteed capacity;
verify the actual account plan before enabling delivery.
Current terms: [Images pricing](https://developers.cloudflare.com/images/pricing/)
and [Workers pricing](https://developers.cloudflare.com/workers/platform/pricing/).

## Browser behavior and gateway qualification

Visible detail artwork is eager/high priority. Other managed IPFS images enter a
viewport queue; ordinary HTTPS/local images retain native browser behavior.
Managed thumbnails require hydration before requesting bytes, trading early
browser discovery for a bounded queue of six active requests (three per origin
when multiple providers are available). A priority hero can start from SSR before
the JavaScript scheduler runs. The gateway list refresh does not restart active
or already loaded images; queued images can adopt it before their first request.
Responsive preview sizes match the card, icon, banner or detail context. Gallery
switches and unmounts cancel timers and invalidate stale events. Thumbnail
attempts expire after 12 seconds and detail-image attempts after 20 seconds.
Exhausted image attempts show the existing local stock artwork for their token,
logo or banner context, with an unavailable status for assistive technology. Detail
views retain keyboard-usable retry and original-file actions over the artwork; cards
and gallery thumbnails add no nested controls. Stock artwork has no gateway retries
or deadlines, and its own failure cannot restart the original request. Non-image
card previews do not start players; detail audio/video have explicit preload
policies and HTML stays sandboxed.

The direct gateway pool assigns a stable starting provider by CID/path, bounds
requests and temporarily cools down failed providers. It does not race every image
across every gateway. Optimized failure gets one direct attempt; direct-only
delivery can try at most two distinct providers. Multiple aliases for one service
do not provide independent capacity. Never bypass TLS failures or use alias
rotation to evade provider limits. Keep CDN transformation sources stable rather
than randomly selecting an upstream on every request.

Before enabling another gateway, check several real CIDs and directory paths,
actual image bytes/MIME, hotlink behavior, TLS, redirects, published limits and
permitted usage. One success is not a performance guarantee. Unavailable content
and cold IPFS retrieval remain upstream constraints.

## Verification, rollout and rollback

Run Worker checks, API/signature parity tests and storefront media/browser tests.
Local mocks do not prove deployed transformation availability or performance.
Verify actual dimensions, bytes, animation, cache hits and fallback using the
deployed Worker before configuration activation. Roll out Worker, API descriptors,
then storefront. Removing the three signing settings disables descriptors; the
storefront remains compatible with original media fields.

For reproducible measurements, prepare a local JSON array with 30 representative
public samples, each containing an `id`, `original`, and optional `small`/`large`
URLs from actual API descriptors. Do not commit expiring URLs or credentials.
Run `node scripts/benchmark-media.mjs /path/to/samples.json > /tmp/media.csv`.
The script downloads sequentially, discards bytes and emits timing/size/cache
observations without printing signed URLs. An immediate repeat is only a warm
request candidate; use returned cache evidence rather than assuming a hit. Do
not add random query parameters to manufacture a cold cache.

Compare matching device/network conditions and separate CDN hits, misses and
direct fallback. Targets are at least 70% median byte reduction for large raster
previews and 50% lower median warm-preview completion time. Track measured results,
gateway eligibility and deployment evidence in Linear.
