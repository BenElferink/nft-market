# Market projection and coverage contract

The Blink/Adder and Maestro-inspired refactor preserves the complete existing
marketplace contract. [The deployment registry](../backend/registry/market-profiles.json)
is authoritative for network, exact payment hash, language, ABI and actions;
[venue aliases](../backend/registry/venues.json) and the
[composition matrix](../backend/registry/market-composition.json) are independent
constraints. No source replacement enables a disabled profile or unlisted action.

## Retained datasets

| Dataset | Retention and acceptance rule |
| --- | --- |
| Broad catalogue | Track all observed mint/burn units, exact supply, first slot, metadata field versions and CIP-68 references. Include assets that have never been listed. A missing row is not zero supply. |
| Market outputs | Preserve complete Values, exact outrefs/addresses, original datum identity, created/spent slots and transaction ordinals for every watched profile/alias. Retain explicit CNFT and Token Riot dependency outputs. |
| Settlement facts | Preserve all selected transaction outputs, input/reference ordering, redeemers, body signers, mint/burn, fee and validity presence. Preserve create-then-spend within the same block. Failed transactions retain their actual collateral outcome, not successful mint/spend effects. |
| Original evidence | Capture only authenticated originals for selected transactions, with network/block/transaction identity and provenance. Preserve NULL/unknown versus known-empty. SQL outbox/cursor commit atomically; S3 references pin VersionID and SHA-256. |
| Book, activity, sales and aggregates | Only authenticated supported settlements produce sale quantities and consideration. Preserve complete baskets, raw members, fee/refund allocation and once-only economic totals. Incidental assets and unknown dispositions do not become sales. |
| Application state | Fresh start resets credits, configuration/auth sessions, quotes and pending bodies. Historical chain reconstruction does not import or resubmit old pending application transactions. |

## Exact profile coverage

This matrix names every profile in registry version 1. It is an implementation
contract, not native mainnet acceptance evidence. Dependency and disabled profiles
remain visible to discovery/diagnostics without acquiring trading authority.
Staged migration requires an independent owner recovery and new Aggro listing;
an absent `migrate` action never authorizes an atomic migration.

| Profile | Venue | Role / ABI | Enabled actions | Composition / maximum |
| --- | --- | --- | --- | --- |
| `jpg-v2-swap` | `jpg-v2` | swap / `jpg-v2-swap` | buy, unlist, migrate, acceptOffer, cancelOffer | same-script / 2 |
| `jpg-v3-ask` | `jpg-v3` | ask / `jpg-v3-ask` | buy, unlist, migrate | open / 10 |
| `jpg-fee-collector` | `jpg-v3` | fee / `none` | None | open / 1 |
| `jpg-legacy-buysell` | `jpg-v2` | ask / `jpg-v1-sale` | buy, unlist | single-order / 1 |
| `jpg-legacy-offers` | `jpg-v2` | swap / `jpg-v1-offer` | buy, unlist, acceptOffer, cancelOffer | single-order / 1 |
| `jab-legacy` | `jamonbread` | market / `jab-v1` | buy, unlist | single-order / 1 |
| `jab-instant-buy` | `jamonbread` | ask / `jab-v2-ib` | buy, unlist, migrate | single-order / 1 |
| `jab-offer` | `jamonbread` | offer / `jab-v2-offer` | acceptOffer, cancelOffer | single-order / 1 |
| `jab-treasury` | `jamonbread` | treasury / `jab-v2-treasury` | None | single-order / 1 |
| `wayup-ask` | `wayup` | ask / `wayup-v2` | buy, unlist, migrate | open / 10 |
| `flipr-v1` | `flipr` | ask / `flipr-v1` | buy, unlist | single-order / 1 |
| `flipr-v2` | `flipr` | ask / `flipr-v2` | buy, unlist | single-order / 1 |
| `tokhun-v1` | `tokhun` | market / `tokhun-v1` | None | single-order / 1 |
| `cnft-v1` | `cnftio` | ask / `cnft-v1` | buy, unlist | single-order / 1 |
| `cnft-v2` | `cnftio` | ask / `cnft-v2` | buy, unlist | single-order / 1 |
| `cnft-v3-direct` | `cnftio` | swap / `cnft-v3-direct` | buy, unlist, acceptOffer, cancelOffer | single-order / 1 |
| `cnft-v3-escrow` | `cnftio` | market / `cnft-v3-escrow` | cancelOffer | single-order / 16 |
| `cnft-v3-exchanger` | `cnftio` | market / `cnft-v3-exchanger` | cancelOffer | single-order / 1 |
| `genesis-v1` | `genesishouse` | ask / `genesis-v1` | buy, unlist | single-order / 1 |
| `genesis-v2` | `genesishouse` | ask / `genesis-v2` | buy, unlist | single-order / 1 |
| `genesis-v3` | `genesishouse` | ask / `genesis-v3` | buy, unlist | single-order / 1 |
| `genesis-v4` | `genesishouse` | ask / `genesis-v4` | buy, unlist | single-order / 1 |
| `tokenriot-market` | `tokenriot` | swap / `tokenriot-v2` | buy, unlist, acceptOffer, cancelOffer | single-order / 1 |
| `tokenriot-config` | `tokenriot` | configuration / `tokenriot-config` | None | single-order / 1 |
| `crashr-market` | `crashr` | swap / `crashr-ask` | None | open / 1 |
| `cnft-v3-auction` | `cnftio` | market / `cnft-v3-auction` | settleAuction | single-order / 1 |
| `spacebudz-v1-launch` | `spacebudz` | market / `spacebudz-v1` | None (indexing only) | single-order / 1 |
| `spacebudz-v1` | `spacebudz` | market / `spacebudz-v1` | None (indexing only) | single-order / 1 |

