#!/usr/bin/env python3
"""Normalize bounded P-NFT-13 metadata. Import is offline; native GETs are opt-in."""
import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import selectors
import signal
import ssl
import stat
import subprocess
import sys
import threading
import time
from urllib.parse import urlencode

SQL = 'projects/ben-gcloud/instances/aggro-run-sql'
SQL_NAME = 'aggro-run-sql'
SQL_CREATED = '2026-10-24T16:24:16.039Z'
SQL_CONNECTION = 'ben-gcloud:us-central1:aggro-run-sql'
API = 'projects/ben-gcloud/locations/us-central1/services/aggro-run-api'
API_UID = '7413b6b9-6a9f-47f3-bc23-0fac5da75849'
WORKER = 'projects/ben-gcloud/locations/us-central1/workerPools/aggro-run-worker'
GKE = 'projects/ben-gcloud/locations/us-central1/clusters/aggro'
REGISTRY = 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/'
GCLOUD = '/opt/homebrew/bin/gcloud'
MAX_INPUT = 8 * 1024 * 1024
MAX_BODY = 1024 * 1024
MAX_TOTAL_BODY = 8 * 1024 * 1024
MAX_PAGES = 8
MAX_BACKUPS = 128
MAX_REQUESTS = 2 + MAX_PAGES + MAX_BACKUPS + 3
MAX_SECONDS = 120
PER_REQUEST_SECONDS = 10
MAX_AGE_NS = 24 * 60 * 60 * 10**9
NS = 10**9
STATUSES = {'SQL_BACKUP_RUN_STATUS_UNSPECIFIED', 'ENQUEUED', 'OVERDUE', 'RUNNING',
            'FAILED', 'SUCCESSFUL', 'SKIPPED', 'DELETION_PENDING', 'DELETION_FAILED', 'DELETED'}
TYPES = {'SQL_BACKUP_RUN_TYPE_UNSPECIFIED', 'AUTOMATED', 'ON_DEMAND', 'FINAL'}
DECIMAL = re.compile(r'(?:0|[1-9][0-9]{0,18})')
MAX_INT64 = 2**63 - 1
TOKEN = re.compile(r'[A-Za-z0-9._~+/=-]{1,2048}')
STAMP = re.compile(r'(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z')


class Refused(ValueError):
    """Only fixed categories, never raw supplied/native values, enter diagnostics."""


def need(ok, category):
    if not ok:
        raise Refused(category)


def native_int64(value):
    """Native int64 JSON fields are canonical nonnegative strings, not just19digits."""
    return type(value) is str and DECIMAL.fullmatch(value) is not None and int(value) <= MAX_INT64


def keys(value, required, optional=()):
    need(type(value) is dict and set(required) <= set(value) <= set(required) | set(optional), 'unsupported-fields')


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False).encode()


def fingerprint(value):
    return hashlib.sha256(canonical(value)).hexdigest()


def pairs(items):
    result = {}
    for key, value in items:
        need(key not in result, 'duplicate-json-key')
        result[key] = value
    return result


def parse(raw):
    def number(_):
        raise Refused('unsupported-json-number')
    try:
        return json.loads(raw, object_pairs_hook=pairs, parse_float=number, parse_constant=number)
    except (ValueError, UnicodeError, RecursionError):
        raise Refused('invalid-json') from None


def stamp_ns(value):
    need(type(value) is str and STAMP.fullmatch(value) is not None, 'invalid-utc-timestamp')
    match = STAMP.fullmatch(value)
    try:
        base = datetime.strptime(match[1], '%Y-%m-%dT%H:%M:%S').replace(tzinfo=timezone.utc)
    except ValueError:
        raise Refused('invalid-utc-timestamp') from None
    delta = base - datetime(1970, 1, 1, tzinfo=timezone.utc)
    return (delta.days * 86400 + delta.seconds) * NS + int((match[2] or '').ljust(9, '0'))


