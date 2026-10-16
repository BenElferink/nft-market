# NFT media delivery

NFT images load directly in the browser. IPFS references use the existing public
Pinata gateway; ordinary HTTPS URLs and private owner uploads keep their original
source. No new account, payment setup, image optimizer, NFT image bucket, pinning
node or schema migration is required. Arbitrary Next.js optimization stays disabled.

## Browser loading and fallback

Every image has its real `src` in the initial server HTML. Cards, logos and gallery
thumbnails use native `loading="lazy"`; the main detail image uses `loading="eager"`
and `fetchPriority="high"`. The browser controls scheduling, connection reuse,
cache reuse and lazy-loading distance. After hydration, pending images show a
decorative shimmer until they load or fail. A DOM check skips the overlay for
already-loaded images. The skeleton never gates requests, and server-rendered
artwork can appear before hydration or with JavaScript disabled.

There is no JavaScript media queue, media visibility observer, provider cooldown,
proxy attempt, automatic retry or application deadline. Scrolling and elapsed time
do not remove an unfinished image's source. Slow successful images may finish
rather than being replaced after a fixed timeout. This removes application delays;
it does not reduce original file size or guarantee public gateway performance.

A real image error shows the existing local token, logo or banner stock artwork.
Hydration checks also recover errors that happened before React attached its
handlers. The fallback has an accessible unavailable status without visible error
text. Detail views retain keyboard-usable Retry media and Open original actions;
cards and gallery thumbnails contain no nested controls. Only an explicit retry
starts another attempt. Source changes and retries have separate sessions, so
late events cannot affect a replacement image. A failed stock image is hidden
without recursively retrying or invoking the original error handler again.

Known collection latest-mint images are shared directly in desk responses rather
than looked up again by the card. Missing collection artwork can still request a
mint image when near the viewport. This metadata lookup is separate from native
image loading. Existing owner media locks, HTML sandboxing and audio/video preload
policies remain in place; non-image previews do not start media players.

## Configuration and compatibility

Vercel still needs only its public API URL and network. There are no media-specific
backend settings or delivery descriptors. Remove retired `MEDIA_GATEWAYS`,
`MEDIA_DELIVERY_PROVIDER`, `MEDIA_DELIVERY_ORIGIN`, `MEDIA_DELIVERY_KEY_ID` and
`MEDIA_DELIVERY_SIGNING_KEY` entries from operator env files. The secret loader
rejects them as unsupported; old runtime environment entries do not activate a
processor. Exact preview-origin CORS remains a separate API setting described in
[GKE operations](gke.md).

The simplified storefront is compatible with the previous API's original media
fields and ignores extra delivery metadata. Roll out the frontend preview
independently; use the API-only immutable release procedure for backend cleanup.
Preserve the current contract release, trading state, indexers and database.

## Verification

Test pending skeletons clearing on load/error, cached-image recovery, native
`src` in SSR, eager detail/lazy thumbnails, images loading with
JavaScript disabled, slow requests surviving beyond the former deadlines,
actual errors, stock-art failure, explicit keyboard retry and gallery/source races.
Check collection/activity/wallet/listing siblings and 320/768/1440 layouts for
clipping or nested controls. Keep video/HTML security regressions in coverage.

Inspect the final Vercel commit and rendered browser behavior. When comparing
performance, separate page/API latency, image request start and image completion;
control cache/network/viewport conditions. Native scheduling removes our queue
but cannot make an unavailable CID or an 11MB original fast. Do not claim CDN
resizing or a measured speed gain from fixture tests.

`node scripts/benchmark-media.mjs /path/to/samples.json > /tmp/media.csv` can measure
sequential direct downloads with discarded bytes. Samples contain an `id` and an
`original` HTTPS URL. Use returned cache evidence; a fast error is not a successful
image, and an immediate repeat does not by itself prove a cache hit. Record work
history and real measurements in Linear.
