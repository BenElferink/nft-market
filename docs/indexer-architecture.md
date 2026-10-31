# Blink ingestion and Aggro projections

Aggro uses Blink Labs software for chain ingestion, ledger decoding and Plutus
data handling, with an Aggro-owned projection architecture informed by Maestro.
The rebuilt Render broker requires `HISTORY_SOURCE=adder`. Changing hosting alone
does not satisfy this architecture. Production provider qualification and trading
activation remain separate gates.

```mermaid
flowchart LR
  N[Qualified native endpoint] --> A[Isolated Blink Adder pipeline]
  A --> B[Bounded original-byte events]
  B --> D[gOuroboros decode and ordered facts]
  D --> R[Aggro catalogue and market reducers]
  R --> P[(PostgreSQL projections, queue fence and cursor)]
  R --> O[(Selective evidence outbox)]
  O --> S[Versioned S3 originals]
  API[Public API] --> P
  API --> BR[Private broker: fresh ledger queries]
  BR --> OG[Verified Ogmios]
```

## Product choices

The [Blink product catalogue](https://blinklabs.io/products) covers more than an
indexer. These are explicit choices for Aggro, not claims of live adoption:

| Product | Aggro role |
| --- | --- |
| [Adder](https://github.com/blinklabs-io/adder) | Required Render ingestion adapter. Its actual pipeline applies backpressure between a native UTxO RPC input and blocking output. Source identity, bounded pulls and SQL commit acknowledgement remain Aggro-owned. |
| [gOuroboros](https://github.com/blinklabs-io/gouroboros) | Existing production codec boundary for ledger blocks, transactions, values, addresses, datums and exact identities. Native events use it before projecting. |
| [Plutigo](https://github.com/blinklabs-io/plutigo) | Existing Plutus data and program parsing used by contract/venue validation. It is not treated as proof of remote ledger evaluation. |
| [Dingo](dingo-local.md) | Separate local node qualification. No production dependency until its network, bytes, resource and advisory gates are resolved. |
| Bursa | Wallet tooling considered, but Aggro retains CIP-30 user wallets and the narrowly scoped private fee signer. Introducing a wallet service would add custody and key authority outside this rebuild. |
| Tx Submit API | Considered for a future owned-node route. Submission currently goes through the private broker after exact intent, witness and activation checks. An extra submit service adds no needed capability here. |
| nview and TxTop | Operator tools for an owned node; no node is hosted in this Render design. |
| cardano-up | Useful for local developer node environments; not a service dependency or evidence that a native provider is qualified. |
| Demeter | Managed provider option. Existing Ogmios access does not prove UTxO RPC entitlement, native-byte support or acceptable stream billing. Verify the exact endpoint and plan before use. |
| Ansible, Terraform, Helm and Docker projects | Relevant to owned node infrastructure. Aggro uses one pinned application image on Render; it does not retain Kubernetes/Google deployment tooling solely to adopt more products. |

Keep the backend, Adder and local Dingo Go graphs separate. Their pinned
gOuroboros/Plutigo versions differ. The Adder bridge is built into the same image
as a separate executable and communicates over private pipes; do not use
`go.work`, `replace`, vendoring or a backend Adder import to combine the graphs.
See [dependency versions and byte contracts](chain-provider-evidence.md).

## Maestro designs implemented by Aggro

The reference is [Maestro Cardano Indexer at
4c53d46](https://github.com/maestro-org/maestro-cardano-indexer/tree/4c53d46de6b9bd911fbcc56ce5596ebcd7948cda).
Its chain enrichment, reducer and storage boundaries inform the design. Aggro
does not import Maestro code, deploy its services or copy its TiKV/Redis topology.

Reference provenance also includes [Bitcoin
054feddb](https://github.com/maestro-org/maestro-bitcoin-indexer/tree/054feddb2c4bffafb3956dba215d6023a2f38d99)
and [Dogecoin
df3a44f](https://github.com/maestro-org/maestro-dogecoin-indexer/tree/df3a44f3944aff5d4a4ea3a47f8b9999df3b1307),
for future interface design only. Their root LICENSE files are Apache-2.0, but
NOTICE files record additional provenance: Cardano Koios SQL under CC BY 4.0;
Bitcoin MIT/CC0-derived material; Dogecoin Scrolls, ord, rust-bitcoin and
metashrew origins. No code is copied here. Any future reuse needs a per-file
license review rather than relying on the root license alone.

1. **Source and decoding:** `provider.ChainSource` owns transport and original
   evidence. `decodeHistoryBlock` creates ordered, validated facts without a
   SQL or provider handle. A malformed transaction rejects the pull before any
   mutation transaction opens. Raw evidence remains separate from decoded facts.
2. **Dependency resolution:** the SQL reducer loads only retained input/reference
   outputs after taking the queue fence and cursor lock. It resolves outputs
   created earlier in the same block in ledger order. This compact application
   resolver is not a copy of the whole-chain UTxO set. External ledger queries
   never occur while that SQL transaction is held.
3. **Application projections:** `reduceHistoryBlock` applies catalogue supply,
   metadata and selective market facts. Mint/burn coverage spans the chain;
   output retention covers watched venues, CIP-68 references and explicit
   settlement dependencies. Catalogue coverage is not limited to listed NFTs.
4. **Atomic publication:** mutations, original-evidence outbox, cursor and fenced
   job completion commit together. Adder acknowledgement follows the exact
   durable checkpoint. A crash cannot acknowledge an uncommitted prefix.
5. **Query consistency:** APIs expose only committed projections and their
   coverage gates. Current ownership and transaction execution still require a
   fresh ledger check. Missing data, incomplete coverage and known empty results
   remain different states.

The SQL reducer intentionally still owns state-dependent rules and ordering;
it is not a generic pure mutation DSL. PostgreSQL's atomic commit avoids adding
a second cursor database or distributed commit coordinator. Full replay uses an
isolated fresh baseline; promotion requires equivalent identities, counts,
economic values and coverage, not merely successful requests.

The Maestro reducer pattern needs application-specific constraints here.
End-of-block holdings can omit an output created and consumed in one block;
Aggro preserves both events because market activity and settlement need them.
Re-encoding a transaction does not recover original bytes. A rollback contradicting
an already committed stable point freezes progress for explicit recovery; it
does not silently overwrite cursors or reactivate loyalty.

## Source qualification and failure behavior

`scripts/render-blueprint.py` selects Adder but leaves
`UTXORPC_ORIGINAL_CBOR_VERIFIED=false` and `UTXORPC_METERING_VERIFIED=false`.
Startup must fail until the exact target has independent receipts for both.
Those variables are assertions about evidence, not switches to bypass it.
No paid provider entitlement is inferred from an existing Ogmios account.

The bridge preserves FollowTip Apply, Undo, retained-point Reset, post-action
tip and original `NativeBytes`. It requests one event per consumer demand and
uses blocking output, not a lossy observer feed. The broker owns network identity,
checkpoint validation, session admission and reconnect. Physical provider
capacity is released before waiting on SQL.

On native transport unavailability, the existing bounded fallback proves the
same durable point through Ogmios before proceeding. That JSON path records
unavailable originals; it never re-encodes them. Evidence corruption, wrong
network or checkpoint contradiction does not trigger fallback. Adder remains
the required configured source and is retried on the next pull. See
[Adder source semantics and tests](adder-source.md).

## Regression boundaries

`history_projection_test.go` checks malformed batches, cancellation and ordered
create/spend events. `history_source_test.go` covers commit-before-ack, fencing,
capacity release and exact-point fallback. `history_native_test.go` covers
multi-era original bytes and projection parity. The catalogue, metadata,
references, spending-input and settlement suites preserve exact unit, address,
datum, transaction and economic identities under replay and retries.

The [market coverage contract](market-projection-contract.md) names all profiles
and public read surfaces. Local fixture passes do not establish full mainnet
history, endpoint capabilities, replay duration, storage cost or live readiness.
See [Render operations](render-runtime.md), [pipeline behavior](indexer-pipelines.md)
and [original evidence](chain-provider-evidence.md) for the other boundaries.
