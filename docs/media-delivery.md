# NFT media delivery

Valid IPFS media loads through one public API request:
`GET /ipfs/{CID}/{encoded path}?filename=...`. The API uses only the free public
`gateway.pinata.cloud` gateway, without credentials. Ordinary HTTPS,
Arweave and approved private owner uploads retain their sources.
Arbitrary Next.js optimization stays disabled.

## Stored form

The indexer stores IPFS media as a content reference, never as a gateway URL:
`ipfs://{CID}[/{encoded path}][?filename=...]`. `indexer.MediaURL` produces it from
`ipfs://` values, `ipfs://ipfs/` values, `ipfs/` paths, bare CIDs and the known
gateway URLs (the public gateway, `ipfs.io`, `dweb.link`, `nftstorage.link`,
`cloudflare-ipfs.com`, `w3s.link` and the retired dedicated gateway). Validation is
unchanged, including rejection of unsafe retired-gateway URLs. Arweave (`ar://`
becomes `https://arweave.net/...`), other HTTPS URLs and `/media/{id}` values are
unchanged. The API fields `image`, `files[].src`, `logo`, `banner` and
`latestMintImage` therefore carry a content reference, not a browser-fetchable
URL; clients render IPFS media only through `/ipfs/asset/{unit}/...` (images by
variant, other files by `files/{k}`). Without a unit the storefront shows stock art
and never builds a `/ipfs/{CID}` or gateway URL from a reference.

Rows written before this change keep the `https://gateway.pinata.cloud/ipfs/...`
form until a backfill converts them. That form is the literal prefix
`https://gateway.pinata.cloud/ipfs/` followed by the raw content, byte for byte, so
the #252 conversion is the literal prefix swap `https://gateway.pinata.cloud/ipfs/`
to `ipfs://`: the exact, lossless inverse for indexer-written rows. It must not use
`CanonicalMediaRef` or `MediaURL`, which re-parse and may re-escape the path.

History reprojection re-derives `assets.image` and `body` from
`chain_history_assets.metadata`, which can still hold the gateway form an indexer
wrote before #251. `historyAssetDocument` therefore canonicalizes `image` and every
`files[].src` with `CanonicalMediaRef` on the way out (the raw `metadata` subtree is
left as stored), and `store.UpsertAssetInserted` applies the same literal prefix
swap as a last-line guard, so no assets writer can put the gateway form back after the
#252 backfill (#289). Collection logo, banner and `latestMintImage` are derived from
`assets.image`, so they follow. Regression tests reproject `ipfs://`,
`ipfs://ipfs/`, raw-CID and legacy gateway-form history and assert the stored
`image`/`body` hold no gateway URL.

Listings snapshot the asset's `name`, `image` and `files` when they are decoded, and
activity and sales copy media from that stored listing or event source, not from
`assets`. A listing snapshotted before the backfill therefore used to keep writing
the gateway form into activity and sales after its asset was converted. Every
writer of a table that holds stored media now applies `store.SwapGatewayMedia`
(the same literal prefix swap, on `image` and `files[].src` only) to the document
it serializes, so the insert and the `ON CONFLICT` update are both covered:
`UpsertAssetInserted`, the metadata repair `UPDATE assets`, `UpsertListing`,
`UpsertOffer`, `UpsertSale` and `indexer.PersistEvent`. A store test fails when
a new `INSERT` into `assets`, `listings`, `offers`, `sales` or `activity` (or an
`UPDATE assets`) is added without the guard.

The guard and the #252 backfill only cover the literal
`https://gateway.pinata.cloud/ipfs/` prefix. `eligibleRows` 0 does not mean there
are no gateway URLs at all: other public gateways and the dedicated
`*.mypinata.cloud` host that `MediaURL` maps on ingest are not counted, and other
body keys (`traits`, `description`) are left as stored.

Both forms must work everywhere, so stored values are compared by a decoded key,
not by string or by re-normalizing with `MediaURL`: the CID, the percent-decoded path
(tolerant: an invalid escape keeps its raw text) and the raw query, compared as bytes
(`indexer.MediaKey` / `SameMedia`; `mediaKey` / `sameMediaRef` in the storefront,
with identical equality). `url.Parse` is not used because it drops `#...`. The key is
used by the files route index mapping, the collection settings `approvedMedia`
unchanged-value check, and the storefront's image, files and duplicate checks.
The storefront reads both forms and renders them identically, encoding spaces and
non-ASCII path text once (and lowercasing a base32upper CIDv1) when it builds the API
URL; saved carts keep old strings. SQL that matches on `/media/` is unaffected.

