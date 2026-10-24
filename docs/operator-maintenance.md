# SQL maintenance ownership and operator commands

The PostgreSQL platform fence prevents a capacity change from overlapping a
migration or explicit business repair. It is separate from worker source/queue
leases and does not stop application writers. A cutover, restore or replay
orchestrator must still quiesce and verify every relevant writer.

`platform_change_fence` stores a nonexpiring kind, unpredictable owner, monotonically
increasing token and start time. The shared advisory key `1095191378` serializes
admission and recovery with the capacity controller. A process crash releases
its physical session lock; it does **not** clear the durable row. There is no
age-based takeover or automatic failure recovery.

## Command classification

| Command | SQL effect | Maintenance behavior |
| --- | --- | --- |
| `migrate` | Transactional schema changes and concurrent indexes | Holds one borrowed connection and one advisory count throughout; claims `migration` before work when the fence exists; releases only after all changes succeed |
| `console-grants` | Fixed console/provider privilege reconciliation | Claims `migration`; returns its acquisition connection before running the fixed reconciliation functions |
| `loyalty-activate`, `loyalty-rewind` | Explicit loyalty program/accounting mutation after authenticated history proof | Claims `repair`; fixed SQL capability rechecks the exact cursor and owner/token in its transaction |
| `datum-accept-unavailable MANIFEST --apply` | Reviewed exact-output acceptance records | Claims `repair`; fixed SQL capability checks the retained evidence, claims and exact owner/token |
| `datum-accept-unavailable MANIFEST` | Business checks rolled back | No durable maintenance owner; temporary archive reader pins and verified cold hydration can still write archive/cache state |
| `replay-check SLOT` | Repeatable-read business verification | No maintenance owner of its own; caller must stop writers. Shared provider admission still writes quota/lease accounting |
| `chain-check` | Provider identity, protocol and tip checks | No business maintenance owner; uses shared SQL-backed provider admission |
| `queue-kick chain\|market` | One idempotent ordinary discovery enqueue | No maintenance owner; uses the fixed queue capability |
| `maintenance-status` | Fixed fence read | Prints exact current owner/token; does not recover or claim |
| `maintenance-recover KIND OWNER TOKEN RECEIPT_SHA256` | Exact compare-and-clear plus an atomic audit receipt | Explicit reviewed recovery only; refuses mismatched owner/token and any unresolved capacity intent |

A read-only verifier does not protect an external restore or a replay that
writes data. Such an orchestrator must acquire and retain its own durable
`replay` owner around the mutating work and required proof. The legacy GKE
replay workflow separately stops writers/fences connections; this source change
does not authorize or run that workflow against Cloud SQL.

Argument syntax and datum manifest identity are checked before the command
claims a durable repair owner. Once claimed, a provider/proof/business error,
context cancellation, process crash or failed release deliberately retains the
owner. Inspect the reported owner/token before retrying. A successful business
commit followed by lost release acknowledgement is also an inspection case;
never assume that the business write failed or repeat activation blindly.

## One-connection pools and permissions

The reviewed migration and operator workload pool size is one. Migration uses
`maintenance.LockConn` on its already acquired connection: closing that guard
unlocks exactly its count and does not release the caller-owned pool handle.
`maintenance.Run`/`BeginOperation` acquire a durable owner using a short session,
then return that connection to the same pool before provider admission or
business queries. The operation context carries the exact `Fence`.

Migration038 grants `aggro_operator` and `aggro_migrator` only fixed fence
read/acquire/release/recover functions. It grants no direct fence/recovery table
DML. Runtime API, indexer, authorizer, console and controller roles cannot acquire,
release or recover maintenance. The controller retains only its existing fence
read and fixed resize capabilities. Migration039 supplies separately reviewed
operator business/read/provider-admission/archive capabilities; an operator
identity never silently falls back to a schema-owner or migrator connection.

Fixed business repair functions call the owner-only
`maintenance_assert_owner(kind,owner,token)` under the same transaction advisory
lock and an exact row lock. A completed or recovered owner cannot authorize a
later mutation. The assertion itself is not executable by application/operator
roles. SQL functions use fixed schema-qualified objects and a `pg_catalog`
search path.

## Fresh bootstrap and upgrades

Before migration036, the controller's required tables, fence and functions do
not exist, so a resize cannot be admitted. The migration session already holds
the shared advisory lock. When036 first creates the fence, the runner claims its
`migration` owner in that **same SQL transaction**, before publishing036's
migration-history record. It does not alter any applied036 SQL bytes.

An existing036 database can upgrade to038 using the actual schema-owning
migration identity and the same held connection/advisory lock. Until038 helpers
are installed, the guard permits direct fence operations only for the actual
fence-table owner. Restricted operator roles fail closed; no credentials are
switched and no bootstrap table or automatic adoption is introduced.

A crash after036 commits but before038 installs still leaves a durable owner.
The actual schema owner can inspect/recover it under the shared lock, then
resume the migration. A crash before036 commits leaves the required controller
schema absent. Applied checksums and existing migrations remain immutable.

## Reviewed abandoned-owner recovery

1. Leave controller activation disabled and prevent new operator work. Read the
   exact target, kind, owner, token and start time with the configured identity:

   ```sh
   backend maintenance-status
   ```

2. Prove the original process and SQL work ended, including an ambiguous commit
   or concurrent-index build. Inspect resulting business/schema state and any
   provider session ownership separately. Elapsed time or a closed local
   connection alone is insufficient proof of external operation termination.
3. Retain a reviewed external receipt naming the exact database target, owner,
   token, physical termination evidence and resulting state. Pass its lowercase
   SHA-256 digest, never a fabricated placeholder, to:

   ```sh
   backend maintenance-recover KIND OWNER TOKEN RECEIPT_SHA256
   ```

4. Read the fence again, verify the atomic recovery record with the authorized
   audit identity, and decide whether to resume or abandon the original work.
   A new owner always has a later token; an old receipt cannot clear it.

The command refuses `sql-resize` ownership and any prepared/submitted/ambiguous
capacity intent. Resolve those through the separate exact-target,
operation-bound `capacity_resolve_intent` procedure described in
[Capacity controller](capacity-controller.md). Do not update tables manually,
clear an owner from a scheduled job, or grant runtime roles recovery access.

For the SQL restore/cutover boundary see [Migration and evidence recovery](migration-recovery.md).
Live role provisioning, target recovery, cutover, signing and activation require
their separate named-target authorization; local source tests do not establish
those stages.
