# Native Adder source

The Render broker requires `HISTORY_SOURCE=adder`. The source runs a
separate pinned executable so Adder 0.45.0 and its gOuroboros 0.204.1 graph cannot
alter the backend's gOuroboros 0.210.0 / Plutigo 0.8.0 graph. Build the executable
with the repository's Go 1.27.3 runtime:

```sh
go -C backend/compat/adder build -mod=readonly -o /absolute/path/aggro-adder ./cmd/aggro-adder
```

The executable embeds Adder's real pipeline with a demand-driven UTxO RPC input
and an unbuffered blocking output. It does not use the stock input's normalized
protobuf fallback, fixed-start automatic reconnect, observer/SSE output or
ambiguous rollback mapping. A private stdin/stdout protocol carries original
bytes and fixed error labels. Credentials travel through stdin; the backend
does not inherit its secret-bearing environment into the child or pass keys in
command arguments. HTTP/2 TLS verifies the configured endpoint; redirects are
rejected. Plain HTTP is accepted only for loopback qualification by backend
configuration validation.

## Configuration and target qualification

The source requires all of these explicit settings:

| Setting | Requirement |
| --- | --- |
| `HISTORY_SOURCE` | `adder` |
| `ADDER_BRIDGE_PATH` | Absolute path to the executable regular file |
| `UTXORPC_URL` | Reviewed HTTPS v1beta UTxO RPC endpoint |
| `UTXORPC_API_KEY` | Target credential, when required |
| `UTXORPC_KEY_HEADER` | Defaults to `dmtr-api-key`; valid HTTP header name |
| `UTXORPC_ORIGINAL_CBOR_VERIFIED` | `true` only after target byte/format qualification |
| `UTXORPC_METERING_VERIFIED` | `true` only after target tier/quota/stream-metering receipt |

Both verification flags default to false and fail startup when `adder` is
selected without them. They record operator receipts; setting them does not
establish those receipts. These settings authorize neither a paid plan nor a
production source switch. The selected Free admission policy stays globally
bounded across replicas. Unary `ReadGenesis`, stream openings, received
protocol messages and stream events are counted separately; none is silently
declared a billable unit. The existing v1alpha original-CBOR sample is not a
v1beta Adder qualification.

A separately reviewed [finite native qualification](finite-native-qualification.md)
can exercise the actual source and indexer in a test binary with both flags false.
Its explicit sample boundary and disposable SQL are not production qualification.

The accepted `NativeBytes` format is one exact node-to-client CBOR wrapper
`[block_type, original_block]`. Missing bytes, normalized-only protobuf,
unwrapped bytes, trailing data and eras after Conway fail closed. In particular,
the local Dingo qualification's unwrapped format is not implicitly accepted.
UTxO RPC must provide `ReadGenesis` with the configured network magic and a
post-action `Tip` on each FollowTip action. That point can be the historical
action cursor; it is preserved verbatim and is not a confirmation head. The
independent Ogmios source must also prove the configured network and exact saved
slot/hash before a native open. A discovery open may instead reuse this
process's own proof from its immediately preceding native discovery pull only
when all of these hold: the same source-lease owner and fence; the same network,
watch hash, height, slot and hash as the freshly read durable cursor; that pull
committed and acknowledged exactly that point without an in-pull rollback; its
final independent proof authenticated the point or a descendant; the point lay
at least 129,600 slots (3k/f for k = 2160, f = 0.05) behind that proof's
independent head, so it is immutable; and at most 60 seconds have passed. The
next pull consumes that record whatever its outcome. Restart, lease change, any
failed or completed pull, fallback and metadata repair always re-prove, as does
every point within 129,600 slots of the head, which includes all tip-following
pulls. Network identity is still proven twice per pull, by UTxO RPC
`ReadGenesis` and by the final Ogmios proof. Nothing commits without that final
proof, which authenticates the new candidate's hash-linked ancestry back to the
saved point.

