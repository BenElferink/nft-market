# Qualification metadata collection

`scripts/collect-qualification-evidence.py` normalizes captured metadata for the
exact retained P-NFT-13 SQL instance. The default import path has no credential,
subprocess or network activity. It complements the [launch proposal](launch-qualification.md)
and [backup-cost reconciler](backup-cost-reconciliation.md); none of these tools
qualifies a profile, authorizes execution or approves cutover.

```sh
python3 -B scripts/collect-qualification-evidence.py \
  --input /private/tmp/qualification-captured-inputs.json \
  --input-sha256 LOWERCASE_SHA256_OF_THAT_FILE \
  --out /private/tmp/qualification-evidence.json
```

`--input-sha256` is optional and compares local bytes only. A matching hash does
not authenticate the supplied observation or its claimed origin. Imported input
always yields `inputOrigin: imported`, `importedAuthenticityVerified: false` and
`nativeAttestation: false`, even when it claims to have come from a native API.
Do not relabel synthetic fixtures, reconstructed metadata or a hand-edited
capture as an authenticated native receipt.

Use absolute file paths with no symlink in any component. Input must be a regular
file of at most8MiB; pipes, directories, duplicate JSON keys, fractional JSON
numbers and nonfinite values are refused. The output is an exclusive mode0600
regular file, never overwritten. Unknown body fields are discarded; environment
variables, credentials, raw provider errors, response headers and arbitrary URLs
are not copied into the report. Refusal diagnostics contain fixed categories.

## Captured input contract

The exact synthetic fixture is `fixture()` in
`scripts/test_collect_qualification_evidence.py`; its data is not operational
evidence. The envelope has:

| Field | Shape |
| --- | --- |
| `schemaVersion` | Integer1. |
| `kind` | `QualificationCapturedInputs`. |
| `claimedOrigin` | Optional `native`, `imported` or `null`; unverified when imported. |
| `sql` | Exactly `instance`, `recovery`, `backupPages`, `backupDetails`. |
| `platform` | `null`, or exactly `api`, `worker`, `gke`, each a captured read or `null`. |

A captured read has exactly `observedAt`, `httpStatus`, `body`. Observation time
is UTC RFC3339 `YYYY-MM-DDTHH:MM:SS[.fffffffff]Z` with up to9 fractional digits,
or `null`. HTTP status is an integer100–599 or `null`; body is an object or
`null`. Preserve each read's original observation time. Do not advance instance
identity or policy time when a later backup is read. Metadata older than24hours,
future by even one nanosecond, missing or denied is unusable for a fresh report
and adds a gap. The JSON body may be a native API object; only selected safe
fields reach the output.

`sql.instance` and `sql.recovery` are a read or `null`. Instance metadata must
match project `ben-gcloud`, name `aggro-run-sql`, connection
`ben-gcloud:us-central1:aggro-run-sql` and createTime
`2026-10-24T16:24:16.039Z`. Equality of these supplied fields is not proof of
their authenticity. Missing or mismatched identity makes the backup snapshot
unavailable and incomplete. Policy comes only from this instance read's
`settings.backupConfiguration`, including `transactionLogRetentionDays` and
`backupRetentionSettings` with `retentionUnit: COUNT`.

The recovery object supplies `earliestRecoveryTime` and `latestRecoveryTime`.
The report uses integer nanoseconds for the span and lag, emitted as exact
decimal strings. The interval must follow instance creation and end no later
than its own observation. `sevenDayWindowReported` describes only the supplied
native-window metadata; `coverageQualified` and `productionRecoveryProven`
remain false. Configuration and elapsed time alone never establish a usable
recovery window, application RPO/RTO, restored correctness or production safety.

`backupPages` contains at most8 reads, each additionally having `pageToken`
(`null` for the first page). Body `items` has at most50 backup objects per page.
The next read must use exactly the preceding `nextPageToken`; an absent or empty
next token terminates the inventory. Repeated tokens, out-of-order pages,
duplicates, a denied page or a truncated chain keep the snapshot incomplete.
At most128 unique backup IDs may be represented.

`backupDetails` contains at most128 reads, each additionally having `id`, a
nonnegative integer decimal string without leading zeros (except `0`), up to19
digits and no greater than signed-int64 maximum `9223372036854775807`. List IDs,
detail-envelope IDs and future native detail-GET arguments share this bound;
invalid native list IDs never reach a detail request. The read body must have
that same ID and `instance: aggro-run-sql`.
Every listed backup requires a matching successful detail read; missing, denied,
stale, mismatched or unlisted details prevent completeness. A list row can omit
`instance`, but a supplied wrong instance is a mismatch. Backup IDs are unique
only within the bound instance. No backup is created, forced or restored.

