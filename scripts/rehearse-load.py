#!/usr/bin/env python3
"""Run one bounded local HTTP/SQL smoke against a fresh disposable PG16.13.

Requires an already cached postgres:16.13 image. No image is pulled, Docker
volume or cloud resource is created, and no existing database is accepted.
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
from decimal import Decimal
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import re
import shutil
import signal
import stat
import subprocess
import tempfile
import time
from urllib.parse import urlsplit
import uuid

ROOT = Path(__file__).resolve().parents[1]
IMAGE = 'postgres:16.13'
TTL_SECONDS = 300
SMOKE_SECONDS = 90
CLEANUP_SECONDS = 55
FIXTURES = ('smoke', 'volume', 'skewed', 'mixed')
KIND_LABEL = 'aggro.pro/local-rehearsal'
RUN_LABEL = 'aggro.pro/rehearsal-run'
ISSUE = 'NFT-197'
ID_PATTERN = r'[0-9a-f]{64}'


class RehearsalFailure(RuntimeError):
    """Only fixed, configuration-free messages may reach a receipt or stdout."""


def write_json(path: Path, value: dict) -> None:
    with path.open('x', encoding='utf-8') as handle:
        os.chmod(path, 0o600)
        json.dump(value, handle, indent=2)
        handle.write('\n')
        handle.flush()
        os.fsync(handle.fileno())
    # Persist the journal's directory entry before allowing container creation.
    descriptor = os.open(path.parent, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def file_sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open('rb') as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b''):
            digest.update(chunk)
    return digest.hexdigest()


def local_environment() -> dict[str, str]:
    # Do not pass provider credentials, proxy URLs, application configuration or
    # ambient libpq routing into the workload (or Docker subprocesses).
    return {key: os.environ[key] for key in ('PATH', 'HOME', 'TMPDIR') if key in os.environ}


def fixture_limits(fixture: str) -> dict:
    if fixture not in FIXTURES:
        raise RehearsalFailure('unknown fixed local fixture')
    large = fixture != 'smoke'
    return {'totalSeconds': 205 if fixture == 'mixed' else 175 if large else 85,
            'httpSeconds': 90 if fixture == 'mixed' else 60 if large else 30,
            'requests': 512 if fixture == 'mixed' else 320 if large else 160,
            'concurrency': 2, 'requestBodyBytes': 4096,
            'responseBodyBytes': 256 * 1024, 'perRequestMs': 3000, 'queueJobs': 8}


def phase_counts(fixture: str) -> dict:
    fixture_limits(fixture)
    phases = {'first-origin-request': 1, 'popular-warmup': 4, 'popular-cacheable': 64,
              'unique-cacheable': 32, 'private-cache-bypass': 16, 'wallet-specific': 8, 'venue-mix': 16}
    if fixture != 'smoke':
        phases.update({'deep-cursor': 32, 'sparse-tail': 32, 'policy-selectors': 32})
    if fixture == 'mixed':
        phases.update({'collections-catalog': 24, 'assets-and-desks': 32,
                       'sales-history': 32, 'activity-history': 32,
                       'indexing-retry-freshness': 40})
    return phases


def container_bounds(obj: dict, image: str) -> dict:
    failure = 'actual local container image, isolation or resource bounds differ'
    host = obj.get('HostConfig') or {}
    if (obj.get('Image') != image or host.get('Privileged') is not False
            or host.get('NetworkMode') not in ('default', 'bridge')
            or host.get('Memory') != 512 * 1024 * 1024
            or host.get('MemorySwap') != 512 * 1024 * 1024
            or host.get('NanoCpus') != 1000000000 or host.get('PidsLimit') != 128
            or host.get('Tmpfs') != {'/var/lib/postgresql/data': 'rw,size=384m'}
            or host.get('RestartPolicy', {}).get('Name') != 'no' or host.get('AutoRemove') is not True
            or any(host.get(key) for key in ('PublishAllPorts', 'Devices', 'DeviceRequests', 'CapAdd',
                                           'Binds', 'Mounts', 'VolumesFrom', 'Links', 'PidMode'))
            or host.get('IpcMode') not in (None, '', 'private')
            or host.get('SecurityOpt') not in (None, [])):
        raise RehearsalFailure(failure)
    for mount in obj.get('Mounts') or []:
        if mount.get('Type') != 'tmpfs' or mount.get('Destination') != '/var/lib/postgresql/data':
            raise RehearsalFailure(failure)
    ports = (obj.get('NetworkSettings') or {}).get('Ports')
    if not isinstance(ports, dict) or set(ports) != {'5432/tcp'}:
        raise RehearsalFailure(failure)
    binding = ports['5432/tcp']
    if (not isinstance(binding, list) or len(binding) != 1 or not isinstance(binding[0], dict)
            or binding[0].get('HostIp') != '127.0.0.1'
            or not isinstance(binding[0].get('HostPort'), str)
            or re.fullmatch(r'[0-9]{4,5}', binding[0]['HostPort']) is None):
        raise RehearsalFailure(failure)
    port = int(binding[0]['HostPort'])
    if not 1024 <= port <= 65535 or port == 55690:
        raise RehearsalFailure(failure)
    return {'imageID': obj['Image'], 'networkMode': host['NetworkMode'], 'port': port,
            'hostConfig': {key: host.get(key) for key in ('Memory', 'MemorySwap', 'NanoCpus',
                           'PidsLimit', 'Tmpfs', 'Privileged', 'RestartPolicy', 'AutoRemove')}}


def validate_api_sql_profile(profile: dict, expected_requests: int) -> None:
    failure = 'actual local API SQL profile is incomplete or contradictory'
    def integer(value):
        return type(value) is int and value >= 0
    def duration(value):
        return type(value) in (int, float) and 0 <= value <= 1000000000 and math.isfinite(value)
    fields = {'scope', 'instrumented', 'complete', 'limits', 'handlerRequests',
              'completedRequests', 'requestsWithSql', 'sqlFreeRequests', 'inFlightRequests',
              'queryStarts', 'queryEvents', 'queryErrors', 'inFlightQueries',
              'poolIdentityQueries', 'routes', 'queries'}
    limits = {'distinctKeys': 64, 'queryEvents': 4096, 'requests': 4096, 'sqlBytes': 65536}
    scope = ('point-in-time local aggro_api pool trace accounting; SHA256 of exact SQL, no SQL text/arguments/errors; '
             'pgx Query/QueryRow/Exec lifecycle client elapsed through completion or row consumption, '
             'including network, excluding pool acquisition; not server execution time or SQL wait '
             'attribution; SQL-free requests are not cache-hit proof; internal pool-identity '
             'queries are separate from handler SQL; key/event/sample limits bound recorded evidence, '
             'not query execution')
    if (not isinstance(profile, dict) or set(profile) not in (fields, fields | {'failureCode'})
            or profile.get('instrumented') is not True or profile.get('complete') is not True
            or profile.get('failureCode', '') != '' or profile.get('scope') != scope
            or profile.get('limits') != limits
            or any(type(profile['limits'].get(key)) is not int for key in limits)):
        raise RehearsalFailure(failure)
    counts = fields - {'scope', 'instrumented', 'complete', 'limits', 'routes', 'queries'}
    if (any(not integer(profile[key]) for key in counts)
            or profile['handlerRequests'] != expected_requests
            or profile['completedRequests'] != expected_requests
            or profile['inFlightRequests'] != 0 or profile['inFlightQueries'] != 0
            or profile['queryErrors'] != 0 or profile['queryStarts'] != profile['queryEvents']
            or not 0 < profile['queryEvents'] <= limits['queryEvents']
            or not 0 < profile['poolIdentityQueries'] < profile['queryEvents']
            or profile['requestsWithSql'] + profile['sqlFreeRequests'] != expected_requests
            or profile['requestsWithSql'] == 0 or profile['sqlFreeRequests'] == 0):
        raise RehearsalFailure(failure)
    routes, queries = profile['routes'], profile['queries']
    allowed = {'listings-page', 'wallet-listings', 'collections', 'collection',
               'collection-desk', 'asset', 'sales-page', 'activity-page'}
    route_fields = {'route', 'handlerRequests', 'completedRequests', 'requestsWithSql', 'sqlFreeRequests'}
    if not isinstance(routes, list) or not routes or len(routes) > len(allowed):
        raise RehearsalFailure(failure)
    seen, totals, route_sql_requests = set(), {key: 0 for key in route_fields - {'route'}}, {}
    for item in routes:
        if (not isinstance(item, dict) or set(item) != route_fields
                or not isinstance(item.get('route'), str) or item['route'] not in allowed
                or item['route'] in seen
                or any(not integer(item[key]) for key in totals)
                or item['handlerRequests'] <= 0 or item['handlerRequests'] != item['completedRequests']
                or item['requestsWithSql'] + item['sqlFreeRequests'] != item['completedRequests']):
            raise RehearsalFailure(failure)
        seen.add(item['route'])
        route_sql_requests[item['route']] = item['requestsWithSql']
        for key in totals:
            totals[key] += item[key]
    if any(totals[key] != profile[key] for key in totals):
        raise RehearsalFailure(failure)
    query_fields = {'route', 'sqlSha256', 'count', 'errors', 'commandTagRowsAffectedKnownSubtotal',
                    'missingCommandTags', 'p50Ms', 'p95Ms', 'maxMs', 'totalMs'}
    if not isinstance(queries, list) or not queries or len(queries) > limits['distinctKeys']:
        raise RehearsalFailure(failure)
    keys, sql_routes, events, identity_events = set(), set(), 0, 0
    route_query_counts = {route: 0 for route in seen}
    for item in queries:
        if (not isinstance(item, dict) or set(item) != query_fields
                or not isinstance(item.get('route'), str)
                or item['route'] not in seen | {'pool-identity'}
                or not isinstance(item.get('sqlSha256'), str)
                or re.fullmatch(ID_PATTERN, item['sqlSha256']) is None
                or any(not integer(item[key]) for key in
                       ('count', 'errors', 'commandTagRowsAffectedKnownSubtotal', 'missingCommandTags'))
                or not 0 < item['count'] <= limits['queryEvents']
                or item['commandTagRowsAffectedKnownSubtotal'] > 9223372036854775807
                or item['errors'] != 0 or item['missingCommandTags'] != 0
                or any(not duration(item[key]) for key in ('p50Ms', 'p95Ms', 'maxMs', 'totalMs'))
                or not item['p50Ms'] <= item['p95Ms'] <= item['maxMs'] <= item['totalMs']):
            raise RehearsalFailure(failure)
        key = (item['route'], item['sqlSha256'])
        if key in keys:
            raise RehearsalFailure(failure)
        keys.add(key)
        events += item['count']
        if item['route'] == 'pool-identity':
            identity_events += item['count']
        else:
            sql_routes.add(item['route'])
            route_query_counts[item['route']] += item['count']
    if (events != profile['queryEvents'] or identity_events != profile['poolIdentityQueries']
            or events - identity_events < profile['requestsWithSql']
            or sql_routes != {route for route, count in route_sql_requests.items() if count > 0}
            or any(route_query_counts[route] < count for route, count in route_sql_requests.items())):
        raise RehearsalFailure(failure)


def validate_mixed_evidence(smoke: dict, expected_requests: int) -> None:
    failure = 'mixed local dataset, archive or retry evidence is incomplete'
    mixed = smoke.get('mixed')
    if not isinstance(mixed, dict):
        raise RehearsalFailure(failure)
    expected = {'collections': 64, 'assets': 4096, 'sales': 128, 'activity': 256}
    data = mixed.get('dataset')
    if (not isinstance(data, dict)
            or any(type(data.get(key)) is not int or data[key] != value for key, value in expected.items())):
        raise RehearsalFailure(failure)
    archive = mixed.get('archive')
    if (not isinstance(archive, dict)
            or any(type(archive.get(key)) is not int or archive[key] != value for key, value in
                   {'records': 8, 'probes': 16, 'coldReads': 13, 'unavailableRejected': 1,
                    'objectRanges': 14}.items())
            or any(archive.get(key) is not True for key in
                   ('corruptionRejected', 'repairedReadPassed', 'networkMismatchRejected',
                    'originalBytesPreserved'))):
        raise RehearsalFailure(failure)
    indexing = mixed.get('indexing')
    if (not isinstance(indexing, dict)
            or any(type(indexing.get(key)) is not int or indexing[key] != value for key, value in
                   {'jobs': 8, 'completed': 8, 'firstAttempt': 1, 'retryAttempt': 2,
                    'retryFailures': 1, 'effectsObserved': 8, 'duplicateCallbacksFenced': 8,
                    'freshRows': 8}.items())
            or any(indexing.get(key) is not True for key in
                   ('notBeforeDeadline', 'initialReadPassed', 'freshReadPassed',
                    'failurePersisted', 'ownedRowsRestored', 'originalRowsUnchanged'))):
        raise RehearsalFailure(failure)
    def timestamp(value):
        match = re.fullmatch(r'(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.(\d{1,9}))?Z', value) if isinstance(value, str) else None
        if not match:
            raise RehearsalFailure(failure)
        try:
            seconds = int(datetime.strptime(match[1], '%Y-%m-%dT%H:%M:%S').replace(tzinfo=timezone.utc).timestamp())
        except (ValueError, OverflowError):
            raise RehearsalFailure(failure) from None
        return Decimal(seconds) + Decimal('0.' + (match[2] or '0'))
    if timestamp(indexing.get('claimedRetryAt')) < timestamp(indexing.get('retryAt')):
        raise RehearsalFailure(failure)
    validate_api_sql_profile(smoke.get('actualApiSqlProfile'), expected_requests)


def validate_receipts(smoke: dict, evidence: dict, smoke_sha256: str, fixture: str = 'smoke') -> None:
    failure = 'local smoke receipts do not preserve execution and qualification boundaries'
    if (type(smoke.get('schemaVersion')) is not int or smoke.get('schemaVersion') != 1
            or smoke.get('kind') != 'local-sql-api-load-smoke'
            or smoke.get('localExecutionPassed') is not True
            or smoke.get('targetProfilesQualified') is not False
            or smoke.get('fixtureName') != fixture
            or type(evidence.get('schemaVersion')) is not int or evidence.get('schemaVersion') != 1
            or evidence.get('kind') != 'local-profile-evidence-map'
            or evidence.get('localSmokeExecuted') is not True
            or evidence.get('localFixtureName') != fixture
            or evidence.get('localSmokeReceiptSha256') != smoke_sha256
            or re.fullmatch(ID_PATTERN, smoke_sha256) is None
            or evidence.get('controllerPublication', False) is not None):
        raise RehearsalFailure(failure)
    limits = fixture_limits(fixture)
    if (smoke.get('limits') != limits
            or any(type(smoke['limits'].get(key)) is not int for key in limits)):
        raise RehearsalFailure(failure)
    # The selected fixed fixture must not silently downgrade to the small smoke.
    expected_phases = phase_counts(fixture)
    phases = smoke.get('phases')
    if not isinstance(phases, list) or len(phases) != len(expected_phases):
        raise RehearsalFailure(failure)
    observed_phases = set()
    for phase in phases:
        if not isinstance(phase, dict):
            raise RehearsalFailure(failure)
        name = phase.get('name')
        if (not isinstance(name, str) or name not in expected_phases or name in observed_phases
                or type(phase.get('plannedRequests')) is not int
                or type(phase.get('attemptedRequests')) is not int
                or phase['plannedRequests'] != expected_phases[name]
                or phase['attemptedRequests'] != expected_phases[name]
                or type(phase.get('transportOrValidationErrors')) is not int
                or phase['transportOrValidationErrors'] != 0
                or phase.get('statusCounts') != {'200': expected_phases[name]}
                or type(phase['statusCounts']['200']) is not int):
            raise RehearsalFailure(failure)
        observed_phases.add(name)
    large = fixture != 'smoke'
    expected_data = {'plannedSyntheticListings': 4096 if large else 64,
                     'plannedPolicies': 64 if large else 4, 'plannedWallets': 64 if large else 2,
                     'observedSyntheticListings': 4096 if large else 64,
                     'observedPolicies': 64 if large else 4, 'observedWallets': 64 if large else 2,
                     'maxWalletListings': 64 if large else 32,
                     'dominantPolicyRows': 3686 if fixture == 'skewed' else 64 if large else 16}
    data = smoke.get('dataset')
    if (not isinstance(data, dict)
            or any(type(data.get(key)) is not int or data[key] != value for key, value in expected_data.items())):
        raise RehearsalFailure(failure)
    venues = data.get('observedVenues')
    if (not isinstance(venues, dict) or set(venues) != {'aggro', 'jpg-v2', 'jpg-v3', 'cnftio'}
            or any(type(value) is not int or value <= 0 for value in venues.values())
            or sum(venues.values()) != expected_data['observedSyntheticListings']
            or (fixture == 'skewed' and venues['aggro'] != 3686)):
        raise RehearsalFailure(failure)
    if (smoke.get('originalClaimGuardsTested') is not True
            or smoke.get('economicInvariantsUnchanged') is not True
            or not isinstance(smoke.get('queue'), dict)
            or any(type(smoke['queue'].get(key)) is not int or smoke['queue'][key] != 8
                   for key in ('enqueued', 'pendingDuplicatesRejected', 'completed'))):
        raise RehearsalFailure(failure)
    if fixture == 'mixed':
        validate_mixed_evidence(smoke, sum(expected_phases.values()))
    profiles = evidence.get('profiles')
    if not isinstance(profiles, list) or len(profiles) != 6:
        raise RehearsalFailure(failure)
    expected = {(workers, tier) for workers in (1, 2)
                for tier in ('db-custom-1-3840', 'db-custom-2-8192', 'db-custom-4-16384')}
    observed = set()
    for item in profiles:
        if (not isinstance(item, dict) or item.get('automaticSelectionAllowed') is not False
                or item.get('status') != 'unqualified'
                or item.get('qualifiedAt', False) is not None
                or item.get('targetFingerprint', False) is not None
                or not isinstance(item.get('profile'), dict)):
            raise RehearsalFailure(failure)
        profile = item['profile']
        if type(profile.get('workers')) is not int or not isinstance(profile.get('tier'), str):
            raise RehearsalFailure(failure)
        observed.add((profile['workers'], profile['tier']))
    if observed != expected:
        raise RehearsalFailure(failure)
    plan = evidence.get('plan')
    workloads = plan.get('futureWorkloads') if isinstance(plan, dict) else None
    if (not isinstance(plan, dict) or plan.get('targetExecutionAuthorized') is not False
            or plan.get('localSmokeLimits') != limits
            or any(type(plan['localSmokeLimits'].get(key)) is not int for key in limits)
            or not isinstance(workloads, list) or not workloads
            or any(not isinstance(item, dict) or item.get('executed') is not False for item in workloads)):
        raise RehearsalFailure(failure)


def execute(out: Path, fixture: str = 'smoke') -> int:
    fixture_limits(fixture)
    lifetime = 420 if fixture == 'mixed' else TTL_SECONDS if fixture == 'smoke' else 390
    execution_limit = 210 if fixture == 'mixed' else SMOKE_SECONDS if fixture == 'smoke' else 180
    started = time.monotonic()
    deadline = started + lifetime
    run_id = uuid.uuid4().hex
    endpoint = None
    attempt = None
    phase = 'preflight'
    docker_env = local_environment()
    if 'DOCKER_CONFIG' in os.environ:
        docker_env['DOCKER_CONFIG'] = os.environ['DOCKER_CONFIG']
    report = {
        'schemaVersion': 1, 'kind': 'local-load-smoke',
        'startedAt': datetime.now(timezone.utc).isoformat(),
        'fixtureName': fixture, 'ttlSeconds': lifetime, 'executionLimitSeconds': execution_limit,
        'cleanupLimitSeconds': CLEANUP_SECONDS, 'localOnly': True,
        'cloudResourcesCreated': 0, 'targetPITRQualified': False,
        'profilesQualified': False, 'output': str(out), 'imageRef': IMAGE,
        'pythonVersion': platform.python_version(),
        'containerLimits': {'cpus': 1, 'memoryBytes': 512 * 1024 * 1024,
                            'tmpfsBytes': 384 * 1024 * 1024, 'pids': 128},
        'containers': [], 'cleanup': [], 'passed': False,
    }
    log = (out / 'commands.log').open('x', encoding='utf-8')
    os.chmod(out / 'commands.log', 0o600)
    prior_handlers = {}

    def event(value: dict) -> None:
        # Intentionally omit argv, environment, stdout and stderr: even a
        # subprocess error can include a SQL URL or ambient configuration.
        log.write(json.dumps({'phase': phase, **value}) + '\n')
        log.flush()

    def terminated(signum, _frame):
        raise RehearsalFailure(f'local smoke interrupted by signal {signum}')

    def invoke(argv, operation, *, timeout=15, env=None, check=True, quiet=False,
               cleanup_deadline=None):
        limit = cleanup_deadline if cleanup_deadline is not None else deadline
        remaining = limit - time.monotonic()
        if remaining <= 0:
            raise RehearsalFailure('bounded cleanup deadline exceeded' if cleanup_deadline is not None
                                   else 'local smoke lifetime exceeded')
        bound = min(timeout, remaining)
        event({'operation': operation, 'timeoutSeconds': round(bound, 3)})
        try:
            result = subprocess.run(argv, cwd=ROOT, env=env,
                                    stdout=subprocess.DEVNULL if quiet else subprocess.PIPE,
                                    stderr=subprocess.PIPE, timeout=bound, check=False)
        except subprocess.TimeoutExpired:
            event({'operation': operation, 'timedOut': True})
            raise RehearsalFailure('bounded subprocess timed out') from None
        event({'operation': operation, 'exitCode': result.returncode})
        if check and result.returncode:
            raise RehearsalFailure('bounded subprocess failed')
        return result

    def docker(argv, operation, **kwargs):
        if endpoint is None:
            raise RehearsalFailure('local Docker endpoint has not been verified')
        return invoke(['docker', '--host', endpoint, *argv], operation, env=docker_env, **kwargs)

    def container_identity(obj, candidate=None):
        cid = obj.get('Id', '')
        labels = obj.get('Config', {}).get('Labels') or {}
        if (not isinstance(cid, str) or re.fullmatch(ID_PATTERN, cid) is None
                or obj.get('Name') != '/' + attempt['name']
                or labels.get(KIND_LABEL) != ISSUE
                or labels.get(RUN_LABEL) != attempt['runLabel']
                or (candidate is not None and cid != candidate)):
            raise RehearsalFailure('container identity or run labels differ; refusing deletion')
        return cid

    def no_such_object(result):
        return result.returncode != 0 and b'no such object' in (result.stderr or b'').lower()

    try:
        for sig in (signal.SIGTERM, signal.SIGINT):
            prior_handlers[sig] = signal.signal(sig, terminated)
        if 'DOCKER_HOST' in os.environ or 'DOCKER_CONTEXT' in os.environ:
            raise RehearsalFailure('Docker host/context environment overrides are not allowed')
        context = invoke(['docker', 'context', 'show'], 'docker-context', env=docker_env).stdout.decode().strip()
        if re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,127}', context) is None:
            raise RehearsalFailure('invalid local Docker context')
        raw = invoke(['docker', 'context', 'inspect', '--format', '{{json .Endpoints.docker.Host}}', context],
                     'docker-context-endpoint', env=docker_env).stdout
        endpoint = json.loads(raw)
        if not isinstance(endpoint, str):
            raise RehearsalFailure('only a local Unix Docker daemon endpoint is allowed')
        address = urlsplit(endpoint)
        if (address.scheme != 'unix' or address.netloc or address.query or address.fragment
                or endpoint != 'unix://' + address.path or not Path(address.path).is_absolute()
                or not stat.S_ISSOCK(Path(address.path).stat().st_mode)):
            endpoint = None
            raise RehearsalFailure('only a local Unix Docker daemon endpoint is allowed')
        report['dockerEndpoint'] = endpoint
        image = docker(['image', 'inspect', '--format', '{{.Id}}', IMAGE], 'local-image').stdout.decode().strip()
        if re.fullmatch('sha256:' + ID_PATTERN, image) is None:
            raise RehearsalFailure('expected immutable cached PostgreSQL image ID')
        report['imageID'] = image
        go = os.environ.get('REHEARSAL_GO') or shutil.which('go')
        if not go:
            raise RehearsalFailure('Go executable required on PATH or via REHEARSAL_GO')
        build_env = local_environment()
        for key in ('GOCACHE', 'GOMODCACHE', 'GOPATH', 'GOROOT'):
            if key in os.environ:
                build_env[key] = os.environ[key]
        build_env.update(GOENV='off', GOPROXY='off', GOSUMDB='off', GOVCS='*:off',
                         GOTOOLCHAIN='local', GOWORK='off', GOFLAGS='')
        phase = 'build'
        version = invoke([go, 'version'], 'go-version', env=build_env).stdout.decode().strip()
        if re.fullmatch(r'go version go[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[a-z]+[0-9]+)? [a-z0-9_]+/[a-z0-9_]+', version) is None:
            raise RehearsalFailure('unexpected Go runtime version metadata')
        report['goVersion'] = version
        binary = out / 'load-smoke'
        build_started = time.monotonic()
        invoke([go, '-C', 'backend', 'build', '-mod=readonly', '-o', str(binary), './cmd/load-smoke'],
               'build-load-smoke', timeout=180, env=build_env, quiet=True)
        if not stat.S_ISREG(binary.lstat().st_mode):
            raise RehearsalFailure('local smoke binary was not created')
        os.chmod(binary, 0o700)
        report['buildSeconds'] = round(time.monotonic() - build_started, 6)
        report['buildSha256'] = file_sha256(binary)

        phase = 'start'
        pending = {'name': 'aggro-nft197-' + run_id[:12], 'runLabel': run_id,
                   'kindLabel': ISSUE, 'cidfile': str(out / 'smoke.cid'), 'confirmedID': None}
        write_json(out / 'create-smoke.json', {'dockerEndpoint': endpoint, 'imageID': image, **pending})
        attempt = pending
        cid = docker(['run', '--pull=never', '--detach', '--rm', '--name', attempt['name'],
                      '--cidfile', attempt['cidfile'], '--label', KIND_LABEL + '=' + ISSUE,
                      '--label', RUN_LABEL + '=' + run_id, '--cpus', '1', '--memory', '512m',
                      '--memory-swap', '512m', '--pids-limit', '128',
                      '--tmpfs', '/var/lib/postgresql/data:rw,size=384m',
                      '-p', '127.0.0.1::5432', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
                      '-e', 'POSTGRES_USER=aggro_rehearsal_admin', image,
                      '-c', 'max_connections=200', '-c', 'shared_buffers=64MB'],
                     'create-disposable-postgres', timeout=60).stdout.decode().strip()
        if re.fullmatch(ID_PATTERN, cid) is None:
            raise RehearsalFailure('expected exact created container ID')
        attempt['confirmedID'] = cid
        obj = json.loads(docker(['inspect', '--format', '{{json .}}', cid], 'verify-created-container').stdout)
        container_identity(obj, cid)
        readback = container_bounds(obj, image)
        write_json(out / 'container-bounds.json', {'id': cid, 'runId': run_id, **readback})
        report['containerBoundsVerified'] = True
        report['containers'].append({'id': cid, 'name': attempt['name'], 'role': 'smoke'})
        port = docker(['port', cid, '5432/tcp'], 'local-port').stdout.decode().strip()
        match = re.fullmatch(r'127\.0\.0\.1:([0-9]+)', port)
        if (not match or not 1024 <= int(match[1]) <= 65535 or int(match[1]) == 55690
                or int(match[1]) != readback['port']):
            raise RehearsalFailure('unexpected or reserved local port binding')
        report['containers'][0]['port'] = int(match[1])
        ready_deadline = min(deadline, time.monotonic() + 60)
        phase = 'readiness'
        while True:
            remaining = ready_deadline - time.monotonic()
            if remaining <= 0:
                raise RehearsalFailure('disposable PostgreSQL readiness timed out')
            # The image's temporary initialization server accepts only Unix
            # sockets. Bootstrap needs the final published TCP listener.
            ready = docker(['exec', cid, 'pg_isready', '-h', '127.0.0.1',
                            '-U', 'aggro_rehearsal_admin', '-d', 'postgres'],
                           'postgres-readiness', timeout=min(10, remaining), check=False, quiet=True)
            if ready.returncode == 0:
                break
            time.sleep(min(0.25, max(0, ready_deadline - time.monotonic())))
        version = docker(['exec', cid, 'postgres', '--version'], 'postgres-version').stdout.decode().strip()
        if re.fullmatch(r'postgres \(PostgreSQL\) 16\.13(?: \([^\r\n]*\))?', version) is None:
            raise RehearsalFailure('cached image must run PostgreSQL 16.13')
        report['postgresVersion'] = '16.13'
        phase = 'smoke'
        smoke_env = local_environment()
        smoke_env['LOAD_SMOKE_DATABASE_URL'] = (
            f'postgresql://aggro_rehearsal_admin@127.0.0.1:{match[1]}/postgres?sslmode=disable')
        invoke([str(binary), '-mode', 'smoke', '-fixture', fixture, '-out', str(out)], 'fixed-local-smoke',
               timeout=execution_limit, env=smoke_env, quiet=True)
        report['artifacts'] = {}
        receipts = {}
        for name in ('smoke.json', 'profile-evidence.json'):
            artifact = out / name
            info = artifact.lstat()
            if (not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077
                    or info.st_size <= 0 or info.st_size > 4 * 1024 * 1024):
                raise RehearsalFailure('bounded private smoke artifacts are required')
            with artifact.open('rb') as handle:
                raw = handle.read(4 * 1024 * 1024 + 1)
            if len(raw) != info.st_size:
                raise RehearsalFailure('bounded private smoke artifacts are required')
            receipt = json.loads(raw)
            if not isinstance(receipt, dict):
                raise RehearsalFailure('smoke artifact must contain a JSON object')
            receipts[name] = receipt
            report['artifacts'][name] = {'bytes': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}
        validate_receipts(receipts['smoke.json'], receipts['profile-evidence.json'],
                          report['artifacts']['smoke.json']['sha256'], fixture)
        if time.monotonic() >= deadline:
            raise RehearsalFailure('local smoke lifetime exceeded')
        report['passed'] = True
    except RehearsalFailure as exc:
        report.update(failurePhase=phase, error=str(exc))
    except (OSError, ValueError, TypeError, AttributeError, subprocess.SubprocessError):
        # Never serialize raw subprocess/file/JSON errors: their messages can
        # contain environment values, malformed response bodies or SQL URLs.
        report.update(failurePhase=phase, error='local subprocess, metadata or artifact operation failed')
    finally:
        for sig in prior_handlers:
            signal.signal(sig, signal.SIG_IGN)
        phase = 'cleanup'
        if attempt is not None:
            receipt = {'name': attempt['name'], 'removed': False}
            cleanup_deadline = time.monotonic() + CLEANUP_SECONDS
            try:
                candidate = attempt['confirmedID']
                cidfile = Path(attempt['cidfile'])
                if cidfile.exists():
                    info = cidfile.lstat()
                    if not stat.S_ISREG(info.st_mode) or info.st_size > 65:
                        raise RehearsalFailure('invalid container ID receipt; refusing deletion')
                    value = cidfile.read_text(encoding='ascii').strip()
                    if re.fullmatch(ID_PATTERN, value) is None or (candidate and candidate != value):
                        raise RehearsalFailure('container ID receipts differ; refusing deletion')
                    candidate = value
                # Always reconcile by the pre-recorded name. A malformed/lost
                # response must not make a different or renamed object removable.
                probe = docker(['inspect', '--format', '{{json .}}', attempt['name']],
                               'reconcile-container', timeout=15, check=False,
                               cleanup_deadline=cleanup_deadline)
                if no_such_object(probe):
                    if candidate is None:
                        receipt['creationOutcomeUnknown'] = True
                    else:
                        absent = docker(['inspect', '--format', '{{.Id}}', candidate],
                                        'verify-container-absence', timeout=10, check=False,
                                        cleanup_deadline=cleanup_deadline)
                        receipt.update(id=candidate, removed=no_such_object(absent))
                elif probe.returncode:
                    raise RehearsalFailure('container reconciliation failed')
                else:
                    cid = container_identity(json.loads(probe.stdout), candidate)
                    removed = docker(['rm', '--force', cid], 'remove-owned-container', timeout=30,
                                     check=False, cleanup_deadline=cleanup_deadline)
                    absent = docker(['inspect', '--format', '{{.Id}}', cid],
                                    'verify-container-absence', timeout=10, check=False,
                                    cleanup_deadline=cleanup_deadline)
                    receipt.update(id=cid, removeExit=removed.returncode, removed=no_such_object(absent))
                    if removed.returncode:
                        receipt['error'] = 'container removal command failed'
            except RehearsalFailure as exc:
                receipt['error'] = str(exc)
            except (OSError, ValueError, TypeError, AttributeError, subprocess.SubprocessError):
                receipt['error'] = 'container cleanup metadata or subprocess operation failed'
            report['cleanup'].append(receipt)
            if not receipt['removed'] or 'error' in receipt:
                report['passed'] = False
        report['completedAt'] = datetime.now(timezone.utc).isoformat()
        report['elapsedSeconds'] = round(time.monotonic() - started, 6)
        try:
            log.close()
            write_json(out / 'run.json', report)
        finally:
            for sig, handler in prior_handlers.items():
                signal.signal(sig, handler)
    print(json.dumps({'passed': report['passed'], 'evidence': str(out / 'run.json'),
                      'localOnly': True, 'targetPITRQualified': False, 'profilesQualified': False}))
    return 0 if report['passed'] else 1


def main() -> int:
    class SafeParser(argparse.ArgumentParser):
        def error(self, _message):
            self.exit(2, 'Invalid fixed local workload arguments.\n')
    parser = SafeParser(description=__doc__)
    parser.add_argument('--out', type=Path, help='new private evidence directory; defaults under OS temporary directory')
    parser.add_argument('--fixture', choices=FIXTURES, default='smoke', help='fixed bounded synthetic dataset')
    args = parser.parse_args()
    prior_umask = os.umask(0o077)
    try:
        try:
            out = (args.out if args.out else Path(tempfile.gettempdir()) / ('aggro-nft197-' + uuid.uuid4().hex)).resolve()
            out.mkdir(mode=0o700, parents=False, exist_ok=False)
            os.chmod(out, 0o700)
        except OSError:
            print(json.dumps({'passed': False, 'error': 'new private output directory required'}))
            return 1
        try:
            return execute(out, args.fixture)
        except OSError:
            print(json.dumps({'passed': False, 'error': 'private local evidence receipt could not be written'}))
            return 1
    finally:
        os.umask(prior_umask)


if __name__ == '__main__':
    raise SystemExit(main())