def now_stamp():
    value = time.time_ns()
    seconds, fraction = divmod(value, NS)
    return datetime.fromtimestamp(seconds, timezone.utc).strftime('%Y-%m-%dT%H:%M:%S') + f'.{fraction:09d}Z'


def safe_parent(path):
    """Walk directory descriptors: no symlink in any path component, including parents."""
    path = Path(path)
    need(path.is_absolute() and '..' not in path.parts and len(str(path)) <= 4096, 'unsafe-file-path')
    descriptor = os.open('/', os.O_RDONLY | os.O_DIRECTORY)
    try:
        for part in path.parts[1:-1]:
            child = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=descriptor)
            os.close(descriptor)
            descriptor = child
        return descriptor, path.name
    except BaseException:
        os.close(descriptor)
        raise


def read_regular(path, expected=None):
    if expected is not None:
        need(type(expected) is str and re.fullmatch(r'[a-f0-9]{64}', expected), 'invalid-input-sha256')
    parent, name = safe_parent(path)
    try:
        descriptor = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
    finally:
        os.close(parent)
    with os.fdopen(descriptor, 'rb') as stream:
        before = os.fstat(stream.fileno())
        need(stat.S_ISREG(before.st_mode) and 0 < before.st_size <= MAX_INPUT, 'unsafe-input-file')
        raw = stream.read(MAX_INPUT + 1)
        after = os.fstat(stream.fileno())
        need(len(raw) == before.st_size <= MAX_INPUT and
             (before.st_size, before.st_mtime_ns, before.st_ctime_ns) ==
             (after.st_size, after.st_mtime_ns, after.st_ctime_ns), 'input-changed')
    sha = hashlib.sha256(raw).hexdigest()
    need(expected is None or expected == sha, 'input-hash-mismatch')
    return parse(raw), sha


def new_output(path):
    parent, name = safe_parent(path)
    try:
        descriptor = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW,
                             0o600, dir_fd=parent)
        os.fchmod(descriptor, 0o600)
        os.fsync(parent)
        return descriptor
    finally:
        os.close(parent)


def read_shape(value, extra=()):
    keys(value, ('observedAt', 'httpStatus', 'body') + tuple(extra))
    need(value['observedAt'] is None or type(value['observedAt']) is str, 'invalid-observation-time')
    need(value['httpStatus'] is None or type(value['httpStatus']) is int and 100 <= value['httpStatus'] <= 599, 'invalid-http-status')
    need(value['body'] is None or type(value['body']) is dict, 'invalid-response-body')


def validate_capture(capture):
    keys(capture, ('schemaVersion', 'kind', 'sql', 'platform'), ('claimedOrigin',))
    need(type(capture['schemaVersion']) is int and capture['schemaVersion'] == 1 and
         capture['kind'] == 'QualificationCapturedInputs', 'unsupported-capture')
    need(capture.get('claimedOrigin') in (None, 'imported', 'native'), 'unsupported-origin-claim')
    sql = capture['sql']
    keys(sql, ('instance', 'recovery', 'backupPages', 'backupDetails'))
    for key in ('instance', 'recovery'):
        if sql[key] is not None:
            read_shape(sql[key])
    need(type(sql['backupPages']) is list and len(sql['backupPages']) <= MAX_PAGES and
         type(sql['backupDetails']) is list and len(sql['backupDetails']) <= MAX_BACKUPS, 'capture-count-bound')
    for page in sql['backupPages']:
        read_shape(page, ('pageToken',))
        need(page['pageToken'] is None or type(page['pageToken']) is str and TOKEN.fullmatch(page['pageToken']), 'invalid-page-token')
    ids = set()
    for detail in sql['backupDetails']:
        read_shape(detail, ('id',))
        need(native_int64(detail['id']) and detail['id'] not in ids, 'invalid-detail-id')
        ids.add(detail['id'])
    if capture['platform'] is not None:
        keys(capture['platform'], ('api', 'worker', 'gke'))
        for read in capture['platform'].values():
            if read is not None:
                read_shape(read)


