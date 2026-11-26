# NFT catalogue reads

NFT discovery uses the indexed outstanding supply of an asset, not the amount
held by one wallet, UTxO or listing. A current NFT has quantity exactly `1`.
Quantity greater than `1` is a coin; unknown quantity does not prove an NFT.
CIP-68 reference tokens (label 100), fungible tokens (333), and rich fungible
tokens (444) are excluded even when their current quantity is one. User NFTs
(222) remain eligible.

The collection list, collection batch, search, collection desks, listing feeds,
and ordinary asset/favourites resolution apply that boundary. A listing-only
legacy NFT can be shown from its quantity-one evidence only when no catalogue
row is available. A known catalogue row, including unknown supply, takes
precedence over the amount in a listing.

Historical sales/activity retain unknown or burned-supply history while removing
known coins from ordinary NFT cards. Raw multiasset orders, requested tokens,
collection bids and order-scoped economic events remain readable, with original
members, payment assets and amounts. A raw order containing a coin never makes
that coin an NFT. Wallet recovery and the internal asset ledger are not filtered
as discovery lists. See [activity and feed contracts](activity-api.md).

## Collection desk pages

`GET /collections/{chain}/{policy}/desk` lists a collection's NFTs in keyset
pages (#267). An asset page carries `nextAssetCursor` exactly when
`hasMoreAssets` is true. Pass it back as `cursor`, with `view=assets` and the
same `sort`, `dir`, `q`, `venue` and `traits`, for the next page. A malformed
cursor, one from another policy, sort, direction or filter set, one without
`view=assets` and one combined with `offset` are rejected with 400. A cursor
holds a position only and grants no access.

- **Price sort** lists listed rows first, by price in `dir`, then by display
  name, asset name and listing id. Rows that are not listed follow: unlisted NFTs
  count as priced 0, and a listing that fails the listed rule keeps its price.
- **Name sort** orders by the lower-cased display name, then the asset name and
  id, all ascending or all descending. A missing or empty name sorts as the hex
  asset name, as an unlisted NFT displays it,
  and names compare on their first 256 characters.

A page reads the collection's listing-backed rows (cost grows with its
listings) and, through the `assets_desk_name` index, only as many unlisted NFTs
as the page needs, so a deep page costs what the first does. Pages are not a
snapshot: an NFT listed or delisted between two pages can appear twice (as the
unlisted NFT and as the listing) or be skipped.

Every page is planned for its own collection (no cached generic plan), and an
unlisted NFT is checked against listings by its unit. Search (on the whole
name) and trait filters are checked while the index is read in order, so a
filter that matches few NFTs of a huge collection reads more of it before a page
fills. Traits have no index of their own. `offset` (at most 10,000) remains for
offers and for storefront builds from before cursors. An offset page reads
offset + limit rows of each kind.