## Collection art units

Collection art that is IPFS media loads through `/ipfs/asset/{unit}/{variant}` like
NFT images, using units the API resolves and stores in the collection body:

- `logoUnit` / `bannerUnit` on `CollectionRecord` (also inside `CollectionDesk.collection`):
  the unit of the newest ordinary NFT of the policy whose `image` is the logo / banner.
  "Newest" is `latestMintOrderSQL`, so derived art (the latest mint's image, always an
  NFT's while the policy has an imaged NFT) resolves to `latestMintUnit`. Matching is on
  the value and its literal prefix-swapped twin
  (`https://gateway.pinata.cloud/ipfs/X` and `ipfs://X`), so it is exact for rows in either
  stored form before the #252 backfill. The key is absent for `/media/` uploads, other
  HTTPS values, an empty value, or an IPFS value no NFT carries; clients then show stock
  art for IPFS values and keep a direct https or `/media/` path.
- `collectionLogoUnit` next to `collectionLogo` on activity rows (from the collection's
  `logoUnit`; the logo of collection-offer rows).
- `unit` on `GET /collections/{chain}/{policy}/mint-image` (same value as `latestMintUnit`).

Units are written, not computed on read: `RefreshLockedCollection` calls
`store.RefreshCollectionMediaUnits` in its transaction, and the signed settings save
calls it in the same transaction as the logo/banner UPDATE. `RefreshLockedCollectionMedia`
(history commits) writes the same units from the latest-mint row it chose, looking up
only artwork that row cannot answer. A body marker
`mediaUnitsFor` (not in the API schema) records the logo/banner pair last resolved.
Collections no refresh has touched are settled by `BackfillCollectionMediaUnits`, run by
the periodic `market-start` job: at most 50 collections per pass with an IPFS logo or
banner whose marker differs from the current pair, `FOR UPDATE SKIP LOCKED`. A collection
that matches no NFT gets the marker only, so the backlog drains and a settled pass is a
no-op. No operator command or owner-DSN run is needed. A collection whose `body` is not a
JSON object is skipped (it cannot take keys). Each pass that settles rows logs
`collection media unit pass settled=N`. Resolved and unresolved counts, read-only:

```sql
SELECT count(*) FILTER (WHERE body ? 'logoUnit' OR body ? 'bannerUnit') AS resolved,
       count(*) FILTER (WHERE NOT (body ? 'logoUnit' OR body ? 'bannerUnit')) AS unresolved,
       count(*) FILTER (WHERE body->>'mediaUnitsFor' IS DISTINCT FROM COALESCE(logo,'')||E'\n'||COALESCE(banner,'')) AS pending
FROM catalogue.collections
WHERE chain='cardano' AND jsonb_typeof(body)='object'
  AND (logo LIKE 'ipfs://%' OR logo LIKE 'https://gateway.pinata.cloud/ipfs/%'
    OR banner LIKE 'ipfs://%' OR banner LIKE 'https://gateway.pinata.cloud/ipfs/%');
```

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

Catalogued NFT images (home, collection, wallet and desk cards, activity rows and
the asset gallery) load from the API asset route, never from a provider URL:
`GET {API}/ipfs/asset/{unit}/{variant}`, built by `apiMediaUrl` in
`apps/web/src/lib/api-media.ts` from `NEXT_PUBLIC_API_URL`. Cards use
`thumb256` as `src` with `thumb256 256w, thumb512 512w` as `srcset` and the
layout's `sizes`; activity rows use `thumb256`; the asset detail view uses
`large`, and Open original links to `original`. Only those two keep a GIF
animated; cards, grids, logos, activity rows and banners show a still first frame (see
the variant table). The variants are used only for image media with a unit. On the asset
detail view, HTML, audio and video files with a unit load from the files route (see
below), including media that is also the catalogue's top-level image field (the
indexer derives `image` from `files[0]`, so it is `files/0`). Models and other files use the files route too. Owner `/media/{id}` uploads, `data:` URIs
and anything without a unit keep their existing paths. Collection art derived
from the latest mint is the one non-asset-view use of the variants (see below). Asset OG and Twitter
metadata point at the absolute `thumb512` URL. Elements never set `crossorigin`
(foreign-origin requests are rejected with 403).

