# Third-party venue protocols

New listings and new asset/collection offers always use Aggro Ask/Bid. Existing
foreign orders can be bought, cancelled, migrated to Aggro or filled only when
their deployment profile and exact order form pass validation. Foreign price
updates and offer rejection have no adapter.

## Current capability matrix

The catalog covers seven executable venue families: JPG Store, Jam on Bread,
Wayup/Anvil, Flipr, Genesis House, CNFT and Token Riot. Its 28 deployment profiles
include 21 executable order profiles, three protocol dependencies, two disabled
venues and the two indexing-only SpaceBudz.io marketplace instances. This is a finite mainnet deployment catalog, not a claim of support for
every Cardano marketplace, script version or datum. A different website may use
an admitted script; its brand alone never grants or removes a capability.

The table describes implemented adapters. An enabled action still requires the
exact live source, supported datum/order form, controlling signatures, current
configuration and final browser/private validation. It does not establish
production deployment, real-wallet acceptance or trading activation. `No` means
there is no corresponding adapter for that profile; some deployed programs have
no such branch.

| Deployment profile | Buy | Recovery / exit | Migration to Aggro | Existing offers |
| --- | --- | --- | --- | --- |
| `jpg-v2-swap` | Yes | Owner cancel | Atomic | Fill and cancel |
| `jpg-v3-ask` | Yes | Owner cancel | Atomic | No |
| `jpg-legacy-buysell` | Yes | Owner cancel | Two-step NFT ask | No |
| `jpg-legacy-offers` | Yes | Owner cancel | Two-step NFT ask | Fill and cancel |
| `jpg-fee-collector` | No | No | No | No; fee dependency |
| `jab-legacy` | Yes | Owner cancel | Two-step NFT ask | No |
| `jab-instant-buy` | Yes | Owner cancel | Atomic | No; separate Offer profile |
| `jab-offer` | No | Cancel offer | No | Wallet-held target fill and cancel |
| `jab-treasury` | No | No | No | No; treasury dependency |
| `wayup-ask` | Yes | Payment/stake owner cancel | Atomic | No |
| `flipr-v1` | ADA | Owner cancel | Two-step NFT ask | No |
| `flipr-v2` | ADA or exact native unit | Owner cancel | Two-step NFT ask | No |
| `genesis-v1` | ADA | Owner cancel | Two-step NFT ask | No |
| `genesis-v2` | ADA | Owner cancel | Two-step NFT ask | No |
| `genesis-v3` | ADA | Owner cancel | Two-step NFT ask | No |
| `genesis-v4` | ADA | Owner cancel | Two-step NFT ask | No |
| `cnft-v1` | Yes | Owner cancel | Two-step NFT ask | No |
| `cnft-v2` | Yes | Owner cancel | Two-step NFT ask | No |
| `cnft-v3-direct` | Compatible selections | Owner cancel; configured timeout/emergency exit | Two-step NFT ask | Compatible fill and cancel |
| `cnft-v3-escrow` | No | Owner escrow cancellation | No | No standalone fill; bound auction dependency |
| `cnft-v3-exchanger` | No | Activity-escrow redemption with authenticated counter | No | No generic offer; typed redemption only |
| `cnft-v3-auction` | No | Configured close/emergency exit | No | No standalone offer fill; existing auction progression only |
| `tokenriot-market` | ADA or qualified native consideration | C0 owner cancel or qualified C8 lock exit | Two-step NFT ask | Exact original target pair fill; target-free cancel |
| `tokenriot-config` | No | No | No | No; configuration dependency |
| `tokhun-v1` | Disabled | Disabled | Disabled | Disabled |
| `crashr-market` | Disabled | Disabled | Disabled | Disabled |
| `spacebudz-v1-launch` | No | No | No | No; indexing only |
| `spacebudz-v1` | No | No | No | No; indexing only |

`Two-step NFT ask` means confirmed owner recovery followed by a separately
reviewed and signed Aggro listing. The guided relisting step accepts one selected
quantity-one NFT, with an explicit positive ADA price; the complete remaining
source Value stays in the wallet. It does not expose atomic migration, relist an
existing offer or infer NFT classification from quantity alone. Atomic migration
uses one original source and one to ten explicitly selected, independently priced
eligible Aggro NFT targets; other source Value returns to the owner.

CNFT Escrow/Exchanger cancellation gates name typed escrow recovery, not a generic
offer adapter. Auction `settle-auction` separately supports existing bid
collection, close and emergency close. Public `redeem-activity` separately
supports selected original Activity escrows and a continuing authenticated
counter. These operation families retain their own source/authority rules.

## Venue-specific exclusions and composition limits

Every new listing, asset offer and collection offer uses Aggro. Foreign price
updates and offer rejection have no adapter; cancellation of an owner's existing
offer is a different action. New foreign auctions/bids and protocol administration
are not exposed by these adapters. Native assets returned incidentally from a
source are not automatically traded members or sale consideration.

| Venue / profile | Unsupported forms and limits |
| --- | --- |
| JPG V2 Swap | At most two same-script source orders. Other spending-script combinations and larger batches are excluded; each selected original obligation and complete refund stays independent. |
| JPG V3 Ask | Ordered ADA-price ABI only; no authenticated V3 offer deployment is admitted. Compatible Aggro/JPG V3/Wayup buys or unlists are bounded at ten sources total. |
| JPG legacy V1 | No atomic migration or batching. BuySell trades the datum-named NFT for ADA and refunds incidental native assets; the separate Offers profile admits its qualified complete-Value asks/existing offers. |
| Jam on Bread | V1 supports its named-NFT ADA form, not atomic migration or native offers. V2 offers require ordinary wallet-held targets, not a still-script-locked NFT. One source order; treasury-input reuse is excluded. |
| Wayup/Anvil | ADA payout ABI; no venue-native offer deployment is admitted. Operator fee-bypass construction is excluded. Only the approved Aggro/JPG V3/Wayup mixed sets, at most ten sources, are available. |
| Genesis House V1–V4 | Named-NFT ADA buys and owner recovery only; no native-token prices, venue-native offer branch, atomic migration or batching. Incidental native source assets are refunded. |
| Flipr V1/V2 | No offers, atomic migration or mixed/bulk transactions. V1 native-token prices are excluded. V2 supports its exact native-unit price, not an arbitrary multi-asset payment rule. One source/body signer. |
| Token Riot | One operation; an exact Offering/Swappable pair uses its two mandatory protocol inputs. No atomic migration, replacement wallet-held target or flag-zero fill that creates a foreign continuation. |
| CNFT V1/V2 | No native offer branch, atomic migration, merged positional payouts or generic multi-order batch. Original fixed recipient Values and residual refunds remain exact. |
| CNFT DirectSale | The Activity990-compatible forms are admitted. Activity525 purchases conflict with the single-script-input rule; owner/configured recovery remains available. No atomic migration or arbitrary mixed-script transaction. |
| CNFT Escrow/Auction | Escrow cancellation selects one to sixteen same-owner sources; actual evaluation may require fewer. Auction collection uses its exact bound auction and one to sixteen selected bids, not standalone wallet-NFT offer fills. No new auctions or bids. |
| CNFT Exchanger | Counter/configuration records are dependencies, not orders. Counter refill/removal administration is excluded. The retained redemption protocol accepts at most 32 escrows, subject to execution/size limits; the storefront exposes no redemption action. |

The only mixed-profile buy/unlist sets are Aggro + JPG V3, Aggro + Wayup,
JPG V3 + Wayup, or all three, each capped at ten total sources. JPG V2's two-source
same-script rule is separate. Other adapters retain their single-order or exact
protocol-pair restrictions; no cart is automatically partitioned or signed.

Atomic listed-source offer fills are restricted to Aggro Ask/Bid, JPG V2
Swap/Swap, and the exact Token Riot target pair. Existing JPG Offers V1 and JOB
offers use wallet-held targets. Other combinations require separately reviewed
recovery and later acceptance when both individual operations are supported;
a generic cancel-then-fill body cannot replace an admitted pair.

Tokhun and Crashr remain outside the admitted trading scope. Tokhun's pinned
deployment is verified unsafe; Crashr lacks authenticated mainnet deployment
binding. Their independent future-integration backlog does not change the
disabled catalog flags, remove rejection coverage or authorize a deployment.
Unknown hashes, networks and unsupported forms continue to fail closed. The
identity table and detailed protocol sections below retain the evidence and
operation-specific requirements for every profile.

Provider replacements must preserve the [original evidence and checkpoint contracts](chain-provider-evidence.md), including PR51 migrations and conservative order accounting.

## Deployment identity and gates

[`market-profiles.json`](../backend/registry/market-profiles.json) is the shared
browser/Go catalog. It binds network, full payment script hash, Plutus language,
ABI, order/dependency role, action gates, migration/composition rules,
public provenance and the issue owning the protocol. The five core `actions`
booleans authorize individual transaction adapters; `settleAuction` is an
optional sixth capability for existing CNFT auction progression. `actions.migrate` means an
atomic transaction; a staged workflow instead requires `migration: staged` and
an enabled, independently verified `unlist` action. It never enables the atomic
adapter. A venue label, address prefix or historical spend
never authorizes an action. No environment variable or public API approves a
profile. Candidate test approval never enables a published profile.