def error_category(read):
    if read is None:
        return 'missing'
    body = read['body'] or {}
    error = body.get('error')
    if type(error) is dict:
        details = error.get('details')
        if type(details) is list:
            for detail in details[:32]:
                if type(detail) is dict and detail.get('reason') == 'BILLING_DISABLED':
                    return 'billing-disabled'
    return {401: 'unauthenticated', 403: 'permission-denied', 404: 'not-found',
            429: 'rate-limited'}.get(read['httpStatus'], 'unavailable')


def normalize(capture, evidence_sha, source='imported', now=None):
    """Pure normalization. Supplied fields/hash are comparisons, never authenticity proof."""
    validate_capture(capture)
    need(source in ('imported', 'native') and type(evidence_sha) is str and re.fullmatch(r'[a-f0-9]{64}', evidence_sha), 'invalid-origin')
    now = now or now_stamp()
    now_ns = stamp_ns(now)
    gaps = set()

    def read(value, label):
        if value is None:
            gaps.add(label + '.missing')
            return None, None
        observed = value['observedAt']
        try:
            age = now_ns - stamp_ns(observed)
            fresh = 0 <= age <= MAX_AGE_NS
            if age < 0:
                gaps.add(label + '.future')
            elif not fresh:
                gaps.add(label + '.stale')
        except Refused:
            gaps.add(label + '.unknown-time')
            fresh = False
            observed = None
        if value['httpStatus'] != 200 or type(value['body']) is not dict or 'error' in value['body']:
            gaps.add(label + '.' + error_category(value))
            return None, observed
        return value['body'] if fresh else None, observed

    def field_time(value, label):
        if value is None:
            gaps.add(label + '.missing')
            return None
        try:
            stamp_ns(value)
            return value
        except Refused:
            gaps.add(label + '.invalid')
            return None

    def integer(value, label, maximum=365):
        if type(value) is not int or not 1 <= value <= maximum:
            gaps.add(label + '.unknown')
            return None
        return value

    raw_sql = capture['sql']
    instance, instance_at = read(raw_sql['instance'], 'sql.instance')
    matched = bool(instance and instance.get('project') == 'ben-gcloud' and instance.get('name') == SQL_NAME and
                   instance.get('connectionName') == SQL_CONNECTION and instance.get('createTime') is not None)
    if matched:
        try:
            matched = stamp_ns(instance['createTime']) == stamp_ns(SQL_CREATED)
        except Refused:
            matched = False
    if not matched:
        gaps.add('sql.instance.identity-unmatched')
    settings = instance.get('settings') if matched else None
    settings = settings if type(settings) is dict else {}
    backup_config = settings.get('backupConfiguration')
    backup_config = backup_config if type(backup_config) is dict else {}
    retention = backup_config.get('backupRetentionSettings')
    retention = retention if type(retention) is dict else {}
    pitr = integer(backup_config.get('transactionLogRetentionDays'), 'sql.policy.pitrDays', maximum=35)
    retained = integer(retention.get('retainedBackups'), 'sql.policy.retainedBackups')
    if retention.get('retentionUnit') != 'COUNT':
        retained = None
        gaps.add('sql.policy.retentionUnit.unknown')
    flags = settings.get('databaseFlags')
    limits = [f.get('value') for f in flags if type(f) is dict and f.get('name') == 'max_connections'] if type(flags) is list else []
    connection_limit = int(limits[0]) if len(limits) == 1 and type(limits[0]) is str and DECIMAL.fullmatch(limits[0]) else None
    if connection_limit != 150:
        gaps.add('sql.maxConnections.unknown-or-drift')
    sql_summary = {'resource': SQL, 'createTime': SQL_CREATED, 'observedAt': instance_at,
                   'identityMatched': matched, 'state': None, 'activationPolicy': None,
                   'deletionProtectionEnabled': None, 'maxConnections': connection_limit,
                   'backupEnabled': backup_config.get('enabled') if type(backup_config.get('enabled')) is bool else None,
                   'pitrEnabled': backup_config.get('pointInTimeRecoveryEnabled') if type(backup_config.get('pointInTimeRecoveryEnabled')) is bool else None,
                   'logStorage': backup_config.get('transactionalLogStorageState') if backup_config.get('transactionalLogStorageState') in ('CLOUD_STORAGE', 'DISK') else None,
                   'policy': {'pitrDays': pitr, 'retainedBackups': retained}}
    if matched:
        sql_summary.update(state=instance.get('state') if instance.get('state') in ('RUNNABLE', 'SUSPENDED', 'PENDING_CREATE', 'PENDING_DELETE', 'MAINTENANCE', 'FAILED', 'ONLINE_MAINTENANCE') else None,
                           activationPolicy=settings.get('activationPolicy') if settings.get('activationPolicy') in ('ALWAYS', 'NEVER', 'ON_DEMAND') else None,
                           deletionProtectionEnabled=settings.get('deletionProtectionEnabled') if type(settings.get('deletionProtectionEnabled')) is bool else None)
    if (sql_summary['state'], sql_summary['activationPolicy'], sql_summary['deletionProtectionEnabled'],
            sql_summary['backupEnabled'], sql_summary['pitrEnabled'], pitr, retained) != ('RUNNABLE', 'ALWAYS', True, True, True, 7, 8):
        gaps.add('sql.health-or-policy.unknown-or-drift')

    recovery, recovery_at = read(raw_sql['recovery'], 'sql.recovery')
    earliest = latest = None
    span_ns = lag_ns = None
    if recovery and matched:
        earliest = field_time(recovery.get('earliestRecoveryTime'), 'sql.recovery.earliest')
        latest = field_time(recovery.get('latestRecoveryTime'), 'sql.recovery.latest')
        if earliest and latest:
            first, last, at = stamp_ns(earliest), stamp_ns(latest), stamp_ns(recovery_at)
            if stamp_ns(SQL_CREATED) <= first <= last <= at:
                span_ns, lag_ns = str(last - first), str(at - last)
            else:
                gaps.add('sql.recovery.invalid-window')
    if span_ns is None or int(span_ns) < 7 * 86400 * NS:
        gaps.add('sql.recovery.seven-day-window-unestablished')

    complete = matched
    rows = []
    seen_ids = set()
    detail_map = {d['id']: d for d in raw_sql['backupDetails']}
    used_details = set()
    observations = [instance_at] if matched else []
    expected_token = None
    seen_tokens = set()
    terminal = False
    inventory_seen = False
    for index, page in enumerate(raw_sql['backupPages']):
        body, at = read(page, 'sql.backups.page')
        observations.append(at)
        if terminal or page['pageToken'] != expected_token or page['pageToken'] in seen_tokens or body is None:
            complete = False
            gaps.add('sql.backups.page-chain-incomplete')
            break
        inventory_seen = True
        seen_tokens.add(page['pageToken'])
        items = body.get('items', [])
        if type(items) is not list or len(items) > 50 or len(rows) + len(items) > MAX_BACKUPS:
            complete = False
            gaps.add('sql.backups.inventory-bound-or-shape')
            break
        for item in items:
            if type(item) is not dict or not native_int64(item.get('id')) or item['id'] in seen_ids:
                complete = False
                gaps.add('sql.backups.invalid-or-duplicate-id')
                continue
            backup_id = item['id']
            seen_ids.add(backup_id)
            detail_read = detail_map.get(backup_id)
            detail, detail_at = read(detail_read, 'sql.backups.detail')
            if detail_read is not None:
                used_details.add(backup_id)
            observations.append(detail_at)
            list_bound = item.get('instance') in (None, SQL_NAME)
            detail_bound = bool(detail and detail.get('id') == backup_id and detail.get('instance') == SQL_NAME)
            if not list_bound or not detail_bound:
                complete = False
                gaps.add('sql.backups.detail-unavailable-or-identity-unmatched')
            selected = detail if list_bound and detail_bound else item
            bound = list_bound and detail_bound
            amount = selected.get('maxChargeableBytes') if bound else None
            if not native_int64(amount):
                amount = None
                gaps.add('sql.backups.maxChargeableBytes.unknown')
            status_value, type_value = selected.get('status'), selected.get('type')
            status = status_value if type(status_value) is str and status_value in STATUSES else 'UNRECOGNIZED'
            kind = type_value if type(type_value) is str and type_value in TYPES else 'UNRECOGNIZED'
            if status == 'UNRECOGNIZED' or kind == 'UNRECOGNIZED':
                complete = False
                gaps.add('sql.backups.status-or-type.unknown')
            location = selected.get('location')
            if type(location) is not str or re.fullmatch(r'[a-z][a-z0-9-]{0,62}', location) is None:
                location = None
            start = field_time(selected.get('startTime'), 'sql.backups.startTime')
            end = field_time(selected.get('endTime'), 'sql.backups.endTime')
            if start and (stamp_ns(start) < stamp_ns(SQL_CREATED) or at is None or stamp_ns(start) > stamp_ns(at)):
                start = None
                complete = False
                gaps.add('sql.backups.invalid-time')
            if end and (start is None or stamp_ns(end) < stamp_ns(start) or at is None or stamp_ns(end) > stamp_ns(at)):
                end = None
                complete = False
                gaps.add('sql.backups.invalid-time')
            if status == 'SUCCESSFUL' and (start is None or end is None):
                complete = False
            rows.append({'id': backup_id, 'instance': SQL_NAME if bound else None, 'status': status,
                         'type': kind, 'maxChargeableBytes': amount, 'location': location,
                         'startTime': start, 'endTime': end})
        expected_token = body.get('nextPageToken')
        if expected_token in (None, ''):
            terminal = True
        elif type(expected_token) is not str or TOKEN.fullmatch(expected_token) is None:
            complete = False
            gaps.add('sql.backups.invalid-page-token')
            break
    if not inventory_seen or not terminal:
        complete = False
        gaps.add('sql.backups.inventory-incomplete')
    if used_details != set(detail_map):
        complete = False
        gaps.add('sql.backups.unlisted-detail')
    if any(at is None for at in observations):
        complete = False
    snapshot_at = min((at for at in observations if at is not None), key=stamp_ns, default=None)
    # Use the oldest required read; a newer backup GET must not refresh old policy/identity.
    snapshot = {'schemaVersion': 1, 'kind': 'CloudSQLBackupSnapshot', 'instance': SQL,
                'createTime': SQL_CREATED, 'observedAt': snapshot_at, 'evidenceSha256': evidence_sha,
                'source': source, 'status': 'observed' if matched and inventory_seen else ('missing' if raw_sql['instance'] is None else 'unavailable'),
                'complete': bool(complete), 'identityMatched': matched,
                'policy': {'pitrDays': pitr, 'retainedBackups': retained},
                'backups': sorted(rows, key=lambda row: int(row['id']))}

    platform_summary = {}
    platform = capture['platform'] or {}
    for role, resource in (('api', API), ('worker', WORKER), ('gke', GKE)):
        metadata, at = read(platform.get(role), 'platform.' + role)
        summary = {'resource': resource, 'observedAt': at, 'resourceMatched': False,
                   'frozenUidMatched': None, 'uid': None, 'imageReferences': [],
                   'registryPublicationVerified': False, 'deployedBehaviorVerified': False}
        if metadata:
            same = metadata.get('name') == resource if role != 'gke' else (
                metadata.get('name') == 'aggro' and metadata.get('location') == 'us-central1' and
                metadata.get('selfLink') == 'https://container.googleapis.com/v1/' + GKE)
            summary['resourceMatched'] = same
            if not same:
                gaps.add('platform.' + role + '.identity-unmatched')
            value = metadata.get('uid') if role != 'gke' else metadata.get('id')
            if same and type(value) is str and re.fullmatch(r'[A-Za-z0-9-]{1,128}', value):
                summary['uid'] = value
            if role == 'api':
                summary['frozenUidMatched'] = same and value == API_UID
                if not summary['frozenUidMatched']:
                    gaps.add('platform.api.frozen-uid-unmatched')
            if same and role != 'gke':
                template = metadata.get('template')
                containers = template.get('containers') if type(template) is dict else None
                expected = 'public-api' if role == 'api' else 'continuous-worker'
                if type(containers) is list and len(containers) <= 8:
                    for container in containers:
                        image = container.get('image') if type(container) is dict else None
                        if type(image) is str and re.fullmatch(re.escape(REGISTRY + expected + '@sha256:') + r'[a-f0-9]{64}', image):
                            summary['imageReferences'].append(image)
                if not summary['imageReferences']:
                    gaps.add('platform.' + role + '.immutable-image-unobserved')
        platform_summary[role] = summary

    return {'schemaVersion': 1, 'kind': 'QualificationEvidenceCollection', 'assessedAt': now,
            'inputOrigin': source, 'evidenceSha256': evidence_sha,
            'importedAuthenticityVerified': False, 'nativeAttestation': False,
            'captureIsAtomic': False, 'profileQualified': False, 'coverageQualified': False,
            'cutoverAuthorized': False, 'mutations': False,
            'sql': sql_summary,
            'recovery': {'observedAt': recovery_at, 'earliestRecoveryTime': earliest,
                         'latestRecoveryTime': latest, 'reportedWindowNanoseconds': span_ns,
                         'latestLagNanoseconds': lag_ns,
                         'sevenDayWindowReported': span_ns is not None and int(span_ns) >= 7 * 86400 * NS,
                         'productionRecoveryProven': False},
            'backupSnapshot': snapshot, 'platform': platform_summary,
            'gaps': sorted(gaps),
            'limitations': ['Imported bytes and hashes do not authenticate claimed native observations.',
                            'A native metadata read is not application, provider, load, restore or cutover qualification.',
                            'maxChargeableBytes is a maximum per backup, not exact invoiced usage.',
                            'No clone, backup, workload repair, deployment, signing or retirement is authorized.']}