Each normalized backup contains exactly `id`, `instance`, `status`, `type`,
`maxChargeableBytes`, `location`, `startTime`, `endTime`. Unknown statuses/types
become `UNRECOGNIZED`, never a success. Byte values are nullable decimal strings,
preserving integers beyond JavaScript's exact-number limit, within the same
nonnegative signed-int64 range. Oversized or otherwise invalid sizes become
unknown with a gap, never an out-of-contract numeric value for the reconciler.
PITR policy values outside1–35days and retained counts outside1–365 become
unknown; the selected target remains7days/eight backups, with drift reported.
The
[native field](https://docs.cloud.google.com/sql/docs/postgres/admin-api/rest/v1beta4/backupRuns)
is **maximum chargeable bytes**, not exact invoiced storage or a full-copy
measurement. It may appear in a detail GET when absent from the list. A valid
complete inventory can still have unknown byte values; the cost reconciler must
retain that gap rather than treating them as zero.

The full output's `backupSnapshot` is a `CloudSQLBackupSnapshot` with
`schemaVersion:1`, exact `instance` resource and `createTime`, nullable
`observedAt`/`evidenceSha256`, `source`, `status`, `complete`, `identityMatched`,
`policy: {pitrDays, retainedBackups}` and `backups`. Its observation time is the
**oldest** required instance/list/detail observation. Completeness describes
inventory collection, not billable-byte accuracy, a transactional snapshot,
native attestation or a qualification pass. Denied/partial inventory and identity
mismatches are explicitly unusable. Recovery/platform failures remain separate
and cannot make a successful SQL read prove overall readiness.

## Optional future native capture

The native transport exists for separately authorized read-only checks. This
implementation work does not authorize a new cloud pass, expand the quiet
six-hour stage follow-up or change any existing approval. Under the retained
choice, keep main SQL running. The one authorized clone has already been used;
this tool cannot create another clone, force a backup, retry a Job, restart a
workload, repair billing, grant IAM, deploy or alter retention.

Only an explicit `--capture-native` selects native access. It uses the existing
fixed `/opt/homebrew/bin/gcloud auth print-access-token --quiet`, keeping the
token in memory. No token, account, command, project, instance or URL argument is
accepted. `SSLKEYLOGFILE` is refused before credentials or TLS context creation.
The existing login/access must already be authorized; the tool neither logs in
nor changes credentials/IAM.

Native default is SQL-only, using direct certificate-verified HTTPS GETs:

1. Exact retained instance settings.
2. Its native `getLatestRecoveryTime`.
3. Its complete paginated `backupRuns` list and one detail GET per unique ID.

Instance denial or identity mismatch stops further SQL requests. Each HTTP
request has no body. Redirects, proxy routing and content encoding are refused;
there are no retries. Limits are8 list pages/128 backups,141 total requests,
1MiB per response body,8MiB aggregate response bytes and120seconds total,
including at most15seconds for the CLI token. Headers are limited to8KiB after
the standard HTTP parser. A10second wall-clock alarm per request also bounds
slow-drip headers/body reads; native transport runs only on the main thread and
refuses a caller's pre-existing active alarm. Bounds or request failures preserve an incomplete
result rather than silently claiming a full inventory. Output is reserved
exclusively before credentials; a failed native attempt may leave that empty
file, which should be reconciled rather than overwritten as a retry.

An additional explicit `--include-platform` selects only fixed native GETs for:

- Run API `projects/ben-gcloud/locations/us-central1/services/aggro-run-api`.
- Run worker `projects/ben-gcloud/locations/us-central1/workerPools/aggro-run-worker`.
- GKE cluster `projects/ben-gcloud/locations/us-central1/clusters/aggro`.

Imported platform reads use the same fixed comparison boundaries. The retained
API UID is separately compared with `7413b6b9-6a9f-47f3-bc23-0fac5da75849`.
The worker's frozen UID is unknown. Image observations accept only immutable
`public-api` or `continuous-worker` digests in the exact regional repository.
Environment/config payloads and tag-only references are omitted. A Run template
reference is not registry publication, exact deployed revision equivalence,
provider qualification or verified behavior; those flags remain false. The
optional GKE read is cluster metadata only, with no Kubernetes API access or
workload/list/telemetry calls.

All supported capture paths keep `profileQualified`, `coverageQualified` and
`cutoverAuthorized` false. Review the remaining gaps with the launch/recovery
owners; never use a clean JSON report as execution authority.

## Focused offline verification

```sh
python3 -B -m unittest scripts/test_collect_qualification_evidence.py
```

The suite uses synthetic bodies and an in-memory fake HTTPS adapter. It covers
exact identity, missing/denied/billing-disabled observations, nanosecond time,
stale/future metadata, paging/details completeness, unknown bytes, secret-field
filtering, output safety, default no-network behavior and fixed-GET bounds. It
does not invoke `gcloud`, contact Google/provider services or establish native
qualification.
