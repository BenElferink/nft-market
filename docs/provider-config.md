# Broker provider configuration

`Render provider configuration` is a manually dispatched GitHub workflow for
storing the existing broker's three provider credentials and fixed archive settings. It does not qualify a
provider, start ingestion, enable trading, or request a deployment. The committed
admission file is dormant: dispatch refuses before reading provider credentials
or making Render requests until a reviewed change explicitly arms it.

## Exact scope

The target is `nft-market-broker` (`srv-dbj2g18473hc73b07vr0`) in workspace
`tea-dbiu4c2jnfac73bkd3n0`, environment `evm-dbiv2bajnfac73bmtu50`. The controller
reuses the delivery helper's broker identity, private database, single-instance,
image runtime, predeploy command, no-linked-environment-group and idle-job checks.
It additionally binds the approved immutable image, resolved platform digest and
current live deploy ID. `BROKER_MODE=standby`, `MARKET_IS_LIVE=false`,
`UTXORPC_ORIGINAL_CBOR_VERIFIED=false` and `UTXORPC_METERING_VERIFIED=false` must
remain unchanged throughout the pass.

Only these nine direct service variables can be written:

| Variable | Value source |
| --- | --- |
| `UTXORPC_URL` | Fixed `https://cardano-mainnet.utxorpc-m1.demeter.run` |
| `UTXORPC_API_KEY` | `utxorpc.key` |
| `OGMIOS_URL` | Fixed `wss://cardano-mainnet-v7.ogmios-m1.dmtr.host` |
| `OGMIOS_API_KEY` | `ogmios.key` |
| `KUPO_URL` | Fixed `https://cardano-mainnet-v2.kupo-m1.dmtr.host` |
| `KUPO_API_KEY` | `kupo.key` |
| `UTXORPC_KEY_HEADER` | Fixed `dmtr-api-key` |
| `EVIDENCE_ARCHIVE_ENABLED` | Fixed `true` |
| `EVIDENCE_ARCHIVE_EVICTION_ENABLED` | Fixed `false` |

Archive capture must be configured before the bounded worker starts. Capture
remains idle while the broker is in standby; archive eviction stays disabled.
Existing matching credentials are skipped when only these flags are missing.

Ogmios and Kupo already use the `dmtr-api-key` header in the application. This
workflow does not change their header implementation, rates, account plans,
qualification flags, baseline, IAM permissions or any other role's configuration.
It never sends a request to a provider endpoint.

## GitHub secret and admission

The `render-production` environment secret `DEMETER_BROKER_PROVIDER_CONFIG` must
be a JSON object with **exactly** this structure. The placeholders below are
illustrative and must not be used as real credentials:

```json
{
  "utxorpc": {
    "url": "https://cardano-mainnet.utxorpc-m1.demeter.run",
    "key": "EXISTING_UTXORPC_KEY",
    "keyHeader": "dmtr-api-key"
  },
  "ogmios": {
    "url": "wss://cardano-mainnet-v7.ogmios-m1.dmtr.host",
    "key": "EXISTING_OGMIOS_KEY",
    "keyHeader": "dmtr-api-key"
  },
  "kupo": {
    "url": "https://cardano-mainnet-v2.kupo-m1.dmtr.host",
    "key": "EXISTING_KUPO_KEY",
    "keyHeader": "dmtr-api-key"
  }
}
```

Unknown or duplicate fields, different URLs/headers and empty, non-ASCII,
whitespace-containing or oversized keys are rejected. Secrets enter only the
configuration step's environment and are removed from the Python process's
environment after parsing. They remain in process memory as required for
comparison and transmission to Render; Python does not guarantee secure memory
erasure. No individual credential or credential hash is logged or written to a
receipt. The source and tests contain no actual credentials.

Credential transfer into GitHub and Render needs its own applicable authority;
merging this dormant tooling does not grant it. The existing
`RENDER_DEPLOY_API_KEY` is a Render management credential, not a provider key.
Its permissions are broader than the nine operations this controller allows.

After authorization and source review, update
[`deploy/render-provider-config-admission.json`](../deploy/render-provider-config-admission.json)
through the normal reviewed GitHub workflow with `executionApproved: true`, the
exact current `image`, `platform`, `deployId`, and an aware UTC `expiresAt`.
Admission requires 10 minutes to 24 hours remaining. Dispatch only from current
`main`. The job requires `GITHUB_ACTIONS=true` and the exact main-branch
`render-provider-config.yml` workflow reference, checks the repository, event,
branch, source SHA and first run attempt, then checks current `main` again before mutation. It uses the same
`render-production-delivery` concurrency group as image delivery and runs its
mocked tests before loading native credentials. Existing environment controls
continue to apply; this workflow does not create a new manual reviewer gate.

## Write and failure semantics

The [Render per-variable API](https://api-docs.render.com/reference/update-env-var)
accepts `PUT /services/{serviceId}/env-vars/{envVarKey}` with `{"value":"..."}`.
This controller never calls the collection replacement API, service PATCH,
deploy POST, secret-file operations or environment-group mutations. Identical
existing values are skipped. **Any differing nonempty value among the nine
fields refuses the entire pass before its first write**, including public URLs.
Replacing an existing credential requires a separate reviewed operation.

Render documents a Dashboard
[Save only option](https://render.com/docs/configure-environment-variables), but
the per-variable API description does not explicitly establish whether its PUT
can initiate deployment. Save-only is expected, **not proven**. Consequently,
the controller checks the exact live deployment and service-event IDs before
and after every write. Any new event, changed deploy, pending deploy, unrelated
configuration change or uncertain response stops further writes. A possible
same-image redeployment still has standby and both qualification flags false.
Successful readback reports `noDeployRequestIssued=true` and
`apiSaveOnlySemanticsProven=false`; it does not claim no later asynchronous
deployment can occur or that the new runtime configuration is active.

Each PUT has a private, exclusive intent receipt written first. After a lost
response, wrong response or failed readback, the field remains marked uncertain;
no automatic retry, rollback, deletion or replay is attempted. Earlier verified
fields remain recorded. The nine changes are **not atomic** and GitHub
concurrency cannot prevent unrelated Dashboard/API changes. The final full
comparison preserves service configuration (apart from its modification
timestamp), all unrelated environment variables and secret-file contents.
Provider values are compared in memory and removed before the reused delivery
helper computes its aggregate configuration digest.

The controller has an eight-minute monotonic budget, checked before every
request, with the delivery transport's 20-second request timeout; the job has a
12-minute limit. It makes one request per attempted PUT, with no automatic
transport retries or redirects. Cancellation can leave only an intent receipt;
that is an uncertain result, never permission to repeat a write. The workflow
uploads only sanitized receipt JSON, including on ordinary failures.

On any partial/uncertain result, stop and inspect the exact broker's direct
variables, image, deployment and events through an authorized read-only route.
Compare keys without printing or hashing them. Preserve original receipts.
Resolve the uncertain field and observed deployment before considering a fresh
reviewed admission; do not rerun the failed job. Disarm the admission after the
attended operation. Provider qualification, deployment verification and any
future activation remain separate gates.

## Offline checks

```sh
python3 -m unittest discover -s scripts -p test_render_provider_config.py
python3 -O -m unittest discover -s scripts -p test_render_provider_config.py
python3 -m py_compile scripts/render-provider-config.py
```

The synthetic transport exercises exact writes, reused broker admission,
conflicting keys, inactive flags, unrelated config drift, unexpected deployment
and event changes, lost responses, partial progress, deadlines, exclusive
receipts and credential redaction. It does not establish live Render API
save-only semantics or any provider's account identity, tier, metering or quota.