def endpoint(kind, backup_id=None, page_token=None):
    """The caller selects a fixed read kind, never a URL, command, project or instance."""
    base = '/sql/v1beta4/' + SQL
    fixed = {'instance': ('sqladmin.googleapis.com', base),
             'recovery': ('sqladmin.googleapis.com', base + '/getLatestRecoveryTime'),
             'api': ('run.googleapis.com', '/v2/' + API),
             'worker': ('run.googleapis.com', '/v2/' + WORKER),
             'gke': ('container.googleapis.com', '/v1/' + GKE)}
    if kind in fixed:
        need(backup_id is None and page_token is None, 'unexpected-endpoint-parameter')
        return fixed[kind]
    if kind == 'backup-list':
        need(backup_id is None and (page_token is None or type(page_token) is str and TOKEN.fullmatch(page_token)), 'invalid-page-token')
        query = {'maxResults': '50'}
        if page_token is not None:
            query['pageToken'] = page_token
        return 'sqladmin.googleapis.com', base + '/backupRuns?' + urlencode(query)
    need(kind == 'backup-detail' and page_token is None and native_int64(backup_id), 'unsupported-endpoint')
    return 'sqladmin.googleapis.com', base + '/backupRuns/' + backup_id


def access_token(deadline):
    """Fixed existing CLI, bounded memory/time; stderr and credentials are never receipts."""
    need('SSLKEYLOGFILE' not in os.environ, 'tls-keylogging-environment-refused')
    process = subprocess.Popen([GCLOUD, 'auth', 'print-access-token', '--quiet'], stdin=subprocess.DEVNULL,
                               stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, close_fds=True,
                               start_new_session=True)
    token = bytearray()
    selector = selectors.DefaultSelector()
    try:
        selector.register(process.stdout, selectors.EVENT_READ)
        token_deadline = min(deadline, time.monotonic() + 15)
        while True:
            remaining = token_deadline - time.monotonic()
            need(remaining > 0 and selector.select(remaining), 'credential-unavailable')
            chunk = os.read(process.stdout.fileno(), 1024)
            if not chunk:
                break
            token.extend(chunk)
            need(len(token) <= 16384, 'credential-unavailable')
        need(process.wait(timeout=max(0.001, token_deadline - time.monotonic())) == 0, 'credential-unavailable')
        value = token.decode('ascii').strip()
        need(re.fullmatch(r'[A-Za-z0-9._~-]{1,16384}', value), 'credential-unavailable')
        return value
    finally:
        selector.close()
        process.stdout.close()
        if process.poll() is None:
            os.killpg(process.pid, signal.SIGKILL)
            process.wait()


