#!/usr/bin/env python3
"""Prepare one offline NFT-197 launch experiment proposal; never execute or qualify it."""
import argparse
import copy
from datetime import datetime, timedelta, timezone
from decimal import Decimal, ROUND_CEILING
import hashlib
import json
import os
from pathlib import Path
import re
import uuid

SQL_RESOURCE = 'projects/ben-gcloud/instances/aggro-run-sql'
SQL_CONNECTION = 'ben-gcloud:us-central1:aggro-run-sql'
SQL_CREATED = '2026-10-24T16:24:16.039Z'
API_UID = '7413b6b9-6a9f-47f3-bc23-0fac5da75849'
API_RESOURCE = 'projects/ben-gcloud/locations/us-central1/services/aggro-run-api'
WORKER_RESOURCE = 'projects/ben-gcloud/locations/us-central1/workerPools/aggro-run-worker'
DISK_BYTES = 100 * 1024**3
ROLE_CAPS = {'aggro_api': 32, 'aggro_authorizer': 8, 'aggro_indexer': 16,
             'aggro_console_web': 8, 'aggro_console_collector': 4,
             'aggro_capacity_controller': 4, 'aggro_migrator': 2, 'aggro_operator': 2}
COSTS = ('sqlCompute', 'sqlStorage', 'backupRetained', 'walPitr', 'archiveStorage',
         'archiveVersions', 'archiveOperations', 'worker', 'api', 'console',
         'authorizer', 'gateway', 'egress', 'provider', 'controllerScheduler',
         'collectorRegistry', 'observability', 'dnsSecrets', 'stackOverlap')
GATES = {
    'releaseIdentity': ('pre-execution', 'NFT-197', 'Immutable API/combined-worker publication and reviewed source/input equivalence; a published image is not a deployed worker.'),
    'sourceSafety': ('pre-execution', 'NFT-180', 'Fresh source-bound restore/canonical safety before data copy, cold-database replacement or other mutation; source remains untouched.'),
    'dataAndDispositionApproval': ('pre-execution', 'NFT-197', 'Separate approval for representative source data and exact cold database disposition; preserve SQL instance, protection, backups and prior evidence.'),
    'emptyDestination': ('pre-execution', 'NFT-197', 'Verify the exact receiving database is empty before a full logical restore; never merge data-only into the existing039 schema.'),
    'targetPrivateRoles': ('pre-execution', 'NFT-191', 'Fresh SQL creation/OID, scoped roles and max_connections plus exact private API/worker connector, ingress and identity readback.'),
    'providerBudget': ('pre-execution', 'NFT-197', 'Same reviewed ingestion source with aggregate source+experiment quotas, sessions, eligibility and metering; no paid transition or provider switch.'),
    'fundingAndExecutionApproval': ('pre-execution', 'NFT-197', 'New exact launch experiment budget, limits, TTL and target-only execution approval; cold-stage funding does not extend to this proposal.'),
    'interruptionApproval': ('pre-execution', 'NFT-197', 'Explicit exact-resource interruption/revision-overlap scope and stop/reconcile policy; no production recovery or signing actions.'),
    'cleanupAndPruning': ('pre-execution', 'NFT-197', 'Exact owned-resource UID cleanup plan and preserved credential/receipt lifecycle; keep registry pruning suspended and preserve shared resources.'),
    'representativeData': ('acceptance', 'NFT-197', 'Source distribution/footprint and exact restored data, original bytes, NULL/known-empty, economic/signed-intent/claim invariants; filler size and two markers are insufficient.'),
    'postMigrationCatalog': ('acceptance', 'NFT-197', 'Actual source-to-approved-target schema/index/owner/ACL fingerprints, including040 when selected, not a DDL-file hash relabelled as a catalog observation.'),
    'physicalHeadroom': ('acceptance', 'NFT-192', 'At least30% actual physical free headroom after representative migration plus incremental WAL/index/restore scratch and system usage; no assumed resize.'),
    'apiLoad': ('acceptance', 'NFT-197', 'Exact bounded private-target workload, validated response identities and prices, popular-only cache denominator, p95/errors and SQL-attributed delay.'),
    'workerFreshness': ('acceptance', 'NFT-197', 'Actual one-worker UID/revision, same-provider/canonical identity, real queue/chain freshness and reconnect behavior; eight synthetic jobs do not prove ingestion.'),
    'coldStartAndScaleZero': ('acceptance', 'NFT-197', 'Native cold-start samples and API scale-to-zero while the worker/collector continue; local first-request time is not this proof.'),
    'interruptionReconciliation': ('acceptance', 'NFT-197', 'Actual target-only interruption/drain/overlap receipts, retained uncertain outcomes and no duplicated claims or automatic retry.'),
    'meteredCosts': ('acceptance', 'NFT-197', 'Attributable SKU/provider/backup/WAL/archive usage and gross H730 forecast; unknown remains null, not free.'),
    'recovery': ('acceptance', 'NFT-192', 'Actual native seven-day recoverability and application/evidence RPO<=300s/RTO<=14400s; reuse valid existing proof without another clone or forced backup.'),
}
SHA = re.compile(r'[0-9a-f]{64}')

