# Local API, SQL and recovery qualification

The retained qualification packages run in-process against the fresh PostgreSQL
18 baseline through `internal/testdb`. They refuse nonlocal or incorrectly named
databases and serialize schema resets with the shared fixture lock. They do not
start cloud services, publish images, or authorize target traffic.

```sh
TEST_DATABASE_URL=postgresql://USER:PASSWORD@127.0.0.1:PORT/aggro_go_ci \
  go -C backend test -race -count=1 ./internal/loadqualification ./internal/rehearsal ./internal/releaserehearsal
```

`loadqualification.RunFixture` takes an already admitted disposable pool. Smoke,
volume, skewed and mixed fixtures exercise the actual API handler, origin cache,
SQL queries, claim guards and economic invariants. Reports retain explicit
unqualified target status; local latency is evidence for the recorded fixture
and host only.

The rehearsal fixtures preserve exact catalogue, listing, trade and activity
identity, fee/royalty values, original CBOR bytes, archive digest/range validation,
rollback and restore comparisons. Release-cohort checks retain provider recovery
sequence, absolute retry deadlines, claim fences, continued original jobs and
explicit default-off activation. Synthetic provider peers prove protocol and
failure behavior, not native provider acceptance.

Use [fresh database qualification](render-database-baseline.md) and
[backup qualification](render-backups.md) for the separate real PG18 restricted
login and dump/restore checks. Native capacity, provider coverage, replay,
recoverability, cost and traffic acceptance remain gates in
[Render operations](render-runtime.md). No historical Google profile grid or
standalone deployment rehearsal is retained.

The [Render projection qualification contract](render-projection-qualification.md)
maps these local oracles to the complete profile/query, failure, native recovery
and cost experiments. Its admission and evidence rules keep fixture results
separate from target acceptance and trading activation.