@contextmanager
def request_deadline(deadline):
    """A wall-clock alarm also bounds slow-drip HTTP headers and buffered reads."""
    need(threading.current_thread() is threading.main_thread(), 'native-main-thread-required')
    remaining = min(PER_REQUEST_SECONDS, deadline - time.monotonic())
    need(remaining > 0, 'capture-deadline')
    previous_handler = signal.getsignal(signal.SIGALRM)
    previous_timer = signal.getitimer(signal.ITIMER_REAL)
    # Do not replace an embedding caller's active timeout/handler lifecycle.
    need(previous_timer == (0.0, 0.0), 'active-alarm-refused')

    def expired(_signum, _frame):
        raise TimeoutError('capture-deadline')

    signal.signal(signal.SIGALRM, expired)
    signal.setitimer(signal.ITIMER_REAL, remaining)
    try:
        yield
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, previous_handler)


class NativeTransport:
    def __init__(self, token, deadline, connection_factory=None):
        need('SSLKEYLOGFILE' not in os.environ, 'tls-keylogging-environment-refused')
        self.token = token
        self.deadline = deadline
        self.requests = 0
        self.total_bytes = 0
        self.connection_factory = connection_factory or http.client.HTTPSConnection
        self.context = ssl.create_default_context()

    def get(self, kind, backup_id=None, page_token=None):
        host, path = endpoint(kind, backup_id, page_token)
        result = {'observedAt': now_stamp(), 'httpStatus': None, 'body': None}
        connection = None
        try:
            need(self.requests < MAX_REQUESTS and time.monotonic() < self.deadline, 'capture-bound')
            self.requests += 1
            with request_deadline(self.deadline):
                connection = self.connection_factory(host, timeout=min(PER_REQUEST_SECONDS, self.deadline - time.monotonic()), context=self.context)
                # Direct HTTPSConnection ignores proxy variables and never follows a redirect.
                connection.request('GET', path, headers={'Authorization': 'Bearer ' + self.token, 'Accept': 'application/json'})
                response = connection.getresponse()
                result['httpStatus'] = response.status
                need(sum(len(k) + len(v) for k, v in response.getheaders()) <= 8192, 'response-header-bound')
                need(response.getheader('Content-Encoding', 'identity') == 'identity', 'response-encoding-refused')
                need(not 300 <= response.status <= 399, 'redirect-refused')
                raw = bytearray()
                while True:
                    remaining = self.deadline - time.monotonic()
                    need(remaining > 0, 'capture-deadline')
                    if getattr(connection, 'sock', None) is not None:
                        connection.sock.settimeout(min(PER_REQUEST_SECONDS, remaining))
                    chunk = response.read(min(65536, MAX_BODY + 1 - len(raw)))
                    if not chunk:
                        break
                    raw.extend(chunk)
                    self.total_bytes += len(chunk)
                    need(len(raw) <= MAX_BODY and self.total_bytes <= MAX_TOTAL_BODY, 'response-body-bound')
                body = parse(raw)
                need(type(body) is dict, 'invalid-response-body')
                result['body'] = body
        except (Refused, OSError, ValueError, http.client.HTTPException):
            # Never retain raw exception text, response headers or native error messages.
            result['body'] = None
        finally:
            result['observedAt'] = now_stamp()
            if connection is not None:
                connection.close()
        return result