CHARACTERIZATION_PHASES = (
    ('warmup', 1, 15, 1, 'shared-feed'),
    ('popular', 700, 715, 1, 'shared-feed'),
    ('unique', 32, 47, 32, 'unique-feeds'),
    ('private-authorization', 25, 40, 1, 'shared-feed'),
    ('private-cookie', 25, 40, 1, 'shared-feed'),
    ('wallet', 25, 40, 1, 'wallet'),
)
# Quantities and their liability horizons are required independently of prices.
COST_INPUTS = {
    'sqlCompute': ('SQL tier-hours; distinguish already retained baseline', 'experiment and retained monthly baseline'),
    'sqlStorage': ('provisioned SSD GiB-hours and actual capacity', 'retained storage after experiment'),
    'backupRetained': ('retained backup GiB-hours and retention', 'all retained backup liabilities'),
    'walPitr': ('edition-specific native PITR policy and any separately billed WAL', 'native recovery retention'),
    'archiveStorage': ('live object bytes by storage class and location', 'selected retention and minimum storage duration'),
    'archiveVersions': ('noncurrent versions and soft-delete byte-days', 'retention after object deletion'),
    'archiveOperations': ('class A/B operation counts and retrieval', 'experiment and retained monthly activity'),
    'worker': ('vCPU/GiB seconds including revision overlap and drain', 'experiment and H730 continuous worker'),
    'api': ('billable vCPU/GiB seconds and requests across revisions', 'experiment and measured monthly duty cycle'),
    'console': ('selected console runtime, duty cycle and resources', 'experiment and monthly runtime'),
    'authorizer': ('selected disarmed or separately approved runtime scope', 'experiment and monthly runtime'),
    'gateway': ('selected network/gateway path and billable quantities', 'experiment and monthly network'),
    'egress': ('dump, staging, responses and provider transfer by route', 'transfer and post-run staging retention'),
    'provider': ('aggregate existing plus experiment sessions/requests and eligibility', 'experiment and provider billing period'),
    'controllerScheduler': ('explicit selected zero or independently approved schedule', 'experiment and monthly scope'),
    'collectorRegistry': ('runner/copy Job vCPU/GiB-time through native cleanup plus image/layer storage/operations; collector compute is included in worker', 'preserved images after experiment'),
    'observability': ('log bytes, metrics, exports and retention', 'experiment and retained telemetry'),
    'dnsSecrets': ('versions, access operations and selected DNS records', 'credential/record retention and cleanup'),
    'stackOverlap': ('source and target attributable resource-hours', 'experiment overlap; seven-day source rollback only after separately approved cutover and seven stable days afterward'),
}


class PlanError(ValueError):
    """Diagnostics contain fixed field labels, never input values."""


def need(ok, label):
    if not ok:
        raise PlanError(label)


def keys(value, fields, label):
    need(isinstance(value, dict) and set(value) == set(fields), label + ': missing or unsupported fields')


def integer(value, lower, upper, label):
    need(type(value) is int and lower <= value <= upper, label + ': invalid integer')


