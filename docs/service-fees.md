# Aggro service fees and wallet benefits

Aggro quotes one service fee per supported transaction. One verified wallet
identity shares a lifetime transaction counter within its network and program.
Collection benefits apply after that transaction tier, once per eligible category.
Network fees, royalties and refundable deposits remain separate.

| Earlier stable qualifying transactions | No collection benefit | Bad Fox 3D | Two eligible categories (test configuration) |
| --- | --- | --- | --- |
| 0–99 | 5 / 25 ADA | 4 / 20 ADA | 3 / 15 ADA |
| 100–199 | 4 / 20 ADA | 3 / 15 ADA | 2 / 10 ADA |
| 200–299 | 3 / 15 ADA | 2 / 10 ADA | 1 / 5 ADA |
| 300+ | 2 / 10 ADA | 1 / 5 ADA | 0 / 0 ADA |

Amounts are **single operation / batch of 2–10 assets**. Each category deducts
1 ADA from single-operation pricing and 5 ADA from batch pricing, clamped at zero.
Multiple NFTs in one category do not multiply the benefit; duplicate policies or
category IDs cannot stack. The only configured collection is **Bad Fox 3D** on
mainnet, policy `8804474d85430846883b804375b26b17c563df2338ea9b46652c3164`.
The code supports two categories, tested with synthetic policies. No second
collection policy is configured or advertised. Adding one requires a separate
reviewed operator release after mainnet launch.

Transaction 100 pays the first rate; after it becomes stable, a new quote can use
the second tier. A ten-asset batch earns one credit. Compatible releases keep the
same lifetime program; collection transfers never reset transaction history.
The explicit activation point starts with no historical credit and isolates networks.

## Qualifying activity and identity

Successful listings, purchases, offers, updates, cancellations, acceptances,
rejections and fee-bearing registry operations qualify once for their initiator.
A legitimately quoted **zero-service-fee** transaction also qualifies. Recipients
receive no second credit. Collection offers and registry publish/update/transfer/
claim use single-operation pricing; registry initialization remains exempt.
Phase-two failures, expired unseen attempts and unverified actors earn no credit.
Foreign transaction capabilities remain disabled.

A stake-key signature establishes a stake identity. A stake credential embedded
in an address never proves ownership. Stake-less enterprise wallets may instead
prove a payment identity for lifetime loyalty; these counters are not merged.
Collection benefits require a verified **stake identity** and payment-key control
of the qualifying NFT. Enterprise-address NFT holdings qualify only through an
explicit payment-control proof linked to that stake identity.

Challenges are purpose-bound, single-use and expire after five minutes. The stake
challenge binds the exact network and active payment address. Its bearer session
lasts one hour, is stored hashed in PostgreSQL and stays in browser memory.
A changed active payment context requires a fresh stake challenge. Separate
payment challenges bind the session, network, actor, active payment and holding
address. Payment-control receipts expire with the session; they prove control,
not continuing ownership. Transaction signatures remain independently required.
Unsupported proofs permit an explicit undiscounted continuation, without creating
a replacement identity or resetting earned loyalty progress.

## Bounded ownership evidence

The connected wallet discovers candidate UTxOs on demand through CIP-30. It
reuses local data, applies byte/count limits and uses filtering/pagination only
where supported. It sends at most one candidate and one backup per category,
with a total limit of four outref/unit hints. Hints are short-lived (60 seconds
for display discovery) and discarded when wallet/network context changes. Summary
and quote requests coalesce discovery with a 10-second deadline. Failed discovery
requires retry or explicit opt-out; it cannot silently erase a selected benefit.
Balances, addresses, references and decoded CBOR are untrusted inputs.

The private authorizer authenticates the canonical history checkpoint and acquires
one current Ogmios ledger point to resolve all selected references. It verifies
network, policy, quantity, key-controlled address and payment-control receipt.
There is no new global holder index or recurring scan of wallet histories.

NFT classification reuses canonical mint/supply accounting. The configured Fox
native-script preimage hashes to the policy and closes minting at slot
**144121491**. Coverage must include the complete canonical mint prefix through
that cutoff and establish supply one. Unknown coverage/supply is unavailable;
fungible units and CIP-68 reference/fungible labels are excluded. A future category
must supply an equivalent reviewed minting guarantee and classification coverage.

Only wallet-held NFTs qualify. Listed, escrowed, lent, datum-bearing and script-held
assets do not. Prefer an unchanged qualifying UTxO as a reference input, which
must remain unspent at execution. If mixed NFT/ADA funding requires spending it,
the exact pre-owned NFT must return in ordinary change to the verified active
wallet. This also applies when an operation spends a shared output containing an
unrelated qualifying NFT: retain its proof NFT and unused incidental assets, and
never collect or reference the same output twice. It cannot be collateral, minted/burned, transferred, listed or reused as
seller, royalty, refund, NFT or owner settlement. Holder payment keys must sign
even when evidence is referenced rather than spent.