def capture_native(transport, include_platform=False):
    value = {'schemaVersion': 1, 'kind': 'QualificationCapturedInputs', 'claimedOrigin': 'native',
             'sql': {'instance': None, 'recovery': None, 'backupPages': [], 'backupDetails': []}, 'platform': None}
    sql = value['sql']
    sql['instance'] = transport.get('instance')
    # Stop further SQL reads if the exact current instance identity cannot be bound.
    body = sql['instance']['body'] or {}
    identity = body.get('project') == 'ben-gcloud' and body.get('name') == SQL_NAME and body.get('connectionName') == SQL_CONNECTION
    try:
        identity = identity and stamp_ns(body.get('createTime')) == stamp_ns(SQL_CREATED)
    except Refused:
        identity = False
    if identity and sql['instance']['httpStatus'] == 200:
        sql['recovery'] = transport.get('recovery')
        token = None
        ids = []
        for _ in range(MAX_PAGES):
            page = transport.get('backup-list', page_token=token)
            sql['backupPages'].append(dict(page, pageToken=token))
            page_body = page['body'] or {}
            items = page_body.get('items', [])
            if page['httpStatus'] != 200 or type(items) is not list:
                break
            for item in items[:50]:
                backup_id = item.get('id') if type(item) is dict else None
                if native_int64(backup_id) and backup_id not in ids:
                    ids.append(backup_id)
            next_token = page_body.get('nextPageToken')
            if not next_token or type(next_token) is not str or TOKEN.fullmatch(next_token) is None or len(ids) > MAX_BACKUPS:
                break
            token = next_token
        for backup_id in ids[:MAX_BACKUPS]:
            detail = transport.get('backup-detail', backup_id=backup_id)
            sql['backupDetails'].append(dict(detail, id=backup_id))
            if detail['httpStatus'] is None:
                break
    if include_platform:
        value['platform'] = {role: transport.get(role) for role in ('api', 'worker', 'gke')}
    return value


