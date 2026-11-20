# Private chain broker

Render API and authorizer processes use `provider.Client.Remote` with the typed
`broker.Client` adapter. Only the broker holds upstream endpoint credentials and
SQL admission ownership. Startup must reject provider credentials in public API
or authorizer configuration and configure the broker client before serving traffic.
The broker is an inbound private service, not a background worker.

Render foundation qualification uses explicit `BROKER_MODE=standby`. It retains
the restricted SQL connection and exact-role mTLS while provider operations and
readiness return HTTP 503. Authenticated `GET /health/live` reports standby;
no provider clients, archive clients, indexers or job loops start in that mode.
Only the broker accepts this setting, and standby requires trading paused.
Default `active` mode keeps the full native provider qualification requirements.
See [release staging](render-runtime.md) before changing modes.

`broker.NewClient(origin, serviceauth.Credentials)` accepts an exact HTTPS origin
with no path, user information, query or fragment. It verifies both the hostname
and the broker URI SAN using the dedicated service CA. It disables ambient HTTP
proxies and redirects. There is no generic RPC or URL method on this client.
`broker.Server{Provider: localProvider, Activation: cfg.Activation,
Network: cfg.Public.Network}.Handler()` separately authorizes the verified peer.
The listener must use `serviceauth.Credentials.ServerTLS()`.

## Capabilities and limits

The API and authorizer may call named protocol/tip/clock queries, network proof,
ledger references/addresses, address or asset holdings, datum/script lookup,
transaction matches, canonical-point checks, holder snapshots, expiry recovery
and evaluation. Only the authorizer may submit. Submission also requires the
broker's independently loaded activation control; the provider facade and local
provider keep their own control. Evaluation and passive queries work while
activation is off. This transport never signs a hash or transaction.

Only the API may call `owner-snapshot` with one asset unit. Kupo supplies at most
four distinct candidate outrefs from its exact-unit unspent lookup; its address,
quantity and datum are not ownership evidence. One admitted Ogmios session proves
the configured network magic, acquires a tip no more than 900 seconds old or
30 seconds in the future, and resolves exactly those references at that point.
The returned ledger outputs must all still exist and hold the requested unit.
Missing/spent candidates, overflow, invalid network or ledger evidence fail closed.
An empty hint set remains an unknown owner, not proof of absence. There is no
venue-history scan, generic Kupo verification-cache warmup, signing operation or
ingestion activation in this path. Ownership ignores unrelated wallet datum and reference scripts; bounded opaque
script datum bytes go only to the recognized-venue decoder. Fee-holder snapshot
validation remains strict and unchanged.

Every operation is a POST under `/v1/` with its fixed JSON schema. Unknown fields,
trailing JSON and arbitrary RPC/URL operations are rejected. Requests are bounded
at 128,000 bytes; CBOR strings at 32,768 characters; references/addresses at 200;
holder references at four; responses at 8,000,000 bytes. Address queries validate
the configured Cardano network. The server admits at most 16 concurrent operations
with a 40-second context deadline. Client calls have a 45-second transport timeout
and preserve an earlier caller cancellation/deadline. Submission has no automatic
retry; a lost response remains ambiguous to the transaction lifecycle.

API priority may only be public, batch or transaction; authorizer priority is
always transaction. Public upstream work allowance is reserved atomically from
the original request, transferred to the broker, and refunded only for the unused
allowance returned by the authenticated broker. Concurrent operations on the same
request wait with cancellation while another operation holds its allowance. Transport
failure consumes the reservation rather than inventing unused capacity. Global
provider rate/concurrency and SQL admission remain broker-owned.

Typed admission failures, retry delays, lease loss, unavailable dependencies,
HTTP status classes and known evidence errors survive transport. Arbitrary
upstream error text is not returned. JSON numbers use `UseNumber`; large economic
values remain strings, and nil versus empty arrays are not normalized. CBOR
strings are forwarded without reconstruction. Expiry recovery uses the parsed
ledger's retained original envelope; it never resubmits that envelope.

Generic `provider.Client.Request`, `RPC` and `Connect` are unavailable on the
remote facade. The only local request exceptions are the two exact existing
CoinGecko/Coinbase ADA fiat-price GET URLs with no key/body and at most 10,000
response bytes. These are not broker operations. `Matches` on the remote facade
accepts only a transaction hash lookup with no query parameters; indexing stays
local to the broker. Canonical history checks use `CanonicalPoint`, which keeps a
proven noncanonical result distinct from unavailable provider evidence.
