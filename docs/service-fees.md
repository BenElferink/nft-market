# Aggro service fees and wallet loyalty

Aggro quotes a flat service fee for each supported transaction it builds and
submits. One verified wallet identity shares a lifetime progress counter across
single-asset and batch transactions within one network and loyalty program.

| Earlier stable qualifying transactions | One asset or operation | 2–10 assets |
| --- | --- | --- |
| 0–99 | 5 ADA | 25 ADA |
| 100–199 | 4 ADA | 20 ADA |
| 200–299 | 3 ADA | 15 ADA |
| 300 or more | 2 ADA | 10 ADA |

Transaction 100 pays the first rate; after it becomes stable, a newly quoted
transaction can use the second rate. A ten-asset batch earns one transaction,
not ten. Progress does not expire, and compatible contract releases keep the
same program rather than resetting progress. The program starts at its explicit
activation point; earlier history and other networks do not contribute.

## Eligible actions and identities

Successful fee-paying listings, purchases, offers, updates, cancellations,
acceptances, rejections and registry operations qualify for their fee-paying
initiator. Merely receiving a sale or NFT does not earn a second credit.
Collection offers and registry publish/update/transfer/claim are single
operations. Registry initialization is exempt. Foreign transaction capabilities
remain disabled; this program does not enable additional venues.

An authenticated stake key groups its wallet addresses. A server nonce must be
signed by that stake key: pairing another person's stake credential with a
payment key never proves ownership. A genuinely stake-less enterprise wallet
can instead prove its payment key. These identity classes are not merged.
Unsupported stake ownership proofs allow base-price trading without granting
discounts or creating a replacement payment account. Unverified transactions do
not earn loyalty credit.

Ownership challenges expire after five minutes and are consumed atomically.
They bind network, active payment address and signing credential. The resulting
one-hour bearer session is stored hashed in PostgreSQL; the browser keeps its
token only in memory, scoped to wallet and network. Transaction signatures must
also authorize the active payment key. Wallet private keys stay in CIP-30.

## Connected-wallet discounts page

The `/discounts` page groups wallet discount programs, beginning with transaction
fee loyalty. It is available from the connected-wallet menu beside Favorites and
from transaction confirmation. Disconnected visitors see a connect prompt; the
fee breakdown mounts only for the active wallet. The page takes no wallet address
parameter and is excluded from search indexing. Public wallet inventory pages do
not show the breakdown.

Wallet or network changes reset the view and discard outstanding summary results.
The page uses one compact pricing table with the current rate marked, alongside
progress to the next discount and separate confirmed/pending counts. All tier
prices remain visible in the table; current prices are not duplicated in cards.
Ownership verification and indexing-health states remain explicit. Connection gates the UI;
authenticated ownership proofs still control access to earned history at the API.

## Quote, build, review and submission

The public OpenAPI contract describes four POST endpoints:

| Endpoint | Purpose |
| --- | --- |
| `/loyalty/challenge` | Create a nonce for the wallet context |
| `/loyalty/verify` | Verify the wallet's COSE proof and consume the nonce |
| `/loyalty/summary` | Read authenticated stable/pending progress and indexing health |
| `/loyalty/quote` | Quote one marketplace intent or registry operation |

Quotes carry program/release/network, payment context, action, logical asset
count, prior stable count, tier, exact lovelace amount and expiry. Wall-clock and
slot expiry come from one authoritative current ledger-clock instant, so normal
empty slots after the latest block do not shorten or invalidate a quote. Quotes
expire after five minutes and also bound the transaction's expiry slot. The canonical
operation fingerprint excludes presentation payouts, service quote metadata,
funding inputs, change and network fees. Go independently checks the actual
transaction against the fingerprinted operation and live ledger inputs.

