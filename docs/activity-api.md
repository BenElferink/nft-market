# Public market activity

The homepage reads `GET /activity/page` through the generated `activityPage`
client. Existing `GET /activity?policy=…&unit=…` consumers, including the activity
drawer and asset/collection histories, retain their array response.

## Paginated reads

`GET /activity/page` accepts these optional query parameters:

| Parameter | Behavior |
| --- | --- |
| `chain` | `cardano` or `midnight`; omitted means the currently supported Cardano feed. Midnight returns an empty page until supported. |
| `venue` | A supported venue ID from OpenAPI. `jpg-v2` and `jpg-v3` select the same JPG Store group. |
| `limit` | Integer from 1 to 100, default 36. |
| `cursor` | The opaque `nextCursor` returned for the same chain/venue scope. |

The response is `{ "items": [...], "nextCursor": "…" }`; exhaustion returns
`nextCursor: null`, and an empty page contains `items: []`. Malformed or
scope-incompatible cursors, invalid filters, duplicate query values, and invalid
limits return HTTP 400. Treat cursors as opaque positions, not authorization or
signed snapshots. Changing filters starts a fresh read without a cursor.

Events sort by timestamp descending and ID ascending. Keyset continuation avoids
offset shifts when newer events arrive. Already loaded history remains stable
until the page is reloaded or filters change; there is no automatic prepend.
Chain reorganizations or historical reindexing can still change the underlying
history, so this endpoint does not promise an immutable snapshot.

Listing events hidden by `suppressListingIds`, and sales represented by accepted
offers with the same transaction and unit, are excluded against the whole chain
before filtering and pagination. Suppression relationships may cross page and
venue boundaries; hidden events do not consume the requested page size.

Each page query runs in a read-only transaction with PostgreSQL JIT disabled
locally. This avoids compiler startup costs for the correlated suppression
checks; the setting ends with the transaction and does not change the pooled
connection's defaults. Cursor queries include an explicit timestamp bound so
the ordered index can seek into older history with a generic prepared plan.

## Card fields

The canonical schema is `backend/openapi.json`; run `bun run api:generate` after
changing it. Events retain their raw kinds (`list`, `unlist`, `update-price`,
`sale`, `bid`, `accept`, `reject`, `cancel`) and identity, chain, venue, timestamp,
artwork, and route fields. Structured optional fields include `title`,
`collectionTitle`, `offerKind` (`asset` or `collection`), `amountLovelace`, and
`previousAmountLovelace`. Amounts are integer strings; absence does not mean zero.

Collection offers use the collection title/logo and link to the collection,
including accepted offers with a delivered asset. Asset names/artwork can be
enriched from current metadata; event amounts and times remain historical.
Missing artwork falls back to the storefront's local art. A recorded listing
does not establish current availability.

## Release and verification

When deployment is authorized, run the existing migration Job to install the
additive concurrent activity indexes, then deploy and verify the backend API
before promoting the storefront. The index files support deterministic ordering,
listing suppression, and accepted-offer lookups. They do not change stored event
data. The migration runner retries invalid concurrent indexes as described in
[Render operations](render-runtime.md).

Backend integration tests require `TEST_DATABASE_URL` targeting the isolated,
loopback-only `aggro_go_ci` database. The existing integration harness resets that
test database; never point it at another database. Browser scenarios use the
public API fixture with history exceeding 200 events, all event types, failure
injection, and responsive/theme checks. Fixture evidence does not establish
production deployment or chain completeness.

## Listing and sales feeds

`GET /listings/page` and `GET /sales/page` return
`{items, nextCursor, hasMore, asOf}`. The generated clients are `listingsPage` and
`salesPage`; existing array endpoints retain their contracts. Sales are ordered
by sale time, independently of the homepage's highest-price-per-unit rankings.

Both accept `chain`, `venue`, `limit` (default 36, range 1–100), `cursor`, `q`,
`from`, `to`, and `asOf`. Times are inclusive epoch milliseconds within JavaScript's
safe integer range; `from` defaults to zero, `asOf` to the first request's current
time, and `to` to `asOf`. Required ordering is timestamp descending, ID ascending.
Time zero represents an undated listing: all-time includes it; a positive `from`
excludes it. `q` is a case-insensitive literal substring over asset name,
collection title, unit, policy and record ID; whitespace is trimmed/collapsed.
JPG v2/v3 share one venue scope, and Midnight currently returns an empty page.

Continue with the same normalized search, chain, venue and time bounds. Preserve
`asOf` from the first page, or omit it on continuation to use the cursor's value.
Changing any scope field requires clearing the cursor. Cursors are opaque,
strictly validated positions; malformed, duplicate or incompatible inputs return
400. `hasMore` is exactly `nextCursor !== null`. There is no expensive total
count: the UI reports loaded items and whether another page exists.

Feed reads share the public search budget of two concurrent requests per API
replica and have a two-second database/pool-wait deadline. Invalid filters return
400 before admission; a busy budget returns 429 and an interrupted read returns
503. Sparse filters cannot retain the entire API database pool. Retry preserves
the same cursor and time window.

Listing eligibility and metadata enrichment match the existing listing feed:
quantity one, excluding reference/fungible CIP-68 labels, with current available
metadata over the retained listing. The paginated listings feed selects positive
integral asks and supported native/basket asks with a nonempty seller before
pagination, excluding recovery-only and auction/non-ask records that its row UI
cannot display. Seller and price come from authoritative columns; missing
metadata does not hide an eligible ask. Venue filters also constrain source
listing IDs before card projection, since projections preserve the source venue.
The final card filter, eligibility and ordering still apply before the page limit;
JPG aliases and nonrepresentative member search retain their existing scope.

Sales and activity discovery exclude ordinary rows when indexed supply exceeds
one, or when an original asset quantity exceeds one and indexed supply is absent.
CIP-68 reference/fungible labels are excluded as standalone NFT events. Unknown
and burned supply retain historical events. Raw market orders, order-scoped
member events and collection bids preserve their original quantities and economic
values. These checks apply before pagination. Listing discovery is stricter:
known catalogue supply takes precedence, and raw orders require a known singleton
member rather than inferring supply from a quantity-one ask.

Prices remain integer strings, and display dates come from the same authoritative
timestamp columns used for ordering (undated listings omit their date). The
timestamp ceiling prevents newer current rows from shifting a session; historical backfill, removals, reorganizations or
metadata changes can still alter the indexed result set. This is not an immutable
historical snapshot.

The additive concurrent `listings_page_order` and `sales_page_order` indexes must
be installed with the existing migration runner before an authorized API rollout;
then deploy the API before the storefront that uses the new routes. No schema
reset or production migration is part of local implementation verification.
