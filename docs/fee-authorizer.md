# Private fee authorizer operations

The private authorizer owns wallet proofs, fee quotes and validated candidate
attribution. It runs the same immutable image as the API with its own SQL login,
service certificate and AWS identity. Named operations reconstruct and validate
transaction intent, body, ownership and wallet signatures; callers cannot ask it
to sign an arbitrary hash.

The [market activation control](market-activation.md) defaults off independently
in each process. Inactive readiness and wallet authentication require no signer.
A valid release, registry, key or healthy service does not enable signing or
submission. The fresh rebuild resets pending bodies and application balances;
old pending transactions must never be automatically resubmitted.

## Identity and configuration

Use a dedicated AWS KMS `ECC_NIST_EDWARDS25519` signing key in `us-east-2`, pinned
to its full immutable single-region key ARN. The signer uses `ED25519_SHA_512`
with `MessageType=RAW` over exactly the 32-byte Cardano transaction body hash.
It does not prehash or select `DIGEST`. Startup authenticates the returned key
ARN, algorithm, usage, DER public key and immutable release payment-key hash.
Every returned signature is verified locally against those original bytes before
it can become a Cardano witness.

The authorizer key is separate from treasury payment keys. Never fund its
addresses or use it for wallet, holder, collateral or registry ownership.
Only the authorizer's exact rotating OIDC role may call `GetPublicKey` and `Sign`
on the pinned key. The API and broker receive no KMS permission or configuration.
See [AWS identity and scoped permissions](aws-runtime.md). Provisioning a key and
using it are separate operator gates; tests use synthetic signing fixtures.

| Setting | Consumer |
| --- | --- |
| `FEE_AUTHORIZER_URL` | API and authorizer; exact private HTTPS origin |
| `SERVICE_CA_FILE` | Dedicated private-service CA bundle |
| `SERVICE_CERT_FILE`, `SERVICE_KEY_FILE` | This process's own certificate and private key |
| `BROKER_ORIGIN` | Exact private provider-broker HTTPS origin |
| `AWS_REGION`, `AWS_ROLE_ARN` | Authorizer's Ohio identity, when a signer is configured |
| `AWS_KMS_KEY_ARN` | Authorizer only; exact immutable key ARN |
| `PORT` | Required private listener port |
| `MARKET_IS_LIVE` | Independent default-off activation gate |

Private listeners require TLS 1.3. The API verifies the authorizer DNS SAN and
exact URI service role; the authorizer verifies the API certificate and admits
only that role. Host must equal the configured origin. Browser Origin, forwarded
identity and bearer/Google tokens are rejected. Redirects and environment proxies
are disabled. No transport switch or plaintext fallback exists. Follow the
[certificate runbook](private-service-certificates.md); the CA private key never
belongs on a service.

The API client permits four concurrent connections, bounds each call to 30
seconds and validates bounded JSON responses. Server operations have a 25-second
deadline and bounded admission. Readiness is authenticated and SQL-only; it does
not consume a provider session. A dependency failure never causes local API
signing, a fabricated ownership result, a replacement body or an extended quote.

## Database and release boundaries

The [fresh PostgreSQL 18 baseline](render-database-baseline.md) creates separate
restricted API, broker and authorizer identities. The API cannot write private
challenges, sessions, quotes, candidates or authorization receipts. Its one-way
loyalty suspension function cannot reactivate a program. The authorizer cannot
mutate configuration or credits. No runtime service applies schema migrations or
receives database-owner credentials.

Before enabling holder pricing, independently verify the canonical mint-history
prefix through Fox cutoff 144121491, exact native policy preimage/hash, supply-one
rows and current history health. The public configuration advertises only Bad
Fox 3D on mainnet. Additional categories require a reviewed configuration/release;
environment variables cannot inject policies. The new authorizer public-key hash
must be installed in a new immutable holder release before activation.

## Authorization and recovery

Quotes last five minutes and bind one body. Construction reserves the additional
key witness. Go checks all ordinary signatures before KMS and the complete witness
set afterward. Candidate attribution is durable before signing/provider dispatch.
`fee_authorizations` stores a bounded lease, wallet-signed body, final authorization
witness and final signed CBOR. KMS IO does not hold a PostgreSQL connection lock.

An expired incomplete lease may be reclaimed for the same quote/body. An already
authorized retry reuses exact durable bytes. Provider timeout retains the original
hash as pending; consumed-input retries authenticate wallet signatures and recover
that hash without signing a replacement. Use transaction status and the existing
authenticated expired-unspent recovery check to distinguish settlement from safe
expiry. Absence from an indexer alone proves neither failure nor spendability.

