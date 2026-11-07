# Finite native replay qualification

This operator test samples two Adder/indexer turns against a disposable local
PostgreSQL 18 database. It does not run the broker, change Render configuration,
activate trading, sign anything, or qualify continuous production ingestion.
Normal source construction and `AdderSource.Open` still require both production
qualification flags. The alternative constructor exists only in Go `_test.go`
files; both flags remain **false** throughout this exercise.

The test calls the same private Adder open implementation, separately built
Adder executable, original-byte decoder, indexer `Process`, SQL queue fence and
commit/ACK path as the application. It seeds only the previously authenticated
pre-Mary checkpoint, not market projections. Each turn must advance SQL; the
second opens the exact first committed point. Independent Ogmios network and
intersection/stability proofs still precede each SQL commit. Retained original
components must match their source bytes and remain unchanged after restart. The receipt
reports the actual retained-record count, which can be zero under the unchanged
history-selection rules; captured originals alone do not imply SQL market rows.
This is not a test of the full broker scheduler/source-lease orchestration.

## Bounds and interpretation

- Exactly two progressing turns, with a **test-only maximum of two delivered
  originals per turn**, before the next underlying `Next` call. This deliberate finite sample
  boundary does not establish the production natural deadline/yield behavior.
  An earlier legitimate yield may leave one original in a turn. Acceptance
  therefore requires two to four originals, with both advancing checkpoints
  represented in their ordered turns; an actual pre-bound error remains fatal.
- At most 12 protocol requests: four UTxORPC calls (genesis plus FollowTip per
  turn) and eight Ogmios JSON-RPC calls. Four WebSocket upgrades are counted
  separately. Admission counters reserve before dispatch; there is no retry.
- At most four delivered originals and 16,000,000 retained original CBOR bytes.
  This is not a total network-traffic cap: framing, proof responses and an
  already bounded frame being decoded are separate. Existing decoder/frame
  limits remain in force.
- A 55-second worker context, 65-second test limit, bounded child processes and
  a 90-second controller deadline include cleanup. Every actual source error
  before the finite stop is fatal, including unavailable after a valid prefix;
  no Ogmios ingestion fallback can qualify the result.
- PostgreSQL listens only on 127.0.0.1 in its container namespace. The worker
  shares that namespace; no host port is published. Local mode has no external
  network route. Native mode enables outbound connectivity only for the worker
  invocation and pins the two configured provider endpoints in test code.
- The controller always removes its exact two owned containers and verifies
  absence. Failed or uncertain cleanup prevents acceptance and retains the
  output directory for investigation. Signal cleanup handles INT, TERM and HUP.

A successful receipt proves this finite sample only. It explicitly leaves full
historical coverage, stream-unit metering, populated native REST, populated
RPO/RTO, and production natural-yield qualification false. An unavailable range,
insufficient ordinary progress or ambiguous result is a gap, not success.

## Build and local check

Use the pinned Go 1.27.3 and PostgreSQL 18.4 images in the controller. Build three
executables in a private artifact directory, preserving separate modules:

```sh
go -C backend/compat/adder build -mod=readonly -o "$artifact/aggro-adder" ./cmd/aggro-adder
go -C backend/compat/adder build -mod=readonly -o "$artifact/fixture-peer" ./testdata/fixture-peer
go -C backend test -mod=readonly -race -c -o "$artifact/finite-replay.test" ./internal/provider
python3 -m unittest discover -s scripts -p test_qualify_finite_replay.py
```

In the approved build environment, create `freeze.json` with `sourceRevision`,
`images` (the controller's exact image-ID map), `files` (SHA256 of those three
executables), and `sourceFiles` (repository-relative SHA256 of the complete
backend source including test fixtures and new test files, plus
`scripts/qualify-finite-replay.py`). Review the final source and this build
manifest together. The controller verifies every entry before creating SQL.
The artifact directory must be operator-owned and private; never manufacture a
manifest for an unreviewed executable. Build a normal backend binary too and
check that diagnostic constructor/source symbols are absent.

```sh
python3 scripts/qualify-finite-replay.py \
  --artifacts "$artifact" --output "$new_private_output"
```

Local mode is the default, reads no credentials, and exercises the **same**
diagnostic source against the real separately built Adder and a synthetic
loopback peer. Its first block is the captured real Mary original; the following
empty successors are explicitly synthetic and are never native coverage proof.
The seven focused Go guard tests run alongside the two-turn local integration;
the native test is explicitly skipped. Existing ordinary fixture modes remain
available to the joined Adder/SQL/REST tests.

## One reviewed native invocation

Native execution requires operator authorization for the exact named endpoints
and a separately reviewed tariff/risk decision. A Free label and bounded request
count are not proof of stream-unit accounting or a contractual zero-bill cap.
The reviewed basis is the pinned public
[`demeter-run/ext-cardano-utxorpc` source](https://github.com/demeter-run/ext-cardano-utxorpc/tree/6ec8e2cceb8fcc17104d5e2ad2b7e1633aab6bf8)
plus bounded endpoint observations. It explicitly leaves the deployed provider
version and account billing pipeline unverified. This diagnostic still records
`meteringVerified=false`: accepting that basis is distinct from measuring
account billing. This fixture does not upgrade a plan, query management APIs, create credentials,
or infer permission from another provider's recovery policy.

The controller reads only the existing owner-only 0600 files
`~/.config/aggro/providers/demeter-utxorpc.json` and
`~/.config/aggro/providers/demeter-ogmios.json`. Each must contain exactly
`url`, `keyHeader`, `key`, with `dmtr-api-key` and the matching fixed endpoint.
Keys travel through private stdin only, never argv, environment, receipts or
native logs. Token memory is discarded on process exit; no memory-erasure claim
is made.

After final source/build review, the operator prepares a private JSON permit
with exactly these fields (fill values from the reviewed artifact; this example
is deliberately not executable):

```json
{
  "scope": "NFT-203-one-finite-replay-v1",
  "native": true,
  "expiresAt": "<UTC expiry between 90 seconds and 30 minutes from invocation>",
  "utxoResource": "d70e5dcd-0b39-4be5-a963-4df320f3a904",
  "ogmiosResource": "5d3f8fec-e36b-4156-b024-cb56826759b5",
  "artifactManifestSHA256": "<SHA256 of reviewed freeze.json>",
  "tariffAdmission": "observed-free-expected-zero",
  "qualificationFlagsRemainFalse": true,
  "meteringBasis": "public-source-and-bounded-endpoint-checks",
  "publicSourceCommit": "6ec8e2cceb8fcc17104d5e2ad2b7e1633aab6bf8",
  "deployedVersionVerified": false,
  "accountBillingVerified": false
}
```

Then invoke the same script with `--native --permit <path>
--permit-sha256 <exact hash>` and a new output directory. The controller consumes
an exclusive `native-permit-used.json` before reading keys or creating resources.
Do not remove that marker or replay an ambiguous exercise. A new build directory
or permit does not create new authority. The resource IDs bind reviewed named
ports; the fixture does not claim it independently authenticated management
resource/key equality.

Review `receipt.json`, `observation.json`, original CBOR files and their hashes
together. On failure, `partial-observation.json` records only fixed phases,
counters and completed checkpoints when available. The controller retains only the numeric worker exit code, success-marker count
and fixed failure stage when observed; raw native errors/logs are discarded. Archive the permit, manifest, source revision and receipts privately;
keep keys out of the archive and leave production flags unchanged.
