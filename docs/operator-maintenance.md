# SQL maintenance ownership

The fresh baseline retains a durable maintenance fence for explicit schema and
business repair work. It is separate from worker/source leases and does not stop
application writers. Restore or replay orchestration must separately quiesce and
verify every relevant writer.

`operations.platform_change_fence` stores a nonexpiring kind, unpredictable
owner, monotonic token and start time. Advisory key `1095191378` serializes
admission and recovery. A crash releases the physical session lock but does not
clear the durable row. There is no age-based takeover.

The explicit `backend operator` entrypoint requires trading disabled, the actual
PG18 database owner and a one-connection pool. Continuous services reject that
identity. It is temporary operator authority, not a sixth runtime role. See
[operator capabilities](operator-capabilities.md) for supported operations.

Mutating loyalty operations and applied accepted-datum manifests claim a
`repair` owner. Argument validation happens before admission. After admission,
provider/proof/business errors, cancellation, crashes or a failed release retain
the owner. A successful business commit followed by lost release acknowledgement
requires inspection; never blindly repeat the mutation.

`maintenance.Run` returns its short acquisition connection before business or
provider work, carrying the exact fence in the operation context. Fixed SQL
repair functions lock and recheck that owner/token in their transaction. Stale,
released or recovered tokens cannot authorize later writes. The functions use
schema-qualified objects and fixed search paths.

## Abandoned-owner recovery

1. Stop new operator work and inspect the exact database target and fence with
   `backend operator maintenance-status`.
2. Prove the original process and SQL work ended. Inspect ambiguous commits and
   resulting business/schema state. Elapsed time and a closed local connection
   alone are insufficient proof.
3. Retain a reviewed external receipt identifying the target, kind, owner, token,
   physical termination evidence and resulting state. Supply its real lowercase
   SHA-256 digest to
   `backend operator maintenance-recover KIND OWNER TOKEN RECEIPT_SHA256`.
4. Read the fence and atomic recovery record, then explicitly decide whether to
   resume the original work. New owners receive later tokens.

Do not clear fence tables manually or give continuous runtime roles recovery
access. A read-only replay check does not itself protect an external restore or
stop writers. [Backup recovery](render-backups.md) and
[Render operations](render-runtime.md) retain separate named-target acceptance.