def timestamp(value):
    need(isinstance(value, str) and re.fullmatch(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z', value) is not None, 'UTC RFC3339 timestamp required')
    try:
        return datetime.fromisoformat(value.replace('Z', '+00:00'))
    except ValueError:
        raise PlanError('invalid UTC timestamp') from None


def digest(value, label):
    need(isinstance(value, str) and SHA.fullmatch(value) is not None, label + ': SHA-256 required')


def amount(value):
    need(isinstance(value, str) and re.fullmatch(r'[0-9]{1,6}(?:\.[0-9]{1,6})?', value) is not None, 'bounded nonnegative decimal string required')
    return Decimal(value)


def uid(value, label):
    try:
        need(isinstance(value, str) and str(uuid.UUID(value)) == value and uuid.UUID(value).int != 0, label + ': canonical UID required')
    except (ValueError, AttributeError):
        raise PlanError(label + ': canonical UID required') from None


def pairs(items):
    value = {}
    for key, item in items:
        need(key not in value, 'duplicate JSON field')
        value[key] = item
    return value


def read(path):
    try:
        with Path(path).open('rb') as stream:
            raw = stream.read(1_048_577)
        need(len(raw) <= 1_048_576, 'input exceeds1MiB')
        value = json.loads(raw, object_pairs_hook=pairs,
                           parse_float=lambda _: (_ for _ in ()).throw(PlanError('fractional JSON numbers unsupported')),
                           parse_constant=lambda _: (_ for _ in ()).throw(PlanError('nonfinite JSON unsupported')))
        return value, hashlib.sha256(raw).hexdigest()
    except (OSError, UnicodeError, json.JSONDecodeError, RecursionError):
        raise PlanError('unable to read bounded JSON input') from None



def review_characterization(workload, gap):
    """Select the existing low-rate workload without creating an execution packet."""
    selection = workload.get('characterization')
    summary = {
        'purpose': None, 'definitionStatus': 'unselected',
        'sustainedPopularAcceptanceEstablished': False,
        'httpAttempts': None, 'maximumPhaseSeconds': None,
        'distinctSemanticKeys': None, 'requestsIncludingSeparateColdSamples': None,
        'popularMeasurement': None,
    }
    gap('workload.sustainedPopularAcceptance', 'acceptance',
        'Sustained popular95% acceptance remains unestablished; low-rate characterization and a tiny warm sample cannot supply it.')
    if selection is None:
        gap('workload.characterization', 'pre-execution',
            'Select a reviewed workload definition; legacy or null selection is unknown, not sustained acceptance.')
        return summary
    keys(selection, ('purpose', 'cachePolicySha256', 'marketTtlSeconds', 'perRequestSeconds', 'phases'), 'workload.characterization')
    need(selection['purpose'] == 'sustained-low-rate-characterization', 'unsupported workload purpose')
    integer(selection['marketTtlSeconds'], 5, 5, 'characterization market TTL')
    integer(selection['perRequestSeconds'], 15, 15, 'characterization request timeout')
    phases = selection['phases']
    need(type(phases) is list and len(phases) == len(CHARACTERIZATION_PHASES), 'characterization phase count differs')
    for phase, expected in zip(phases, CHARACTERIZATION_PHASES):
        keys(phase, ('kind', 'requests', 'maxSeconds', 'distinctKeys', 'keyGroup'), 'characterization phase')
        for field in ('requests', 'maxSeconds', 'distinctKeys'):
            integer(phase[field], 1, 1_000_000, 'characterization phase bound')
        need(tuple(phase[field] for field in ('kind', 'requests', 'maxSeconds', 'distinctKeys', 'keyGroup')) == expected,
             'characterization allocation differs from the reviewed low-rate definition')
    # This is the repository's source policy, never a claim about a deployed image.
    policy_path = Path(__file__).resolve().parents[1] / 'backend/internal/api/cache-policy.json'
    policy_raw = policy_path.read_bytes()
    policy = json.loads(policy_raw, object_pairs_hook=pairs)
    routes = [row for row in policy['routes'] if row['method'] == 'GET' and row['path'] == '/listings/page']
    need(len(routes) == 1 and type(routes[0]['ttlSeconds']) is int and routes[0]['ttlSeconds'] == 5,
         'reviewed source market TTL differs; update the workload through review')
    source_policy_sha = hashlib.sha256(policy_raw).hexdigest()
    if selection['cachePolicySha256'] is None:
        gap('workload.characterization.cachePolicySha256', 'pre-execution', 'Bind the exact reviewed source cache policy; deployed equivalence remains separately unverified.')
    else:
        digest(selection['cachePolicySha256'], 'characterization cache policy')
        need(selection['cachePolicySha256'] == source_policy_sha, 'characterization source cache policy hash differs')
    if workload['requestsPerSecond'] is not None:
        need(amount(workload['requestsPerSecond']) == Decimal(1), 'low-rate characterization requires1RPS')
    need(workload['maxConcurrency'] is None or workload['maxConcurrency'] == 1, 'low-rate characterization requires concurrency1')
    attempts, seconds, semantic_keys = 808, 897, 34
    need(workload['trafficSeconds'] is None or seconds <= workload['trafficSeconds'], 'characterization phases exceed traffic budget')
    need(workload['distinctKeys'] is None or semantic_keys <= workload['distinctKeys'], 'characterization exceeds semantic key budget')
    cold = workload['coldStartSamples']
    need(workload['maxRequests'] is None or attempts + (1 if cold is None else cold) <= workload['maxRequests'],
         'characterization and separate cold samples exceed request budget')
    # Later phases reserve the inherited global pacing interval, plus timeout.
    for index, phase in enumerate(phases):
        intervals = phase['requests'] - (1 if index == 0 else 0)
        need(intervals + selection['perRequestSeconds'] <= phase['maxSeconds'], 'characterization phase pacing is impossible')
    summary.update({
        'purpose': selection['purpose'], 'definitionStatus': 'selected-review-only',
        'cachePolicySha256': source_policy_sha, 'cachePolicyScope': 'repository-source-only; deployed-runtime-unverified',
        'marketTtlSeconds': 5, 'httpAttempts': attempts, 'maximumPhaseSeconds': seconds,
        'distinctSemanticKeys': semantic_keys,
        'requestsIncludingSeparateColdSamples': None if cold is None else attempts + cold,
        'popularMeasurement': {
            'plannedAttempts': 700, 'minimumHitsForUnchanged95PercentTarget': 665,
            'minimumFirstToLastDispatchSeconds': 699, 'maximumPhaseSeconds': 715,
            'denominator': 'all popular attempted requests; warmup, unique, private and wallet excluded',
            'actualHits': None, 'actualAttempts': None, 'actualHitMillionths': None,
            'actualCachedOnlyP95Microseconds': None,
            'latencyScope': 'mixed hit/miss p95 cannot establish cached-only p95',
        },
    })
    return summary


def build(value, input_sha, now):
    need(isinstance(now, datetime) and now.utcoffset() == timedelta(0), 'planner clock must be UTC')
    digest(input_sha, 'input hash')
    keys(value, ('schemaVersion', 'release', 'source', 'sql', 'apiObserved', 'workerObserved',
                 'proposal', 'dataPlan', 'workload', 'provider', 'funding', 'evidence'), 'proposal input')
    need(type(value['schemaVersion']) is int and value['schemaVersion'] == 1, 'unsupported schemaVersion')
    gaps = []

    def gap(code, phase, detail):
        gaps.append({'code': code, 'phase': phase, 'detail': detail})

    def optional(item, check, code, phase='pre-execution'):
        if item is None:
            gap(code, phase, 'Unknown; explicit evidence/selection is required at this boundary.')
        else:
            check(item)

    def reference(item, code, phase='pre-execution'):
        optional(item, lambda x: digest(x, code), code, phase)

    def observed(item, code, phase='pre-execution'):
        optional(item, timestamp, code, phase)
        if item is not None:
            at = timestamp(item)
            need(at <= now, 'observation cannot be in the future')
            if now - at > timedelta(hours=24):
                gap(code + '.stale', phase, 'Historical observation retained; refresh the exact resource at its execution/acceptance boundary.')

    release = value['release']
    keys(release, ('revision', 'apiImage', 'workerImage'), 'release')
    need(isinstance(release['revision'], str) and re.fullmatch(r'[0-9a-f]{40}', release['revision']) is not None, 'immutable source revision required')
    for field, image_name in (('apiImage', 'public-api'), ('workerImage', 'continuous-worker')):
        optional(release[field], lambda x, name=image_name: need(isinstance(x, str) and re.fullmatch(
            r'us-central1-docker\.pkg\.dev/ben-gcloud/nft-market/' + name + r'@sha256:[0-9a-f]{64}', x) is not None, 'immutable reviewed image required'), 'release.' + field)

    source = value['source']
    keys(source, ('observedAt', 'evidenceSha256', 'primaryUID', 'databaseOID', 'sourceDatabaseBytes',
                  'dumpBytes', 'migrationSetSha256', 'schemaSha256', 'indexSetSha256'), 'source')
    observed(source['observedAt'], 'source.observedAt')
    reference(source['evidenceSha256'], 'source.evidenceSha256')
    optional(source['primaryUID'], lambda x: uid(x, 'source primary'), 'source.primaryUID')
    optional(source['databaseOID'], lambda x: integer(x, 1, 4_294_967_295, 'source OID'), 'source.databaseOID')
    optional(source['sourceDatabaseBytes'], lambda x: integer(x, 1, 2**60, 'source footprint'), 'source.sourceDatabaseBytes')
    optional(source['dumpBytes'], lambda x: integer(x, 1, 2**60, 'dump bytes'), 'source.dumpBytes', 'acceptance')
    for field in ('migrationSetSha256', 'schemaSha256', 'indexSetSha256'):
        reference(source[field], 'source.' + field)

    sql = value['sql']
    keys(sql, ('resource', 'connectionName', 'createTime', 'observedAt', 'evidenceSha256', 'databaseOID',
               'observedMaxConnections', 'migrationSetSha256', 'schemaSha256', 'indexSetSha256'), 'sql')
    need(sql['resource'] == SQL_RESOURCE and sql['connectionName'] == SQL_CONNECTION and timestamp(sql['createTime']) == timestamp(SQL_CREATED), 'SQL creation tuple differs from the retained target')
    observed(sql['observedAt'], 'sql.observedAt')
    if sql['observedAt'] is not None:
        need(timestamp(sql['observedAt']) >= timestamp(SQL_CREATED), 'SQL observation precedes creation')
    reference(sql['evidenceSha256'], 'sql.evidenceSha256')
    optional(sql['databaseOID'], lambda x: integer(x, 1, 4_294_967_295, 'target OID'), 'sql.databaseOID')
    optional(sql['observedMaxConnections'], lambda x: need(type(x) is int and x == 150, 'retained target max_connections differs'), 'sql.observedMaxConnections')
    for field in ('migrationSetSha256', 'schemaSha256', 'indexSetSha256'):
        reference(sql[field], 'sql.' + field)

    api = value['apiObserved']
    keys(api, ('observedAt', 'evidenceSha256', 'serviceUID', 'readyRevision', 'minInstances', 'maxInstances', 'concurrency', 'poolSize'), 'apiObserved')
    observed(api['observedAt'], 'apiObserved.observedAt')
    reference(api['evidenceSha256'], 'apiObserved.evidenceSha256')
    optional(api['serviceUID'], lambda x: need(x == API_UID, 'retained API UID differs'), 'apiObserved.serviceUID')
    optional(api['readyRevision'], lambda x: need(isinstance(x, str) and re.fullmatch(re.escape(API_RESOURCE) + r'/revisions/aggro-run-api-[a-z0-9-]{1,63}', x) is not None, 'API revision differs'), 'apiObserved.readyRevision')
    need(all(type(api[k]) is int and api[k] == n for k, n in (('minInstances', 0), ('maxInstances', 1), ('concurrency', 1), ('poolSize', 2))), 'retained cold API bounds differ')

    worker = value['workerObserved']
    keys(worker, ('observedAt', 'evidenceSha256', 'uid', 'readyRevision'), 'workerObserved')
    for field in ('uid', 'readyRevision'):
        optional(worker[field], (lambda x: uid(x, 'worker')) if field == 'uid' else
                 (lambda x: need(isinstance(x, str) and re.fullmatch(re.escape(WORKER_RESOURCE) + r'/revisions/[a-z][a-z0-9-]{3,62}', x) is not None, 'worker revision differs')), 'workerObserved.' + field, 'acceptance')
    observed(worker['observedAt'], 'workerObserved.observedAt', 'acceptance')
    reference(worker['evidenceSha256'], 'workerObserved.evidenceSha256', 'acceptance')
    need((worker['uid'] is None) == (worker['readyRevision'] is None), 'partial worker creation identity is contradictory')

    proposal = value['proposal']
    keys(proposal, ('apiMaxInstances', 'apiConcurrency'), 'proposal')
    optional(proposal['apiMaxInstances'], lambda x: integer(x, 1, 8, 'proposed API max'), 'proposal.apiMaxInstances')
    optional(proposal['apiConcurrency'], lambda x: integer(x, 1, 20, 'proposed API concurrency'), 'proposal.apiConcurrency')

    data = value['dataPlan']
    keys(data, ('method', 'coldTargetDisposition', 'receivingDatabase', 'physical'), 'dataPlan')
    need(data['method'] == 'full-logical-restore-then-migrate' and data['receivingDatabase'] == 'aggro', 'only the exact reviewed logical receiving-database plan is supported')
    need(data['coldTargetDisposition'] in ('undecided', 'replace-exact-cold-database-after-separate-approval'), 'unsupported cold database disposition')
    if data['coldTargetDisposition'] == 'undecided':
        gap('dataPlan.coldTargetDisposition', 'pre-execution', 'The cold039 database contains two synthetic markers; choose a separately approved empty destination plan.')
    physical = data['physical']
    fields = ('capacityBytes', 'baseUsedBytes', 'additionalWalPeakBytes', 'additionalIndexPeakBytes', 'additionalRestoreScratchPeakBytes')
    keys(physical, (*fields, 'observedAt', 'evidenceSha256'), 'dataPlan.physical')
    for field in fields:
        optional(physical[field], lambda x, f=field: integer(x, 1 if f == 'capacityBytes' else 0, 2**60, 'physical bytes'), 'physical.' + field, 'acceptance')
    observed(physical['observedAt'], 'physical.observedAt', 'acceptance')
    reference(physical['evidenceSha256'], 'physical.evidenceSha256', 'acceptance')
    peak, free = None, None
    need(physical['capacityBytes'] is None or physical['capacityBytes'] <= DISK_BYTES, 'physical capacity exceeds the declared100GiB profile; no resize is proposed')
    need(physical['capacityBytes'] is None or physical['baseUsedBytes'] is None or physical['baseUsedBytes'] <= physical['capacityBytes'], 'base physical use exceeds capacity')
    known_usage = [physical[k] for k in fields if k != 'capacityBytes' and physical[k] is not None]
    known_peak_lower_bound = sum(known_usage) if known_usage else None
    if physical['capacityBytes'] is not None and known_peak_lower_bound is not None and known_peak_lower_bound * 10 > physical['capacityBytes'] * 7:
        gap('physical.below30PercentFree', 'acceptance', 'Known usage alone does not preserve30% free; unknown increments cannot repair that failure. Stop and review, never resize or delete automatically.')
    if all(physical[k] is not None for k in fields):
        peak = sum(physical[k] for k in fields if k != 'capacityBytes')
        need(physical['baseUsedBytes'] <= physical['capacityBytes'], 'base physical use exceeds capacity')
        free = physical['capacityBytes'] - peak

    workload = value['workload']
    limits = {'totalSeconds': (1, 14400), 'trafficSeconds': (1, 3600), 'maxRequests': (1, 1_000_000),
              'maxConcurrency': (1, 160), 'distinctKeys': (1, 10000), 'coldStartSamples': (1, 100),
              'idleObservationSeconds': (1, 3600), 'interruptions': (1, 1)}
    workload_fields = (*limits, 'requestsPerSecond', 'selectorEvidenceSha256')
    keys(workload, (*workload_fields, 'characterization') if 'characterization' in workload else workload_fields, 'workload')
    for field, (lo, hi) in limits.items():
        optional(workload[field], lambda x, a=lo, b=hi: integer(x, a, b, 'workload bound'), 'workload.' + field)
    rate = None
    if workload['requestsPerSecond'] is not None:
        rate = amount(workload['requestsPerSecond'])
        need(0 < rate <= 1000, 'proposed rate is out of bounds')
    else:
        gap('workload.requestsPerSecond', 'pre-execution', 'Select a low-traffic peak envelope; daily viewers do not determine a burst rate.')
    reference(workload['selectorEvidenceSha256'], 'workload.selectorEvidenceSha256')
    workload_review = review_characterization(workload, gap)
    planned_requests = workload_review['httpAttempts'] or 1
    if workload_review['httpAttempts'] is None and rate is not None:
        minimum_traffic_seconds = 1 if workload['trafficSeconds'] is None else workload['trafficSeconds']
        planned_requests = int((rate * minimum_traffic_seconds).to_integral_value(rounding=ROUND_CEILING))
    planned_requests += 1 if workload['coldStartSamples'] is None else workload['coldStartSamples']
    need(planned_requests <= 1_000_000, 'known traffic and cold-start samples exceed the hard request ceiling')
    if workload['maxRequests'] is not None:
        need(workload['maxRequests'] >= planned_requests, 'request budget cannot cover the proposed sustained traffic and cold-start samples')
    if workload['totalSeconds'] is not None:
        minimum_phase_seconds = sum(1 if workload[k] is None else workload[k] for k in ('trafficSeconds', 'idleObservationSeconds'))
        need(minimum_phase_seconds + 9 <= workload['totalSeconds'], 'experiment TTL cannot cover phases plus the bounded worker drain/cleanup allowance')
    if workload['maxConcurrency'] is not None:
        possible_instances = 8 if proposal['apiMaxInstances'] is None else proposal['apiMaxInstances']
        possible_concurrency = 20 if proposal['apiConcurrency'] is None else proposal['apiConcurrency']
        need(workload['maxConcurrency'] <= possible_instances * possible_concurrency, 'HTTP concurrency exceeds the possible proposed private API envelope')

    provider = value['provider']
    keys(provider, ('mode', 'maximumExtraRequests', 'maximumExtraSessions', 'identityEvidenceSha256', 'meterEvidenceSha256'), 'provider')
    need(provider['mode'] == 'unchanged-reviewed-source', 'provider transition is outside the launch proposal')
    optional(provider['maximumExtraRequests'], lambda x: integer(x, 0, 1_000_000, 'provider request bound'), 'provider.maximumExtraRequests')
    optional(provider['maximumExtraSessions'], lambda x: integer(x, 0, 8, 'provider session bound'), 'provider.maximumExtraSessions')
    reference(provider['identityEvidenceSha256'], 'provider.identityEvidenceSha256')
    reference(provider['meterEvidenceSha256'], 'provider.meterEvidenceSha256')
    if provider['maximumExtraRequests'] == 0 or provider['maximumExtraSessions'] == 0:
        gap('provider.noIngestionBudget', 'pre-execution', 'A known-zero extra provider budget cannot execute real worker ingestion; it supplies no freshness qualification.')

    funding = value['funding']
    keys(funding, ('maximumExperimentUsd', 'experimentComponentsUsdMicros', 'monthlyGrossComponentsUsdMicros', 'costEvidenceAt', 'expiresAt', 'cleanupOwner'), 'funding')
    maximum = None if funding['maximumExperimentUsd'] is None else amount(funding['maximumExperimentUsd'])
    if maximum is None:
        gap('funding.maximumExperimentUsd', 'pre-execution', 'A new experiment ceiling is undecided; the cold-stage budget grants no authority here.')
    else:
        need(0 < maximum <= 450, 'experiment ceiling is outside the proposal refusal bound')
    totals = {}
    for field in ('experimentComponentsUsdMicros', 'monthlyGrossComponentsUsdMicros'):
        keys(funding[field], COSTS, 'funding cost components')
        for category, cost in funding[field].items():
            optional(cost, lambda x: integer(x, 0, 10**12, 'cost USD micros'), field + '.' + category,
                     'pre-execution' if field.startswith('experiment') else 'acceptance')
        known = [x for x in funding[field].values() if x is not None]
        totals[field] = {'knownSubtotalUsdMicros': sum(known) if known else None,
                         'totalUsdMicros': sum(known) if len(known) == len(COSTS) else None}
    known_experiment = totals['experimentComponentsUsdMicros']['knownSubtotalUsdMicros']
    need(known_experiment is None or known_experiment <= 450_000_000, 'known experiment costs exceed the hard450USD proposal ceiling')
    need(maximum is None or known_experiment is None or known_experiment <= maximum * 1_000_000, 'known experiment costs exceed the proposed ceiling')
    known_monthly = totals['monthlyGrossComponentsUsdMicros']['knownSubtotalUsdMicros']
    if known_monthly is not None and known_monthly > 450_000_000:
        gap('funding.monthlyAbove450', 'acceptance', 'Known gross monthly components already exceed the existing450USD growth-refusal threshold; no capacity or budget expansion is implied.')
    if funding['costEvidenceAt'] is None:
        gap('funding.costEvidenceAt', 'pre-execution', 'Fresh scoped cost evidence is missing.')
    else:
        cost_at = timestamp(funding['costEvidenceAt'])
        need(cost_at <= now, 'cost evidence cannot be in the future')
        if now - cost_at > timedelta(hours=48):
            gap('funding.costEvidenceAt.stale', 'pre-execution', 'Refresh cost evidence older than48h.')
    if funding['expiresAt'] is None:
        gap('funding.expiresAt', 'pre-execution', 'Exact experiment expiry/cleanup deadline is undecided.')
    else:
        end = timestamp(funding['expiresAt'])
        need(now < end <= now + timedelta(days=31), 'experiment expiry is expired or unbounded')
        need(workload['totalSeconds'] is None or now + timedelta(seconds=workload['totalSeconds']) <= end, 'experiment duration exceeds the proposed expiry')
    optional(funding['cleanupOwner'], lambda x: need(isinstance(x, str) and re.fullmatch(r'[A-Za-z][A-Za-z0-9_.-]{0,63}', x) is not None, 'bounded cleanup owner required'), 'funding.cleanupOwner')

    keys(value['evidence'], GATES, 'evidence')
    gates = []
    for name, (phase, issue, requirement) in GATES.items():
        ref = value['evidence'][name]
        reference(ref, 'gate.' + name, phase)
        gates.append({'gate': name, 'phase': phase, 'issue': issue, 'requirement': requirement,
                      'evidenceSha256': ref, 'status': 'missing' if ref is None else 'supplied-unverified'})
    source_bytes = source['sourceDatabaseBytes']
    residual = None if source_bytes is None else DISK_BYTES * 7 // 10 - source_bytes
    if residual is not None and residual <= 0:
        gap('planning.noResidual', 'pre-execution', 'Source footprint alone exhausts the declared70% planning envelope; actual migration/storage review is required.')
    return {
        'schemaVersion': 1, 'kind': 'AggroLaunchQualificationProposal', 'execution': 'not-authorized',
        'preparation': 'review-only', 'preparedAt': now.isoformat().replace('+00:00', 'Z'),
        'reviewExpiresAt': (now + timedelta(hours=24)).isoformat().replace('+00:00', 'Z'),
        'inputSha256': input_sha, 'plannerSha256': hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
        'input': copy.deepcopy(value), 'gates': gates, 'gaps': gaps,
        'profile': {'scope': 'one-launch-profile-only', 'sqlTier': 'db-custom-1-3840', 'sqlCpu': 1,
                    'sqlMemoryMiB': 3840, 'declaredDiskGiB': 100, 'workers': 1,
                    'api': {'cpu': 1, 'memoryMiB': 512, 'minInstances': 0, 'maxInstances': proposal['apiMaxInstances'], 'concurrency': proposal['apiConcurrency'], 'poolSize': 2, 'revisionOverlap': 2},
                    'worker': {'resource': WORKER_RESOURCE, 'identityStatus': 'proposed-unless-independently-observed', 'cpu': 1, 'memoryMiB': 2048, 'poolSize': 4, 'collectorPoolSize': 1, 'revisionOverlap': 2, 'drainSeconds': 7, 'commonDeadlineSeconds': 8, 'cleanupSeconds': 1}},
        'connectionArithmetic': {'roleCaps': ROLE_CAPS.copy(), 'reservedConnections': 10, 'allocatedIncludingReserve': 86,
                                  'minimumMaxConnections': 123, 'observedMaxConnections': sql['observedMaxConnections'],
                                  'allowanceAt70Percent': None if sql['observedMaxConnections'] is None else sql['observedMaxConnections'] * 7 // 10,
                                  'qualificationProved': False},
        'storageArithmetic': {'sourceFootprintMetric': 'pg_database_size; includes existing indexes; not dump bytes',
                              'declaredDiskBytes': DISK_BYTES, 'seventyPercentEnvelopeBytes': DISK_BYTES * 7 // 10,
                              'planningResidualBytes': residual, 'actualFreeHeadroomProved': False,
                              'knownPeakLowerBoundBytes': known_peak_lower_bound,
                              'reportedPeakBudgetBytes': peak, 'reportedFreeBudgetBytes': free,
                              'incrementalBudgetRule': 'Base is actual whole-filesystem use; additional WAL/index/scratch are conservative increments beyond that base, not total existing indexes or compressed dump size.'},
        'costArithmetic': totals, 'maximumIsApproved': False, 'billingCapEnforced': False,
        'workloadReview': workload_review,
        'costInputWorksheet': [
            {'component': name, 'quantityRequired': COST_INPUTS[name][0], 'liabilityHorizon': COST_INPUTS[name][1],
             'ownerRole': 'billing-and-qualification-owner',
             'experimentUsdMicros': funding['experimentComponentsUsdMicros'][name],
             'monthlyGrossUsdMicros': funding['monthlyGrossComponentsUsdMicros'][name],
             'experimentStatus': 'missing-quantity-or-evidence' if funding['experimentComponentsUsdMicros'][name] is None else 'supplied-unverified',
             'monthlyStatus': 'missing-quantity-or-evidence' if funding['monthlyGrossComponentsUsdMicros'][name] is None else 'supplied-unverified'}
            for name in COSTS
        ],
        'executionRequirements': {
            'driverSha256': hashlib.sha256(Path(__file__).with_name('run-private-launch-reads.py').read_bytes()).hexdigest(),
            'runnerImage': None, 'imageEvidenceSha256': None, 'resourceLimitsEvidenceSha256': None,
            'requiredCapabilities': ['Python3.9+ with ssl/fcntl and trusted TLS roots', 'exact reviewed driver', 'private TLS/SNI and approved IAM identity'],
            'runnerResources': {'cpuMilli': None, 'memoryMiB': None},
            'maximumAutomaticRetries': 0, 'absoluteStopAndCleanupRequired': True,
            'exactOwnedUidsRequired': True, 'credentialValuesMayEnterReceipts': False,
            'existingRetainedStageJobAllowanceApplicable': False,
            'status': 'requirements-only-not-a-Job-or-execution-packet',
        },
        'httpSafetyRequirements': {'requestBodyBytes': 0, 'maximumResponseBytes': 262144, 'redirects': False, 'proxies': False,
                                   'onlyNativeBoundPrivateTarget': True, 'popularCacheDenominator': 'popular-cacheable-only',
                                   'targetDriverImplementedByThisPlanner': False},
        'acceptanceTargets': {'cachedP95Ms': 300, 'uncachedP95Ms': 1000, 'popularCacheHitMillionths': 950000,
                              'responseIdentityAndInvariantErrors': 0, 'nativeRpoMaximumSeconds': 300, 'applicationRtoMaximumSeconds': 14400},
        'acceptanceMetrics': {name: None for name in ('validatedApiP95', 'popularCacheHitFraction', 'sqlWaitAttribution',
                              'canonicalWorkerFreshness', 'coldStartDistribution', 'apiZeroWithWorkerOne',
                              'interruptionAndReconnect', 'meteredSkuProviderCosts', 'nativeRecoveryAndApplicationRpoRto',
                              'transactionPreparationAndSubmissionCapacity')},
        'targetEvidenceVerified': False, 'profileQualified': False, 'automaticSelectionAllowed': False,
        'controllerPublication': None, 'cutoverAuthorized': False, 'registryReactivationAuthorized': False,
        'requiredOrder': [
            'Review fresh source safety, exact target/data disposition, private roles/provider bounds, funding, interruption and UID cleanup scope; obtain separate explicit authorization before any mutation.',
            'Only after that authorization, prepare the exact receiving database while preserving its SQL instance/protection/backups; verify empty before full logical restore, then migrate and reconcile representative data/catalog/invariants.',
            'Before the bounded target load, refresh exact API/worker/SQL identities, scoped role limits and physical headroom; run only the separately approved private-target experiment with its absolute deadline.',
            'Review actual API/cache/SQL, worker/provider freshness, cold-start/scale-zero, interruption, cost and recovery receipts independently. Accepting evidence, controller publication and cutover remain separate actions.',
        ],
        'separateGates': ['Production transfer/cutover and traffic approval remain with NFT-198; source retirement is later.',
                          'No Adder/Dingo transition, second worker, larger SQL tier, signing, authorizer, trading, controller or Scheduler activation is proposed.',
                          'The retained cold API min0/max1/concurrency1 and three-GET probe are configuration/smoke observations, not representative capacity.',
                          'Future execution needs a separately reviewed bounded private-target driver; the loopback local harness is not a remote load runner.',
                          'Read-only browse/worker experiments do not establish transaction preparation/submission performance or signing/trading acceptance; those remain separate explicitly authorized work.',
                          'Stop traffic/owned target work at expiry or interruption; retain uncertain identities/outcomes and reconcile before any retry. No automatic source/shared SQL/backups deletion or clone is proposed.',
                          'Existing valid recovery evidence may be reused; actual seven-day window/application recovery is an acceptance gap, not a prerequisite for preparing this proposal.'],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--input', required=True, type=Path)
    parser.add_argument('--out', required=True, type=Path)
    args = parser.parse_args()
    value, fingerprint = read(args.input)
    result = build(value, fingerprint, datetime.now(timezone.utc))
    raw = (json.dumps(result, indent=2, allow_nan=False) + '\n').encode()
    fd = os.open(args.out, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, 'wb') as stream:
        stream.write(raw)


if __name__ == '__main__':
    try:
        main()
    except PlanError as error:
        raise SystemExit('Launch proposal refused: ' + str(error)) from None
    except (OSError, ValueError, TypeError, KeyError, OverflowError, RecursionError):
        raise SystemExit('Launch proposal refused: invalid input or output already exists.') from None
