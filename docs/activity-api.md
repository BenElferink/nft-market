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

The canonical schema is `backend/openapi.json`; run `pnpm api:generate` after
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
[GKE operations](gke.md).

Backend integration tests require `TEST_DATABASE_URL` targeting the isolated,
loopback-only `aggro_go_ci` database. The existing integration harness resets that
test database; never point it at another database. Browser scenarios use the
public API fixture with history exceeding 200 events, all event types, failure
injection, and responsive/theme checks. Fixture evidence does not establish
production deployment or chain completeness.