New asks and asset/collection offers use Aggro's release-bound Ask/Bid scripts.
Their exact network, script hashes and registry configuration come from the
immutable release, never a venue label. All profile and composition limits in
[third-party venue protocols](third-party-venues.md) remain binding, including
CNFT auction/activity dependency semantics and disabled Tokhun/Crashr gates.

## Shared authority, freshness and application boundaries

Every profile above uses the same authoritative historical event contract:
qualified Adder Apply/Undo/Reset events, with exact network and original block
identity, plus independent Ogmios checkpoint verification. The current stability
rule is 2160 slots. Replay resumes the durable slot/hash and watch fingerprint;
mainnet may skip only the authenticated pre-native-asset prefix ending at height
5406746, slot 23068793, hash
`69c44ac1dda2ec74646e4223bc804d9126f719b1c245dadc2ad65e8de1b276d7`.
Other networks retain origin discovery. A contradiction crossing committed state
freezes work for explicit fenced recovery. See [source semantics](adder-source.md)
and [shared provider admission](provider-admission.md) for bounds and accounting.

Current status for every profile is **local implementation/test evidence**;
exact native endpoint rights, original-byte support, UTxO RPC entitlement,
metering, physical session termination and observed per-profile/alias coverage
are **unknown pending qualification**. No row asserts these provider properties.
Unsupported actions remain those excluded by the registry, even if an event is
visible. An unavailable native transport can resume the same freshly verified
point through Ogmios; original bytes then remain unknown. Malformed or
contradictory native evidence cannot silently select that fallback.

| Behavior | Authority and freshness | Required invariants |
| --- | --- | --- |
| Catalogue, filters, sorts and pagination | Committed SQL projections and their coverage cursor; anonymous caching follows [the public read-cache contract](public-read-cache.md). | Deterministic cursor ordering and exact unit/policy; incomplete history never becomes an empty result or completed coverage. |
| CIP-25/CIP-68 metadata | Ordered ledger metadata/reference events at the committed point. | Preserve field versions, reference identity, unknown fields and same-block ordering. Signed off-chain collection settings start fresh and remain separate. |
| Wallet authentication and holder proof | `/loyalty/challenge`, `/loyalty/verify` and holder challenge/verify; exact wallet/network proof and fresh broker resolution where required. | Replay-resistant challenge/session binding and verified stake/holder identity; no signer or trading activation is required merely to authenticate. No anonymous cache. |
| Fees and loyalty | `/loyalty/summary`, `/loyalty/quote`, committed accepted settlements and the private authorizer. | Exact fee/credit amounts, stake ownership, quote expiry and once-only reservations/consumption; historical chain reconstruction does not restore old application credit balances. See [fee authorization](fee-authorizer.md). |
| Transaction and registry operations | `/transactions/{validate,prepare,submit}` and `/registry/{validate,submit}`; fresh broker UTxO/protocol/evaluation checks and immutable release identity. | Default-off activation, explicit signing intent, exact output/value/witness checks and durable idempotent pending/recovery state. Fresh schema creates no old pending submission to replay. |
| Current owner, holdings and recovery | `/assets/{chain}/{unit}/owner`, wallet holdings and `/chain/*` query/recovery routes through the private broker. | Exact network/outref/hash and freshness; historical SQL ownership never authorizes a spend. Wallet/private/mutating routes remain uncached. |

The [fresh database contract](render-database-baseline.md) assigns catalogue and
market projections, reset application state, operational queues/checkpoints and
private-authorizer records to distinct schemas and role capabilities. Runtime
roles cannot install the baseline or acquire owner repair privileges. Provider
quota and session controls are durable and shared; target entitlement or freshness
must not be inferred from configured limits or successful synthetic tests.

## Public reads and replay oracles

| Consumer | Required oracle |
| --- | --- |
| `/collections`, collection detail/desk, `/assets/batch`, asset detail and `/search` | Exact policy/unit identities, metadata, supply, completeness and deterministic pagination. Never reduce catalogue coverage to listed assets. |
| `/listings`, `/listings/page`, `/offers`, wallet listings/offers and auction/activity-escrow reads | Exact source outref/profile/action, full order Value, owner and dependency identity. Unsupported forms remain unavailable. |
| `/activity`, `/activity/page`, `/sales/page`, home/volume/floor rollups | Exact transaction, ordinal, disposition, raw member quantity, ADA/native consideration and fee/refund allocation; no duplicated basket total. |
| Wallet holdings, owner and transaction construction | Fresh broker ledger resolution of exact outrefs and wallet authority. SQL history is evidence, not current ownership. |
| Replay/restart | Same committed checkpoint hash/slot/watch identity, counts, member sets and economic totals; stale job/session/repair fences reject mutations. Provider outage does not advance incomplete coverage. |

Existing regression suites are the executable behavior oracles: registry and
cardano profile tests; native/history parity, CIP-25/CIP-68, same-block ordering,
references and byte tests; venue Value/CNFT/Token Riot settlement tests; store
activity/page/volume tests; browser/private transaction and recovery fixtures.
Run these against the fresh PG18 baseline. Successful HTTP status alone does not
establish parity. Bounded empty queries are coverage gaps, not global absence.

Native acceptance must separately record per-profile/alias observed coverage,
unsupported/unknown forms, broad unlisted-catalogue samples, rebuild duration,
provider consumption and attributable storage/cost. Do not mark that gate passed
from local fixtures or infer all eras/profiles from one native sample.

The [Render projection qualification contract](render-projection-qualification.md)
defines the experiment matrix, complete-dataset comparison and exact admission
records needed to test this contract, including recovery and reversible adoption.