Without the index, before `install-assets-desk-name-index-v1` has run (see
[operator maintenance](operator-maintenance.md#collection-desk-keyset-index-267)),
pages are the same, but each one sorts the whole collection. The API then logs a
warning at startup and still starts.

## Collection trait facets

The collection desk's `view=all` response lists the trait filters of the whole
collection, independent of the query and page. It reads them from
`collection_trait_facets`, which every whole-collection refresh rewrites
atomically; it does not aggregate them per request. Refreshes that run under
the global history lock (metadata repair and a policy window's final batch)
enqueue the collection-refresh job for them instead. A value comes from the
asset's `traits`. A plain listing's `traits` count only when the asset has none,
or when a quantity-one listing has no catalogue row. `Collection`, `Name` and
`Policy` are excluded, as are empty values. Non-string values keep their JSON
text form.

Facets therefore lag asset changes by the collection-refresh delay. A market
write alone does not refresh them, so a value that came only from a listing
changes at the policy's next refresh. For example, a burned asset's value stays
after the spend of the listing that carried it. In a quiet policy that next
refresh can be days away or never come.

A set over 250,000 pairs, 4,096 trait names or 16 MiB (trait and value of each
pair, as encoded in JSON) is computed as empty. All of its filters then
disappear, low-cardinality ones included, and the response looks like that of a
collection without traits. A 164k-asset collection with one short unique value
per asset is inside the bounds. With two such values per asset it is over them.
The bounds exist so that one response cannot exhaust the API's memory.

A collection whose set was never computed (before the backfill, or before a new
policy's first refresh) is aggregated per request while its assets and listings
together number at most 25,000. Above that the response has an empty `facets`
array until the set is computed, because aggregating it would exhaust the desk's
five-second bound.

## Automatic collection names

Owner-selected titles take precedence. Otherwise, the indexer first uses its
existing exact shared asset-name stem, including edition-number removal. If
those stems disagree, it tries a meaningful whole-word prefix shared by every
nonempty observed live asset name. For example, `Berry Alba`, `Berry Amethyst`
and `Berry Aquamarine` infer `Berry`.

The fallback is case-sensitive and conservative: partial-word matches, generic
names such as `NFT`, very short prefixes and inconsistent separators do not
produce a title. A single letter or a label word such as `No` left directly
before the numbers (`Karavahana p2`, `SparKs No1`) and an unmatched opening
quote are not kept. Conflicting names fall back to `Policy <prefix>`. Empty names
and reference tokens do not determine the name. Mint/burn/metadata refreshes
recalculate the result under the collection lock; owner overrides survive.

## Metadata and owners

CIP-25 identity matching and CIP-68 datum projection use the shared
[history metadata rules](ogmios-history.md). Completeness is distinct from a
displayable name or image; local fixtures do not establish production coverage.

The owner endpoint needs a current, verified provider read. Historical supply
and a listing's seller are not current-owner proof. The Render broker can serve
these reads in its explicit [request-only mode](render-runtime.md), separately
from continuous ingestion. Standby returns unavailable. A valid enterprise or
Byron owner can have no stake credential; an unsupported script owner remains
unknown rather than borrowing a seller's or royalty recipient's stake key.

## Protocol overview

`GET /protocol` is an anonymous, cached public read of protocol facts grouped
by blockchain, for the storefront protocol page. It returns `generatedAt`
(RFC 3339) and `chains[]`; `chain` is a `ChainId` (only `cardano` today) with
its `network`, a `tip` and one `venues[]` row for every value of the `Venue`
enum. Slots and lovelace amounts are decimal strings; counts are integers.
Unknown is always `null`, never `0`.

- **tip.** `observedSlot`/`observedAt` are the node head the native chain source
  published and the broker rollup validated (a live chain-source lease, known
  schema, in-range slot, well-formed hash, no future observation, process
  heartbeat at most 45 s old); `observedAt` is when the source worker observed
  it. `stableTargetSlot` is `max(0, observedSlot - stabilitySlots)` (2160, the
  indexer stability depth), `coveredSlot` is the history cursor's covered prefix
  and `distanceSlots` is `max(0, stableTargetSlot - coveredSlot)`. `status` is
  derived on every request from the stored observation: `ok` when it is at most
  two minutes old; `stale` when older (last-seen slot and time are kept, the
  stable target and distance are withheld, so a stalled node never reports
  lag); or `unavailable` when no valid observation is stored or it lies in the
  future (observed, stable and distance are null). `coveredSlot` is null only
  when the cursor is absent. `history` is a bounded sparkline series of
  `{at, observedSlot, coveredSlot, stableTargetSlot, distanceSlots}` samples,
  oldest first, at most 288 entries covering the last 24 hours; the rollup
  records one at most every 5 minutes. Slots are decimal strings or `null`
  (`stableTargetSlot` and `distanceSlots` derive per sample by the same rules
  as the live fields; a sample whose head was older than two minutes has a
  null `observedSlot`, so a stalled node never shows lag in the series), and it is
  `[]` when none was recorded yet. It never carries the block hash.
- **venues.** `status` derives from the reviewed
  [market-profile registry](third-party-venues.md): `disabled` when the venue
  has no profile with an enabled action on the configured network (Tokhun and
  Crashr today). Any other venue, and Aggro, is `pending` unless `/config`
  reports `tradingAvailable` (also when that cannot be read), and `active` once
  it does: while trading is unavailable every submission is rejected, so no
  venue can be traded through Aggro ([market activation](market-activation.md)).
  `actions` and `profiles` describe registry capability, not live availability.
  Aggro has no registry profile, so its `profiles` and `actions` are empty.
  `actions` is the union of enabled actions over the venue's
  profiles; `profiles` lists each registry profile (`id`, `role`, `paymentHash`,
  its own `actions`). Fee, treasury, configuration and mint roles are listed but
  never carry actions.
- **liquidity.** `listingCount` counts current `catalogue.listings` rows by
  `body.venue`, the same population as `/home` `listingCount` (which counts all
  rows; per venue the counts sum to it, less rows with no venue). `sales` has
  `1d`, `7d` and `30d` windows over `catalogue.sales.sold_at_ms` with an exact
  `count` and `volumeLovelace`. Volume uses the same definition and window
  bounds as the home rollup's `volume24hLovelace`: the sum of
  `catalogue.sales.price_lovelace` per sale row (an order-scoped sale carries one
  price for the whole order and is not repeated per member). Rows with no venue
  are not attributed. `liquidity` is `null` for every venue when no aggregate has
  ever been computed, or when the last good one is older than thirty minutes.

Only chain data and registry facts are exposed: never process, lease, queue,
provider-admission or raw error detail, and never the block hash. The request
path performs no table scan: the handler reads one
`operations.home_rollups` row, scope `protocol:cardano`, that the broker keeps
current (see [indexing pipelines](indexer-pipelines.md#protocol-rollup)), plus
the same `tradingAvailable` value `/config` returns. With a live market and an
installed release that value may consult the chain provider
(verify/lookup/resolve); the whole computation runs under a 3 s deadline, and
if availability cannot be determined in time executable venues fail safe to
`pending`. If the row read fails the
endpoint returns the normal uncached API error; a missing or unreadable row
yields `unavailable` and null liquidity with the venue list intact. Freshness is
the broker's 15 s tip cadence plus the 5 s cache lifetime; liquidity is
recomputed every 10 min (the listings-by-venue count has no venue index; adding
one is a tracked follow-up) and is at most about 10 min old plus the cache
lifetime. Waiters of a computation that ignores its deadline give up after 3.5 s
with the normal unavailable error and the next request recomputes. No new index, table or grant is used.
