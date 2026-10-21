# Third-party venue protocols

New listings and new asset/collection offers always use Aggro Ask/Bid. Existing
foreign orders can be bought, cancelled, migrated to Aggro or filled only when
their deployment profile and exact order form pass validation. Foreign price
updates and offer rejection have no adapter.

## Deployment identity and gates

[`market-profiles.json`](../backend/registry/market-profiles.json) is the shared
browser/Go catalog. It binds network, full payment script hash, Plutus language,
ABI, order/dependency role, five action gates, migration/composition rules,
public provenance and the issue owning remaining proof. The five `actions`
booleans authorize individual transaction adapters. `actions.migrate` means an
atomic transaction; a staged workflow instead requires `migration: staged` and
an enabled, independently verified `unlist` action. It never enables the atomic
adapter. A venue label, address prefix or historical spend
never authorizes an action. No environment variable or public API approves a
profile. Candidate tests approve only a disposable backend copy.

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
| [jpg-v2-swap](https://github.com/jpg-store/contract-v2/tree/bedd4274622e3f77afb57c42aa08833cd7a0daa7) | `9068a7a3f008803edac87af1619860f2cdcde40c26987325ace138ad` | PlutusV2 / swap | [NFT-160](https://linear.app/yulegent/issue/NFT-160) |
| [jpg-v3-ask](https://github.com/jpg-store/contracts-v3/tree/de7365cb3f06421002cb692b1f86631c9e6c1a9e) | `c727443d77df6cff95dca383994f4c3024d03ff56b02ecc22b0f3f65` | PlutusV2 / ask | [NFT-161](https://linear.app/yulegent/issue/NFT-161) |
| [jpg-fee-collector](https://github.com/jpg-store/contracts-v3/blob/de7365cb3f06421002cb692b1f86631c9e6c1a9e/lib/jpg/constants.ak) | `84cc25ea4c29951d40b443b95bbc5676bc425470f96376d1984af9ab` | Native / fee | [NFT-161](https://linear.app/yulegent/issue/NFT-161) |
| [jpg-legacy-buysell](https://github.com/jpg-store/contracts-v1/tree/2113993ee7bca2c73551a092724c39fd647f1872) | `4a59ebd93ea53d1bbf7f82232c7b012700a0cf4bb78d879dabb1a20a` | PlutusV1 / ask | [NFT-160](https://linear.app/yulegent/issue/NFT-160) |
| jpg-legacy-offers | `a55f409501bf65805bb0dc76f6f9ae90b61e19ed870bc00256813608` | PlutusV1 / swap | [NFT-160](https://linear.app/yulegent/issue/NFT-160) |
| jab-legacy | `821b4bf7aaf48d3e641cd70355f86de9ff6bf1ef97950a8b1c97729c` | PlutusV1 / market | [NFT-162](https://linear.app/yulegent/issue/NFT-162) |
| [jab-instant-buy](https://github.com/JamOnBread/contract/tree/9b67ca4b103bfded5417a89bd0f148fb1efc7f3d) | `ceb5d9e9b6a10ecea85712a32cd1ecc21245b24af76416855f130c68` | PlutusV2 / ask | [NFT-162](https://linear.app/yulegent/issue/NFT-162) |
| [jab-offer](https://github.com/JamOnBread/contract/tree/9b67ca4b103bfded5417a89bd0f148fb1efc7f3d) | `f93ccc5c684e2d936d6a5b21fb54fa14de86c62adccf916f31d0bf95` | PlutusV2 / offer | [NFT-162](https://linear.app/yulegent/issue/NFT-162) |
| [jab-treasury](https://github.com/JamOnBread/contract/tree/9b67ca4b103bfded5417a89bd0f148fb1efc7f3d) | `2ebc898f717d90206abe59b91c5e54fbae8744e16d4abe5a521f8588` | PlutusV2 / treasury | [NFT-162](https://linear.app/yulegent/issue/NFT-162) |
| wayup-ask | `a76f0fb801a29f591e9871576508d85b0b5f3c38774f65032f58fdad` | PlutusV2 / ask | [NFT-167](https://linear.app/yulegent/issue/NFT-167) |
| flipr-v1 | `ac036d365ea5d81f7cfbffc067a7c519041c79e47b68b0b883b7bd11` | PlutusV1 / ask | [NFT-166](https://linear.app/yulegent/issue/NFT-166) |
| flipr-v2 | `f16f90ccb2795b16c55e59898203b5126c506c729207192c9760e18d` | PlutusV1 / ask | [NFT-166](https://linear.app/yulegent/issue/NFT-166) |
| tokhun-v1 | `3f44f789aeeabb8059f56cc358f94e2559f81233df464624d865ee3a` | PlutusV1 / market | [NFT-168](https://linear.app/yulegent/issue/NFT-168) |
| cnft-v1 | `a27b0572bf383c751e13597a600538e465bf9f4eb2df497b15101b27` | PlutusV1 / ask | [NFT-164](https://linear.app/yulegent/issue/NFT-164) |
| [cnft-v2](https://github.com/elRaulito/cnft-delist/tree/417fc51d9c43b36be86e4d4d09f391b90eb695bf) | `483788748bd6129043bfc87fba9c0b5bc7e49b892efdc9dd783e3285` | PlutusV1 / ask | [NFT-164](https://linear.app/yulegent/issue/NFT-164) |
| [cnft-v3-direct](https://github.com/Canonical-LLC/cnft-io-marketplace/tree/b3be3865cfb5fa4175c06bbae74575896de9023f) | `cb08fd2cf22dc45b23a7ff9c03468d94c93133606ba2abfdc833a76a` | PlutusV1 / swap | [NFT-164](https://linear.app/yulegent/issue/NFT-164) |
| cnft-v3-escrow | `8ea445f8c91b71a539d276d4fa6002ca2df1d9edac3ceff987d8c7b4` | PlutusV1 / market | [NFT-164](https://linear.app/yulegent/issue/NFT-164) |
| cnft-v3-exchanger | `438a0728b3fa87565f2afd0d97e3eba82471d98da138cdffb5fe9121` | PlutusV1 / configuration | [NFT-164](https://linear.app/yulegent/issue/NFT-164) |
| genesis-v1 | `cb40e79f9719a8cccfecce30f77461f456b492e5307231e66157c925` | PlutusV1 / ask | [NFT-165](https://linear.app/yulegent/issue/NFT-165) |
| [genesis-v2](https://github.com/Canonical-LLC/Genesis-Auction-House/tree/430a413c8b8d5158051d136cc6b543f4818e757b) | `fe762a90c4e7a3c2810f5b4e2b37f96f049c25a9172044e86f23f44e` | PlutusV1 / ask | [NFT-165](https://linear.app/yulegent/issue/NFT-165) |
| [genesis-v3](https://github.com/Canonical-LLC/Genesis-Auction-House/tree/36af5fd29fd3c714104e0fa13735924fbd0780cb) | `85a51b82cf24be7053565d6189dbda829f16c9c1ebf1ce506965d54a` | PlutusV1 / ask | [NFT-165](https://linear.app/yulegent/issue/NFT-165) |
| genesis-v4 | `ddfe3afc2489187680a006800475d7781341793ab1432bf7fefb37bf` | PlutusV1 / ask | [NFT-165](https://linear.app/yulegent/issue/NFT-165) |
| [tokenriot-market](https://github.com/TokenRiot/token-riot-contracts/tree/9b10c035bd9f672d8a171c3a15b66aecdb6cea84) | `387756888f0016dbcdf5a1d77816aca87e666002075cf2221a612cbf` | PlutusV2 / market | [NFT-163](https://linear.app/yulegent/issue/NFT-163) |
| [tokenriot-config](https://github.com/TokenRiot/token-riot-contracts/tree/9b10c035bd9f672d8a171c3a15b66aecdb6cea84) | `15b6269723881b5ab53ffaccbd142dbec125cde76abf7fc0ba70f534` | PlutusV2 / configuration | [NFT-163](https://linear.app/yulegent/issue/NFT-163) |
| [crashr-market](https://github.com/Crashr-io/contracts/tree/e84e8bbc9bc3ea46a7e599a46e2870ec6c26120d) | `1e9fb7b37ebd6b54488031575fc78771d7f921c6b088c891565395eb` | PlutusV2 / swap | [NFT-169](https://linear.app/yulegent/issue/NFT-169) |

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
  raw offer residual to satisfy its exact seller output; minimum-ADA top-ups to
  those proceeds stay disabled under NFT-174. Existing owner recovery remains
  available.
- **JPG V3 Ask:** ordered ADA payouts and owner, Buy `C0[outputOffset]`, Cancel
  `C1[]`. The exact fee collector receives a BLAKE2b-256 serialized-OutRef datum
  tag; no-datum payouts follow consecutively.
- **Jam on Bread V2 InstantBuy/Offer:** exact full addresses, published treasury
  stakes, withdrawal methods and integer provisions/royalties. Accept uses
  `C0[empty selling-portions list]`, Cancel `C1[]`. One source order is spent at a
  time. New treasury outputs are created; treasury-input reuse is excluded.
  Existing asset/collection offers require a wallet-held NFT. Independent Go
  validation enforces seller proceeds and NFT delivery even where the venue
  validator alone permits a weaker transaction.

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
- **Token Riot V2:** explicit ADA single-NFT `Swappable` asks only. Buy is
  `C6[buyer, specificToken]`; empty specific token selects ADA. The configuration
  NFT is located and freshly resolved at its pinned script. Fees come from its
  exact current datum, never published defaults. Seller ADA must equal the datum
  price; a price below the actual compact output minimum is rejected. Royalties
  and venue minimum funding are shown before signing. The buyer receives the NFT
  with all source ADA. Owner `C0[]` recovery returns the entire original Value to
  the datum's full owner address. Active locks, coupled offers and atomic
  migration stay disabled. Finite ledger validity is checked against lock bounds.
- **Legacy V1 recovery:** JPG BuySell/Offers V1, Genesis v2/v3, CNFT v2/DirectSale,
  and Flipr v1/v2 use their own strict datums and owner cancel branches. Only
  understood single-NFT asks and existing JPG offers are eligible. Recovery is
  service-free, requires one owner signer and one script input, and excludes
  all inline datums and reference inputs. CNFT v2 additionally consumes an
  ordinary owner payment input. Complete source ADA/assets return to the owner;
  wallet inputs fund network fees or minimum-ADA increases. Original tag-102
  constructors and proven bignum-zero encodings survive witness assembly.
- **Legacy V1 purchases/fills:** JPG BuySell, JPG Offers ADA asks and Genesis v2/v3
  single-NFT asks support buys with their exact `C0[]` / Offers `C1[]` branches.
  Existing exact/collection JPG Offers support service-free `C1[]` fills.
  Full payout addresses, deployed integer rounding and minimum fees/royalties
  are preserved; aliased payment roles are aggregated before settlement.
  Source escrow is returned separately, and Go requires delivery of the source
  NFT even where the old validator does not. One source and one operation body
  signer are permitted, with no other datum-bearing funding inputs.
- **Flipr V1/V2 purchases:** the pinned V1-language programs use
  `C0[]`, with royalty units per thousand and a 20-per-thousand venue share.
  V1 payout inequalities require rational ceilings; V2 uses integer floors and
  splits the venue share between its fixed key and datum fields eight/nine.
  The ADA-only purchase subset bounds royalties at 980 and the extra fee at 20;
  broader recovery decoding remains separate. Neither program sets a one-ADA
  payout floor. Current compact-output minima are applied to every distinct
  recipient before review, and the reviewed funding total includes those top-ups.
  Construction and Go independently require the exact source NFT, one buyer,
  NFT/receipt delivery and the separate complete source-ADA refund. V1 does not
  check its source NFT itself; V2 does not enforce buyer signature or delivery.
  Catalog approval applies only to this strict subset. Token prices and
  unverified offer forms remain unavailable.

The enabled action catalog includes JPG V2 buy/unlist/migrate/accept/cancel,
JPG V3 buy/unlist/migrate, JOB InstantBuy buy/unlist/migrate, JOB Offer
accept/cancel, Wayup buy/unlist/migrate, Token Riot buy/unlist, and the verified
legacy owner recovery and purchase/fill actions above. The catalog booleans remain authoritative
for each exact deployment and form. The reviewed limits are two JPG V2 orders,
ten JPG V3 orders, and one order for each other adapter. Final aggregate execution
budgets, reserved wallet/private witnesses, size, minimum fees and collateral
must also fit current protocol limits. An unavailable execution limit fails
closed. Larger V2 batches remain disabled.

An approved profile action remains conditional on strict decoding, authenticated
datum availability, ownership, exact value and composition. Empty native asset
names are valid bytestrings, distinct from missing/malformed fields.

Hash-datum witnesses retain their authenticated original CBOR slices through
integrity hashing, final evaluation and CIP-30 key-witness assembly. Supported
forms include nonpreferred one-, two- and four-byte length headers, bounded
chunked bytes, wide scalar integers, bignums and both constructor encodings;
the SDK still decodes the semantic Plutus data. The wire reader bounds bytes,
nesting and node count before parsing. Non-Plutus values, duplicate semantic
map keys and malformed chunks fail closed. Wallet assembly replaces only key
witnesses and retains the original body, scripts, datums, redeemers and
auxiliary data. Eight-byte **container or bytestring length headers** remain
disabled because the SDK semantic decoder does not support them; eight-byte
scalar integers are distinct and supported. NFT-171 retains that remaining gap.

Genesis v2 supports strict ADA buys, full owner recovery and separate Aggro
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
signer; recovery precedes a separately reviewed Aggro listing. Genesis v1/v4
remain unsupported.

CNFT DirectSale purchases remain disabled. Its Exchanger outputs and Activity
mint must match the exact datum and applied policy program. The upstream
Activity policy `9902279d9e834859a5fca5b9a334d070aa1ae686be2f49407aae5ea9`
admits the DirectSale deployment; the observed applied variant
`525da7e55559e091dd6ed93c115c4b7d53c6416bc7de07af9587daee` admits different
spending hashes. Matching unparameterized source is insufficient to approve
that variant. NFT-164 owns final-body mint/exchange, expiry/boost and independent
settlement proof for each supported pair.

## Atomic composition and explicit separate reviews

The following exact sets support `buy` and `unlist` in one body. Every order
permutation preserves each contract's output offset, tag and datum witnesses.

| Profiles in one transaction | Count limits |
| --- | --- |
| Aggro + JPG V3 Ask | At most ten sources total |
| Aggro + Wayup | At most ten sources total, one Wayup |
| JPG V3 Ask + Wayup | At most ten sources total, one Wayup |
| Aggro + JPG V3 Ask + Wayup | At most ten sources total, one Wayup |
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
| Token Riot Offering | Disabled pending exact paired-target execution evidence |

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
file so old receipts remain classified. No production key is invented while
release manifests are null.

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

## Disabled forms and proof owners

| Scope kept disabled | Required evidence / issue |
| --- | --- |
| JOB legacy V1 | Original payout/authority and recovery proof; [NFT-162](https://linear.app/yulegent/issue/NFT-162) |
| Token Riot active-lock exits, paired-ask offers and token prices | Observed C7 ask/C4 offer pair with exact target outrefs, original datums, full values, signers, bounded validity and current configuration; [NFT-163](https://linear.app/yulegent/issue/NFT-163) |
| CNFT v1, Escrow/Exchanger, DirectSale buy/close/offer forms | Versioned execution and authenticated mint/exchange dependencies; [NFT-164](https://linear.app/yulegent/issue/NFT-164) |
| Genesis House v1/v4 | Version-specific deployment/ABI and execution proof; [NFT-165](https://linear.app/yulegent/issue/NFT-165) |
| Flipr token-priced and other unsupported payout/offer forms | Exact token payment and additional lifecycle obligations; [NFT-166](https://linear.app/yulegent/issue/NFT-166) |
| Wayup operator bypass construction and multiple Wayup/bundled sources | Separate authority/composition proof; [NFT-167](https://linear.app/yulegent/issue/NFT-167), [NFT-174](https://linear.app/yulegent/issue/NFT-174) |
| Tokhun | Opaque datum commitments and authorization; [NFT-168](https://linear.app/yulegent/issue/NFT-168) |
| Crashr | Mainnet deployment/use and executed lifecycle; source/audit identity alone is insufficient; [NFT-169](https://linear.app/yulegent/issue/NFT-169) |
| Eight-byte datum container/bytestring length headers | SDK semantic decoding and exact final-body proof; [NFT-171](https://linear.app/yulegent/issue/NFT-171) |
| Other mixed profile sets and listed-source offer pairs | Exact action-specific deployed-body and independent settlement proof; [NFT-173](https://linear.app/yulegent/issue/NFT-173) and the respective venue proof owner above |
| Listed JPG V2 offer proceeds needing minimum-ADA top-ups | Deterministic normalized seller accounting and deployed-body payout proof; [NFT-174](https://linear.app/yulegent/issue/NFT-174) |
| Bundles, token-priced swaps, unsupported payouts, underfunded JOB orders and their recovery | Dedicated exact-value/authority decoding and deployed recovery tests; [NFT-174](https://linear.app/yulegent/issue/NFT-174) |

No cart is silently partitioned, signed or submitted. V1 cannot combine inline
datums/reference inputs with Aggro creation, and Token Riot Remove returns the
complete value to its original full datum owner address. These profiles cannot claim atomic migration.

## Confirmed recovery and separate Aggro listing

The asset page and owned-wallet cards expose **Migrate in two steps** for NFT
asks on JPG BuySell/Offers V1, Genesis v2/v3, CNFT v2/DirectSale, Flipr v1/v2 and
unlocked Token Riot. Cards and compact feeds link to that asset flow. Staged
descriptors without verified cancellation remain unavailable; existing offers,
bundles, locked/coupled Token Riot orders and other unsupported forms do not gain
recovery authority. Every source is prepared and checked live before signing.

1. Choose a new Aggro price and explicitly review the ordinary service-free
   recovery. The existing deployed cancellation program returns the full source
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
transaction retry journal. Reloading or refreshing the asset from listed to
unlisted preserves the workflow. Original CBOR is rechecked on restoration;
stored flags are progress hints, not ledger or ownership evidence. Operation and
revision checks prevent delayed responses from replacing newer progress.
Wallet/payment-address/network/provider changes invalidate active reviews,
including away-and-back switches; reconnecting the controlling wallet can resume
saved progress after fresh node and wallet checks. Full bounded CIP-30 address
sets support owners whose payment key differs from the change key. Corrupt or
unresolved signed records block replacement signatures rather than guessing
success. New listings and offers remain Aggro-only.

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

Deploy the matching Go API/authorizer/indexer before the new frontend. Older
browsers may ignore optional order fields; new preparation requires the matching
server. Public bytecode/provenance and historical witnesses are under
[`packages/tx/test-fixtures`](../packages/tx/test-fixtures) and Go Cardano testdata.
Protocol modules independently implement public ABI/math. JOB upstream also has
a NOTICE covering treasury/stake choices; retain published protocol destinations
and consult that NOTICE when using its SDK/source.

`pnpm test:integration` with `GO_TEST_BINARY` set exercises browser construction,
actual pinned deployed programs and independent Go preparation/validation.
`pnpm test:unit`, `pnpm typecheck`, web lint/build and Go race tests cover adjacent
behavior. Persistence tests require a guarded loopback PostgreSQL database
named `aggro_go_ci`. Local evaluation/synthetic witnesses do not establish
mainnet settlement, deployment readiness or operator activation. See
[deployment gates](deploy.md).