A failed card image goes straight to stock art: no retry and no second path.
Detail Retry repeats the same `large` URL, then stock art returns. The storefront
never sees signed nftcdn URLs, and `next.config.ts` fails the build or dev server
(`apps/web/env-guard.mjs`) if any variable name matches `NFTCDN` or
`NEXT_PUBLIC_*(KEY|TOKEN|SECRET)`. Vercel preview deployments still load images:
the API admits plain `<img>` loads that carry no `Origin` header.

Audio/video use the files route `files/{k}` (k is the file's position in the
catalogue files list), native metadata preload and explicit retry after a terminal
error. A src absent from the catalogue files list has no reference: audio and
video show the poster and "Media unavailable", HTML shows the poster and a type
badge. An entry the indexer synthesized from the image field (not on-chain file
metadata) still has a reference (`files/0`) and the route returns 404 for it:
audio and video then show "Media unavailable" with retry, and HTML shows the
route's 404 inside the sandboxed frame (known limit: the client cannot tell the
cases apart);
there is no legacy `/ipfs/{CID}` fallback. Extra image files load from the same
route, and a model or unknown file's "Open file" link appears only with a reference.
Non-image thumbnails remain stock previews with a type badge. HTML uses a
sandboxed iframe (`sandbox="allow-scripts"`, `referrerPolicy="no-referrer"`) that
loads the files route's directory form (`files/{k}/`) so relative assets resolve; a
file with no reference shows the poster plus a type badge. Files and models expose a
single API file link.
HTML scripts/styles/fonts and relative IPFS assets can use the same bounded
endpoint. The sandbox permits scripts but never same-origin privileges. Proxy
responses enforce CSP and nosniff, strip cookies and provider headers, and keep
requests credential-free. Sandboxed HTML's opaque `Origin: null` is admitted
only for valid GET/HEAD IPFS media and the asset files route; it does not grant access to other API routes.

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

## Upstream breaker, hotlink guard and failure logs

Each upstream (Pinata for `/ipfs/{content}`, nftcdn for `/ipfs/asset`) has its
own in-process circuit breaker over a rolling 30 seconds (30 one-second buckets,
constant memory). It counts every call that reached the upstream and the subset
that signals a shared outage: upstream 429, 502 and 503 and connection-level
network errors, plus 403 for nftcdn only (there it means our key or signature is
broken for everything). Timeouts, 504, early body failures, Pinata 403, 404 and
client cancellations never count, so one dead CID or a burst of bogus CIDs cannot
black out the route. The breaker opens for 30 seconds only when the window holds
at least 20 counted failures AND they are at least 50% of all attempts; while
open, requests get `503` with `Cache-Control: no-store` without contacting the
upstream. Then it re-closes with a clean window (no half-open probe); a
still-failing upstream re-trips it after 20 more failures. `/ipfs` also passes a
valid `If-None-Match` upstream and answers an upstream 304 with `304`, the
validator and the immutable `Cache-Control`, no body. The asset route's whole
fetch is bounded at 20 seconds, below the 25 second request deadline, so a slow
nftcdn body is an upstream timeout and not a client cancel.

**Dead-CID limits (`/ipfs/{content}` only).** Of the 80 admitted requests, 16 may
stream from Pinata at once. Before a request takes one of those 16 slots it waits
for its root CID's fetch permit, held only until the upstream's first body chunk
(not while streaming): 1 concurrent upstream fetch per root CID, so a dead CID
occupies at most one slot whatever paths are requested. Waiting requests hold no
upstream slot and end with `502` if the client goes away. A CID/path whose fetch
times out (including a body that stalls after headers until the 15 s budget) or
gets an upstream `502` or `504` is then answered with an immediate `502` and
`Cache-Control: no-store`, without any upstream call, for 60 seconds. The cache
is keyed by a SHA-256 of CID and path (the filename query is excluded), holds at
most 4096 entries, drops expired entries first and then the oldest, and is
in-process (it resets on restart and is not shared between instances). Upstream
`404`, `429`, `403`, network errors and client cancellations are not cached, and
the breaker still counts only upstream-wide signals. Fresh random CIDs still each
need a fetch: that flood is bounded only by the 16 upstream slots and the per-IP
minute limit. A per-client concurrency cap needs trusted client identity (the
API keys on the socket peer, which behind the proxy may be shared), so it is a
follow-up.

