# Market activation control

Backend `MARKET_IS_LIVE` is independent of contract-release installation, registry
initialization, provider readiness and the presence of a valid signing key. It
accepts only the exact strings `true` and `false`; an unset or empty value is off.
Other values fail startup. Keep it unset or `false` throughout the fresh-state
Render rebuild. Enabling it is a separate operator action requiring approval.

`config.Activation` is the shared process-local contract. Its zero value denies
transaction signing and submission with `config.ErrMarketInactive`. Load it from
trusted startup configuration, never from an HTTP request, database replay or
provider response. Configuration is immutable for a process lifetime: changing
an environment variable requires replacing every affected running process. This
is not a distributed instantaneous revocation mechanism; already-issued signatures
and transactions already dispatched to the chain cannot be revoked by this flag.

## Enforced boundaries

- The public API returns `tradingAvailable: false` without consulting chain
  readiness when inactive. It retains the configured public release metadata.
- API and private-authorizer transaction/registry submission endpoints reject
  inactive requests before forwarding, provider queries or database writes.
  Registry initialization, publication, updates, transfers and claims all use
  this submission boundary.
- `transactions.Service` checks activation before validation, durable-candidate
  writes, signing and recovery/resubmission of stored signed bytes. Its internal
  signing helper also rejects an inactive call. The KMS adapter independently
  checks activation before signing network I/O, even with a valid pinned key.
- Provider submission, raw Ogmios `submitTransaction` RPC, persistent-session
  calls and recognized HTTP submission envelopes reject inactive calls before
  dispatch. This known pre-dispatch denial is not reported as an ambiguous
  pending transaction.

Passive transaction preparation, validation/evaluation, chain reads, indexing,
wallet proof verification and off-chain authenticated administration remain
subject to their existing authorization and validation rules. They do not gain
signing or submission authority. Validation of a registry initialization is
passive; actually initializing it requires a submission and is denied while off.
Browser wallet connection policy remains a separate frontend control.

## New runtime integration

A broker or replacement signer must load its own activation configuration and
check `RequireLive()` at its mutation/signing/dispatch boundary. Pass the same
configuration into every transaction service and provider instance it owns.
Preserve the typed denial across retries and job recovery: do not transform it
into a pending submission or resubmit stored artifacts. A public process must
never receive signer authority merely because activation is enabled.

The shared contract and existing provider boundary are available for the Render
broker integration. These checks alone do not establish that a newly built broker
or replacement AWS signer enforces the contract; their concrete dispatch paths
require their own tests and native deployment verification.

The flag does not prove an installed release is usable or grant control over
positions associated with old release/signing identities. When enabled, the
existing release, registry, ownership, wallet-witness, economic and provider
checks still apply. No on-chain activation is performed by setting up this code.