The quote excludes NFTs that the operation lists or sells; retaining another
qualifying NFT may preserve the category. Buying a first Fox never discounts that
purchase. The acquired NFT may benefit a subsequent transaction after current
ledger verification. Changed evidence requires a new quote and renewed review;
no silent NFT substitution or fee increase is permitted.

## Quotes, authorization and stable credit

The public API forwards these named operations to the private Go authorizer:

| Endpoint | Purpose |
| --- | --- |
| `/loyalty/challenge`, `/loyalty/verify` | Establish the stake/payment loyalty identity |
| `/loyalty/holder/challenge`, `/loyalty/holder/verify` | Prove control of an active/holding payment key |
| `/loyalty/summary` | Authenticated stable/pending counts, health, personalized schedule and benefit presentation |
| `/loyalty/quote` | Immutable price/evidence snapshot for one intent or registry operation |
| `/transactions/prepare` | Resolve foreign settlement and protocol minima before review/quoting; no signing authority |
| `/transactions/validate`, `/transactions/submit` | Independently validate, authorize and dispatch marketplace transactions |
| `/registry/validate`, `/registry/submit` | The equivalent registry flow, retaining initialization exemption |

OpenAPI and the generated client define exact payloads. Quotes include program,
release, network, action, logical asset count, stable count, tier, base/deduction/
final lovelace amounts, configuration version, evidence, verification point and
expiry. The authoritative clock supplies both five-minute wall-clock and slot
bounds. The operation fingerprint excludes presentation, funding/change and
network fees; actual ledger contents and settlement are independently checked.
A quote binds atomically to one body hash. Identical validation is idempotent;
ordinary tier advancement preserves a valid quote. Expired, revoked or ownership-
invalid quotes require refresh and renewed review.

Foreign buys and migration use the service quote after live preparation. Pure
foreign unlist, offer cancellation and acceptance are service-free and cannot
obtain fee authorization witnesses. All new listings and offers use Aggro. See
the [venue protocol reference](third-party-venues.md) for profile gates, escrow
funding and treasury minimum ADA in confirmations.

Staged recovery/relisting uses two explicit intents. The foreign recovery has no
Aggro service fee. Only after exact-output confirmation and fresh wallet
ownership checks does the separate Aggro listing obtain its current royalty
ceiling and a new private service quote. A rejected listing review retains the
completed recovery; no fee quote or second signature is obtained automatically.

The public API cannot write proofs, sessions, quotes, candidates, authorization
records, program configuration or earned credits. It may only forward requests
and request one-way accounting suspension. The private authorizer owns these
proof/quote/attribution writes; operator configuration and stable accounting keep
separate privileged roles. Internal TLS, workload identity and scoped PostgreSQL
roles protect the boundary. See [private authorizer operations](fee-authorizer.md).

Before co-signing, Go validates operation, exact pricing, retention, ledger state,
and every payer/holder/collateral/operation witness. Only the pinned authorization
witness may be missing. A dedicated Cloud KMS PureEd25519 key signs the **raw
32-byte Cardano body hash**, with key-version/public-key/CRC/signature checks.
Builders reserve that witness. The authorizer checks final size and minimum
network fee, including execution budgets and consumed reference scripts, then
verifies the complete witness set. No arbitrary-hash HTTP signing route exists.

A candidate and recoverable authorization claim precede KMS/provider dispatch;
the final witness and exact signed bytes are durable before provider submission.
Retries reuse the original body. A consumed-input retry of an already authorized
body returns its original pending hash after wallet-signature authentication.
Provider timeout is not confirmation. Disabling the signer blocks new signatures;
it cannot revoke a body already signed within its bounded validity interval.

Stable credits are unique by program/network/hash. Every candidate is reconciled
against successful canonical history, including creation-only and registry activity
outside the public feed. Credits require the existing **2,160-slot stability**
window. Candidate changes, credits and the stable cursor commit together. Rollback
removes later credit, restores replayable candidates and suspends new pricing
until reviewed recovery. Missing/unverifiable accounting is never presented as
zero progress. Pending counts remain separate from earned progress.

## Contract releases

Legacy scripts retain their ordinary 2 ADA minimum path and original frozen
blueprint. New `holder-v1` scripts add a release-pinned authorization key for
1 ADA and zero-fee waivers. Positive fees use exactly one transaction-wide inline
marker `Constr(2, [])`, at a compact enterprise address with the same treasury
payment key. A displayed 1 ADA output must satisfy current minimum UTxO exactly;
it is never padded. At zero the service output is omitted entirely.