Both media routes reject `Sec-Fetch-Site: cross-site` requests whose Referer
origin is not `https://aggro.pro` or accepted by the API's CORS origin allowlist
(local and Vercel preview origins) with `403 no-store`; an unparseable, relative
or empty Referer counts as not allowed. Exceptions: top-level navigations
(`Sec-Fetch-Mode: navigate` with `Sec-Fetch-Dest: document`, e.g. a shared link)
are allowed, while iframe embeds stay guarded; `/ipfs/{content}` allows a request
with no Referer header at all, because sandboxed IPFS HTML (opaque origin,
`no-referrer`) loads its relative assets that way, and also its `Origin: null`
reads, as does the asset files route; the `/ipfs/asset` image variants stay strict.
On the non-strict routes a Referer whose host is the API's own host also passes (a
files document with `Referrer-Policy: strict-origin` sends the API origin to its
own assets); the strict image variants do not take that exception. Because the
files route is not strict, an image listed in a token's `files[]` can be fetched
through it without the strict guard. Requests without `Sec-Fetch-Site` (crawlers,
curl, OG fetchers) and `same-origin`, `same-site` and `none` are unaffected. The
guard stops only naive hotlinks: a third party can strip the Referer (for
example with `Referrer-Policy: no-referrer`) and load `/ipfs` content anyway.
It is not access control.

Each upstream failure logs one line, `media upstream failure`, with
`upstream=ipfs|asset`, `class=429|403|5xx|timeout|network|body|other|cancel`,
the breaker `state=closed|open`, the fixed `kind` string and the integer upstream
`status`. `class=cancel` marks a request whose client went away; it is logged
and never counted. Breaker transitions log `media upstream breaker opened` and
`media upstream breaker closed`. Logs never contain URLs, CIDs, units, queries,
`tk`, headers, keys or error text.

## NFT images through nftcdn: `/ipfs/asset`

