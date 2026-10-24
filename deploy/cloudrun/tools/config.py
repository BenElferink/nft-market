"""Strict, secret-free Cloud Run target contracts. No cloud clients or subprocesses."""
from __future__ import annotations

import copy
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation
import hashlib
import ipaddress
import json
from pathlib import Path
import re
from urllib.parse import urlsplit

PROJECT = 'ben-gcloud'
PROJECT_NUMBER = '436948270663'
REGION = 'us-central1'
REGISTRY = f'{REGION}-docker.pkg.dev/{PROJECT}/nft-market/'
MAX_FILE_BYTES = 1_048_576
PROFILES = {
    'api': dict(cpu=1, memoryMiB=512, minInstances=0, maxInstances=8, concurrency=20, poolSize=2, revisionOverlap=2),
    'console': dict(cpu=1, memoryMiB=512, minInstances=0, maxInstances=2, concurrency=20, poolSize=2, revisionOverlap=2),
    'authorizer': dict(cpu=1, memoryMiB=1024, minInstances=0, maxInstances=2, concurrency=4, poolSize=2, revisionOverlap=2),
    'worker': dict(cpu=1, memoryMiB=2048, instances=1, maxInstances=2, poolSize=4, revisionOverlap=2, drainSeconds=7, cleanupSeconds=1),
    'collector': dict(poolSize=1, maxInstances=2, revisionOverlap=2),
    'controller': dict(cpu=1, memoryMiB=512, minInstances=0, maxInstances=1, concurrency=1, poolSize=2, revisionOverlap=2),
}
ROLE_WORKLOADS = {
    'aggro_api': ('api', 32), 'aggro_authorizer': ('authorizer', 8),
    'aggro_indexer': ('worker', 16), 'aggro_console_web': ('console', 8),
    'aggro_console_collector': ('collector', 4),
    'aggro_capacity_controller': ('controller', 4),
    'aggro_migrator': ('migration', 2), 'aggro_operator': ('operator', 2),
}
GATES = ('controller', 'scheduler', 'archiveWrites', 'archiveEviction', 'authorizerRelease', 'adderSource')
SECRET_ENVS = {
    'api': {'DATABASE_URL', 'OGMIOS_URL', 'OGMIOS_API_KEY', 'KUPO_URL', 'KUPO_API_KEY'},
    'worker': {'DATABASE_URL', 'OGMIOS_URL', 'OGMIOS_API_KEY', 'KUPO_URL', 'KUPO_API_KEY'},
    'authorizer': {'DATABASE_URL', 'OGMIOS_URL', 'OGMIOS_API_KEY', 'KUPO_URL', 'KUPO_API_KEY'},
    'console': {'DATABASE_URL', 'CONSOLE_PASSWORD_HASH'},
    'collector': {'CONSOLE_COLLECTOR_DATABASE_URL'}, 'controller': {'DATABASE_URL'},
}
FIXED = re.compile(r'[a-z][a-z0-9-]{0,61}[a-z0-9]|[a-z]')
SHA = re.compile(r'[a-f0-9]{40}')


class SafetyError(ValueError):
    """Only non-sensitive field labels belong in public diagnostics."""


def require(value, message):
    if not value:
        raise SafetyError(message)


def keys(value, expected, label):
    require(isinstance(value, dict) and set(value) == set(expected), label + ': missing or unsupported fields')


def integer(value, lo, hi, label):
    require(type(value) is int and lo <= value <= hi, label + ': invalid integer')
    return value


def text(value, label):
    require(isinstance(value, str) and 0 < len(value) <= 2048 and not any(ord(c) < 32 for c in value), label + ': required text')
    return value


def identifier(value, label):
    require(isinstance(value, str) and FIXED.fullmatch(value) is not None, label + ': invalid resource identifier')
    return value


def timestamp(value, label):
    text(value, label)
    try:
        result = datetime.fromisoformat(value.replace('Z', '+00:00'))
        require(result.tzinfo is not None and result.utcoffset().total_seconds() == 0, label + ': UTC timestamp required')
        return result
    except (ValueError, OverflowError):
        raise SafetyError(label + ': invalid UTC timestamp') from None


def amount(value, label, places=2):
    require(isinstance(value, str), label + ': decimal USD string required')
    try:
        result = Decimal(value)
        require(result.is_finite() and result >= 0 and result.as_tuple().exponent >= -places, label + ': invalid USD amount')
        return result
    except InvalidOperation:
        raise SafetyError(label + ': invalid USD amount') from None


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False)


def fingerprint(value):
    return hashlib.sha256(canonical(value).encode()).hexdigest()


