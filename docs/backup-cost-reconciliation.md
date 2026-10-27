# Cloud SQL backup cost reconciliation

`scripts/reconcile-backup-costs.py` reviews supplied, non-secret backup metadata
offline. It opens no cloud, database, provider or billing connection and changes
no retention setting. The selected policy remains **seven PITR days and eight
retained automated backups** on the exact retained `aggro-run-sql` instance.

Cloud SQL reports `maxChargeableBytes` as a maximum byte count for a backup, not
its actual metered usage over an interval. A missing value is unknown; an explicit
`"0"` is known zero for that metadata field. See the
[BackupRun API field definition](https://docs.cloud.google.com/sql/docs/postgres/admin-api/rest/v1beta4/backupRuns).

Backups after the first are incremental. When the oldest backup is removed, the
next oldest can grow to preserve the baseline. The reconciler therefore sums
each listed maximum size **once**, includes manual and final backups, and reports
changed sizes and missing IDs at later sampled endpoints. It does not multiply a
database's size by the configured backup count. See
[backup sizing](https://docs.cloud.google.com/sql/docs/postgres/backup-recovery/backups#backup-size).

The inventory does not need to contain eight backups while history is building.
The policy check compares configuration with seven/eight; it does not confuse
the current list length with configured retention. Google recommends an automated
backup count one greater than the log-retention days. See
[retention guidance](https://docs.cloud.google.com/sql/docs/postgres/backup-recovery/backup-options#transaction-log-retention).

## Inputs and provenance

Use a new report path in a real directory, without symlink path components. Inputs
are bounded regular JSON files (at most 4 MiB); the report is created exclusively
with mode `0600`, never overwriting an existing path. Relative paths are resolved
from the working directory. On systems where `/tmp` is a symlink, use the real
`/private/tmp` path. Files must contain no credentials or private data.

The inventory accepts:

- A complete `schemaVersion: 1`, `kind: "QualificationEvidenceCollection"`
  collector document. Only its `backupSnapshot` is consumed; other readiness
  claims and fields are not propagated.
- One exact `CloudSQLBackupSnapshot` object, as below.
- A JSON array of exact snapshots, oldest to newest; or
  `{"schemaVersion":1,"kind":"CloudSQLBackupSnapshotSeries","snapshots":[...]}`.

```json
{
  "schemaVersion": 1,
  "kind": "CloudSQLBackupSnapshot",
  "instance": "projects/ben-gcloud/instances/aggro-run-sql",
  "createTime": "2026-10-24T16:24:16.039Z",
  "observedAt": "2026-10-27T05:00:00.000000001Z",
  "evidenceSha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "source": "imported",
  "status": "observed",
  "complete": true,
  "identityMatched": true,
  "policy": {"pitrDays": 7, "retainedBackups": 8},
  "backups": [
    {
      "id": "1",
      "instance": "aggro-run-sql",
      "status": "SUCCESSFUL",
      "type": "AUTOMATED",
      "maxChargeableBytes": "107374182400",
      "location": "us",
      "startTime": "2026-10-27T03:00:00Z",
      "endTime": "2026-10-27T03:05:00Z"
    }
  ]
}
```

This is a synthetic format example, not native evidence. Exact snapshot and
backup fields are required. Nullable fields are `observedAt`, `evidenceSha256`,
both policy values, backup `instance`, `maxChargeableBytes`, `location`,
`startTime` and `endTime`. `createTime` is required to bind the instance lifetime.
`source` is `imported` or `native`; `status` is `observed`, `unavailable` or
`missing`. Provider backup status/type values must be bounded uppercase enums;
unknown enums are retained as unresolved. Identifier and byte-count strings are
canonical nonnegative signed-int64-range decimal strings; JSON integers are not
accepted for these API fields.

The consumer checks the resource, creation timestamp and each backup's instance
again. `identityMatched` and a `native` source label remain supplied metadata
claims, not independent origin authentication. Both input files are SHA-256
hashed, and each normalized snapshot hash and supplied evidence hash is retained.
The report never inherits a producer's qualification result. Imported hashes
bind supplied bytes; they do not make those bytes native proof.

## Explicit rates

Supply rates separately, with exact backup locations, region, effective windows
and dated primary sources. There are no default prices, free-tier offsets,
budget ceilings or inferred location mappings. Rate windows for a single
location may touch but cannot overlap. Missing location coverage stays unpriced,
not free. UTC timestamps support up to nine fractional digits; effective end
times are exclusive.

```json
{
  "schemaVersion": 1,
  "kind": "CloudSQLBackupRateSchedule",
  "region": "us-central1",
  "currency": "USD",
  "unit": "GiB-hour",
  "rates": [
    {
      "backupLocation": "us",
      "usdPerGiBHour": "0.1",
      "effectiveFrom": "2026-10-27T00:00:00Z",
      "effectiveUntil": "2026-10-28T00:00:00Z",
      "source": {
        "url": "https://cloud.google.com/sql/pricing",
        "retrievedAt": "2026-10-26T00:00:00Z"
      }
    }
  ]
}
```

The sample `0.1` rate is deliberately synthetic. Replace it with a reviewed rate
and its actual retrieval/effective dates before making a financial comparison.
The tool validates source URL shape and chronology, but never fetches or verifies
the published tariff. It accepts credential-free Google Cloud SQL pricing or
backup documentation URLs only; no query strings, fragments or user information.

## Usage and report interpretation

Review supplied inventory without extrapolating costs past its observations:

```sh
python3 scripts/reconcile-backup-costs.py \
  --input /private/tmp/backup-snapshots.json \
  --rates /private/tmp/backup-rates.json \
  --as-of 2026-10-27T05:00:01Z \
  --max-age-seconds 21600 \
  --out /private/tmp/backup-metadata-review.json
```

An explicit `--forecast-until 2026-10-28T05:00:00Z` adds a fixed-inventory scenario
starting at `--as-of`, using the last supplied snapshot. It assumes the included
maximum sizes remain unchanged through that horizon. It does not add future
daily backups or predict deletion, growth, rebasing, policy pruning or residual
billing. It is therefore **neither a guaranteed future bound nor an actual bill
cap**, even when every supplied field is available. No interpolation of sampled
endpoints or actual charged byte-hours is attempted.

Amounts use exact integer nanosecond durations and exact decimal rate fractions.
Each backup/rate-window term is rounded upward to one USD micro before summing.
No binary floating-point timestamp or monetary arithmetic is used. Billable-size
fields are never interpreted as invoice line items.

- `knownListedMaximumBytesSubtotal` sums known sizes once for correctly identified
  listed rows. It remains a partial subtotal when some rows lack sizes, locations
  or lifecycle evidence. It is `null` when the snapshot identity or observed
  inventory is unavailable; unknown inventory is never declared free.
- `completeListedMaximumBytesSum` is available only when the observation is fresh,
  declared complete, correctly bound, hash-bearing and consistent with the selected
  policy, and every row has a known size/location/type with successful lifecycle
  status and observed start/end times within the instance lifetime. Missing
  successful-backup lifecycle times preserve the partial size subtotal and priced
  reserve but withhold complete row and aggregate forecasts. Its name describes
  supplied metadata arithmetic, not a native cap.
- `knownFixedInventoryReserveUsd` prices the available portion of the explicit
  scenario. Missing rates, unknown rows and incomplete inventories remain visible.
  `completeFixedInventoryReserveUsd` is `null` unless every relevant scenario term
  and supplied-evidence check is complete. This does not establish qualification,
  continuously observed usage, funding approval or an invoice total.
- Pending, failed, skipped, deletion-pending, deletion-failed, deleted and unknown
  states retain possible residual liability. Known maximum sizes are included in
  the partial reserve; they are not silently treated as already unbillable. A
  deleted status or an ID absent from a later list proves no physical erasure,
  native pruning or reconciled residual bill.
- Every interval between samples is unknown. The gap after the latest timestamp
  is reported explicitly and is not extrapolated by default. A missing or denied
  latest observation never falls back to an older success as a current inventory.
- Retention expiry and deletion authority are always unestablished. The forecast
  end is a modeling horizon; unresolved retained liability continues afterward,
  with its tail owner explicitly unknown until an operator assigns one.

`actualBackupCostUsd`, `actualChargedByteHours` and `billCapUsd` remain `null`;
qualification, execution/funding approval and retention-change authority remain
`false`. Reconcile actual metered backup usage and lifecycle billing separately.
CLI parse failures use a fixed diagnostic and withhold supplied argument values;
unsupported options and malformed quantities never echo their contents.
This tool complements the separate NFT-303 conservative full-copy funding
scenarios; it does not overwrite them or turn their allowance into spending
authority. Seven-day recovery coverage still requires the actual native recovery
window, not these cost calculations.

Run the credential-free focused checks with:

```sh
python3 scripts/test_reconcile_backup_costs.py
```