### Successor prefetch

A discovery pull runs open, stream, final proof, commit and acknowledgement in
order, so the provider idles while SQL works and SQL idles while the provider
streams (#320). Ordinary discovery therefore streams its successor in the
background. After its own stream closes with a non-rolled-back candidate ending
at E, at least 129,600 slots behind the newest independently proved head, the
pull opens one more bounded native session at exactly E, with no opening proof
(`OpenSuccessor`: only at the newest block the same source's predecessor
stream delivered). It streams under the ordinary bounds, closes the session and
parks the buffered blocks in memory, while the producing pull proves, commits
and acknowledges E.

The prefetch runs only when all of these hold:

- the broker's SQL pool has an idle connection, since every streamed frame
  costs admission statements;
- the in-process native stream turn is free (discovery and metadata repair
  take that turn normally; the prefetch only tries it);
- the shared session slot is granted within the reconnect grace plus one
  second (`WithSessionWait`, never more than the queue wait), which also bounds
  the SQL waiter's expiry. The producing pull released the same port moments
  earlier and a released port stays closed for that grace, so a shorter wait
  would always be refused; a longer one would hold a place in the queue ahead
  of required work.

The next ordinary discovery pull uses the parked result only when, under the
proof gate and together with taking the retained checkpoint proof, every
reuse condition above holds for E: committed and acknowledged without
rollback, immutable, same source lease, network, watch set and covered slot,
fresh, and E is exactly the freshly read durable cursor. It waits for an
in-flight prefetch no longer than that prefetch's own budget, adopts the
stream under its own job fence (`AdoptFence`, once, before any
acknowledgement), and then runs its own final independent proof and fenced
commit exactly as any other pull. Any other pull taking the gate (metadata
repair, an Ogmios pull), repair arming, a failed proof, commit or
acknowledgement, Close, a lease or watch change, an error or a timeout
discards the prefetch. A prefetch error, including UTxO RPC
`RESOURCE_EXHAUSTED` and its shared cooldown, never fails, retries or delays
the producing job. The prefetch never takes the history lock or a history row
lock and never opens an Ogmios connection.

## Commit, rollback and recovery

The application requests one event at a time. The native input has no application
prefetch queue. Native messages and backend frames have byte bounds; a discovery
pull is also bounded by total bytes, blocks, responses, mint units and time.
The native mint-unit bound is 250, applied after whole blocks: the pull stops
after the block that reaches 250 distinct minted units, so the last block may
exceed it within the byte bounds. Native per-unit work is SQL only (no provider
calls and no per-unit `sync-asset` jobs) and fixed per-pull proofs dominate, so
a larger window amortizes them (archived NFT-375). The single atomic commit
must stay well under the 10 s source-lease renewal window (archived NFT-404). Production
pulls of 48-93 units fitted about 1.6 s plus 8.3 ms per unit with no measurable
per-block term, which projects to about 3.7 s at 250. That is an extrapolation,
not a guarantee: the whole last block can carry the commit past 250 units,
CIP-68 references project four asset rows each, and per-policy media and
collection refreshes grow with policy size. Watch `commit_ms` in the
`history pull` log; lease-loss coupling is tracked in archived NFT-411. Ogmios and legacy
discovery keep the 48-unit bound.
The backend takes the shared provider session slot before it spawns the child,
so the child's seven-second process budget (capped at the lease deadline) starts
at spawn and is not spent waiting for the slot; `session_wait_ms` in the
`history pull` log shows that wait. A failed release is logged at once as
`provider session release failed` (WARN, with provider, network, port digest,
token, attempt and a fixed error category); a retry that lands logs its attempt
count at INFO and exhausted retries log `provider session release abandoned`
at ERROR.
The child owns a six-second cancellation deadline and a seven-second hard exit
which survive backend death. An independently watched parent pipe cancels a
stalled provider immediately on EOF. Cancellation also closes blocked output.
The backend waits for actual child termination before releasing its shared
provider session; uncertain owners are retained for explicit recovery under the
[provider admission contract](provider-admission.md).

The authoritative decoder verifies header/body identity using the pinned backend
codec, preserves original body/witness/auxiliary slices with transaction ordinal
and block provenance, and projects complete Values, datum preimages, canonical
input/reference ordering, signer sets, purpose/index redeemers, mint/burn,
validity presence, metadata, collateral outcomes and actual successful fees.
Original standalone transaction envelopes are never synthesized from block
components. Only transactions selected by the existing history retention rules
enqueue original components into the SQL archive outbox. The complete chain is
not archived.

The provider process and session close before a final independent Ogmios proof.
On one new sequential admitted socket, the broker verifies network identity and
the exact final retained ordinary candidate with `findIntersection`, then
validates that response's complete head point. The final request/admission step
allows the configured SQL queue wait plus one session hold (20 seconds by default,
at most 23). The granted lease still limits dialing and proof together to at most
eight seconds, shortened by the caller; existing admission
cleanup uses separate bounded cleanup contexts and must succeed. The socket
closes before waiting for SQL. Only the authenticated contiguous prefix at least
2160 slots behind this independent head can publish. An observed canonical
ordinary successor beyond the cutoff is required for empty-slot coverage; a
bootstrap, duplicate, EBB, timeout or head observation alone cannot prove it.
Candidates inside already covered intervals fail closed. An uncommitted
candidate that no longer intersects defers without declaring the durable
checkpoint invalid. Failed final proofs publish nothing and cannot trigger the
native-unavailable ingestion fallback.

This adds one sequential Ogmios proof session per candidate batch, normally
genesis plus intersection calls, and, for an immutable checkpoint reused under
the rule above, no opening proof session. Shared admission/recovery can add its existing
bounded handshake/recovery work. Earlier native sample call counts do not
qualify this new flow; physical-session and metering qualification remain open.

History evidence,
projections, jobs and the existing watch-bound checkpoint then commit in one
queue/source-fenced transaction. The source acknowledges only the exact durable
row after commit; FollowTip itself has no remote commit-ACK operation. A failed
or ambiguous commit/ACK therefore resumes SQL's saved point. The watch
fingerprint and 2160-slot stability rule remain unchanged. Byron epoch boundaries
never become invented ordinary-block checkpoints.

`Reset` identifies a retained point. `Undo` identifies a removed block and maps
to its original-header ancestor, using a known in-pull or durable point. The
post-action chain tip remains separate and may be ahead of that stream cursor;
it is usable as the retained point only when its hash binds the removed header's
ancestor. An unknown ancestor fails closed. Uncommitted suffixes can be
discarded. A rollback or contradiction
crossing the durable point freezes affected work for the existing explicit
recovery process; it does not authorize a SQL rewind.

An unavailable native transport may fall back at the discovery boundary to
freshly verified Ogmios from the same durable slot/hash. Malformed native
evidence, wrong network/point and unsupported format do not trigger silent
fallback. A candidate prefix may be independently authenticated and confirmed
after an ordinary transport end or admission yield. Original full-block/transaction components remain unknown
when the legacy Ogmios JSON path is used. Fresh listing and transaction queries
retain their separate validated ledger path.

Before Conway the ledger encodes required signers, inputs, reference inputs and
collateral as plain CBOR arrays that it decodes into sets, so exact wire
duplicates are legal and collapse; Ogmios JSON already shows the collapsed set.
The native adapter applies the same set semantics (sort, then drop exact
duplicates) before the shared strict validator, which still rejects duplicates in
an already-normalized document. A reference input that is also a spent input is
accepted in every era: the ledger enforces disjointness only at PV9-10, and
history is already ledger-validated. Distinct members are never added, dropped or
reordered beyond the canonical sort. A native decode failure names the
transaction hash and block slot/hash.

An explicit FollowTip gRPC `NOT_FOUND` is a native history/intersection rejection,
not an outage. The bridge preserves that distinction both when opening the stream
and when its status arrives after `Receive` ends. The backend rejects the pull as
evidence failure, including any buffered prefix, without Ogmios fallback. This
does not assert a canonical-chain rollback: the endpoint may simply lack the
requested historical range. Actual `UNAVAILABLE` transport failures retain the
existing fresh-checkpoint fallback. Only fixed categories cross the private
bridge protocol; provider error messages are discarded.

## Local checks

For the joined executable-to-REST check, load the official `golang:1.27.3-bookworm`
and `postgres:18-bookworm` Docker images, then run:

```sh
sh scripts/test-native-projection.sh
```

The script refuses implicit image pulls. `NATIVE_TEST_GO_IMAGE` and
`NATIVE_TEST_PG_IMAGE` can select already reviewed local images; Go must report
exactly 1.27.3 and the disposable database must report PostgreSQL 18. It builds
the real `aggro-adder` and an explicitly test-only UTxO RPC peer from the isolated
Adder module, then separately compiles the backend integration test with the
race detector. Builds can fetch the pinned modules; execution has no external
network route and publishes no host ports. Cleanup removes the disposable database
container and verifies absence of each owned container; unresolved cleanup fails
the command and retains its work directory. The local module/build cache is
reusable via `NATIVE_TEST_CACHE`. `python3 scripts/test_native_projection_runner.py`
checks cleanup failure handling with a fake Docker executable; it is not the
Adder/SQL integration check.

The test connects real Adder transport to original-CBOR decoding, fenced SQL
projection and checkpoint commit, a new Engine/child after restart, and populated
asset/collection REST handlers. It checks exact mint/burn supply, output address,
values and fees above JavaScript's safe integer range, datum bytes, transaction
ordinal and archived original body/witness/auxiliary slices. A synthetic unstable
successor stops each pull before its effects can become durable. Duplicate
restart leaves the durable projection unchanged. SQL rejection rolls back the
whole projection and a fresh attempt resumes the earlier checkpoint. Wrong
native network, malformed originals and an independently rejected checkpoint
leave the projection unchanged.

This reuses the constructed PR51 fixture, including its explicitly synthetic
points and seeded prior burn supply. It is not a valid on-chain transaction,
sale/settlement acceptance, browser QA, provider quota/physical-session proof,
or proof that a hosted endpoint retains the required historical range. The
fixture-only qualification flags never configure a production source.

Use a fresh loopback PostgreSQL 18 `aggro_go_ci` database for the SQL fixtures.
Never point `TEST_DATABASE_URL` at development or production data.

```sh
go -C backend test -race -count=1 ./internal/indexer -run 'TestNative'
go -C backend test -race -count=1 ./internal/provider ./internal/config -run 'Test(Native|Adder)'
go -C backend/compat/adder test -mod=readonly -race -count=1 ./...
go -C backend/compat/adder vet ./...
go -C backend/compat/adder mod verify
```

The offline multi-era and constructed PR51 fixtures, HTTP/2 loopback provider,
real parent-death subprocess tests, SQL failures, claim fencing, duplicate
restart, source close before SQL waits, and exact-point Ogmios fallback test the
source implementation. They do not establish live metering, production
original-byte availability, provider termination behavior after a frozen host,
deployment, cutover or activation.

### Native frame accounting

The backend checks the exact admission lease before reading each native frame.
After the read, one SQL statement rechecks the owner/token and records both the
stream-event and message counters while holding the admission row lock. Both
counters commit together or roll back together. A failed accounting statement
is retained as an admission failure, never relabeled as an upstream outage or
ordinary turn yield. The existing admitted functions and runtime permissions
are unchanged. This removes three SQL round trips per frame; it does not change
request quotas, session lifetimes, byte limits, checkpoint proofs or coverage,
and is not a measured ingestion-throughput claim.