Seller, royalty, refund, NFT and owner settlements remain independently tagged
by spent reference/role. A single NFT involving both Ask and Bid pays once.
Aggro enforces the exact personalized schedule on every supported build/submit
path; ordinary contract minima alone do not implement those prices. Creation-only
transactions still depend on Aggro enforcement. Direct external submissions do
not receive Aggro's personalized pricing guarantee.

Release generation requires an explicit authorization key and a new immutable
manifest path. Existing installed manifests are not overwritten. Legacy positions
need their original scripts and must migrate before unsupported lower pricing.
Inspect actual deployments and positions before cutover; local tests establish
neither deployment state nor mainnet readiness.

## Fee benefits page

`/discounts` ("Fee benefits") is linked from the menu and footer, beside Favorites,
and from transaction review. Without a wallet it shows the loyalty ladder before
holder discounts, derived from `aggroServiceFee`; a guest pays the first row, and
using confirmed history needs a connected, verified wallet. It takes no
wallet-address parameter and is excluded from indexing.
The compact four-tier table shows original loyalty prices, green applied holder
deductions and final personalized fees, with an applied-benefit label, rounded
progress and separate confirmed/pending counts. Prices are not duplicated in cards. At the final transaction tier the page shows the lowest unlocked tier.

An understated Bad Fox 3D section offers verification, View collection and
**Buy lowest on Aggro**. Artwork uses verified collection metadata and existing
fallbacks; empty metadata is not replaced by unrelated imagery. The suggested
listing is supported, non-self-owned Aggro inventory; discovery is bounded to 100
price-ordered candidates, and exhaustion is reported as unavailable rather than sold out; its price is not claimed to
be an external marketplace floor. Buying opens the existing full-cost review and
requires explicit confirmation. Stale/sold/self/unsupported listings never trigger
an automatic replacement. First acquisition stays pending until confirmed and
verified for a later transaction.

Loading, disconnected, unsupported-proof, proof failure, unavailable indexing,
expired evidence, maximum tier and sold-out states are explicit. Users can retry
verification or explicitly continue without collection benefits at their loyalty
rate. Wallet/network changes cancel stale work and discard quotes/summaries.
Checkout rechecks the originating wallet session after building and validation,
before opening a signature prompt. If the session changes while that prompt is
open, the exact signed body and witnesses remain available for explicit recovery;
the app does not automatically submit them from the changed session.
Refreshing fee history or an expired quote keeps an open holder-purchase review
and its selected listing. The underlying summary withholds stale eligibility and
prices until refreshed. New signatures require a current authoritative quote;
status checks and identical signed retries remain available after quote expiry.
Authenticated proof that a signed transaction expired with unspent inputs
releases that transaction's acquisition observer without clearing other watches.
Submitted body hashes are observed until ledger confirmation before bounded
rediscovery; provider acceptance alone cannot unlock a first-acquisition benefit.
It also cannot complete checkout or remove cart items: the exact signed request
remains recoverable until ledger confirmation, even after a successful submit response.
Discovery opens no signing prompt, and explicit holder verification reuses valid
server proof receipts. Wallet changes cancel observers and stale discovery.
Secondary holder explanations live in expandable help. Keyboard focus,
responsive layouts, themes and reduced motion are part of this flow.

## Operator activation and recovery

Apply additive migrations 007–010 through the normal migration job. They do not
activate a program or reset history. Provision the separate authorizer role,
immutable release, TLS/IAM/KMS identity and classification coverage before cutover,
following [the authorizer runbook](fee-authorizer.md). Preserve all lifetime credits.
Keep trading disabled throughout deployment and verification.

Migration 010 lets the indexer invoke the existing one-way accounting suspension
helper when canonical history fails. It adds no table privileges or reactivation
operation. The indexer's existing migration-007 accounting `UPDATE` grants remain;
this grant does not redesign that trusted accounting role.

For a new program, choose its explicit ID and current authenticated stable point:

```sh
backend loyalty-activate PROGRAM_ID STABLE_SLOT STABLE_BLOCK_HASH
```

The operator command proves and locks that exact cursor. Existing IDs and competing
programs are rejected; compatible holder rollout keeps the existing program.
Activation never enables trading. Review the pending-quote/candidate cutover and
representative complete lifecycles before the separate production operator gate.

After a rollback, stop affected writers and recover a reviewed common canonical
prefix at or after activation. At that exact recovered cursor, run:

```sh
backend loyalty-rewind PROGRAM_ID COMMON_STABLE_SLOT COMMON_STABLE_BLOCK_HASH
```

Later credits are removed, affected candidates become pending, and canonical replay
can credit them once. Never substitute an arbitrary tip for a common prefix.
Recovery before activation needs a separately reviewed plan. Monitor watermark
lag, pending age, proof/quote failures, authorization claims, KMS errors and unknown
provider outcomes. Track implementation, tests, deployment and deployed verification
separately in GitHub Issues.
