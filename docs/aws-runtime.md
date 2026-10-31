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