`GET|HEAD /ipfs/asset/{unit}/{variant}` serves a catalogued NFT's image from
[nftcdn.io](https://nftcdn.io/doc) without touching IPFS gateways. The browser
loads images only from the API; the API fetches from nftcdn server-side. The
literal `asset` segment takes precedence over the `/ipfs/{content...}` wildcard.

| Variant | Upstream |
| --- | --- |
| `thumb256`, `thumb512`, `large`, `still` | `/image?size=256`, `512`, `1024`, `1024` |
| `original` | `/image` |

`/image?size=N` is always a still first frame (WebP), so `thumb256`, `thumb512` and
`still` never animate. `still` is the 1024 px variant for banners and other hero art
on listing pages. GIF assets (a `files[].mime` of `image/gif`, or an image path ending
`.gif`) serve `large` from `/preview?size=1024`, which stays animated, so the asset
page's main media animates; `original` stays on `/image` and is the full animation.
Before #316 every sized GIF variant came from `/preview`: an animated ORE `thumb512` was
3.9 MB, `thumb256` 1.3 MB and `large` 15 MB. Any other variant is 404. `unit` must be a valid Cardano unit; CIP-68
reference tokens (`000643b0`) are 404 because nftcdn serves the user token.

**Gate.** The unit must exist in `catalogue.assets` (`chain='cardano'`) with a
nonempty `image`. The verdict, positive or negative, is cached in-process
(50,000 entries, 10 minutes) because the API pool holds two connections. Unknown
units are 404 without any upstream request, so the route cannot proxy arbitrary
assets. Cold lookups are coalesced per unit, run one at a time, and time out
after 2 seconds; a timeout or database error is a 503 `no-store` and is never cached.

**Signing.** nftcdn URLs are `https://{CIP-14 fingerprint}.{host}/{path}?{params}tk={token}`,
where the token is the base64url (unpadded) HMAC-SHA256 over the full URL with
an empty `tk`, parameters in final order. The host and key follow `NETWORK`:
mainnet uses `aggro.nftcdn.io` with `NFTCDN_KEY`; preprod uses `preprod.nftcdn.io`
with nftcdn's published public sample key; preview uses `preview.nftcdn.io`
unsigned. Mainnet without `NFTCDN_KEY` answers 503 `no-store`. The signed URL,
the key and the upstream host never appear in a response body, header, log or
error; transport errors are replaced by a constant error before use.

**Proxy rules.** The stream machinery is shared with `/ipfs/{content}`: per-IP
admission of 600 requests/minute, 80 admitted and 16 concurrent upstream
transfers (a separate pool from IPFS), single byte ranges, a 64 MiB cap, bounded
streaming with truncation abort, and a MIME allowlist (here `image/*` only).
The upstream request has an 8 second header timeout inside a 20 second whole-fetch
budget, forwards only a validated `Range` and `If-None-Match`, sends no client
cookie, Referer, Origin or User-Agent, and never follows redirects. A 304 passes
through with its ETag. Only `Content-Type`, `Content-Length`, `Content-Range`,
`Accept-Ranges` and a valid `ETag` survive from nftcdn; the API sets its own
script-free CSP (`sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'`,
so even an SVG cannot run script), `nosniff` and `Referrer-Policy: no-referrer`.

**Status and caching.** nftcdn 404 becomes 404; any other upstream failure,
timeout or invalid response becomes a generic 502; both are `no-store`. Success
carries `Cache-Control` and `CDN-Cache-Control: public, max-age=86400`; this is
the only route that sets `CDN-Cache-Control`, and existing caching headers on
JSON, `/ipfs/{content}` and `/media/{id}` are unchanged. The 25 second request
deadline covers streaming, so a large `original` sent to a slow client can be
aborted mid-transfer. That is accepted: `original` is used only for "Open original".

**CORS.** Responses on this prefix carry a constant
`Access-Control-Allow-Origin: https://aggro.pro` and no `Vary: Origin`, so the
edge stores one copy per URL. A request with any other `Origin` is 403. The rule
keys on the decoded path, so `/ipfs/%61sset/...` is treated identically.

## Collection art from the latest mint

A collection with no owner-set art shows its latest mint. The API exposes that
mint's unit as optional `latestMintUnit` on `CollectionRecord` and `CollectionDesk`
(the newest NFT with an image, never a CIP-68 `000643b0` reference token; absent
when there is none). When it is a valid asset unit and the collection is not
owner-locked, the storefront loads the logo from `thumb512` and the banner from
`still` through `/ipfs/asset` (`collectionArt` in `apps/web/src/lib/collection-art.ts`),
and collection OG/Twitter metadata uses the absolute `thumb512` URL. Owner uploads
(`/media/{id}`, or `mediaOwnerSet`) never use the latest-mint unit. Without it, a
stored IPFS logo or banner with a valid in-policy `logoUnit` / `bannerUnit` (see
[collection art units](#collection-art-units)) loads from that unit's `thumb512` /
`still`, owner-locked art included, because a raw CID can be an unresized original or
hang until the gateway's upstream timeout. Any other value keeps its stored image URL
path. A failed image shows the stock
`/art/logo.svg` or `/art/banner.svg`, with no Pinata fallback; if the unit's asset was
burned, a copy of the collection body that lags (home rollups, caches) can show stock
art until it refreshes.

The unit comes from the same row as the stored logo, banner and `latestMintImage`
(`latestMintCTE` in `store/catalog.go`): the newest imaged ordinary NFT (`created_at_slot`,
then `fetched_at`, then `asset_name`, all descending, never a `000643b0` token). A fungible
(333), RFT (444) or quantity above 1 asset is never chosen over an imaged NFT, however
new, so art and unit always name one NFT and no unit that nftcdn may not serve is sent
(#282). Only a policy with no imaged NFT takes its art from the newest imaged asset of any
kind; that row emits no unit, and the collection keeps its stored image URL.
`GET /collections/{chain}/{policy}/mint-image` reads the same row, so its `image` is the
`unit`'s own image. The storefront also ignores a unit that is outside the collection's policy, or whose latest-mint image is `data:`,
relative or not an image, so on-chain SVG collections keep their inline art.

The field is written into the stored collection body by `RefreshLockedCollection`
together with `latestMintImage`, and the desk endpoints also set it from a live lookup,
so a desk response carries it as soon as the API is deployed. Other collection reads
(home, top collections, lists, cards) return the stored body, so an existing collection
gets `latestMintUnit` only when it is next recomputed, until then its art keeps using the
stock art. A recompute happens when its catalogue window or asset
metadata refresh completes (`indexer/catalog.go`, `history_catalog.go`), when the
history pipeline processes one of its mints or burns, or when a metadata repair touches
one of its assets; an owner-signed resync forces a full catalogue pass. A refresh that
finds no imaged mint removes a stale unit.

Collections last derived before the newest-NFT rule (#282) can still store a token's image
with no unit. `BackfillCollectionArt`, run by the same periodic `market-start` job after the
media-unit pass, re-derives at most 100 per pass: collections with art derived from assets (no
`mediaOwnerSet`, no `/media/` logo or banner), an imaged `latestMintImage`, no `latestMintUnit`,
not both `logoUnit` and `bannerUnit`, and no `mediaArtRule` marker. A row with both units is
served by unit, and one rule 1 derived from an NFT is the same row under rule 2, so neither is
selected; most collections predate the `latestMintUnit` key and would otherwise queue ahead of
the few hundred that need re-deriving. (A rule 1 row whose token art shares its image with an
older NFT already has that NFT's units and keeps them; the collection page shows the newest
NFT through `latestMintUnit`.) A policy whose refresh fails is skipped and retried on the next
pass; the others in the batch still settle. Each collection
has its own short transaction (`FOR UPDATE SKIP LOCKED`, then `RefreshLockedCollectionMedia`
with completeness flags untouched), so a writer holding the row is skipped until the next pass.
The pass marks each row with body `mediaArtRule` (not in the API schema), so a policy with no
imaged NFT is visited once and the backlog drains. No operator command or owner-DSN run is
needed, and the pass can be removed once the pending count is 0. Each pass that settles rows
logs `collection art pass settled=N`. Pending count, read-only:

```sql
SELECT count(*) AS pending
FROM catalogue.collections
WHERE chain='cardano' AND jsonb_typeof(body)='object'
  AND NOT COALESCE(media_owner_set,false)
  AND COALESCE(logo,'') NOT LIKE '%/media/%' AND COALESCE(banner,'') NOT LIKE '%/media/%'
  AND NOT (body ? 'latestMintUnit' OR (body ? 'logoUnit' AND body ? 'bannerUnit'))
  AND COALESCE(body->>'latestMintImage',' ')<>''
  AND body->>'mediaArtRule' IS DISTINCT FROM '2';
```

## NFT files through nftcdn: `/ipfs/asset/{unit}/files/{k}`

`GET|HEAD /ipfs/asset/{unit}/files/{k}` and `/ipfs/asset/{unit}/files/{k}/{path...}`
serve HTML documents (with their relative sub-resources), audio and video of a
catalogued NFT from nftcdn's `/files/{i}/{path}` endpoint, signed server-side
like the images. Signed URLs and the key never reach a response, header or log.
A bare `/files/{k}` is the file itself (audio, video); `/files/{k}/` is the HTML
directory form, whose relative links resolve under the same prefix (nftcdn documents
the trailing slash as required for relative links in an IPFS directory). The
storefront uses the bare form for `<audio>`/`<video>` and the directory form for the
sandboxed HTML iframe (`sandbox="allow-scripts"`, `referrerPolicy="no-referrer"`).
An iframe reports no load error, so a failed HTML document shows nftcdn's or the
API's error text inside the frame; there is no legacy fallback for HTML.

**Index mapping.** `{k}` is a position in the catalogue's `files` list; nftcdn's
`{i}` is a position in the on-chain metadata `files` array. They differ, because
the indexer prepends the image to `files` when there is one and drops duplicate
sources. The files gate lookup therefore reads `body.files` (the catalogue list)
and `body.metadata.files` (the raw array), normalizes each raw entry with the
indexer's own `MediaURL` rule (`indexer.MetadataFileSources`) and maps each
`files[k].src` to the first raw entry with the same comparison key (see Stored form).
Catalogue rows in either stored form (gateway URL or `ipfs://`) therefore map. A `files[k]`
with no match (for example an image taken from the top-level `image` field that is
not also in `files`) has no nftcdn index and is a 404, as is an unknown `k`, a
unit with no catalogue row, a CIP-68 reference token, or an `{i}` nftcdn does not
have. Entries whose source is not an HTTP(S), IPFS or Arweave URL (for example
`data:` URIs) are not in the catalogue list, so they have no reference and show the
poster or stock art.
The mapping (up to 256 entries) is cached with its own 50,000 entry, 10 minute LRU
and shares the image gate's per-unit coalescing and one-at-a-time database lookups.

**Validation.** `{k}` is 1 to 3 decimal digits without leading zeros, at most 255.
The remaining path is at most 1,024 characters of URL-safe characters, with
non-empty segments (one trailing slash is allowed), no segment that decodes to `.`
or `..`, and no encoded `/`, `\` or control character. Any encoded percent (`%25`)
is refused, so no second decoder can see a different path. Anything else is a 404 with no upstream request. The client query
string is ignored and never forwarded; the whole sub-path is part of the signed
string.

**Headers.** The proxy rules (single ranges, 64 MiB cap, streaming) are the image
route's, but images and files have separate admission pools (each 80 admitted, 16
concurrent upstream transfers) and separate circuit breakers. A video or audio
stream holds its slot for the whole transfer, and sub-paths are client-chosen, so
file load and failures can never starve or stop image delivery. Files failures log
`upstream=asset route=files`, and a 403 is not counted there. MIME types follow `/ipfs` (images, audio, video, models, fonts,
`text/html`, `text/plain`, CSS, JavaScript, JSON, wasm, PDF, octet-stream);
others are a 502. nftcdn's own CSP, CORS, cache and cookie headers are never
forwarded. Every response carries the `/ipfs` sandbox CSP (`sandbox allow-scripts;
default-src 'none'; script-src/style-src/img-src/media-src/font-src/connect-src
https: ...`), so a document is opaque-origin and its relative assets load from
this API. `text/html` responses add `Referrer-Policy: strict-origin` (other files
stay `no-referrer`). Success carries `Cache-Control` and `CDN-Cache-Control:
public, max-age=86400`; errors are `no-store`. Files responses carry a constant
`Access-Control-Allow-Origin: null` with no `Vary: Origin`; accepted request
origins are none, `null` and `https://aggro.pro`, everything else is 403. The image
variants keep `Access-Control-Allow-Origin: https://aggro.pro` and still reject
`Origin: null`. The `/ipfs/%61sset/...` form gets the same treatment.

**Hotlink guard.** The files route uses the non-strict guard: a sandboxed
document has an opaque origin, so its relative loads are cross-site with neither
Referer nor Origin and must pass; a present third-party Referer is still a 403.

**Range.** A single `Range` is forwarded and 206 with `Content-Range` is passed
through for audio and video seeking (a 64 MiB total cap still applies, so larger
files do not play). On preprod nftcdn's `/files` answers 206 for byte ranges and
`Accept-Ranges: bytes` on 200 and HEAD; its 206 omits `Accept-Ranges` and so does
ours.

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
trading state, indexers and database.

**Storefront banner rollout order (#316).** The `still` variant is new. Deploy the API
before the storefront that asks for it: an older API answers `still` with 404 and the
banner shows stock art. A newer API with an older storefront only makes thumbnails and
logos static; the banner stays animated until the storefront deploys. Browsers and the
edge can hold the previous animated `thumb*` responses for up to a day.

**Storefront image rollout order (`/ipfs/asset`).** The storefront has no switch
back to the old image path. Before promoting a storefront build that loads NFT
images from `/ipfs/asset`, deploy the API image that contains the route, set
`NFTCDN_KEY` on the API service only, and verify in production that
`GET {API}/ipfs/asset/{catalogued unit}/thumb256` returns 200 `image/webp`.
If the route answers 503 (key missing, gate lookup failing), every catalogued
card, activity row and detail hero shows stock art until the API is fixed.
Shells that export `NFTCDN_KEY` for `scripts/benchmark-nftcdn.mjs` will also
trip the storefront env guard, so unset it before running web builds.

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
history and measurements in GitHub Issues.

`node scripts/benchmark-media.mjs /path/to/samples.json > /tmp/media.csv` can measure
sequential direct downloads with discarded bytes. Samples contain an `id` and an
`original` HTTPS URL. Use returned cache evidence; a fast error is not a successful
image, and an immediate repeat does not by itself prove a cache hit. Record work
history and real measurements in GitHub Issues.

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
Keep samples and results outside the repository and record findings in GitHub Issues.