def _pairs(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, 'JSON contains a duplicate field')
        result[key] = value
    return result


def read_json_with_sha256(path):
    try:
        with Path(path).open('rb') as stream:
            raw = stream.read(MAX_FILE_BYTES + 1)
        require(len(raw) <= MAX_FILE_BYTES, 'JSON file exceeds the size bound')
        value = json.loads(raw, object_pairs_hook=_pairs,
                           parse_constant=lambda _: (_ for _ in ()).throw(SafetyError('Non-finite JSON number')))
        return value, hashlib.sha256(raw).hexdigest()
    except (OSError, UnicodeError, json.JSONDecodeError, RecursionError):
        raise SafetyError('Unable to read bounded JSON input') from None


def read_json(path):
    return read_json_with_sha256(path)[0]


def instance_name(c):
    return c['target']['resourcePrefix'] + '-sql'


def connection_name(c):
    return f'{PROJECT}:{REGION}:{instance_name(c)}'


def service_name(c, workload):
    return c['target']['resourcePrefix'] + '-' + {'controller': 'scaler'}.get(workload, workload)


def identity(c, workload):
    return service_name(c, workload) + f'@{PROJECT}.iam.gserviceaccount.com'


def validate_budget(value, c):
    keys(value, ('schemaVersion', 'instanceConnectionName', 'maxConnections', 'reservedConnections', 'roles'), 'sql.roleBudget')
    require(value['schemaVersion'] == 1 and type(value['schemaVersion']) is int, 'sql.roleBudget: unsupported schema')
    require(value['instanceConnectionName'] == connection_name(c), 'sql.roleBudget: wrong instance')
    maximum = integer(value['maxConnections'], 10, 100000, 'sql.roleBudget.maxConnections')
    reserve = integer(value['reservedConnections'], 1, maximum, 'sql.roleBudget.reservedConnections')
    require(isinstance(value['roles'], list) and len(value['roles']) == len(ROLE_WORKLOADS), 'sql.roleBudget: all fixed login roles required')
    seen, total = set(), reserve
    for entry in value['roles']:
        keys(entry, ('role', 'connectionLimit', 'workloads'), 'sql.roleBudget.roles')
        role = entry['role']
        require(role in ROLE_WORKLOADS and role not in seen, 'sql.roleBudget: unknown or duplicate role')
        seen.add(role)
        workload, approved_cap = ROLE_WORKLOADS[role]
        cap = integer(entry['connectionLimit'], 1, maximum, 'sql.roleBudget.connectionLimit')
        require(cap == approved_cap, 'sql.roleBudget: role cap differs from the reviewed workload allocation')
        require(isinstance(entry['workloads'], list) and len(entry['workloads']) == 1, 'sql.roleBudget: exact workload allocation required')
        allocation = entry['workloads'][0]
        keys(allocation, ('name', 'poolSize', 'maxInstances', 'revisionOverlap'), 'sql.roleBudget.workloads')
        require(allocation['name'] == workload, 'sql.roleBudget: role/workload mismatch')
        expected = c['services'].get(workload, dict(poolSize=1, maxInstances=1, revisionOverlap=1))
        for field in ('poolSize', 'maxInstances', 'revisionOverlap'):
            require(type(allocation[field]) is int and allocation[field] == expected[field], 'sql.roleBudget: workload bounds differ from service profile')
        require(allocation['poolSize'] * allocation['maxInstances'] * allocation['revisionOverlap'] <= cap, 'sql.roleBudget: role cap overcommitted')
        total += cap
    require(total * 10 <= maximum * 7, 'sql.roleBudget: allocations and internal reserve exceed 70 percent')
    return total


def validate_cache_policy(value):
    keys(value, ('schemaVersion', 'routes'), 'cachePolicy')
    require(value['schemaVersion'] == 1 and type(value['schemaVersion']) is int, 'cachePolicy: unsupported schema')
    require(isinstance(value['routes'], list) and 0 < len(value['routes']) <= 100, 'cachePolicy: bounded allowlist required')
    seen = set()
    for route in value['routes']:
        keys(route, ('method', 'path', 'ttlSeconds', 'category'), 'cachePolicy.routes')
        require(route['method'] == 'GET', 'cachePolicy: only anonymous GET routes may be shared')
        path = route['path']
        require(isinstance(path, str) and re.fullmatch(r'/(?:[a-z0-9_-]+|\{[a-zA-Z][a-zA-Z0-9_]*\})(?:/(?:[a-z0-9_-]+|\{[a-zA-Z][a-zA-Z0-9_]*\}))*', path) is not None, 'cachePolicy: unsupported route template')
        require(path not in seen, 'cachePolicy: duplicate route')
        seen.add(path)
        require(path.split('/')[1] not in {'wallet', 'loyalty', 'transactions', 'registry', 'chain', 'health', 'config', 'media', 'ipfs'}, 'cachePolicy: private or fresh route cannot be cached')
        require(not any(part in path for part in ('/owner', '/activity-escrows', '/auction-bids', '/resync')), 'cachePolicy: live ownership or transaction route cannot be cached')
        require(route['category'] in {'market', 'metadata'}, 'cachePolicy: unsupported category')
        require(type(route['ttlSeconds']) is int and route['ttlSeconds'] == {'market': 5, 'metadata': 60}[route['category']], 'cachePolicy: category TTL must remain 5 or 60 seconds')
    return value