class Arguments(argparse.ArgumentParser):
    def error(self, message):
        self.exit(2, 'Qualification collector refused: invalid arguments; supplied values withheld.\n')


def main(argv=None):
    parser = Arguments(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument('--input', type=Path, help='Offline captured JSON; no credentials or network.')
    mode.add_argument('--capture-native', action='store_true', help='Explicit fixed SQL metadata GETs; requires existing authorized access.')
    parser.add_argument('--input-sha256')
    parser.add_argument('--include-platform', action='store_true', help='Separately opt into exact Run API/worker/GKE GETs in native mode.')
    parser.add_argument('--out', type=Path, required=True)
    args = parser.parse_args(argv)
    descriptor = None
    try:
        need(not args.include_platform or args.capture_native, 'platform-native-opt-in-required')
        need(args.input is not None or args.input_sha256 is None, 'input-hash-without-input')
        if args.capture_native:
            need('SSLKEYLOGFILE' not in os.environ, 'tls-keylogging-environment-refused')
            descriptor = new_output(args.out)  # Fail unsafe/existing output before credentials.
            deadline = time.monotonic() + MAX_SECONDS
            token = access_token(deadline)
            capture = capture_native(NativeTransport(token, deadline), args.include_platform)
            sha = fingerprint(capture)
            source = 'native'
        else:
            capture, sha = read_regular(args.input, args.input_sha256)
            validate_capture(capture)
            descriptor = new_output(args.out)
            source = 'imported'
        output = normalize(capture, sha, source)
        with os.fdopen(descriptor, 'wb') as stream:
            descriptor = None
            stream.write(canonical(output) + b'\n')
            stream.flush()
            os.fsync(stream.fileno())
        print('Qualification metadata normalized; qualification and execution remain gated.')
        return 0
    except (Refused, OSError, ValueError, RecursionError, subprocess.SubprocessError):
        print('Qualification collector refused or unavailable; raw inputs, credentials and errors withheld.', file=sys.stderr)
        return 2
    finally:
        if descriptor is not None:
            os.close(descriptor)


if __name__ == '__main__':
    raise SystemExit(main())
