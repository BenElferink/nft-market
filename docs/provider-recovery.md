# Provider session termination and recovery qualification

An expired SQL lease and a closed local socket are different observations. A
provider may also keep a connection in its own accounting after the peer has
closed. The selected Free baseline permits one Ogmios connection; neither a
zero active-SQL count nor a local timeout proves that upstream limit is clear.

The runtime deliberately refuses to reclaim an **expired, unreleased owner**.
Healthy turn expiry closes the transport and releases normally. An unexpected
process crash, an unconfirmed relay shutdown or a lost SQL release can leave
service unavailable until reviewed recovery. This is an explicit availability
tradeoff, not an automatic failover guarantee. Paid transitions remain manual.

## What each observation establishes

| Observation | Establishes | Still unknown |
| --- | --- | --- |
| SQL usable deadline passed | Old calls must be fenced before dispatch | Whether any peer socket closed |
| SQL owner remains after usable/grace expiry | New replicas must return bounded backpressure | Remote provider timeout/revocation and accounting |
| Owning OS process exited and loopback peer observed EOF/reset | That exact local fixture connection terminated | A remote proxy/provider's state or accounting delay |
| Frozen holder remains connected past SQL expiry | The local deadline watchdog cannot run while its whole process is stopped | When a remote peer would time it out |
| Resumed holder rejects an old call and closes its peer | Local fencing/watchdog works after scheduling resumes | Behavior during a permanent host or network partition |
| Peer is closed but a simulated provider rejects a new upgrade | Physical closure and admission accounting can disagree | Any actual provider's delay distribution |
| One HTTP429 installs the shared cooldown | Replicas must not amplify reconnect attempts during that cooldown | When upstream capacity becomes eligible again |

The reconnect quarantine is two to five seconds in the configured source
contract. An actual HTTP429 retains the shared30s cooldown. Those bounds do not
constitute a provider-side idle-timeout or session-revocation guarantee. An
unresolved holder never becomes free merely because either timer elapsed.

## Local qualification fixtures

`backend/internal/provider/physical_recovery_test.go` uses an isolated PostgreSQL
fixture and a real loopback WebSocket peer. Its helper is a separate OS process;
Darwin/Linux signals affect only the child PID created by that test.

* The crash fixture kills a running holder directly with SIGKILL, observes its
  process exit and peer closure, then lets the SQL lease expire naturally. New
  clients remain blocked until the schema owner confirms the exact observed
  owner/token with a digest of the local termination observations. Wrong/stale
  tokens cannot clear another owner; the recovery receipt is recorded atomically.
* The independent frozen-holder fixture sends SIGSTOP through natural usable and
  grace expiry. The peer stays connected and replicas never open another socket.
  SIGCONT permits the local watchdog to close/release; an old call is rejected
  before reaching the peer while the helper is still alive. No recovery receipt
  is fabricated for the frozen process.
* The accounting-delay fixture closes its peer normally, then deliberately keeps
  **simulated** provider accounting occupied. A new upgrade receives one429;
  subsequent replicas return SQL-backed backpressure without another upgrade.
  It observes the unchanged shared30s cooldown and does not fast-forward it.

Initial and recovered sessions use the same synthetic durable history
slot/hash/watch/coverage and an unsigned transaction with a noncanonical CBOR
body. The peer checks both the exact bytes and the hash from the production
parser. Recovery must not rewrite the saved cursor, recanonicalize a transaction,
rebuild wallet intent or automatically replay a possible submission. These
fixtures establish transport/recovery invariants, not real-chain canonicality,
ledger validity, wallet signing or production ingestion progress.

Run with the pinned Go runtime and a disposable loopback-only PostgreSQL16
`aggro_go_ci` database. The existing fixture resets that database's test schemas:

```sh
go -C backend test -race -count=1 -timeout=90s \
  -run '^TestPhysicalQualification' ./internal/provider

go -C backend test -race -count=1 \
  -run '^(TestAdmissionBeforeDispatchPreservesIntentAndDoesNotBecomePending|TestAdmissionInfrastructureFailureAfterPossibleWriteRemainsPending)$' \
  ./internal/transactions
```

The latter tests preserve a reviewed body/hash/witness fixture under known
pre-dispatch capacity refusal, and preserve the original pending body hash after
possible write/response loss. They use local deterministic test keys and a fake
ledger, not a wallet, KMS key or live submission. A transient capacity error must
not be converted into a successful transaction or a request to rebuild/re-sign.

## Named-target qualification before relying on recovery

Local tests cannot measure remote reverse proxies, idle timeout, explicit
revocation, TCP partitions, session-accounting retirement or continuing Free
eligibility. Leave these facts unknown until separately authorized evidence
exists for the exact target and plan. A loopback EOF and a synthetic429 are not
that evidence.

Before an actual recovery is relied upon, the authorized operator must choose
between retaining fail-closed manual recovery with its availability limitation,
or qualifying a different provider/capacity arrangement. Do not silently raise
connection limits, enroll in a paid tier, change credentials, probe a live port,
or bypass the SQL fence to obtain that evidence.

A target-specific qualification record should identify:

1. The exact network, provider/plan, configured physical port identity, software
   revision, process/relay owner and SQL token. Keep credentials out of evidence.
2. Independently observed process/relay termination and physical peer closure,
   with timestamps and the relevant proxy/provider boundary. A partition or a
   paused host requires an authorized termination/revocation path; if its outcome
   remains unknown, keep backpressure.
3. Provider-side timeout/revocation semantics and any observed accounting delay,
   including whether a rejected reconnect was connection-, request- or
   quota-related. Preserve unknown/ambiguous reasons instead of inferring one
   from a generic429.
4. The operator's availability/capacity decision and reviewed recovery receipt.
   A SHA-256 digest records an audit pointer; it is not proof of termination by
   itself. Runtime API/indexer/authorizer/console/operator logins cannot confirm
   an abandoned provider session as a schema owner.
5. The exact resumed committed checkpoint and unchanged pending transaction
   identities, bounded reconnect attempts and no physical overlap. Unknown
   submission outcome remains pending under its original body hash.

Use the existing owner-only procedure in
[Provider admission: confirmed recovery](provider-admission.md#expired-owners-and-confirmed-recovery).
It requires the exact expired owner/token and retains a reconnect quarantine.
This runbook grants no authority to perform that recovery or any live probe.
[NFT-203](https://linear.app/yulegent/issue/NFT-203) remains the target qualification
and operator-decision boundary; target throughput and failure SLOs remain a
separate qualification stage.