Browser construction caps validity at the earliest of the normal five-minute
budget, the quote wall-clock expiry and its network-specific ledger-slot expiry.
Protocol planners may shorten that interval further. An expired quote or an
incompatible preplanned interval requires a fresh review; construction never
extends a quote to accommodate a stale provider tip.

Disabling the signer stops new authorizations but cannot revoke an already signed,
valid body. Its ledger TTL bounds that exposure. Do not renew expired quotes or
silently swap an NFT/listing to make an old signature usable. Rollback suspends quotes
until reviewed canonical recovery; retain candidates for replay and preserve exact
network/program/hash deduplication, including legitimately zero-fee transactions.

### Controlled outage rehearsal

Use an isolated, explicitly approved target stack for operational failure tests.
Do not use production liveness checks to infer successful KMS, caller identity,
TLS or rollback recovery. Keep trading disabled and preserve the original
database, pending candidates and immutable release throughout the exercise.

Before each failure, record the release/image digests, pinned key version and
public hash, trusted CA, database baseline checksum, canonical checkpoint and
the exact quote/body/candidate identities. Retain timestamps and redacted
authorization state; never include wallet secrets, caller tokens or raw signed
bodies in general logs. A signed body is a usable artifact until its ledger TTL,
even while signing is disabled.

Exercise these boundaries separately so a failure has one attributable cause:

1. Race two different bodies against one quote; exactly one body may bind. Retry
   that body concurrently and after a process restart, retaining one candidate
   and one durable authorization. Expired/incompatible quotes must require a
   new reviewed quote/body rather than extending their lifetime.
2. Deny signing, caller authentication or CA trust, and interrupt database or
   provider access. New requests must fail closed. Restore each dependency and
   retry only the original identity; a missing dependency must never become a
   zero-fee quote, fabricated ownership or replacement transaction.
3. Lose the provider response after dispatch. Preserve the original final signed
   bytes/hash and candidate before restarting the authorizer and indexer. Check
   transaction status and consumed inputs without resigning or silently rebuilding.
   A pending response is uncertainty, not settlement or safe expiry.
4. Change ownership/holder evidence before signing and immediately after KMS
   returns. Reject dispatch and preserve any already created artifact; disabling
   signing or failing this check cannot revoke its signature. Never substitute
   another NFT or increase the reviewed service fee.
5. Rehearse a canonical rollback on the isolated stack. Verify quote suspension,
   credit rewind, pending/stable separation and once-only replay, including
   zero-service-fee, creation and registry paths. Preserve original pending
   identities. Re-enablement must use the privileged operator path after
   canonical verification, never an API role or automatic health recovery.

Capture the actual operational alert/log and before/after checkpoint, candidate,
authorization and credit state for each case. Verify CA/key rotation and image
rollback against the frozen release: a mismatched pinned key, incompatible SQL
or untrusted CA must prevent startup/requests. Follow the normal reviewed CA
rollover; do not bypass TLS. A database restore is a separately approved operation
under [indexer recovery](indexer-recovery.md), not a prerequisite for every outage.

The local recovery suite uses disposable loopback PostgreSQL (`aggro_go_ci`)
and deterministic provider/KMS fixtures. It can be run with:

```bash
cd backend
TEST_DATABASE_URL=postgres://USER:PASSWORD@127.0.0.1:PORT/aggro_go_ci \
  go test -race -count=1 ./internal/feeauthorizer ./internal/loyalty ./internal/transactions
```

These tests intentionally recreate that test database's schemas. They cover
local persistence, concurrency, trust failures and restart recovery; they cannot
prove actual IAM, deployed CA/key rotation, operational alerts, provider behavior,
canonical ledger settlement or recovery of the target environment. Record those
remaining gates independently before accepting the controlled rehearsal.

## Release verification boundary

Local Aiken, protocol-budget, browser, Go/PostgreSQL/race and mocked KMS tests are
implementation evidence. Before release, separately verify actual IAM and key
identity, TLS/network policies, scoped DB grants, immutable manifests, fresh baseline
installation, classification coverage, signer outage/recovery and representative
transaction lifecycles in the target environment. Production trading activation
remains behind the existing explicit operator gate. Report **Implemented**,
**Tested**, **Deployed** and **Deployment-verified** independently.
