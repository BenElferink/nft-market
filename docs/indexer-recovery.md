# Verified isolated replay

Deep rollback or unrecoverable derived-state defects require a separately
reviewed recovery against an isolated database. Ordinary retries, signed resyncs
and bootstrap do not rewind an existing saved point. No automatic replay/cutover
or retired Kubernetes recovery orchestrator is available.

Rebuild derived chain/catalogue and market state from the fresh PG18 baseline,
keeping the original database intact. Do not copy old books, sales, activity,
consumption tombstones, cursors or volume totals as proof of a fresh replay.
Stop and verify all relevant writers before frozen verification or transfer;
maintenance ownership alone does not quiesce them.

`backend operator replay-check SLOT` verifies the provider network and saved
chain intersection, chain and every configured venue's created/spent coverage,
full catalogue coverage, unfinished historical windows, unresolved failures,
spent outputs in books and exact sales-volume invariants. The slot is a minimum
coverage floor, not a claim that every table is an exact as-of snapshot. The
check grants no cutover or signing authority.

Any proposed transfer must separately preserve owner-authored catalogue/CMS
settings, immutable media metadata and signed-write receipts without importing
stale ownership, royalties, supply, quotes or cursors. Compare exact known
outrefs, economic values, metadata and order against authenticated chain evidence.
Resume invalidates a frozen verification proof.

Before replacing a database, retain exact source/destination identities, schema
and row/economic comparisons, writer termination, authenticated checkpoint and
isolated restore proof. Failed or ambiguous phases remain stopped for review;
never delete or un-fence resources by a name prefix. Image rollback does not
reverse database writes.

The retained [local fixtures](load-qualification.md) test economic/byte identity,
claim fencing and recovery comparisons on disposable PG18 databases. Native
replay and replacement orchestration remain separate acceptance in
[Render operations](render-runtime.md) and [backup recovery](render-backups.md).
