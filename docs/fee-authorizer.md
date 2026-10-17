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

## Release verification boundary

Local Aiken, protocol-budget, browser, Go/PostgreSQL/race and mocked KMS tests are
implementation evidence. Before release, separately verify actual IAM and key
identity, TLS/network policies, scoped DB grants, immutable manifests, migration
cutover, classification coverage, signer outage/recovery and representative
transaction lifecycles in the target environment. Production trading activation
remains behind the existing explicit operator gate. Report **Implemented**,
**Tested**, **Deployed** and **Deployment-verified** independently.
