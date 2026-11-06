# AWS identity, signing and private object storage on Render

Render Pro services use a separate IAM role for each workload. Set `AWS_ROLE_ARN`
on the service; Render creates and rotates its OIDC token and supplies
`AWS_WEB_IDENTITY_TOKEN_FILE`. Do not set the token-file variable manually in the
service configuration. The AWS identity provider audience is `sts.amazonaws.com`.
Scope each role's trust policy to the exact Render workspace/environment/service
subject, without workspace-wide wildcards. See [Render managed OIDC](https://render.com/docs/oidc).

`internal/awsidentity.LoadRenderConfig` requires `AWS_REGION=us-east-2`, an exact
IAM role ARN and a readable token file. It refuses static credentials, profiles,
shared configuration overrides, container credential sources and custom AWS
endpoint/CA overrides. It disables shared credential/configuration files, IMDS,
HTTP proxies and redirects. The SDK caches short-lived STS credentials and reads
the rotating token file again when they expire. No credential values are logged.
The authorizer's role receives only the approved key's public-key/signing rights;
public API and console roles receive no KMS signing rights. Backup and object
storage rights belong to separately scoped identities.

## Private signer contract

`feeauthorizer.NewAWSKMSSigner` accepts an AWS KMS client, a full single-region
Ohio key ARN, the reviewed release's public-key hash and explicit activation
configuration. It fetches public metadata once at startup and verifies exact ARN,
`SIGN_VERIFY` usage, `ECC_NIST_EDWARDS25519` key spec, supported
`ED25519_SHA_512` algorithm, DER public-key type and Cardano public-key hash.
Aliases, key IDs without ARNs, other regions and multi-region key IDs are refused.
The adapter implements the existing private `FeeSigner` interface; it exposes no
public signing endpoint.

AWS documents `ED25519_SHA_512` with `MessageType=RAW`; the prehash variant instead
uses `DIGEST`. The adapter sends the original 32-byte Cardano transaction-body
hash as the Ed25519 message, without an additional caller-side prehash. It checks
the returned ARN and algorithm and verifies the 64-byte signature with Go's
Ed25519 implementation before returning it. See [AWS key specifications](https://docs.aws.amazon.com/kms/latest/developerguide/symm-asymm-choose-key-spec.html),
[GetPublicKey](https://docs.aws.amazon.com/kms/latest/APIReference/API_GetPublicKey.html)
and [Sign](https://docs.aws.amazon.com/kms/latest/APIReference/API_Sign.html).

The [default-off activation control](market-activation.md) independently blocks
signing even after startup public-key verification succeeds. Public-key reads do
not require trading activation. Sign operations still require prior independent
transaction, wallet-witness, ownership and economic validation by the private
authorizer. Setting up AWS credentials or installing a key does not grant release
or on-chain activation approval.

## Qualification boundary

Local tests use synthetic keys, fake SDK responses and a simulated STS transport.
They verify request semantics, expiry-triggered token rotation, pin mismatches,
malformed responses, cancellation and inactive signing denial. They do not prove
native AWS Ed25519 interoperability, Render OIDC trust, IAM least privilege or
network access. Native qualification requires the new account, exact resource
identities and a separately reviewed fixed synthetic nontransaction challenge.
It must not use a wallet transaction body or activate trading. Native key
nonexportability and provisioning policy remain deployment acceptance evidence.

## Fixed native KMS qualification

`/app/runtimecheck` also provides `--mode kms-metadata` and
`--mode kms-synthetic`. These are explicit operator commands, separate from the
application signer and release installation. Both require `MARKET_IS_LIVE=false`
and authenticate the STS exchange and caller before any KMS request. They accept
only this compiled target:

| Identity | Required value |
| --- | --- |
| Account / region | `374315430813` / `us-east-2` |
| Role | `arn:aws:iam::374315430813:role/aggro-render-authorizer` |
| Service | `srv-dbj305m7bikc73e9c8cg` |
| Workspace | `tea-dbiu4c2jnfac73bkd3n0` |
| Environment | `evm-dbiv2bajnfac73bmtu50` |
| Key ARN | `arn:aws:kms:us-east-2:374315430813:key/97585b0b-2fc8-4d4d-9d5b-c6aed7155577` |
| Public-key hash | `9876254cba8a417a6ee887655468e945743adf4f3eeee12687fd0a7b` |

These pins do not assert that the role is provisioned or currently authorized.
Review the actual role trust/policies, key metadata/policy/grants, native target,
image, execution budget and authorization before running either command. No key
creation, policy change or trading activation occurs in the helper.

The metadata command is:

```sh
/app/runtimecheck --mode kms-metadata --account 374315430813 \
  --role-arn arn:aws:iam::374315430813:role/aggro-render-authorizer \
  --service-id srv-dbj305m7bikc73e9c8cg \
  --workspace-id tea-dbiu4c2jnfac73bkd3n0 \
  --environment-id evm-dbiv2bajnfac73bmtu50
```

It makes one `GetPublicKey` call and verifies the exact key ARN, key spec, usage,
algorithm, bounded DER Ed25519 public key and pinned Cardano hash. It never calls
`Sign`. `AWS_KMS_KEY_ARN` may be unset for a signerless workload; if present it
must match the compiled key. Neither mode accepts a key/hash override, message,
file, CBOR, object scope, positional input or rotation-timeout option.

Changing only the mode to `kms-synthetic` additionally requests at most one
`Sign`, **only after separate native admission for this fixed synthetic signing
operation**. Its message is the SHA-256 digest of the literal UTF-8 bytes
`aggro.native-acceptance.kms.v1\x00synthetic-nontransaction-fixture\n`, with
`\x00` representing one NUL byte and `\n` one newline. The fixture identifier is
`aggro.runtimecheck.kms.synthetic.v1`. This is a new nontransaction fixture, not
a reproduction of an earlier root qualification. It never uses a wallet body or
caller-selected digest. Signing uses `ED25519_SHA_512` and `MessageType=RAW` over
those exact 32 bytes. The helper verifies the returned key/algorithm/signature and
locally rejects a one-bit altered message; it makes no second signing request.

IAM permission for this key does not bind `Sign` to these challenge bytes. The
fixed-message restriction is enforced by this reviewed binary; an exact-key RAW
Sign grant still gives that role general RAW signing capability on the key.
Review that authority and its lifetime separately before native execution.

Both modes use the same one-attempt SDK configuration and total 30-second deadline
as identity checks; an outer 40-second process bound can cover shutdown overhead.
There is no automatic retry. Failures produce fixed `runtimecheck_kms_metadata_*`
or `runtimecheck_kms_synthetic_*` diagnostics; credentials, token paths, raw
provider errors and signatures are not output. Successful `kms` receipts contain
only compiled public identity/hash, metadata/signature verification booleans,
the fixed challenge identifier when applicable, and `marketIsLive:false`.
Metadata receipts report synthetic signature verification as false. Both modes
retain `rotationVerified:false` and emit no partial success receipt on failure.

A synthetic success proves only this fixed challenge under the identified
workload and key. It does not prove key nonexportability/provisioning policy,
negative IAM permissions, token rotation, an immutable contract release,
transaction/wallet validation or permission to sign transactions. The production
signer's `RequireLive` boundary remains unchanged. A release is still required
before installing an application signer; these operator modes do not set a
release, enable the market or expose a public signing endpoint. Local tests
verify the real public-key pin separately from synthetic-key signature fixtures;
they do not possess the production private key or establish native KMS access.

## Private S3 versions

`objectstore.Open(ctx, bucket, prefix)` loads the same rotating OIDC provider and
constructs the pinned AWS SDK v2 S3 client. Use distinct workload roles: API media
read/write under `cardano/`, broker evidence read/write under `evidence/`, and an
independent backup role under its backup prefix. The API has no KMS, provider or
cloud management permissions. Console has no AWS object/signing permissions.

The bucket must be in `us-east-2`, versioning enabled, Block Public Access enabled,
and bucket-owner-enforced ownership. The adapter uses SSE-S3 encryption, no ACLs,
no public URLs and conditional immutable creation. Scope permissions to approved
buckets/prefixes: `s3:PutObject`, `s3:GetObjectVersion`; create conflict recovery
also needs `s3:GetObject` for its initial current-version HEAD. It immediately
pins and rechecks that version's checksum and length. Every ordinary read uses
exact VersionId. Deny object/version deletion and deny runtime roles permission
to change lifecycle or versioning settings. Independently verify that no lifecycle
expiration rules exist: a bucket-policy deny does not stop S3 Lifecycle from
deleting objects. Native settings are a separate acceptance gate. See
[S3 Lifecycle behavior](https://docs.aws.amazon.com/AmazonS3/latest/userguide/object-lifecycle-mgmt.html).

Uploads require SHA-256 returned by S3 and exact-version HEAD verification.
Reads verify original bytes against the stored SHA-256; archive ranges verify
both compressed and original payload checksums. ETags are never checksum evidence.
The adapter exposes no delete, list, bucket-management or signed-URL API. It
retains all versions until current SQL references, native PITR and at least seven
retained daily dump manifests can be proven unreachable. This implementation
provides safe retention, not a PITR-aware purge proof. See
[evidence and media version contract](evidence-archive.md#s3-version-contract).

Official API contracts: [PutObject](https://docs.aws.amazon.com/AmazonS3/latest/API/API_PutObject.html),
[HeadObject](https://docs.aws.amazon.com/AmazonS3/latest/API/API_HeadObject.html), and
[GetObject](https://docs.aws.amazon.com/AmazonS3/latest/API/API_GetObject.html).
Local fake SDK and PostgreSQL18 tests establish contract behavior; they do not
establish native versioning, IAM, lifecycle, checksum or restore readiness.

Private service TLS keys use a separate offline CA, never the Cardano KMS key.
See [offline certificate provisioning](private-service-certificates.md).

## Bounded native identity and object acceptance

The unified image includes `/app/runtimecheck`, an explicit operator acceptance
command, separate from application entrypoints. Supply only nonsecret expected
identifiers:

```sh
/app/runtimecheck --mode identity --account 374315430813 \
  --role-arn arn:aws:iam::374315430813:role/REVIEWED_ROLE \
  --service-id ACTUAL_RENDER_SERVICE_ID \
  --workspace-id ACTUAL_RENDER_WORKSPACE_ID \
  --environment-id ACTUAL_RENDER_ENVIRONMENT_ID
```

It requires `RUNTIME_PLATFORM=render`, `MARKET_IS_LIVE=false`, exact matches with
`AWS_ROLE_ARN` and `RENDER_SERVICE_ID`, and the strict Render AWS configuration
above. Only pathless IAM role ARNs in the approved account are accepted. All
arguments are validated before AWS requests. The SDK exchanges Render's token
and validates the authenticated `AssumeRoleWithWebIdentity` response before
credentials can enter the SDK cache: `Provider` must exactly equal either the
full issuer `https://oidc.render.com/<workspace>` or the account-bound provider
ARN `arn:aws:iam::374315430813:oidc-provider/oidc.render.com/<workspace>`.
No normalization, bare hostname, wildcard, extra path or trailing slash is accepted.
`Audience` must be `sts.amazonaws.com`, and
`SubjectFromWebIdentityToken` must exactly match
`workspace:<workspace>:environment:<environment>:service:<service>`. Missing or
mismatched claims are refused even if an overly broad IAM trust policy allowed
the exchange. Workspace and environment arguments require exact `tea-`/`evm-`
identifiers (or the explicit `default` environment), without wildcards. This
uses STS-authenticated claims, not locally decoded JWT contents or environment
variables as token evidence. It then calls STS `GetCallerIdentity`; the returned
account and assumed-role identity must match. See the
[AWS response fields](https://docs.aws.amazon.com/STS/latest/APIReference/API_AssumeRoleWithWebIdentity.html#API_AssumeRoleWithWebIdentity_ResponseElements).
The API reference describes the issuer URL; the
[AWS EKS STS exchange example](https://docs.aws.amazon.com/eks/latest/best-practices/identity-and-access-management.html)
shows the registered provider ARN. Successful receipts identify the observed form
only as `providerRepresentation: https_issuer` or `iam_oidc_provider_arn`, never
by echoing an unvalidated provider value.
`GetCallerIdentity` requires no additional IAM identity-policy permissions. Each request,
including credential exchange, has one attempt and no automatic retry; the whole
identity/object check has a 30-second deadline. The separate timed rotation
mode below defaults to a 20-minute deadline, with an explicit bounded operator
override. SDK errors and session identifiers are not logged.
Failures emit fixed `runtimecheck_<stage>_<cause>` codes, distinguishing token
file access, credential exchange, authenticated claim mismatches and caller
identity failures. Unknown provider error codes/messages and token-file paths
are never echoed. Preserve failed receipts when investigating native access;
do not broaden trust or substitute credentials to make a check pass.

For `--mode object-roundtrip`, add exactly one `--scope`:

| Scope | Configured bucket | Required prefix |
| --- | --- | --- |
| `media` | `MEDIA_BUCKET` | `cardano/` (fixed) |
| `evidence` | `EVIDENCE_ARCHIVE_BUCKET` | `EVIDENCE_ARCHIVE_PREFIX=evidence/` |
| `backup` | `BACKUP_BUCKET` | `BACKUP_PREFIX=database/` |

Identity admission precedes all object calls. The command accepts no custom key,
message or file input. It conditionally writes fixed domain-separated synthetic
bytes to `<prefix>qualification/runtimecheck-v1.bin`, then verifies exact-version
HEAD metadata and GET bytes through the existing objectstore adapter. Repeated
checks may reuse the same immutable version after verifying its contents. Output
contains only expected identity metadata and the verified locator/version/hash;
the synthetic payload is not printed. The object is retained; no deletion, list,
SQL, provider, KMS, signing or activation operation is available. Existing scoped
S3 permissions suffice; do not broaden IAM for this helper.

Success proves this service's current token exchange and, for object mode, this
one versioned object's round trip. It does not prove token rotation across
expiry, negative IAM boundaries, lifecycle settings, all retained objects,
backup restoration, or trading readiness. These modes always report
`rotationVerified=false`. Local fake-SDK tests establish validation, retry,
mismatch, checksum, cancellation and secret-output behavior, not native AWS
acceptance.

For bounded native token and credential rotation acceptance, use
`--mode identity-rotation` with the same exact account, role, service, workspace
and environment arguments; no object scope is accepted. The optional
`--rotation-timeout` accepts a Go duration
from `20m` through `75m`, inclusive; omitting it preserves the `20m` default.
The option is rejected in identity and object-roundtrip modes, even when explicitly
set to `20m`. This changes only the total observation budget. Credential duration,
poll interval, grace period, message and token path remain nonconfigurable.
Run it in one dedicated service job or authorized operator shell; it is unsuitable
for a predeploy hook. A shorter parent deadline still applies.

The qualification-only provider requests `DurationSeconds=900`, the
[documented STS minimum](https://docs.aws.amazon.com/STS/latest/APIReference/API_AssumeRoleWithWebIdentity.html).
Application credential configuration is unchanged. The check obtains and
validates the first identity, verifies an immediate SDK credential-cache hit,
and then reopens Render's token file every 15 seconds using a bounded 64 KiB
regular-file reader. Projected-file symlinks and atomic replacement work; empty,
oversized or nonregular files fail closed. This bounded reader also applies to
the other runtimecheck modes.

The probe waits for both changed token bytes and the first STS credential's
actual response expiry plus two seconds. It requires the corresponding
monotonic elapsed interval as well as wall time to pass, so a forward wall-clock
jump cannot create early-expiry evidence. It retains the same SDK credential
cache and client, with zero early-expiry window and jitter. It never invalidates
that cache, rewrites the token, adjusts credential expiry, decodes JWT claims,
or constructs a replacement cache during the wait.

Only then does a second `GetCallerIdentity` trigger the SDK's normal expiry
refresh. Both exchanges must pass the exact provider, audience and subject
checks; both caller identities must match the approved account and role. The
actual token submitted on the second exchange must differ from the first, and
the returned credential set must differ and have a later, still-valid expiry.
The probe allows at most two exchanges and two identity requests, one attempt
per request, with 30-second operation bounds inside the selected total bound.
The override does not invalidate the cache, request longer STS credentials,
accelerate expiry, add retries, or relax either authenticated exchange.
It makes no object, KMS, chain-provider, SQL or activation calls.

Only full success produces `rotationVerified=true`, with fixed booleans,
exchange count, UTC credential expiry timestamps, elapsed milliseconds and the
validated provider-representation enum. Token contents, token/credential
fingerprints, access keys, session identifiers and credential values are never
printed, including on failures. Fingerprints are used only in memory to compare
the observed file, actual submitted tokens and returned credentials.

[Render documents automatic token rotation](https://render.com/docs/oidc) but
publishes no AWS refresh interval. Neither the default nor an extended observation
budget guarantees success. Separate inspection of unverified JWT lifetime fields
may inform an operator's time budget, but those fields are not identity evidence,
rotation proof or inputs to this acceptance helper. The helper never decodes JWT
claims to choose its deadline or decide whether to refresh. For a reviewed
one-off exercise, `--rotation-timeout 70m` can be paired with an outer 72-minute
process timeout; the cost and target must be checked before execution, and a
timeout does not authorize an automatic retry. An unchanged token, cancellation,
timeout or any failed identity check leaves rotation unproven and emits only a fixed failure code;
do not force refresh or broaden trust to turn that result into a pass. Local
SDK fixtures return deliberately short synthetic expiries while still
asserting a 900-second request. They prove the code path, not native elapsed
expiry or platform rotation. A successful native receipt applies only to the
identified service and observed rotation cycle.

Timeouts during the rotation wait distinguish the last successful bounded token
read from the actual credential-expiry threshold at exit:

| Fixed diagnostic suffix (after `runtimecheck_rotation_`) | Observation |
| --- | --- |
| `timeout_token_unobserved` | The wait ended before its first successful token read. |
| `timeout_token_unchanged` | The last read matched the first exchanged token; both expiry clocks crossed the threshold. |
| `timeout_expiry_not_crossed` | The last read differed, but the wall and monotonic expiry requirement was not satisfied. |
| `timeout_token_unchanged_and_expiry_not_crossed` | The last read matched and the expiry requirement was not satisfied. |
| `timeout_before_refresh` | The last read differed and expiry crossed while waiting; the deadline prevented another exchange. |

Cancellation remains `runtimecheck_rotation_canceled`. These labels do not prove
the file stayed unchanged between polls, explain a provider's rotation cadence,
or establish successful rotation. A later read that reverts to the original token
replaces the prior diagnostic observation. No token, fingerprint, credential,
path or raw provider error appears in the diagnostic. Earlier receipts containing
only `runtimecheck_rotation_timeout` do not establish which condition was missing.