def validate(c, now=None, *, recovery=False):
    """Check structure, plus current growth evidence except for historical recovery plans."""
    now = now or datetime.now(timezone.utc)
    keys(c, ('schemaVersion', 'target', 'images', 'network', 'sql', 'services', 'archive', 'secrets', 'gates', 'budget', 'controllerTarget', 'controllerTargetReceiptSha256'), 'config')
    require(c['schemaVersion'] == 1 and type(c['schemaVersion']) is int, 'config: unsupported schema')
    t = c['target']
    keys(t, ('project', 'region', 'resourcePrefix', 'idStatus', 'sourceRevision', 'apiHost', 'consoleHost', 'storefrontOrigin', 'authorizerUri', 'controllerUri'), 'target')
    require(t['project'] == PROJECT and t['region'] == REGION, 'target: project/region must match the reviewed contract')
    require(t['idStatus'] == 'proposed', 'target: IDs are proposed inputs, not observed resources')
    identifier(t['resourcePrefix'], 'target.resourcePrefix')
    require(3 <= len(t['resourcePrefix']) <= 15, 'target.resourcePrefix: use 3 through 15 characters')
    require(isinstance(t['sourceRevision'], str) and SHA.fullmatch(t['sourceRevision']) is not None, 'target.sourceRevision: immutable revision required')
    require(t['apiHost'] == 'api.aggro.pro' and t['consoleHost'] == 'console.aggro.pro' and t['storefrontOrigin'] == 'https://aggro.pro', 'target: canonical public origins required')
    try:
        uri = urlsplit(text(t['authorizerUri'], 'target.authorizerUri'))
        _ = uri.port
    except ValueError:
        raise SafetyError('target.authorizerUri: invalid origin') from None
    require(uri.scheme == 'https' and uri.port is None and uri.username is None and uri.password is None and uri.path == '' and uri.query == '' and uri.fragment == '' and uri.hostname and uri.hostname.endswith('.run.app') and uri.netloc == uri.hostname and re.fullmatch(r'[a-z0-9.-]+', uri.hostname) is not None, 'target.authorizerUri: exact HTTPS run.app origin required')
    require(uri.hostname.startswith(service_name(c, 'authorizer') + '-'), 'target.authorizerUri: must identify the proposed authorizer service')
    try:
        control = urlsplit(text(t['controllerUri'], 'target.controllerUri'))
        valid_control = control.scheme == 'https' and control.port is None and control.username is None and control.password is None and control.path == '' and control.query == '' and control.fragment == '' and control.hostname and control.hostname.startswith(service_name(c, 'controller') + '-') and control.hostname.endswith('.run.app') and control.netloc == control.hostname
    except ValueError:
        valid_control = False
    require(valid_control, 'target.controllerUri: exact HTTPS run.app origin required')
    keys(c['services'], PROFILES, 'services')
    require(all(type(v) is int for profile in c['services'].values() if isinstance(profile, dict) for v in profile.values()) and c['services'] == PROFILES, 'services: profiles, overlap, pools and shutdown budgets must match the reviewed contract')
    keys(c['images'], ('api', 'console', 'worker', 'authorizer', 'controller'), 'images')
    for workload, image in c['images'].items():
        keys(image, ('uri', 'sourceRevision', 'reviewRef'), 'images.' + workload)
        require(isinstance(image['uri'], str) and re.fullmatch(re.escape(REGISTRY) + r'[a-z][a-z0-9-]*@sha256:[a-f0-9]{64}', image['uri']) is not None, 'images: immutable digest in the approved repository required')
        require(image['sourceRevision'] == t['sourceRevision'], 'images: source revision mismatch')
        review = urlsplit(text(image['reviewRef'], 'images.reviewRef'))
        require(review.scheme == 'https' and bool(review.hostname) and review.username is None and review.password is None, 'images: credential-free HTTPS review evidence reference required')
    net = c['network']
    keys(net, ('name', 'subnet', 'subnetCidr', 'psaRange', 'psaCidr', 'existingCidrs', 'privateGoogleAccess', 'egress'), 'network')
    require(net['name'] == 'aggro', 'network: explicit reviewed existing VPC required')
    identifier(net['subnet'], 'network.subnet')
    identifier(net['psaRange'], 'network.psaRange')
    require(net['privateGoogleAccess'] is True and net['egress'] == 'PRIVATE_RANGES_ONLY', 'network: private routing and Private Google Access required')
    require(isinstance(net['existingCidrs'], list) and net['existingCidrs'], 'network: existing CIDR inventory required')
    try:
        subnet, psa = (ipaddress.ip_network(net[k], strict=True) for k in ('subnetCidr', 'psaCidr'))
        existing = [ipaddress.ip_network(v, strict=True) for v in net['existingCidrs']]
    except (ValueError, TypeError):
        raise SafetyError('network: invalid CIDR inventory') from None
    rfc1918 = [ipaddress.ip_network(v) for v in ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')]
    require(all(v.version == 4 and any(v.subnet_of(r) for r in rfc1918) for v in (subnet, psa)), 'network: private RFC1918 IPv4 CIDRs required')
    require(subnet.prefixlen <= 26 and psa.prefixlen <= 24, 'network: insufficient Direct VPC or PSA address reserve')
    require(not subnet.overlaps(psa) and all(not v.overlaps(e) for v in (subnet, psa) for e in existing), 'network: proposed CIDRs overlap existing or each other')
    sql = c['sql']
    keys(sql, ('databaseVersion', 'edition', 'tier', 'availabilityType', 'diskGiB', 'postMigrationUsedGiB', 'measurementAt', 'roleBudget'), 'sql')
    require(sql['databaseVersion'] == 'POSTGRES_16' and sql['edition'] == 'ENTERPRISE' and sql['availabilityType'] == 'ZONAL', 'sql: explicit PG16 Enterprise single-zone required')
    require(sql['tier'] in {'db-custom-1-3840', 'db-custom-2-8192', 'db-custom-4-16384'}, 'sql: only reviewed dedicated-core profiles allowed')
    disk = integer(sql['diskGiB'], 100, 500, 'sql.diskGiB')
    require(disk % 50 == 0, 'sql.diskGiB: initial allocation must use 50 GiB increments')
    used = amount(sql['postMigrationUsedGiB'], 'sql.postMigrationUsedGiB', places=9)
    required = max(100, int((used / Decimal(35)).to_integral_value(rounding='ROUND_CEILING')) * 50)
    require(required <= 500 and disk >= required, 'sql: post-migration headroom cannot fit the selected disk/cap')
    measured = timestamp(sql['measurementAt'], 'sql.measurementAt')
    require(measured <= now, 'sql: footprint evidence cannot be in the future')
    if not recovery:
        require((now - measured).total_seconds() <= 86400, 'sql: current migration-date footprint evidence required')
    validate_budget(sql['roleBudget'], c)
    a = c['archive']
    keys(a, ('bucket', 'prefix', 'versioning', 'publicAccessPrevention', 'uniformBucketLevelAccess', 'ageDeletion'), 'archive')
    require(isinstance(a['bucket'], str) and re.fullmatch(r'[a-z0-9][a-z0-9-]{1,61}[a-z0-9]', a['bucket']) is not None, 'archive.bucket: explicit proposed bucket name required')
    require(a['bucket'] not in {'ben-gcloud-nft-market-pg-backups', 'ben-gcloud-nft-market-media', 'ben-gcloud-cloudbuild'}, 'archive: do not repurpose shared/source buckets')
    require(isinstance(a['prefix'], str) and len(a['prefix']) <= 199 and re.fullmatch(r'[a-z0-9-]+(?:/[a-z0-9-]+)*', a['prefix']) is not None, 'archive.prefix: bounded object prefix required (maximum 199 bytes before the trailing slash)')
    require(a['versioning'] is True and a['publicAccessPrevention'] == 'enforced' and a['uniformBucketLevelAccess'] is True and a['ageDeletion'] is False, 'archive: private versioned objects and no age deletion required')
    keys(c['secrets'], SECRET_ENVS, 'secrets')
    for workload, references in c['secrets'].items():
        required_database = 'CONSOLE_COLLECTOR_DATABASE_URL' if workload == 'collector' else 'DATABASE_URL'
        require(isinstance(references, dict) and set(references) <= SECRET_ENVS[workload] and required_database in references, 'secrets: missing database or unapproved workload secret')
        if workload == 'console':
            require('CONSOLE_PASSWORD_HASH' in references, 'secrets: console owner password hash reference required')
        if workload in {'api', 'worker', 'authorizer'}:
            require({'OGMIOS_URL', 'KUPO_URL'} <= set(references), 'secrets: scoped provider endpoint references required')
        for env, reference in references.items():
            keys(reference, ('secret', 'version'), 'secrets.reference')
            identifier(reference['secret'], 'secrets.reference.secret')
            require(isinstance(reference['version'], str) and re.fullmatch(r'[1-9][0-9]{0,18}', reference['version']) is not None, 'secrets: immutable numeric version required')
    database_refs = [references['CONSOLE_COLLECTOR_DATABASE_URL' if workload == 'collector' else 'DATABASE_URL']['secret'] for workload, references in c['secrets'].items()]
    require(len(set(database_refs)) == len(database_refs), 'secrets: each workload must have a distinct database credential secret')
    binding = c['controllerTarget']
    receipt = c['controllerTargetReceiptSha256']
    if binding is None:
        require(receipt is None, 'controller: receipt cannot substitute for an unknown target')
    else:
        keys(binding, ('network', 'project', 'region', 'workerPool', 'workerUid', 'workerRevision', 'sqlInstance', 'sqlConnectionName', 'sqlCreateTime', 'sourceRevision'), 'controllerTarget')
        require(binding['network'] == 'mainnet' and binding['project'] == PROJECT and binding['region'] == REGION and binding['workerPool'] == service_name(c, 'worker') and binding['sqlInstance'] == instance_name(c) and binding['sqlConnectionName'] == connection_name(c) and binding['sourceRevision'] == t['sourceRevision'], 'controller: wrong target identity')
        require(isinstance(binding['workerUid'], str) and re.fullmatch(r'[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}', binding['workerUid']) is not None, 'controller: observed worker UID required')
        revision_prefix = f'projects/{PROJECT}/locations/{REGION}/workerPools/{service_name(c, "worker")}/revisions/'
        require(isinstance(binding['workerRevision'], str) and binding['workerRevision'].startswith(revision_prefix) and FIXED.fullmatch(binding['workerRevision'][len(revision_prefix):]) is not None, 'controller: observed exact worker revision required')
        timestamp(binding['sqlCreateTime'], 'controller.sqlCreateTime')
        require(isinstance(receipt, str) and re.fullmatch(r'[a-f0-9]{64}', receipt) is not None, 'controller: target receipt SHA256 required')
    keys(c['gates'], GATES, 'gates')
    require(all(c['gates'][k] is False for k in GATES), 'gates: controller/scheduler/archive/release/source activation is outside offline scope')
    b = c['budget']
    keys(b, ('currency', 'monthlyForecastUsd', 'overlapForecastUsd', 'maximumOverlapUsd', 'overlapHours', 'createdAt', 'expiresAt', 'costEvidenceAt', 'costEvidenceRef', 'cleanupOwner', 'approvalRef'), 'budget')
    require(b['currency'] == 'USD' and amount(b['monthlyForecastUsd'], 'budget.monthlyForecastUsd') <= 450, 'budget: USD forecast must preserve the 450 growth refusal')
    require(amount(b['overlapForecastUsd'], 'budget.overlapForecastUsd') <= amount(b['maximumOverlapUsd'], 'budget.maximumOverlapUsd'), 'budget: overlap forecast exceeds named budget')
    hours = integer(b['overlapHours'], 168, 720, 'budget.overlapHours')
    created, expires = timestamp(b['createdAt'], 'budget.createdAt'), timestamp(b['expiresAt'], 'budget.expiresAt')
    require(created <= now and 0 < (expires - created).total_seconds() <= hours * 3600, 'budget: future or unbounded overlap TTL')
    if not recovery:
        require(now < expires, 'budget: expired overlap TTL')
    cost_at = timestamp(b['costEvidenceAt'], 'budget.costEvidenceAt')
    require(cost_at <= now, 'budget: cost evidence cannot be in the future')
    if not recovery:
        require((now - cost_at).total_seconds() <= 48 * 3600, 'budget: cost evidence is stale')
    text(b['costEvidenceRef'], 'budget.costEvidenceRef')
    text(b['cleanupOwner'], 'budget.cleanupOwner')
    require(b['approvalRef'] is None, 'budget: source input cannot authorize a cloud operation')
    return copy.deepcopy(c)