[`market-composition.json`](../backend/registry/market-composition.json) separately
gates exact profile sets and actions. An individually enabled action, or an
`open` profile, does not authorize an unlisted combination. Browser selection,
preparation and independent Go settlement share this matrix and still validate
every live source and the final transaction.

Third-party profiles target mainnet. Unknown networks, hashes, languages and
order forms fail closed. Dependencies cannot authorize orders. In particular,
JPG `84cc25ea4c29951d40b443b95bbc5676bc425470f96376d1984af9ab` is a native fee
collector; `c727443d77df6cff95dca383994f4c3024d03ff56b02ecc22b0f3f65` is V3 Ask.
Discovery checks complete checksummed script credentials. The
[watch registry](../backend/registry/venues.json) includes the actual JPG Ask
base, observed Token Riot base and separate Genesis House versions; the fee
collector is excluded from the order book.

| Profile | Full payment script hash | Language / role | Proof owner |
| --- | --- | --- | --- |
| [jpg-v2-swap](https://github.com/jpg-store/contract-v2/tree/bedd4274622e3f77afb57c42aa08833cd7a0daa7) | `9068a7a3f008803edac87af1619860f2cdcde40c26987325ace138ad` | PlutusV2 / swap | archived NFT-160 |
| [jpg-v3-ask](https://github.com/jpg-store/contracts-v3/tree/de7365cb3f06421002cb692b1f86631c9e6c1a9e) | `c727443d77df6cff95dca383994f4c3024d03ff56b02ecc22b0f3f65` | PlutusV2 / ask | archived NFT-161 |
| [jpg-fee-collector](https://github.com/jpg-store/contracts-v3/blob/de7365cb3f06421002cb692b1f86631c9e6c1a9e/lib/jpg/constants.ak) | `84cc25ea4c29951d40b443b95bbc5676bc425470f96376d1984af9ab` | Native / fee | archived NFT-161 |
| [jpg-legacy-buysell](https://github.com/jpg-store/contracts-v1/tree/2113993ee7bca2c73551a092724c39fd647f1872) | `4a59ebd93ea53d1bbf7f82232c7b012700a0cf4bb78d879dabb1a20a` | PlutusV1 / ask | archived NFT-160 |
| jpg-legacy-offers | `a55f409501bf65805bb0dc76f6f9ae90b61e19ed870bc00256813608` | PlutusV1 / swap | archived NFT-160 |
| jab-legacy | `821b4bf7aaf48d3e641cd70355f86de9ff6bf1ef97950a8b1c97729c` | PlutusV1 / market | archived NFT-162 |
| [jab-instant-buy](https://github.com/JamOnBread/contract/tree/9b67ca4b103bfded5417a89bd0f148fb1efc7f3d) | `ceb5d9e9b6a10ecea85712a32cd1ecc21245b24af76416855f130c68` | PlutusV2 / ask | archived NFT-162 |
| [jab-offer](https://github.com/JamOnBread/contract/tree/9b67ca4b103bfded5417a89bd0f148fb1efc7f3d) | `f93ccc5c684e2d936d6a5b21fb54fa14de86c62adccf916f31d0bf95` | PlutusV2 / offer | archived NFT-162 |
| [jab-treasury](https://github.com/JamOnBread/contract/tree/9b67ca4b103bfded5417a89bd0f148fb1efc7f3d) | `2ebc898f717d90206abe59b91c5e54fbae8744e16d4abe5a521f8588` | PlutusV2 / treasury | archived NFT-162 |
| wayup-ask | `a76f0fb801a29f591e9871576508d85b0b5f3c38774f65032f58fdad` | PlutusV2 / ask | archived NFT-167 |
| flipr-v1 | `ac036d365ea5d81f7cfbffc067a7c519041c79e47b68b0b883b7bd11` | PlutusV1 / ask | archived NFT-166 |
| flipr-v2 | `f16f90ccb2795b16c55e59898203b5126c506c729207192c9760e18d` | PlutusV1 / ask | archived NFT-166 |
| tokhun-v1 | `3f44f789aeeabb8059f56cc358f94e2559f81233df464624d865ee3a` | PlutusV1 / market | #209 |
| cnft-v1 | `a27b0572bf383c751e13597a600538e465bf9f4eb2df497b15101b27` | PlutusV1 / ask | archived NFT-164 |
| [cnft-v2](https://github.com/elRaulito/cnft-delist/tree/417fc51d9c43b36be86e4d4d09f391b90eb695bf) | `483788748bd6129043bfc87fba9c0b5bc7e49b892efdc9dd783e3285` | PlutusV1 / ask | archived NFT-164 |
| [cnft-v3-direct](https://github.com/Canonical-LLC/cnft-io-marketplace/tree/b3be3865cfb5fa4175c06bbae74575896de9023f) | `cb08fd2cf22dc45b23a7ff9c03468d94c93133606ba2abfdc833a76a` | PlutusV1 / swap | archived NFT-164 |
| cnft-v3-escrow | `8ea445f8c91b71a539d276d4fa6002ca2df1d9edac3ceff987d8c7b4` | PlutusV1 / market | archived NFT-164 |
| cnft-v3-exchanger | `438a0728b3fa87565f2afd0d97e3eba82471d98da138cdffb5fe9121` | PlutusV1 / market (owner escrows and counter) | archived NFT-164 |
| [cnft-v3-auction](https://github.com/Canonical-LLC/cnft-io-marketplace/tree/b3be3865cfb5fa4175c06bbae74575896de9023f) | `46940c5c982734e46592c785fe3a2aa56c15327625f11dfa62ef8fc1` | PlutusV1 / market (existing auction) | archived NFT-164 |
| genesis-v1 | `cb40e79f9719a8cccfecce30f77461f456b492e5307231e66157c925` | PlutusV1 / ask | archived NFT-165 |
| [genesis-v2](https://github.com/Canonical-LLC/Genesis-Auction-House/tree/430a413c8b8d5158051d136cc6b543f4818e757b) | `fe762a90c4e7a3c2810f5b4e2b37f96f049c25a9172044e86f23f44e` | PlutusV1 / ask | archived NFT-165 |
| [genesis-v3](https://github.com/Canonical-LLC/Genesis-Auction-House/tree/36af5fd29fd3c714104e0fa13735924fbd0780cb) | `85a51b82cf24be7053565d6189dbda829f16c9c1ebf1ce506965d54a` | PlutusV1 / ask | archived NFT-165 |
| genesis-v4 | `ddfe3afc2489187680a006800475d7781341793ab1432bf7fefb37bf` | PlutusV1 / ask | archived NFT-165 |
| [tokenriot-market](https://github.com/TokenRiot/token-riot-contracts/tree/9b10c035bd9f672d8a171c3a15b66aecdb6cea84) | `387756888f0016dbcdf5a1d77816aca87e666002075cf2221a612cbf` | PlutusV2 / swap | archived NFT-163 |
| [tokenriot-config](https://github.com/TokenRiot/token-riot-contracts/tree/9b10c035bd9f672d8a171c3a15b66aecdb6cea84) | `15b6269723881b5ab53ffaccbd142dbec125cde76abf7fc0ba70f534` | PlutusV2 / configuration | archived NFT-163 |
| [crashr-market](https://github.com/Crashr-io/contracts/tree/e84e8bbc9bc3ea46a7e599a46e2870ec6c26120d) | `1e9fb7b37ebd6b54488031575fc78771d7f921c6b088c891565395eb` | PlutusV2 / swap | #210 |
| [spacebudz-v1-launch](https://github.com/Berry-Pool/spacebudz/tree/3c5dd2b2dfb905d7649c9312563a2ab530867892/src/cardano/market) | `aba3c2914116298a146af57d8156b1583f183fc05c0aa48ee95bec71` | PlutusV1 / market (indexing only) | #338 |
| [spacebudz-v1](https://github.com/Berry-Pool/spacebudz/tree/9b6402fc94b287d0cbb7cabbac3205a430fc5cb1/src/cardano/market) | `0449932f9da0258d220c39f803ceb8e2c45fdc605e8dd42f35558b58` | PlutusV1 / market (indexing only) | #338 |

## Adapter forms

- **JPG V2 Swap:** exact owner and `ExpectedValue` payout maps, full addresses,
  explicit quantities followed by residual wildcard quantities, single-NFT asks
  and existing asset/collection offers. Cancel `C0[]`, Accept `C1[]`. All spending
  scripts must have the same payment hash, including on cancellation. An owned
  JPG V2 ask can fill an existing JPG V2 asset/collection offer atomically; both
  inputs use `C1[]`, irrespective of their ledger input order. The source owner
  is the sole operation body signer and must differ from the offeror. Offer
  proceeds and the distinct source ADA/ancillary-asset refund go to the source
  datum's exact seller address. The refund excludes the sold NFT and never
  increases sale proceeds or the indexed sale price. Listed fills require the
  raw offer residual as economic seller proceeds. When that residual is below
  the current plain-output minimum, the seller output contains exactly 2 ADA
  and a versioned inline marker bound to both consumed order references. The
  current ledger minimum must fit within that floor. The review discloses the
  self-funded seller minimum separately; it adds no proceeds, price or volume.
  Priced historical recognition requires the exact original source refund and
  fixed obligations, retained funding, actual ledger fee and net proceeds proof.
  The strict low-proceeds form additionally binds that exact marker; ordinary
  wallet change cannot substitute for proceeds. Proven fills whose historical
  minimum funding cannot be attributed remain accept activities with unavailable
  prices and contribute no sale or volume.
  A single-NFT source can also request exact named native units, or native
  units together with ADA. The browser and private validator retain raw
  quantities through uint64 maximum and exact empty asset names. Ordered
  recipient obligations, the complete owner-bound source ADA refund and NFT
  delivery are checked separately. Current output minimum funding adds no
  economic price or volume. These purchases use the ordinary V2 service tag
  and private fee authority, without a V1 fee receipt. Canonical settlement
  recognizes that two-signer, single-source purchase separately from a paired
  offer fill. Policy wildcard prices, pointer-address payouts and multi-asset
  source trades use the complete-Value adapters described below.
- **JPG V3 Ask:** ordered ADA payouts and owner, Buy `C0[outputOffset]`, Cancel
  `C1[]`. The exact fee collector receives a BLAKE2b-256 serialized-OutRef datum
  tag; no-datum payouts follow consecutively.
- **Jam on Bread V2 InstantBuy/Offer:** exact full addresses, published treasury
  stakes, withdrawal methods and integer provisions/royalties. Accept uses
  `C0[empty selling-portions list]`, Cancel `C1[]`. One source order is spent at a
  time. New treasury outputs are created; treasury-input reuse is excluded.
  Existing asset/collection offers require a wallet-held NFT. Independent Go
  validation enforces seller proceeds and NFT delivery even where the venue
  validator alone permits a weaker transaction. Seller, royalty, withdrawal
  and offeror addresses preserve valid bounded ledger pointers; ownership
  continues to use their exact controlling payment keys.

- **Wayup V2:** exact deployed `C0[payouts, owner]`. Normal buy uses
  `C0[outputOffset]`, an inline serialized-OutRef hash at the pinned fee address,
  then consecutive ADA-only no-datum payouts. Fee is at least 1 ADA and capped
  at 10 ADA, with the deployed integer gross-up below the cap. Cancellation is
  `C1[]`; the authenticated owner can be a payment or stake key. The API exposes
  `marketOwnerKey` for UI eligibility; builders and Go recheck live authority.
  Migration signs with that source owner and makes the connected payment key
  the new Aggro Ask owner. Operator fee bypasses are never constructed. The
  indexer also recognizes confirmed operator purchases using their distinct
  first-payout marker and records the actual fee-exempt payout price. Self
  transfers do not create sales.
- **Token Riot V2:** `C6[buyer, specificToken]` buys an authenticated `Swappable`
  source using ADA or its exact native payment asset. Policy wildcards require an
  explicit wallet token selection, including a valid empty asset name; no token
  quantity is interpreted as lovelace. The configuration NFT is located and
  freshly resolved at its pinned script, and fees use its actual current datum.
  Exact seller amounts cannot be increased after review; required native-output
  minimum ADA is separate from native consideration. The buyer receives the NFT
  and all source ADA. Existing `Offering` orders are bound to the exact original
  ask outref and datum: filling consumes both orders with `C7` and `C4`, and the
  seller receives the complete offered Value. A wallet-held NFT cannot replace
  that ask. `C0[]` cancellation returns the entire original Value, including
  stale offers. Active-lock recovery uses the distinct `C8[]` branch and its
  current configuration cancellation fee. Finite validity bounds and every
  participating redeemer are independently checked. Atomic migration stays
  disabled; recovery precedes a separate Aggro listing.
- **Legacy V1 recovery:** JPG BuySell/Offers V1, Genesis v1/v2/v3/v4, CNFT
  v1/v2/DirectSale and Flipr v1/v2 have separate versioned datums and owner
  cancel branches. A catalog gate and exact recovery decoder must admit the
  live order before recovery is offered. Recovery is
  service-free, requires one owner signer and one script input, and excludes
  all inline datums and reference inputs. CNFT v2 additionally consumes an
  ordinary owner payment input. Complete source ADA/assets return to the owner;
  wallet inputs fund network fees or minimum-ADA increases. Original tag-102
  constructors and proven bignum-zero encodings survive witness assembly.
- **Legacy V1 purchases/fills:** JPG BuySell, JPG Offers ADA asks and Genesis
  v1/v2/v3/v4
  single-NFT asks support buys with their exact `C0[]` / Offers `C1[]` branches.
  Existing exact/collection JPG Offers support service-free `C1[]` fills.
  Full payout addresses, deployed integer rounding and minimum fees/royalties
  are preserved; aliased payment roles are aggregated before settlement.
  Source escrow is returned separately, and Go requires delivery of the source
  NFT even where the old validator does not. One source and one operation body
  signer are permitted, with no other datum-bearing funding inputs.
- **Jam on Bread V1:** the six-field deployed form uses full seller and royalty
  addresses. Buy is `C0[]`; owner recovery is `C1[]`. Fee and royalty thresholds
  use the original integer rules. Seller proceeds and source ADA occupy one
  seller ledger output, while review amounts separate the two components.
  Aliased payout roles share one full-address output. This validator forbids a
  datum on every public-key output: its service output is untagged only inside
  the independently authenticated JOB buy context with the source-bound private
  fee receipt. That exception never applies to another adapter. Typed owner
  recovery returns the complete Value even when economic fields prevent a buy.
  A buy requires exactly one unit of the datum-named NFT; incidental source
  tokens return in the same mandatory full seller output. They are not offered
  or traded members. Full pointer seller/royalty addresses preserve the original
  ABI. The nominal price excludes output minimum funding and the returned source
  ADA; confirmation discloses those separately without subtracting escrow twice.
- **Flipr V1/V2 purchases:** the pinned V1-language programs use
  `C0[]`, with royalty units per thousand and a 20-per-thousand venue share.
  V1 payout inequalities require rational ceilings; V2 uses integer floors and
  splits the venue share between its fixed key and datum fields eight/nine.
  The ADA-only purchase subset bounds royalties at 980 and the extra fee at 20;
  broader recovery decoding remains separate. Neither program sets a one-ADA
  payout floor. Current compact-output minima are applied to every distinct
  recipient before review, and the reviewed funding total includes those top-ups.
  Construction and Go independently require the exact source NFT, one buyer,
  NFT/receipt delivery and the separate complete source refund of ADA and
  incidental native units to the maker. V1 does not
  check its source NFT itself; V2 does not enforce buyer signature or delivery.
  The V2 native-price, browser-construction and accounting modules keep payment
  quantities in the exact datum unit,
  with floors for its native seller, royalty and fee obligations; minimum ADA
  is additional output funding. Its complete redeemer constructor dispatch has
  only buy and owner cancel branches. A published profile gate still controls
  runtime admission of each form.

The enabled action catalog includes JPG V2 buy/unlist/migrate/accept/cancel,
JPG V3 buy/unlist/migrate, JOB InstantBuy buy/unlist/migrate, JOB Offer
accept/cancel, Wayup buy/unlist/migrate, Token Riot buy/unlist/existing-offer
accept/cancel, compatible CNFT direct and legacy buy/recovery/offer actions,
CNFT auction settlement and Activity redemption, and the verified legacy owner
recovery and purchase/fill actions above. The catalog booleans remain authoritative
for each exact deployment and form. The reviewed limits are two JPG V2 orders,
ten JPG V3/Wayup sources, and sixteen explicitly selected same-owner CNFT
Escrow cancellations. Other adapters retain their individual or exact-pair limits. Final aggregate execution
budgets, reserved wallet/private witnesses, size, minimum fees and collateral
must also fit current protocol limits. An unavailable execution limit fails
closed. Larger V2 batches remain disabled.

An approved profile action remains conditional on strict decoding, authenticated
datum availability, ownership, exact value and composition. Empty native asset
names are valid bytestrings, distinct from missing/malformed fields.

Hash-datum witnesses retain their authenticated original CBOR slices through
integrity hashing, final evaluation and CIP-30 key-witness assembly. Supported
forms include nonpreferred one-, two-, four- and eight-byte length headers, bounded
chunked bytes, wide scalar integers, bignums and both constructor encodings;
the SDK still decodes the semantic Plutus data. The wire reader bounds bytes,
nesting and node count before parsing. Non-Plutus values, duplicate semantic
map keys and malformed chunks fail closed. Wallet assembly replaces only key
witnesses and retains the original body, scripts, datums, redeemers and
auxiliary data. A bounded semantic decoding copy normalizes wide length headers
for the SDK, while authenticated datum hashes, integrity hashes, evaluation and
signing retain the original wire bytes. Nested duplicate map keys are rejected
by semantic Plutus equality, including maps whose entries use another order.

Genesis v1/v2 support strict ADA buys, full owner recovery and separate Aggro
relisting. Its exact published program uses six fields: policy, asset
name, price, seller payment key, inverse fee denominator and fee payment key.
Buy is `C0[]`; owner cancellation is `C1[]`. Fees are
`max(1 ADA, floor(price * 10 / denominator))`; seller proceeds are at least
`max(1 ADA, price - fee)`. A shared seller/fee recipient must receive at least
`max(2 ADA, price, fee)`. There are no royalty fields or native offer branch.
The adapter rejects trailing fields even though the deployed decoder ignores
them. Cancellation checks authority only in the program, so independent
validation still requires the entire source value back to its owner. Purchases
retain the existing private quote/native receipt boundary and one buyer body
signer; recovery precedes a separately reviewed Aggro listing. Genesis v3/v4
use their separate eight-field royalty-bearing form. V4's complete deployed
program has the same relevant semantics as V3, with a different trace string;
its hash, original wire witnesses and execution vectors remain independently
pinned. None of these four validators has a native offer branch.

CNFT V1/V2 retain positional seller, fee and royalty outputs, including their
original integer rounding and final Boolean escrow field. These outputs cannot
be merged or topped up. V3 DirectSale uses its own Value/deadline datum and
single-actor context. Its Exchanger outputs and Activity mint must match the
exact datum and applied policy program. The upstream
Activity policy `9902279d9e834859a5fca5b9a334d070aa1ae686be2f49407aae5ea9`
admits the DirectSale deployment; the observed applied variant
`525da7e55559e091dd6ed93c115c4b7d53c6416bc7de07af9587daee` admits different
spending hashes. The latter policy's extra input requirement conflicts with the
DirectSale single-script-input rule; it cannot authorize this DirectSale buy.
Escrow cancellation burns its authenticated BidMinter tokens. Existing Exchanger
Activity redemption is permissionless: it consumes selected original owner
escrows and the current authenticated counter, burns exactly the matching
Activity, and transfers counter-funded rewards to the original owners. Reward
assets are transferred, not burned; every other source and counter asset is
returned or retained in its exact source partition. Escrow's coupled
auction acceptance cannot be presented as a standalone wallet-NFT offer fill.
These distinct branches do not inherit one another's catalog approval.

Owner-only recovery is separate from sale decoding. The JPG V2/V3, JOB V2 and
Wayup recovery decoders handle bundles, token escrows and economically invalid
orders using a minimal typed datum, authenticated owner and complete source Value.
Malformed typed payout/withdrawal structures still fail before recovery.
`recoveryOnly` never supplies a zero-price purchase, offer acceptance or floor.
JOB owner recovery preserves valid pointer addresses with the same authenticated
payment key. Typed pointer data outside representable address bounds retains
payment-key-only recovery to its enterprise address.
Wayup recovery retains payment-or-stake authority. An authenticated matching
payout supplies the full key-payment refund address. Beneficiary-only buy
refunds use the datum owner enterprise address; stake-key recovery still needs
a matching payout credential and never guesses payment ownership. Typed payout
amounts need not qualify for a sale; recovery returns the original Value and
never produces sale or operator-purchase accounting evidence.

## Atomic composition and explicit separate reviews

The following exact sets support `buy` and `unlist` in one body. Every order
permutation preserves each contract's output offset, tag and datum witnesses.

| Profiles in one transaction | Count limits |
| --- | --- |
| Aggro + JPG V3 Ask | At most ten sources total |
| Aggro + Wayup | At most ten sources total |
| JPG V3 Ask + Wayup | At most ten sources total |
| Aggro + JPG V3 Ask + Wayup | At most ten sources total |
| JPG V2 Swap only | At most two sources, same payment script hash |

Aggro unlisting requires the ordinary transaction service quote even when other
sources are foreign. Foreign-only unlisting remains service-free. A mixed buy
has one service charge for the whole selected batch. Each source's authenticated
price, sale split, original escrow and NFT deposit appears in the review;
source escrow is subtracted once when calculating new wallet funding.

| Existing offer contract | Eligible NFT source |
| --- | --- |
| Aggro Bid | Wallet-held NFT or Aggro Ask |
| JPG V2 Swap | Wallet-held NFT or owned JPG V2 Swap ask |
| JPG Offers V1 | Wallet-held NFT |
| JOB Offer | Wallet-held NFT |
| Token Riot Offering | Its exact original Token Riot ask, consumed in the same reviewed pair |

JPG V2 rejects other spending-script hashes. Aggro Bid authenticates its pinned
Ask script. JOB and V1 paths retain their one-source/context restrictions.
Token Riot has its separate exact-target paired protocol. None of these rules
can be replaced by a generic cancel-then-fill transaction. Other combinations
stay unavailable and explain that recovery and acceptance need separate reviews.

The cart lets the user choose an exact outref subset for a review. It never
automatically partitions a cart or opens the next transaction. Pending status
and explicit retries use the saved original signed subset; confirmation removes
only those outrefs, preserving unselected sources and later additions.

## Preparation, confirmation and signing

`POST /transactions/prepare` resolves live foreign terms before review, including
service-free cancellation and offer acceptance. The public API forwards a typed
intent/wallet request to the private validator. Preparation cannot sign or
submit. Go authenticates outrefs, profile, raw datum and source value, then
converges each output's current protocol minimum ADA using its actual wire form.
Equality-constrained seller legs are rejected when below that minimum. Buy/migration obtain the
Aggro fee quote after preparation. Pure foreign unlist, offer cancellation and
acceptance are service-free and cannot obtain Aggro fee authority. Existing
chain/release/trading readiness gates still apply.

The browser independently authenticates the script and live data and compares
its entire settlement with prepared terms. Changed payouts/minima require a
fresh review. Hash inputs remain hash inputs. Original datum CBOR, datum hashes,
`scriptDataHash`, cost models, fees, collateral, execution budgets and the exact
final evaluated/returned CBOR are bound together. Wallet witness assembly
preserves body hash and original datum encoding. Every foreign adapter evaluates
the exact returned CBOR and verifies all declared execution budgets after the
SDK finishes balancing.

Go independently checks inputs, script/hash/language/witnesses, signing
authority, conservation, every recipient/amount/asset/datum, ordered tags and
redeemers, minimum outputs, budgets and confirmed amounts before CIP-30.
Submission repeats validation and authenticates signatures. Pending/retry flows
reuse the original body; wallet/network changes fence late responses.

Legacy charged buys require the approved `holder-v1` release and a private fee
quote, including when holder discounts reduce service to zero. Their V1 context
contains only the buyer's required body signer. A native `requireSig` minting
policy makes the pinned private fee key's actual signature mandatory without
exposing a second body signer to V1. The policy hash includes the native language
prefix; its one receipt name is BLAKE2b-256 of UTF-8
`aggro-fee-authorization-v1:<lowercase-source-tx-hash>#<decimal-index>`.
The one minted receipt is delivered beside the bought NFT. Go binds that mint,
script, source and recipient before authorization and checks exact valid wallet
and fee witnesses after signing and on durable retries. The fee key cannot
control wallet funding, collateral or holder proof inputs.

The buyer receives a persistent fee receipt that other wallets can display;
burning it also requires the private authorizer. The confirmation discloses this
asset, and its actual minimum ADA is included in `nftDepositLovelace`. Collectible
selectors exclude only receipt policies derived from the current approved key
and reviewed [key history](../backend/registry/fee-authorization-history.json);
ordinary wallet value accounting and return keep those assets. Before rotating
an approved fee key, archive the previous key under its network in that reviewed
file so old receipts remain classified. Synthetic fixture keys must never become
production receipt identities.

V1 buys consume qualifying holder evidence as ordinary wallet inputs and return
the complete assets to verified active change. Those input keys require actual
wallet signatures, without adding V1 body signers. References and inline datums
remain prohibited. The service output uses the hash of the canonical ServiceTag
without an extra datum witness. Other transaction paths keep their existing
signer and inline-tag rules; new listings and offers still use Aggro.

`marketTerms.payouts` contains authenticated payout details. Mixed Aggro terms
separate financial components even where one tagged seller ledger output
combines proceeds and returned source ADA. Separate scalar financial fields
also handle merged JOB treasury outputs:

| Field | Meaning |
| --- | --- |
| `sellerLovelace` | Seller proceeds, excluding a returned listing deposit on buys |
| `royaltyLovelace` | Underlying collection royalty component |
| `venueFeeLovelace` | Venue obligations plus fresh-treasury minimum funding beyond the royalty component |
| `depositLovelace` | Returned deposit component, or new Aggro deposit for migration |
| `escrowLovelace` | Actual ADA already in the consumed source input, including Aggro in mixed bodies |
| `nftDepositLovelace` | Actual ADA accompanying the receiver's NFT output |

Buy totals subtract actual source escrow, not a normalized refund. Offer fills
show seller credit and additional wallet funding separately. Listed fills show
the original source refund as information, apart from offer sale proceeds.
Migration shows
the ask as information and any deposit increase as a debit. Network fees are
additional. JOB's fee row explicitly includes required new treasury funding.

CNFT confirmation separates source-derived economic consideration from complete
ledger outputs. A combined owner payout can include sale proceeds, returned
escrow and native residuals; only its economic component counts as seller
proceeds. Informational ledger rows disclose full Values and protocol escrows,
while additional wallet funding covers output minima and Activity escrows.
V1/V2 fixed payout positions remain exact. A fully burned witness token has no
remaining Value entry; input-plus-mint conservation removes zero net units while
retaining strict asset matching for every payout.

Native consideration is represented by `priceAssets` for exact multi-asset
listing prices, `nativePrice` for exact/policy-wildcard prices, and `amountAssets`
for offer or activity amounts. `marketTerms.payouts[].assets` names every native
recipient transfer using full units and integer quantities. A wildcard requires
an explicit eligible wallet token selection in `selectedPaymentUnit`. Raw native
quantities never become ADA, guessed decimals, a collection floor or ADA bid
depth. Mixed prices display their actual ADA and native components separately.
`Sale.priceAssets` and activity native fields retain the same distinction.
JPG V2 complete-Value native/mixed orders use the source-bound cart flow below.
Other native/mixed orders and recovery-only sources retain their individual
action entrypoints and remain excluded from purchase cart restoration/review.

Wallet listing discovery accepts at most 200 validated payment-address hints.
The server derives enterprise projections and owner payment keys and retains
the original seller, source outref and recovery metadata in its response.
Public discovery and shared staking credentials never grant spend authority;
live preparation and wallet signatures still prove the controlling payment key.

## Admission boundaries and proof owners

| Scope | Boundary / issue |
| --- | --- |
| JOB legacy V1 | Byte-pinned purchases and typed full-Value owner recovery are admitted. Exact private receipt/untagged-service checks, browser V1 evaluation and final-body mutations constrain the service exception to this authenticated source; archived NFT-162 |
| Token Riot active-lock exits, paired-ask offers and token prices | C8/current-fee lock exit, exact-target C7/C4 existing-offer fill, target-free cancellation and native C6 buys are admitted. A bound ask/offer pair is one operation with two mandatory inputs; the single-operation cap is retained. Final-body, config, quote and Value mutations are rejected; archived NFT-163 |
| CNFT V1/V2 and compatible Direct/Escrow/Exchanger forms | V1/V2 buy and owner recovery, compatible DirectSale buy/fill/cancel, Escrow cancellation and Exchanger redemption are admitted with exact protocol, browser/private-validator and fee-authorization checks. Exchanger counters are dependencies selected by authenticated datum, never owner orders; archived NFT-164 |
| CNFT DirectSale with Activity `525da7…` | The pinned policy requires a companion input incompatible with DirectSale's single-script-input rule. This combination cannot be constructed; archived NFT-164 |
| Genesis House V1/V4 | Exact deployed-program, original-wire, private receipt-authorized purchase, full owner recovery and separately confirmed Aggro relisting are admitted; no offer or atomic migration branch is inferred; archived NFT-165 |
| Flipr V2 native prices | Exact native prices, empty asset names, complete source ADA refunds and typed C1 recovery run through the browser, private fee authorization/validation and raw native accounting. The pinned program has only buy/cancel branches; offer creation/fills and atomic migration do not inherit those capabilities; archived NFT-166 |
| Wayup operator authority and complete raw sources | Operator authority is a separate administrative branch. Complete raw basket purchases and matrix-approved batches bind original obligations and source refunds. Typed bundle/token-escrow recovery preserves payment-or-stake ownership, the authenticated full refund address and full Value through browser/private validation. Missing owner-bound refund addresses fail closed; archived NFT-167, archived NFT-174 |
| Tokhun | Verified unsafe: the exact pinned mainnet validator does not authenticate ownership, prices, payment or delivery. No external authenticated order protocol is available. All trading and recovery actions are disabled; #209 |
| Crashr | No authentic mainnet deployment binding is available for the audited source hash. An exact first-party deployment publication or authentic mainnet outref is required; #210 |
| Eight-byte datum container/bytestring length headers | Bounded semantic decoding and original-wire preservation run through authentication, browser balancing, deployed-program evaluation and private final-body validation; archived NFT-171 |
| Other mixed profile sets and listed-source offer pairs | Exact action-specific deployed-body and independent settlement proof; archived NFT-173 and the respective venue proof owner above |
| Listed JPG V2 offer proceeds needing minimum-ADA top-ups | The strict form binds a versioned source-bound 2 ADA seller output and exact source refund. Historical sale attribution additionally requires retained funding, actual fee and net proceeds proof. Proven fills with unattributable minimum funding retain an accept activity with unavailable price and no sale or volume; archived NFT-174 |
| JPG V2 exact native and mixed prices | Single-NFT purchases preserve exact named raw native consideration, full source ADA refunds and separate current minimum funding through browser construction, private fee authority and canonical accounting. Policy wildcards, pointer payouts and source baskets use the complete-Value adapters below; archived NFT-160, archived NFT-174 |
| General priced bundles and swaps | The admitted complete-Value adapters bind raw source baskets, every ordered obligation and exact final-body allocation. Protocol and capacity limits remain source-specific; archived NFT-174 |

No cart is silently partitioned, signed or submitted. V1 cannot combine inline
datums/reference inputs with Aggro creation. Token Riot returns the complete
source Value to its authenticated owner during recovery, with the distinct
active-lock fee when the C8 branch applies. Purchases and paired fills use the
original program's distinct complete-Value delivery rules. These profiles cannot claim atomic migration.

## Confirmed recovery and separate Aggro listing

The asset page and owned-wallet cards expose **Migrate in two steps** for NFT
asks on approved JPG BuySell/Offers V1, Genesis, CNFT, Flipr and Token Riot
profiles. Cards and compact feeds link to that asset flow. Staged
descriptors without verified cancellation remain unavailable; existing offers,
bundles and coupled orders do not gain relisting authority. An active-lock exit
uses its separately admitted cancellation branch; it cannot inherit an ordinary
unlocked cancellation plan. Every source is prepared and checked live before signing.

1. Choose a new positive ADA price for the Aggro listing and explicitly review
   the ordinary service-free recovery. Native-priced sources start with a blank
   new price; that unsigned choice may survive reload, but recovery review and
   signing require the user to enter a positive price. The existing deployed cancellation program returns the full source
   Value to its owner. V1 recovery has no inline datums or reference inputs.
   Wallet funding pays its network fee independently of the returned deposit.
2. Persist the original recovery CBOR/body hash, source outref, unit, wallet,
   network and planned price before submission. Acknowledgement or a timeout is
   not confirmation. Status checks never build or sign; an explicit retry sends
   only the saved body/witnesses. An expired-unspent proof permits a fresh review.
3. Rederive the exact owner refund output from the original CBOR. A fresh
   authenticated node lookup must find that same body-hash/index, full address,
   ADA and all ancillary assets, without a datum or reference script. Fresh
   CIP-30 UTxOs must contain the same complete output. This node proof establishes
   inclusion even when Kupo's wallet-output view lags. A replacement output
   containing the same NFT cannot substitute for it.
4. Explicitly open a second Aggro listing review. `TxBuildListItem.sourceUtxo`
   binds the recovered outref; `/transactions/prepare` checks current ownership
   and returns `maxRoyaltyBps` from the current registry. Preparation supports
   only one quantity-one NFT for this constrained operation. The review displays
   that ceiling, chosen price and a fresh private service quote. Browser build
   and Go validation/submission independently require that exact input and the
   still-current ceiling. A changed registry requires a new review.

The two confirmations produce separate wallet intents and network fees; step
two is never automatically signed or submitted. Rejecting or closing its review
retains completed recovery. The user can keep the NFT in their wallet after a
fresh ownership check. The returned deposit remains wallet value; the Aggro ask
has its own minimum ADA and service fee.

Progress lives in this browser tab's session storage, separately from the signed
transaction retry journal. Its bounded source record retains the complete original
Value, raw price and obligations, source identity and maker authority. Reloading or
refreshing the asset from listed to unlisted preserves the workflow, including
owners using payment-key pointer addresses. Original CBOR is rechecked on restoration;
stored flags are progress hints, not ledger or ownership evidence. Operation and
revision checks prevent delayed responses from replacing newer progress.
Wallet/payment-address/network/provider changes invalidate active reviews,
including away-and-back switches; reconnecting the controlling wallet can resume
saved progress after fresh node and wallet checks. Full bounded CIP-30 address
sets support owners whose payment key differs from the change key. Corrupt or
unresolved signed records block replacement signatures rather than guessing
success. New listings and offers remain Aggro-only.

A qualified Token Riot C8 locked recovery also retains a bounded review receipt
with the exact configuration outref and ordered cashier output. Restoration
checks that receipt against the saved body, source Value, owner return, signer
and redeemer without substituting a newer configuration. The receipt is a
projection of the reviewed transaction; live preparation and independent private
validation authenticate the configuration and remain mandatory before signing.
Withdrawal review permits only the exact complete maker return: unlisting keeps
original obligations, while offer cancellation removes target trade obligations.
Trade and offer-fill reviews retain their original exact terms.

Deploy the matching transaction API/authorizer before exposing this frontend;
older preparation cannot authorize exact-source listings. No schema migration,
history replay or activation is implied by staged orchestration itself.

## Indexer, verification and rollout

Understood orders store exact profile/address/terms. Unknown schemas are not
quoted using generic field guesses. Sale/acceptance classification requires the
matched ABI, authenticated datum, confirmed redeemer and full payout/NFT proof.
Unknown spends remove consumed book entries without manufacturing sales/volume.
Legacy JPG offer fills additionally require exactly one retained canonical body
signatory from Ogmios `requiredExtraSignatories`. Residual seller ADA must reach
that actor's payment credential, separately from any fixed fee/royalty it is
already owed. Extra wallet change cannot substitute for seller proceeds. Missing,
ambiguous or inconsistent historical actor evidence leaves the fill unproven.
Receipt policies from the current approved release and reviewed key history are
excluded from book and sale targets across all venues; ancillary receipt assets
and raw ledger value remain retained.
Token Riot historical `C6` buys use the exact reference outrefs retained with the
successful spending transaction. Original configuration datum bytes/hash,
script address and configuration NFT quantity are authenticated from retained
outputs, using `(slot, transaction index)` for creation and consumption bounds.
Same-block updates therefore cannot substitute a later configuration. A bounded,
repeatable-read lookup proves seller/venue/royalty outputs and distinct buyer NFT
delivery; absent or inconsistent historical evidence produces no sale. It never
queries today's configuration. Live construction still resolves the current
configuration separately.

Migration `024_historical_reference_inputs.sql` adds nullable historical reference,
body-signatory and ordinal evidence; existing rows stay unproven. The versioned watch fingerprint
requires a reviewed canonical replay under [the recovery runbook](indexer-recovery.md)
before existing coverage can be reused. The replay must include the configuration's
creation, not only its buy transaction (the retained mainnet vectors use a
configuration created at slot `106195598`). Do not patch the cursor fingerprint,
copy a live configuration into history or reset production history in place.
Fresh ingestion and rollback preserve the same evidence and sale/volume
idempotency. Deployment, replay/cutover and operator activation are separate gates.

### SpaceBudz.io marketplace (indexing only)

The SpaceBudz.io V1 market trades only SpaceBudz (policy `d5e6bf05…13d4cc`).
Aggro records its listings, bids and sales but exposes no trading action: both
profiles keep every action gate closed. The protocol overview API therefore
reports the venue `disabled`; the storefront's protocol page shows it as
"Coming soon", with its listings and sales, because trading is planned (#344). Two instances share one validator source
and differ only in compiled parameters. `spacebudz-v1-launch` (10–18 Oct 2021)
uses bid-token policy `6bec713b…` and `spacebudz-v1` (from 18 Oct 2021) uses
`800df05a…`.

- **Datum** `TradeDatum`: `StartBid` `Constr 0 []`, `Bid` `Constr 1 [TradeDetails]`,
  `Offer` `Constr 2 [TradeDetails]`, with `TradeDetails = Constr 0 [owner key,
  ASCII bud id, requested amount]`. `Offer` (holding exactly that SpaceBud, at
  least 70 ADA) is a listing. `Bid` (holding that bud's bid token, requested
  amount 1) is an asset offer for the locked lovelace. `StartBid` is not an order.
  Seller and offeror come only from the datum key; the label-406 owner address
  is unauthenticated metadata and is ignored.
- **Datum source.** Order transactions publish the hash-only datum in metadata
  label 405 (output index → datum CBOR) and none in the witness set. History
  decoding admits such bytes only for a SpaceBudz script output whose datum hash
  equals their blake2b-256; malformed or absent metadata is ignored, never fatal.
- **Sales.** Redeemer `Buy` (`Constr 0`) on an `Offer` is a sale at the requested
  amount; `Sell` (`Constr 1`) on a `Bid` is an accepted bid at the locked
  lovelace. Both require the sole retained body signer (buyer for Buy, seller
  for Sell), the SpaceBud reaching the buyer's payment key, and the validator's
  `correctSplit` to the seller and fee keys (at or above 400 ADA 1.6% + 0.4% +
  0.4%, else 2.4%). The launch validator checked each input separately, so one
  payment could cover two buys, and a `BidHigher` beside a sale could reuse the
  seller's output as the outbid refund: a sale is proven only when it is the
  transaction's sole Buy/Sell spend and every other redeemed input is a retained
  SpaceBudz `Cancel`. `Cancel` and `BidHigher` follow the generic
  unlist and bid-cancel paths with no price or volume.
- **Coverage and activation.** The addresses live in
  `backend/registry/venues-gated.json`, outside the watch set and its
  fingerprint, so merged code keeps the installed cursor valid. SpaceBudz
  outputs were never retained, so the owner arms the bounded
  `venue-history-backfill` (see [operator capabilities](operator-capabilities.md)).
  The broker's discovery worker then re-reads from block 6352817 (the block
  before the first SpaceBudz transaction) to the cursor at arming, keeping only
  these addresses' outputs, their spends, transactions and referenced datums;
  the primary walk yields until it finishes. Each page is one fenced commit, so
  a failure resumes from the last committed block. The final commit compares
  the observed Buy/Sell candidates with the armed bounds: inside them it moves
  the cursor to the extended fingerprint in the same transaction, and the market
  engine then indexes the venue from retained history; outside them the cursor
  keeps the base fingerprint and the walk resumes without the venue (a warning
  logs the counts; re-arming re-reads idempotently). Activation also waits
  while a metadata repair is pending. Gated addresses join in ordered stages
  (`stage` in `venues-gated.json`; the 2021 contracts are stage 1). Stage N arms
  only from the fingerprint of stages 1..N-1 and activates only its own
  addresses, so a later stage never changes an earlier stage's fingerprint. A
  stage whose contracts start after the covered slot arms with an empty range
  (resume = cursor) and activates in its first commit without a chain read.
  Never move an address between stages or edit an activated stage. Activation
  cannot be undone by an image rollback: a binary without that stage refuses
  its fingerprint.

Migration `026_historical_transaction_value.sql` retains nullable transaction
mint Values, mint redeemers and validity slots for source-bound CNFT settlement.
An empty known Value or unbounded interval differs from missing evidence.
Validity bounds retain the ledger's full unsigned 64-bit slot range; settlement
converts bounds to milliseconds with arbitrary-precision arithmetic. Negative,
fractional, null and out-of-range bounds remain malformed evidence.
Historical rows remain NULL; the migration does not backfill or replay history.
DirectSale accounting requires its exact Activity mint, output datums, deadline
and source refund. Native quantities are recorded separately from actual ADA.
Owner cancellation and Exchanger recovery never create a sale.

Concurrent migration `027_market_order_owner_key.sql` indexes authenticated
owner-key projections for bounded public wallet discovery. Apply it using the
concurrent migration procedure; its lookup result is not transaction authority.

Deploy the matching Go API/authorizer/indexer before the new frontend. Older
browsers may ignore optional order fields; new preparation requires the matching
server. Public bytecode/provenance and historical witnesses are under
[`packages/tx/test-fixtures`](../packages/tx/test-fixtures) and Go Cardano testdata.
Protocol modules independently implement public ABI/math. JOB upstream also has
a NOTICE covering treasury/stake choices; retain published protocol destinations
and consult that NOTICE when using its SDK/source.

`bun run test:integration` with `GO_TEST_BINARY` set exercises browser construction,
actual pinned deployed programs and independent Go preparation/validation.
`bun run test:unit`, `bun run typecheck`, web lint/build and Go race tests cover adjacent
behavior. Persistence tests require a guarded loopback PostgreSQL database
named `aggro_go_ci`. Local evaluation/synthetic witnesses do not establish
mainnet settlement, deployment readiness or operator activation. See
[deployment gates](deploy.md).


### Complete source Values and raw payment choices

`marketOrder` identifies the immutable network/profile/outref, original datum
hash, complete source Value, maker authority, refund address and ordered payment
obligations. Prepared source allocations partition the original Value exactly;
explicit ordinary-wallet supplementation is separate. A focused asset row is a
projection of that canonical order, with its own `projectionId`. Its price is
the complete order total (`priceScope: order`), including on asset and policy
history pages. Membership never allocates a bundle price to an individual NFT.
NFT floor, best-bid and top-sale comparisons exclude these order totals.
An ordinary singleton may also carry a manifest for complete-source review. It
retains `priceScope: asset` only when its sole offered or requested quantity is
one, the independent catalog proves that unit is an eligible NFT, and its
consideration is only ADA. For named-NFT protocols, incidental source assets
returned to the maker do not become offered assets. An exact or single-policy
one-unit offer follows the same catalog requirement. Requested or source
quantity one alone never establishes uniqueness. Collection floors/bids and
single/batch resolution apply this rule even when catalog metadata arrives
after the source; confirmed singleton sales retain one scalar price and volume
total. Basket, native/mixed, recovery and unknown-supply orders remain outside
these NFT price comparisons.

JPG V2 complete-source asks retain every native unit and raw quantity. Named
payments and policy-wildcard quantities are additive at each original full
recipient address. `selectedPayments` chooses exact raw native units for each
ordered payout/policy pair; the wallet must fund named and wildcard quantities
together. ADA-only source offers keep `offered: []`, expose every requested
target, and require all of them to be delivered. Their public gross amount is
the complete ADA escrow; seller proceeds are escrow minus the original ordered
ADA obligations. New output minimums are additional funding, not proceeds.
No requested quantity, including one, establishes NFT classification.
An original ADA-only recipient may use a connected taker payment key, including
another original stake address. Its fixed ADA remains an ordered protocol payout
and is credited once in confirmation, separately from residual seller proceeds.
The maker and every native exact/wildcard recipient remain distinct from all
connected taker keys. Historical financial proof adds every original ADA
obligation to that taker authority to the residual proceeds and source refund;
one output or pre-existing change cannot pay multiple roles.

JPG V3 complete-source asks use only the published ordered positive ADA payout
ABI. The mandatory tagged fee follows the exact integer division order, even
when the economic fee rounds to zero and its physical output needs minimum
funding. Every raw source member is delivered and the full source ADA is
refunded independently. JOB InstantBuy and Wayup basket adapters retain the same
complete-Value distinction. JOB V2 InstantBuy owner unlisting also preserves
connected mainnet key funding with an authenticated inline datum. This exception
comes from the exact C1 owner-exit plan and is rederived at final validation;
it does not admit hash datums, reference scripts, foreign keys, buys or offer
fills. The browser keeps collateral datum-free. Existing JOB offers return all
incidental native escrow to the maker separately from the incoming requested target; a target
matching a maximum-quantity escrow unit must use multiple physical outputs.
Beneficiary-only JPG/Wayup payouts use the authenticated owner enterprise address
for source ADA refunds when no exact owner payout address exists.

Logical requested, native consideration and traded-target quantities may sum
across at most 256 outputs, up to `256 * (2^64 - 1)` per unit. Each source,
offered-source quantity and physical output remains bounded by `2^64 - 1`.
The browser and private planner split larger logical payments into physical
outputs; this never authorizes a larger ledger Value. Actual serialized size,
execution budgets and output minima still constrain a transaction. Confirmation
has a separate bounded allowance for payment, delivery, refund and funding rows.

Atomic migration accepts one original owner source and one to ten explicit new
Aggro targets. Each selected NFT needs a separately chosen positive ADA price,
one fresh globally unique live unit and a current royalty ceiling. Receipt,
reference and fungible token units cannot become Aggro asks. All unselected
source assets and the complete source ADA return to the active owner wallet.
The service quote counts the newly created asks, while purchase quotes count
consumed source orders. V1 sources retain the separate confirmed recovery and
Aggro relisting workflow.

Pointer addresses retain their exact ledger bytes throughout full-recipient
comparisons, datum conversion, collateral, wallet matching and final outputs.
The pinned Evolution SDK uses the checked-in Bun patch (`patchedDependencies`); frozen-lockfile
installation applies matching runtime, source and declaration fixes.

Migrations `028` and `029` add atomic raw membership projections and nullable
canonical ledger fee evidence. Historical recognition requires authenticated
source bytes, canonical inputs/redeemers, complete retained funding Values and
the appropriate native mint/burn proof. Missing ordinary inputs may be resolved
only from exact outrefs in already retained creator transactions. Existing
history without the evidence stays unknown until canonical replay supplies it.
The actual [Ogmios transaction fee](https://ogmios.dev/typescript/api/interfaces/_cardano_ogmios_schema.Transaction.html)
is retained as ADA lovelace. Input/output differences may include deposits or
withdrawals and cannot stand in for that fee. Offer accounting proves new raw
target delivery and seller net ADA acquisition, without counting old wallet
change or arbitrary output padding. Unbound historical minimum-funding effects
prevent financial attribution. A JPG fill with independently proven complete
source consumption, native acquisition, recipient obligations and ADA
conservation still records an accept activity with its original manifests and
raw members; its price is explicitly unavailable and it creates no sale or
volume. The paired source is not separately recorded as a cancellation. Current
private preparation still binds and validates exact executable minima. Rollback
and replay preserve the canonical activity and any proved economic total.

### Existing CNFT auctions

The exact published V1 Auction `46940c…8fc1` and Escrow `8ea445…c7b4`
programs support existing-order progression through `settle-auction` only.
The catalog keeps buy, unlist, migrate, offer fill and new-order creation off
for the Auction profile. New listings and offers remain on Aggro.

`collect-bids` consumes the original auction and one to sixteen explicitly
selected, currently live bound Escrow bids. Its complete requested Value,
original bid time, BidMinter witness, refunds and auction continuation are
independently authenticated. Collection is permissionless and keeps assets
locked; it emits `update-auction` with zero sales volume. Selection size is an
input bound; actual program execution limits can require a smaller batch.
`close` is a separate permissionless operation strictly after the authenticated
batcher deadline. A winning close delivers the complete advertised Value to the
current winner and records one winning-bid total with all advertised members.
A close without a highest bid returns the source to its seller. Emergency
recovery requires the exact datum emergency payment key and refunds the highest
bid before returning the remaining source. Recovery never creates a sale.

The typed auction and bid state accompanies each canonical original-source
manifest. Preparation binds every source independently to exact allocations.
Original Boost holdings go to their authenticated protocol recipient; when the
same asset is advertised, the complete advertised membership remains visible
and a separate native `walletFunding` row identifies the required actor funding.
The source partition is never relaxed to conceal this overlap.

`GET /listings/{id}/auction-bids?cursor=…` uses requested-asset membership and
bounded 32-candidate keyset pages, then authenticates current ledger sources and
original datum preimages. A page may be empty after filtering spent or
incompatible bids while still returning `hasMore` and `nextCursor`; clients must
use that cursor to continue. Bid discovery does not create or automatically
collect bids. The UI loads bids explicitly, selects existing sources, and uses
the normal prepare/review/validate/signing flow for each action.

Historical recognition reconstructs every participating script input, actor,
redeemer, mint/burn, original datum and ordered settlement output in one retained
canonical snapshot. Missing ordinary funding may be hydrated only from its
already-retained creator transaction. Current ledger state cannot complete old
settlement evidence. Exact native conservation, recipient/refund partitions and
Activity escrow preimages are checked before an aggregate sale is admitted.
Synthetic exact-program and retained-body fixtures do not establish historical
mainnet settlement or operator activation.

### CNFT raw source selections

Legacy V1/V2 and compatible DirectSale orders expose a canonical original-source
manifest, complete selectable native source Values and ordered positive fixed
recipient obligations. DirectSale has no authenticated ask/offer advertisement
bit; compatibility display kind and representative quantity never replace its
fixed payouts or the actual reviewed source partition. Zero fixed payout rows
remain in authenticated datum/program evaluation and are omitted from economic
obligation review as no-ops.

Purchases require explicit nonempty raw source quantities; an existing offer can
select an explicit empty array for ADA-only proceeds. Unselected native source
units return to the maker. Original Boost holdings retain their authenticated
protocol recipient. Active and reviewed historical authorization receipt units
remain in full source/refund Values while excluded from selectable membership.
Source/wallet changes and wallet refresh invalidate prior choices and open
reviews. Preparation, browser construction and private validation independently
bind the same original source, obligations, explicit choices and per-source
allocations. All new orders still use Aggro.

Recipient/funding native totals use the bounded aggregate domain. Individual
original Values and each physical output remain Word64. Same-recipient native
aggregates are split into physical outputs before minimum-ADA funding; actual
transaction size and execution budgets remain additional bounds. Legacy exact
positional ADA payouts are preserved. Invalid trade consideration never removes
an otherwise valid complete owner recovery path.

Historical DirectSale recognition reconstructs the exact source unlocker and
buy/fill source allocation independently of display kind. Legacy selections use
retained actor net acquisition. Every input Value, fixed recipient, residual,
Boost transfer, Activity mint and authenticated escrow is checked. A recipient's
returning pre-owned fungibles cannot substitute for acquisition. Offer-fill
membership comprises requested native assets delivered to the maker; non-maker
fixed recipients remain enforced payment/protocol obligations. Selected native
source proceeds remain raw native consideration, without an ADA conversion.
Selective/basket settlement records one canonical source price and its actual
traded members, preserving replay idempotency.

Existing DirectSale sources with original `CloseInfo` also support explicit
configured exits. `cnftAction=close` requires a configured timeout strictly
before the transaction's lower validity bound; anyone may fund that recovery.
`cnftAction=emergency-close` requires the exact configured emergency payment key,
including a controlled HD wallet address. Both consume exactly one DirectSale
script source, prove that its original Value covers the configured return, and
return the complete source ADA/native Value to the original owner. Boost remains
with that full owner return; these branches require no Activity or receipt mint.
The actor supplies network fees and any minimum-output increase. Existing C0
owner cancellation remains unchanged. Preparation, browser and private checks
bind the selected exit, original CloseInfo, complete owner partition and exact
refund. Historical configured exits produce recovery activity and zero sales or
volume. No new foreign order is created.

For named JPG BuySell and Genesis sources containing incidental native assets,
strict datum recognition and complete owner recovery remain independent of buy
arithmetic. If the original price/fee terms cannot form an admitted purchase,
the source is explicitly recovery-only, with zero unavailable price, no offered
members or payment obligations, and its complete authenticated source Value.
Owner cancellation returns all original ADA/native assets to the owner's wallet
without service fees or minting. Valid named sales and existing pure-NFT decoder
paths retain their existing behavior.

### Named legacy NFTs and incidental source assets

JPG BuySell, Genesis V1–V4 and Flipr V1/V2 ADA asks preserve the single NFT named by the authenticated
datum as the sole sold member. Other native units in the same source return in
full to the owner with the original source ADA; they never become an implicit
bundle, wallet change or additional consideration. Original V1 singleton signer,
hash datum, source-derived fee receipt and no-inline/no-reference rules still
apply. The complete source manifest and exact private outputs bind the refund,
including empty asset names and Word64 native amounts.

Flipr V2 native-priced asks apply the same named-NFT/source-escrow distinction.
Incidental units, including the exact payment unit, return separately to the
maker; ordinary connected-wallet funding supplies the complete native price.
The advertised manifest binds the complete original Value and raw datum hash,
while only the datum NFT appears in `offered` and sale membership. Price and
refund obligations add when they share a recipient and unit. Word64 source and
physical-output limits remain, as does the existing 64-unit legacy buy bound.
One source/body signer and the original V1 receipt, datum, output, no-inline and
no-reference controls remain mandatory. Recovery returns the complete source;
zero/negative economic fields do not gain a buy action or mixed batching.

### Complete-Value carts and escrow cancellation batches

ADA-priced JPG V3 and Wayup baskets participate in the established Aggro/V3/
Wayup composition matrix, with at most ten sources. Cart projections deduplicate
by source outref, including when different sources contain the same fungible
unit. Each source retains one price and private quote count, independent payout
offsets/tags, full source ADA refund and complete raw delivery. Canonical history
sums shared recipient and refund obligations before proving combined net
acquisition. Unknown ownership of multiple funding payment keys leaves history
unattributed; it does not relax current private connected-wallet validation.

JPG V2 complete-Value purchases admit two original sources under the same pinned
script and `C1[]`, using the existing profile limit of two. ADA, exact native,
mixed and explicit policy-wildcard payments resolve independently for each source.
`selectedPayments.payoutIndex` flattens the original ordered recipient rows in
`build.listings` order; it never repeats one selection against both datums. Named
and wildcard quantities add across both orders and require fresh ordinary wallet
funding. Raw source quantities may repeat across sources without implying global
NFT supply. Each physical source/output stays Word64, and bounded logical native
payments split into separate valid outputs before transaction construction.

The wallet source controls also allow two same-owner JPG V2 `C0[]` cancellations:
two native asks, two existing ADA offers, or one native ask and one ADA offer.
Each complete original Value returns separately to the active review wallet, with
original datum and owner signer preserved. For two offers, `cancel-offer` binds
its first `offer` and exact two-element `offers` array. For a mixed return, the
single `offer` is accompanied by `jpgCancelSource`, an immutable source manifest;
no NFT Listing is fabricated for an ADA-only source. Unrelated trade operands,
extra sources, changed owner/datum/Value and refund reuse reject. The action is
service-free, mint-free and creates no sale.

`GET /wallet/{chain}/offers` uses the same validated `address` and
`paymentAddresses` hints as owner listing discovery. Owner-address/payment-key
indexes and a total 500-row bound discover existing offers without scanning the
global recent feed. Install `offers_wallet_owner_address` and
`offers_wallet_owner_key` through the normal concurrent-index migration phase
before rolling out the matching API; see the [baseline and release procedure](render-database-baseline.md). The connected owner's wallet page loads these sources and
clears stale discovery/reviews on wallet or source changes. Public discovery
never grants spend authority; browser construction and private validation still
resolve each original live source and require the exact owner signature. Buy review/quote cardinality is two source outrefs, independent of asset
membership. Current body size, the 256-output bound and pinned execution budgets
can require smaller selections. These paths create no third-party listings or
offers; new creation remains Aggro-only.

CNFT Escrow owner cancellation also admits an explicit batch of two to sixteen
same-owner sources. `cancel-offer` keeps its first `offer` and binds the complete
ordered `offers` array. Every source is independently resolved and reviewed with
its original datum, complete Value, refund and burn allocation. All outputs must
exclude the authenticated witness policy. The pinned BidMinter Burn branch
requires exactly one flattened negative mint entry, so only identical source
witness burns may aggregate; no Activity mint, receipt or unrelated burn can be
combined. One owner body signer and ordinary connected-wallet funding remain
required. Individual complete refunds stay separate, mint quantities retain the
ledger's signed range, and no cancellation creates sale volume. Actual size and
execution budgets can require fewer sources than the selection bound.

Venue source publication, preview deployment and operator activation have
separate acceptance gates. Follow the current [deployment workflow](deploy.md)
and preserve the configured Vercel branch rules.

Asset detail routes admit source-bound raw native order projections and requested
fixed/wildcard Value-offer targets even when catalog supply is fungible. An order
projection is labeled `Raw source order`; source quantity is not a global NFT
supply claim. Unrelated fungible catalog rows retain their existing routing
boundary. The same complete-Value controls and independent preparation checks
apply at the real detail entry point.

### Retained CNFT Activity redemption protocol

`redeem-activity` accepts an explicit `escrows` selection and an authenticated
`exchangeCounter`. It does not create an escrow, listing, bid or offer. The
standalone `/market/activity-redemption` route and its navigation and inline
order controls are retired. Exchanger records cannot fall through to generic
buy/offer controls. A future contextual claim UI requires an explicit product
decision; protocol decoding, historical accounting and independent transaction
validation remain supported. The retained seedless `GET /market/activity-escrows` and individual-source
`GET /offers/{id}/activity-escrows` use a bounded primary-key
prefix/keyset query and fresh ledger checks. The inventory cursor advances over
indexed candidates even when spent or mismatched-policy rows are filtered out.
The first reviewed counter binds its original outref, full Value, hash datum,
Activity policy, reward asset and rate across subsequent pages and preparation.

For the exact published Exchanger program at first-party revision
`b3be3865cfb5fa4175c06bbae74575896de9023f`, C0 permits multiple owners without an
owner signature. The existing ordinary wallet funds transaction fees and output
minimum increases. Every escrow has a canonical original-source manifest: the
full remainder returns to its owner and only its selected Activity is burned.
Counter rewards are accounted separately; the counter continues once with the
same configuration, count plus total burn, every incidental asset, and reward
balance minus the exact aggregated owner rewards. Counter count is a signed datum integer, independent of physical ledger asset quantity bounds.
The browser and private validator rederive these equations, all C0 spending
redeemers and the one authenticated Activity burn. The operation has no Aggro
service quote or private fee witness.

The inventory/selection limit is 32 escrows, not an execution guarantee. Actual
mainnet protocol evaluation and transaction size limits remain mandatory. A
32-source exact-program vector exceeds even the pure VM's 100,000,000-memory
allowance, so users must reduce selections when evaluation rejects a batch.
Balanced one- and two-source mixed-owner transactions are exercised against the
pinned program and mainnet protocol limits; synthetic vectors do not establish a
new observed successful mainnet transaction.

Historical redemption authenticates all original escrow and counter inputs,
exact Activity burn and continuing counter, complete owner remainders and net
rewards. It emits one `redeem-activity` event per physical escrow with zero ADA
price and raw reward assets, and contributes no sale, traded membership or
volume. Counter refill/removal administration remains a separate operator ABI.

Raw native offer targets remain reachable when catalog metadata has no known
supply or no asset row. The asset response returns an unlisted presentation stub
with quantity omitted; it does not manufacture a listing, NFT classification or
global supply from an order's request. The page qualifies exact or policy-wildcard
targets against the admitted original offer manifest/outref and displays each
order's exact raw requested quantities separately from additional policy wildcard
choices. Unknown global supply is shown explicitly. Existing offer preparation,
wallet funding, complete source binding and private validation remain mandatory.


Token Riot native Offerings may bind an original ADA-only Swappable protocol
peer. The public offer retains `targetSourceOrder`; acceptance names it as
`sourceOrder`, with no fabricated NFT Listing. C7/C4 consume exactly those two
original Values: the complete native Offering and its ADA go to the peer owner,
and the complete peer ADA goes to the Offering maker. The peer owner signs, the
source timelock must permit the exit, the current authenticated configuration
sets the venue fee, and only a nonzero Offering flag permits this wallet exit.
Flag zero would create a continuing foreign order and is excluded. Typed unused
commercial records and signed nonzero flags retain their exact datum bytes; they
do not authorize a flat-rate purchase. Wallet funding, full source allocations,
receipts, final body execution and private confirmation remain independently
validated. The original peer ADA is disclosed as already locked, not new wallet
funding. This exchange remains free of Aggro service charges.

Native offered-member lookup exposes these existing orders on their real asset
route and market/wallet offer rows, even with no asset row or known global
supply. Canonical history retains both original source manifests in one accept
activity, with no traded NFT membership, sale or volume inference. After the
last live offer is consumed, a bounded indexed activity-membership lookup keeps
the raw asset's recorded history reachable in a read-only state. That state
omits unknown supply, has no current source ask or fabricated offer, and creates
no new NFT classification. New listings and offers continue to use Aggro only.
