# NFT media delivery

NFT originals stay on IPFS. The storefront uses a bounded public-gateway queue,
responsive optional previews, and local stock artwork when recovery is exhausted.
No NFT image bucket, pinning node, new service account or database migration is
required. Existing owner-uploaded collection media remains a separate private
GCS workflow. Arbitrary Next.js image optimization stays disabled.

## Configuration

`MEDIA_GATEWAYS` is an optional backend JSON array of up to eight enabled public
HTTPS path-gateway bases ending in `/ipfs/`. The default is
`["https://gateway.pinata.cloud/ipfs/"]`. `/config` publishes this list; Vercel
still needs only the network and public API URL. Only enable providers whose
retrieval, hotlink usage and published limits have been checked.

`MEDIA_DELIVERY_PROVIDER` is optional and defaults to empty: direct gateway
loading, without optimized descriptors. The only supported opt-in value is
`wsrv`. This uses the public [wsrv.nl service](https://wsrv.nl/faq/), which permits
use in products without signup or payment. It is a best-effort third-party
service, with no availability guarantee. It uses Cloudflare internally; we do
not create a Cloudflare account, Worker, Images subscription or billing setup.

**Keep optimization disabled until real marketplace IPFS retrieval and output
checks succeed.** Successful resizing of the provider's own example image does
not establish that it can retrieve our source gateway. A proxy can be blocked or
rate-limited by a gateway even while that gateway works in a browser. Enabling a
failing proxy adds latency before direct fallback.

The retired `MEDIA_DELIVERY_ORIGIN`, `MEDIA_DELIVERY_KEY_ID` and
`MEDIA_DELIVERY_SIGNING_KEY` settings must be removed. Nonempty values fail API
startup and secret-loader validation with a migration error. No signing keys,
tokens, expiry or key rotation are needed for the public provider.

## Optional preview descriptors

The Go API preserves original fields and may add `imageDelivery`, `logoDelivery`,
`bannerDelivery`, `latestMintImageDelivery`, `collectionLogoDelivery` and gallery
file `delivery` objects containing `small` and `large` URLs. A known latest-mint
preview is included in collection responses to avoid a browser lookup waterfall,
including when optimization is disabled. Missing descriptors remain compatible
with direct delivery. Existing private uploads and ordinary HTTPS URLs are not
forwarded to the public resizing service.

Only validated immutable IPFS identities receive descriptors. CIDv0 and lowercase
base32 CIDv1 are supported. Unsafe paths and content-changing queries are
ineligible; a `filename` query is excluded from content identity. Input gateway
origins are never forwarded: the source is always
`https://gateway.pinata.cloud/ipfs/<CID><encoded-path>`, regardless of direct-pool
configuration. This keeps cache identity stable and prevents private or
credential-bearing URLs from being sent to the service.

The two wsrv URLs bound width and height to 384 or 1024 pixels, preserve aspect
ratio, prevent enlargement and request WebP at quality 75. `n=-1` preserves
supported GIF/WebP animation. See [size/fit](https://wsrv.nl/docs/fit) and
[format parameters](https://wsrv.nl/docs/format). Unsupported input or clients
use bounded direct fallback. The API neither fetches nor stores image bytes.

## Provider limits and cost boundaries

wsrv requires no account, API key or payment setup. Its [FAQ](https://wsrv.nl/faq/)
permits product use and documents a limit of 2,500 uncached images per visitor IP
per ten minutes, followed by a one-hour block. Origin filtering and upstream
limits also apply. It caches processed images temporarily; we operate no NFT
image archive. Its current server cache is typically at least seven days and no
more than 31 days, with a one-year browser cache request. Cache retention is a
provider policy, not guaranteed persistence or availability.

Never create accounts, enroll in trials, add payment information or automatically
upgrade a service to recover delivery. Direct loading and local placeholders
remain available when optimization is disabled or fails. Public gateway capacity
is shared; no-account delivery cannot guarantee marketplace-CDN throughput.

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
views retain keyboard-usable retry and original-file actions over the artwork;
cards and gallery thumbnails add no nested controls. Stock artwork has no gateway
retries or deadlines, and its own failure cannot restart the original request.
Non-image card previews do not start players; detail audio/video have explicit
preload policies and HTML stays sandboxed.

The direct gateway pool assigns a stable starting provider by CID/path, bounds
requests and temporarily cools down failed providers. It does not race every
image across every gateway. Optimized failure gets one direct attempt;
direct-only delivery can try at most two distinct providers. Multiple aliases
for one service do not provide independent capacity. Never bypass TLS failures
or use alias rotation to evade provider limits. Keep transformation sources
stable rather than randomly selecting an upstream on every request.

Before enabling another gateway, check several real CIDs and directory paths,
actual image bytes/MIME, hotlink behavior, TLS, redirects, published limits and
permitted usage. One success is not a performance guarantee. Unavailable content
and cold IPFS retrieval remain upstream constraints.

## Verification, rollout and rollback

Run API identity/descriptor/configuration tests and storefront media/browser
tests. Local mocks do not prove external transformation availability or speed.
Before opt-in, verify real IPFS dimensions, bytes, animation, cache behavior and
fallback from the target browser/network. Configure the provider on the API only
after these checks pass. Removing `MEDIA_DELIVERY_PROVIDER` disables descriptors;
existing storefronts remain compatible with the unchanged original fields.

Use an immutable API release and the API-only deployment procedure in
[GKE operations](gke.md), preserving the current contract-release and trading
settings. Verify API health, public configuration, exact preview CORS and rendered
Vercel behavior separately. No external Worker deployment is required.

For reproducible measurements, prepare a local JSON array with representative
public samples, each containing an `id`, `original`, and optional `small`/`large`
URLs from actual API descriptors. Run
`node scripts/benchmark-media.mjs /path/to/samples.json > /tmp/media.csv`.
The script downloads sequentially, discards bytes and emits timing/size/cache
observations without printing media URLs. An immediate repeat is only a warm
request candidate; use returned cache evidence rather than assuming a hit. Do
not add random queries to manufacture cold caches. Failed HTTP responses are
failures, even when returned quickly or cached.

Compare matching device/network conditions and separate CDN hits, misses and
direct fallback. Targets are at least 70% median byte reduction for large raster
previews and 50% lower median warm-preview completion time. Record measurements,
gateway eligibility and deployment evidence in Linear; do not infer gains from
local fixtures or the existence of optional descriptors.