The confirmation screen obtains its quote before construction and displays that
exact service amount. The browser builder writes the quoted output and caps
validity. Go checks the quote, transaction and displayed amounts, evaluates the
body, then atomically binds the quote to its body hash. The same body can be
revalidated; a different body needs another quote. Valid quotes retain their
price across ordinary tier advancement. Expiry requires refreshing and reviewing
again, never a silent amount change before signing.

Submission repeats validation, verifies required payment/collateral witnesses,
and persists a candidate before calling the provider. An unknown provider result
retains the original body hash for recovery. It does not establish confirmation.
Production endpoints require quotes; standalone transaction fixtures can exercise
base pricing without a loyalty database.

## Contract and accounting boundaries

All fee-paying contract branches require one transaction-wide inline service
marker, `Constr(2, [])`, paid to the configured service payment key with at least
2 ADA. Duplicate markers fail. A single NFT accepted through Ask and Bid shares
this one fee. Seller, royalty, refund, NFT and owner payments remain separately
bound to their spent reference and role. The service output cannot fulfill one
of those roles.

The exact 5/25 through 2/10 schedule is enforced by Aggro's service. The universal
2 ADA contract floor is deliberately smaller than some service prices. Creation
transactions execute no spending validator; direct submissions outside Aggro do
not receive the service's exact pricing guarantee. Network fees, royalties and
refundable deposits are separate charges and are not discounted by this program.

Stable credits are keyed by program, network and transaction hash. The history
indexer matches every submitted candidate before selective marketplace retention,
including registry operations with no retained NFT output. Only successful
transactions in the prefix at least 2,160 slots behind the tip earn credit;
phase-two collateral failures, expired unseen attempts and unverified identities
do not. Candidate updates, credits and the stable history cursor commit together.

Summary data distinguishes stable credits from pending candidates and reports its
watermark and health. New quotes require fresh accounting close to the stable
tip. Quote issuance, production validation and submission reprove the exact
history point. Unexpected rollback suspends pricing; a database row or provider
acknowledgement alone is not canonical-chain evidence.

## Operator activation and recovery

Apply additive migration `007_loyalty.sql` through the normal migration job before
starting the new API and indexer images. No enabled program is created by the
migration. Existing databases must retain their migration history.

With trading still disabled, deploy matching reviewed API/indexer/browser code
and the new immutable contract release. Verify the active release and any live
positions first: old contract positions require their original scripts. Do not
overwrite an installed manifest or invent a seed to make local configuration pass.

Choose a program ID and the current authenticated stable history slot/block hash.
Using the backend operator/migration database identity, run:

```sh
backend loyalty-activate PROGRAM_ID STABLE_SLOT STABLE_BLOCK_HASH
```

This command proves the exact current cursor, locks it against advancement, and
creates an enabled program at that point. Existing IDs and competing enabled
programs are rejected. If the cursor advances during review, obtain and review
the new point. Activation does not enable marketplace trading. Verify summaries,
base quotes, registry exemption and representative full transaction lifecycles
before the separate operator trading gate.

After an unexpected stable rollback, stop affected writers and perform reviewed
history recovery to a known common canonical prefix using the history recovery
runbook. With that recovered cursor still at the reviewed point, run:

```sh
backend loyalty-rewind PROGRAM_ID COMMON_STABLE_SLOT COMMON_STABLE_BLOCK_HASH
```

The command requires the enabled suspended program, the authenticated recovered
history cursor, and a point at or after immutable activation. It removes later
credits, returns later confirmed candidates to pending, records the recovered
watermark, and permits canonical replay. Resume history from this point so later
matching candidates are credited once. Do not choose an arbitrary later tip as
a substitute for identifying the common prefix. A rollback before activation
requires a separate reviewed recovery; it cannot silently reset this program.

Monitor program health, stable watermark lag, pending-candidate age, quote errors
and confirmation failures. Maintain the distinction between implementation,
local testing, deployment and verification in the deployed environment. Feature
planning, audit results and release progress belong in Linear; this document
describes the lasting policy and operator workflow.
