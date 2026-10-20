# Private fee authorizer operations

The `backend fee-authorizer` process owns wallet proofs, fee quotes and validated
candidate attribution. It uses the same immutable backend image as the API, with a
separate workload identity, database role and private listener. It never receives a
request to sign an arbitrary hash; named operations independently reconstruct and
validate transaction intent, body, ownership and wallet signatures.

## Identity and configuration

Use a dedicated Cloud KMS **EC_SIGN_ED25519** key version with PureEd25519 raw-data
signing. This key is separate from the treasury payment key. Never fund its
addresses or assign it wallet, holder, collateral or registry-owner roles;
validation rejects those roles even if a signature is supplied. Do not use a digest,
Ed25519ph, an alias such as `primary`, or an unpinned key version. The immutable
release contains the public payment-key hash and `serviceFeeVersion: holder-v1`.
Startup fetches the pinned public key, verifies algorithm/version/CRC32C and rejects
a mismatch. Signing uses `data` containing the raw 32-byte body hash with CRC32C;
the returned signature is verified locally before it becomes a Cardano witness.

Grant only the private `aggro-fee-authorizer` Google service account permission to
read the chosen public key and sign with that key. Scope IAM to the specific key,
not the project; review inherited grants. Bind Kubernetes
`cardano/fee-authorizer` to this account through Workload Identity. Public API,
indexer and treasury identities must have no signing permission. Provisioning IAM
and the key is a separate reviewed operator action, not performed by builds.
See [Cloud KMS algorithms](https://docs.cloud.google.com/kms/docs/algorithms) and
[asymmetric signing](https://docs.cloud.google.com/kms/docs/create-validate-signatures).

Required runtime configuration:

| Setting | Consumer |
| --- | --- |
| `FEE_AUTHORIZER_URL` | API and authorizer; exact private HTTPS origin |
| `FEE_AUTHORIZER_AUDIENCE` | Must equal that origin; pins the Google ID-token audience |
| `FEE_AUTHORIZER_CA_FILE` | API; trusted internal serving CA file |
| `FEE_AUTHORIZER_CALLER_EMAIL` | Authorizer; exact permitted API Google service account |
| `FEE_AUTHORIZER_KMS_KEY_VERSION` | Authorizer only; full immutable key-version resource |
| `FEE_AUTHORIZER_TLS_CERT`, `FEE_AUTHORIZER_TLS_KEY` | Authorizer serving certificate/key paths |
| `FEE_AUTHORIZER_LISTEN` | Private listener, default `:8443` |

Generated GKE manifests use `https://fee-authorizer.cardano.svc:8443`, accept the
existing API Workload Identity `aggro-media@PROJECT.iam.gserviceaccount.com`, and
mount `cardano/fee-authorizer-tls` (keys `tls.crt`, `tls.key`) plus
`public/fee-authorizer-ca` (key `ca.crt`). Provision a reviewed internal CA and a
server certificate whose SAN includes `fee-authorizer.cardano.svc`, then create
these namespace-scoped objects through the normal secret-safe operator procedure.
Never place the serving key in the API namespace. Rotation requires reviewed CA
rollover and pod restarts; no TLS-verification bypass is supported.

The Service is ClusterIP only. Network policy permits API pods to reach the TLS
listener; no HTTPRoute/Gateway exposes it. Every named operation requires a Google
ID token with the pinned audience, verified issuer and exact service-account email.
Health probes use private TCP readiness after startup key verification. Authenticated
`GET /health/ready` checks the process dependencies. Provider/database secrets remain
server-side; the API receives no KMS resource or signing credentials.

## Scoped cold rollout

A reviewed holder release, dedicated GSA/Workload Identity binding, KMS public
identity and permissions, internal serving certificate/CA, and existing scoped
backend/database credentials are operator prerequisites. The deployment command
does not create a Google identity or KMS key, issue a certificate, rewrite Secret
values, grant signing access, initialize contracts or authorize trading. A null
release generates no authorizer Deployment. Do not substitute fixture keys or a
placeholder release to bypass startup verification.

After the separate release/deployment approvals, `make deploy-api VERSION=...`
uses the immutable release record and checks the current schema and existing
UID/schema-matched restore proof for a holder release. It never triggers a new
restore or migration. Missing `cardano/fee-authorizer-tls`,
`cardano/backend-fee-authorizer` or `public/fee-authorizer-ca` blocks the scoped
rollout before configuration or workload changes. These are bounded presence
checks only; they do not certify Secret contents, IAM, CA validity or credential
mapping. Secret checks use the server's metadata table, with output withheld.

The scoped rollout then:

1. Applies only the authorizer KSA, its ingress/API egress policies, and dedicated
   `cardano/fee-authorizer-config` and `cardano/fee-authorizer-release` ConfigMaps.
   It prepares the existing database CA in `cardano`, then applies the private
   Service/Deployment. It does not touch the indexers' shared
   `cardano/backend-config` or `cardano/contract-release`, or roll the indexers.
2. Waits, with a finite deadline, for the authorizer Deployment rollout. Failure
   stops before the API's configuration/Deployment is changed; no public-ready
   success is reported. TCP readiness means startup/public-key pinning and a
   listener, not a successful authenticated authorization or ledger settlement.
3. Applies the public API configuration/CA and application objects, waits for its
   rollout, then verifies the public HTTPS release configuration. The same
   authorizer-before-target-API application ordering also applies to holder full
   deploys and compatible rollbacks. Indexer-only and non-holder scoped rollouts
   do not prepare or wait for the authorizer.

Generic `make secrets` and `make deploy` retain their broader credential,
workload, migration and recovery behavior. Full deploy can rotate credentials,
restart existing API clients and refresh their database CA before the authorizer
wait; the ordering above does not make that command non-disruptive. These commands
are not substitutes for this bounded cold-rollout path. Before any approved cutover, pause incompatible
writers and follow the program/credit/candidate preservation rules below. A
rollback does not revoke already signed bodies. Keep signing permission/use,
real wallet/transaction acceptance and final trading activation separately gated;
listener readiness and `tradingAvailable=false` do not prove signing is disabled.

## Database cutover

`DB_AUTHORIZER_PASSWORD` is a fourth distinct generated database password in the
literal operator env file. The CNPG managed role `aggro_authorizer` must exist
before migrations 008/009 apply their grants. `make secrets` creates its private
backend secret in `cardano`; only that secret receives the KMS key version.
Migrations revoke API writes to challenges/sessions/quotes/candidates and new
proof/authorization tables, and revoke direct program-health updates. The API can
invoke only `suspend_loyalty_program(network)`, which cannot reactivate a program.
The authorizer has no configuration/credit mutation privilege. Indexer and operator
retain their separate accounting/configuration duties.

Apply migration 010 as well: it grants the indexer execution of the existing
one-way `suspend_loyalty_program(text)` helper for rollback/regression handling.
It adds no table privileges and leaves other roles' grants unchanged. Migration
007 already gives the trusted indexer accounting role direct program `UPDATE`
authority; migration 010 neither expands nor removes that existing authority.

Pause trading and affected writers for the reviewed rollout. Inspect actual installed
releases and positions first. Preserve old immutable manifests/blueprint and migrate
legacy positions before they receive unsupported lower prices. Deploy the matching
backend, browser and new holder release; do not substitute test fixture keys/seeds.
Keep the existing loyalty program and all credits. Drain or explicitly revoke old
unbound quotes before switching incompatible release/configuration; preserve pending
candidates and resolve provider-unknown bodies through their original identities.
Run migrations before restarting the public API with its newly restricted role.
A missing private authorizer fails closed rather than falling back to public writes.

Before enabling holder pricing, verify the canonical mint-history prefix through Fox
cutoff 144121491, native policy preimage/hash, supply-one rows and current history
health. The public `/config` advertises only Bad Fox 3D on mainnet. Adding any future
category requires a new reviewed configuration/release after mainnet launch; runtime
environment variables cannot inject a new policy.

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
public hash, trusted CA, database migration checksums, canonical checkpoint and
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
identity, TLS/network policies, scoped DB grants, immutable manifests, migration
cutover, classification coverage, signer outage/recovery and representative
transaction lifecycles in the target environment. Production trading activation
remains behind the existing explicit operator gate. Report **Implemented**,
**Tested**, **Deployed** and **Deployment-verified** independently.
