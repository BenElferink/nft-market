#!/usr/bin/env python3
"""NFT-273 exact private read runner. Default: offline validation; execution is explicit."""
import argparse
from array import array
import base64
from concurrent.futures import FIRST_COMPLETED, ThreadPoolExecutor, wait
from datetime import datetime, timedelta, timezone
from decimal import Decimal
import fcntl
import hashlib
import http.client
import json
import math
import os
from pathlib import Path
import re
import signal
import socket
import ssl
import stat
import threading
import time
from urllib.parse import parse_qsl, urlsplit
import uuid

API = 'projects/ben-gcloud/locations/us-central1/services/aggro-run-api'
API_UID = '7413b6b9-6a9f-47f3-bc23-0fac5da75849'
API_URI = 'https://aggro-run-api-5xpkb3ia5q-uc.a.run.app'
SQL = 'projects/ben-gcloud/instances/aggro-run-sql'
SQL_CONNECTION = 'ben-gcloud:us-central1:aggro-run-sql'
SQL_CREATED = '2026-10-24T16:24:16.039Z'
REGISTRY = 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/'
GSA = 'aggro-run-probe@ben-gcloud.iam.gserviceaccount.com'
VIPS = {'199.36.153.' + str(n) for n in range(8, 12)}
KINDS = ('warmup', 'popular', 'unique', 'private-authorization', 'private-cookie', 'wallet')
CHARACTERIZATION_PURPOSE = 'sustained-low-rate-characterization'
CHARACTERIZATION_PHASES = (
    ('warmup', 1, 15, 1, 'shared-feed'),
    ('popular', 700, 715, 1, 'shared-feed'),
    ('unique', 32, 47, 32, 'unique-feeds'),
    ('private-authorization', 25, 40, 1, 'shared-feed'),
    ('private-cookie', 25, 40, 1, 'shared-feed'),
    ('wallet', 25, 40, 1, 'wallet'),
)
COUNTERS = ('hits', 'misses', 'coalesced', 'bypasses', 'rejected')
APPROVALS = ('execution', 'funding', 'cleanup', 'sourceData', 'catalog', 'headroom', 'rolesNetwork', 'iamCacheTransport', 'selectors')
MAX_INPUT = 8 * 1024 * 1024
MAX_BODY = 262144
MAX_HEADERS = 8192
MAX_TOKEN = 16384


class Refused(ValueError):
    """Only fixed categories may enter receipts/errors."""


def need(ok, category):
    if not ok:
        raise Refused(category)


def keys(value, fields):
    need(type(value) is dict and set(value) == set(fields), 'unsupported-fields')


def match(value, pattern):
    need(type(value) is str and re.fullmatch(pattern, value) is not None, 'invalid-format')


def digest(value):
    match(value, r'[a-f0-9]{64}')


def integer(value, low, high):
    need(type(value) is int and low <= value <= high, 'invalid-integer')


def identifier(value):
    match(value, r'[a-z][a-z0-9-]{0,62}')


def native_uid(value):
    need(type(value) is str and str(uuid.UUID(value)) == value, 'invalid-native-uid')


def stamp(value):
    match(value, r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z')
    return datetime.fromisoformat(value.replace('Z', '+00:00'))


def utc(value):
    return value.isoformat(timespec='microseconds').replace('+00:00', 'Z')


def elapsed_microseconds(start, end):
    return (end - start) // timedelta(microseconds=1)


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
    return json.loads(raw, object_pairs_hook=pairs, parse_float=number, parse_constant=number)


def read_regular(path, expected, limit=MAX_INPUT):
    digest(expected)
    before = Path(path).lstat()
    need(stat.S_ISREG(before.st_mode) and 0 < before.st_size <= limit, 'unsafe-input-file')
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), 'rb') as stream:
        opened = os.fstat(stream.fileno())
        need((before.st_dev, before.st_ino) == (opened.st_dev, opened.st_ino), 'input-replaced')
        raw = stream.read(limit + 1); after = os.fstat(stream.fileno())
        need(len(raw) == opened.st_size <= limit and (opened.st_size, opened.st_mtime_ns, opened.st_ctime_ns) == (after.st_size, after.st_mtime_ns, after.st_ctime_ns), 'input-changed')
    need(hashlib.sha256(raw).hexdigest() == expected, 'input-hash-mismatch')
    return parse(raw)


def save(directory, name, value):
    # All authoritative attempts/results are exclusive; no overwrite/retry journal.
    descriptor = os.open(directory / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(descriptor, 'wb') as stream:
        stream.write(canonical(value) + b'\n'); stream.flush(); os.fsync(stream.fileno())
    descriptor = os.open(directory, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def rate(value):
    match(value, r'(?:0|[1-9][0-9]{0,3})(?:\.[0-9]{1,6})?')
    result = Decimal(value)
    need(0 < result <= 1000, 'invalid-rate')
    return result


def checked_path(path):
    need(type(path) is str and len(path.encode()) <= 4096 and re.fullmatch(r'[A-Za-z0-9/?=&%_.~:+,-]+', path), 'unsafe-selector-path')
    need(not re.search(r'%(?![a-fA-F0-9]{2})', path), 'malformed-query-escape')
    parts = urlsplit(path)
    need(not parts.scheme and not parts.netloc and not parts.fragment, 'unsafe-selector-origin')
    need(parts.path in ('/listings/page', '/wallet/cardano/listings'), 'route-not-allowed')
    query = parse_qsl(parts.query, keep_blank_values=True, strict_parsing=True)
    need(len(query) == len({key for key, _ in query}) and len(query) <= 8, 'duplicate-query-key')
    values = dict(query)
    if parts.path == '/listings/page':
        need({'limit', 'asOf'} <= set(values) <= {'limit', 'asOf', 'chain', 'venue', 'q', 'from', 'to', 'cursor'}, 'unsupported-feed-selector')
        for field in ('limit', 'asOf', 'from', 'to'):
            if field in values:
                match(values[field], r'(?:0|[1-9][0-9]{0,15})')
                need(int(values[field]) <= (100 if field == 'limit' else 9007199254740991), 'feed-selector-bound')
        need(int(values['limit']) >= 1 and values.get('chain', 'cardano') == 'cardano', 'feed-selector-bound')
        if 'venue' in values: match(values['venue'], r'[a-z][a-z0-9-]{0,31}')
        if 'q' in values: need(0 < len(values['q']) <= 128 and all(32 <= ord(c) < 127 for c in values['q']), 'unsafe-search-selector')
        if 'cursor' in values: match(values['cursor'], r'[A-Za-z0-9_-]{1,2048}')
        need(0 <= int(values.get('from', '0')) <= int(values.get('to', values['asOf'])) <= int(values['asOf']), 'invalid-feed-time-range')
        values = {'chain': 'cardano', 'venue': '', 'q': '', 'from': '0', 'to': values['asOf'], **values}
        values['q'] = ' '.join(values['q'].split()).lower()
        if values['venue'] == 'jpg-v3': values['venue'] = 'jpg-v2'
    else:
        need(set(values) == {'address'}, 'unsupported-wallet-selector')
        match(values['address'], r'addr1[a-z0-9]{20,195}')
    # Canonical semantic key rejects nonce fields, query-order/escape aliases as "unique" work.
    return parts.path, tuple(sorted(values.items()))


def expected_row(row):
    fields = {'id', 'chain', 'venue', 'seller', 'priceLovelace', 'asset', 'utxo', 'collectionPolicyId'}
    need(type(row) is dict and fields <= set(row) <= fields | {'priceScope', 'recoveryOnly'}, 'unsupported-expected-row-fields')
    if 'priceScope' in row: need(row['priceScope'] == 'asset', 'order-price-not-supported')
    if 'recoveryOnly' in row: need(row['recoveryOnly'] is False, 'recovery-row-not-supported')
    match(row['id'], r'[A-Za-z0-9_.:#-]{1,512}')
    need(row['chain'] in (None, 'cardano'), 'unsupported-chain')
    match(row['venue'], r'[a-z][a-z0-9-]{0,31}')
    match(row['seller'], r'[A-Za-z0-9_]{1,400}')
    match(row['priceLovelace'], r'[1-9][0-9]{0,77}')
    keys(row['asset'], ('unit', 'policyId', 'assetName', 'quantity'))
    match(row['asset']['policyId'], r'[a-f0-9]{56}')
    match(row['asset']['assetName'], r'(?:[a-f0-9]{2}){0,32}')
    need(row['asset']['unit'] == row['asset']['policyId'] + row['asset']['assetName'], 'asset-identity-mismatch')
    match(row['asset']['quantity'], r'[1-9][0-9]{0,77}')
    need(row['collectionPolicyId'] == row['asset']['policyId'], 'collection-identity-mismatch')
    keys(row['utxo'], ('txHash', 'index')); digest(row['utxo']['txHash']); integer(row['utxo']['index'], 0, 65535)


def validate(packet, now, proposal, executing=False):
    fields = {'schemaVersion', 'runId', 'driverSHA256', 'proposalSHA256', 'releaseRevision', 'api', 'sql', 'route', 'approvals', 'window', 'limits', 'selectors', 'phases'}
    need(type(packet) is dict and fields <= set(packet) <= fields | {'characterization'}, 'unsupported-fields')
    need(type(packet['schemaVersion']) is int and packet['schemaVersion'] == 1, 'unsupported-version')
    native_uid(packet['runId']); digest(packet['driverSHA256']); digest(packet['proposalSHA256'])
    need(packet['driverSHA256'] == hashlib.sha256(Path(__file__).read_bytes()).hexdigest(), 'driver-hash-mismatch')
    match(packet['releaseRevision'], r'[a-f0-9]{40}')
    api = packet['api']
    keys(api, ('resource', 'uid', 'createTime', 'revision', 'revisionUID', 'uri', 'image', 'minInstances', 'maxInstances', 'concurrency', 'poolSize', 'observedAt', 'evidenceSHA256'))
    need(api['resource'] == API and api['uid'] == API_UID, 'wrong-api-identity')
    stamp(api['createTime']); native_uid(api['revisionUID'])
    match(api['revision'], re.escape(API) + r'/revisions/aggro-run-api-[a-z0-9-]{1,80}')
    need(api['uri'] == API_URI, 'wrong-native-api-uri')
    need(type(api['minInstances']) is int and api['minInstances'] == 0 and type(api['poolSize']) is int and api['poolSize'] == 2, 'wrong-api-pool-or-minimum')
    integer(api['maxInstances'], 1, 8); integer(api['concurrency'], 1, 20)
    match(api['image'], re.escape(REGISTRY + 'public-api@sha256:') + r'[a-f0-9]{64}')
    sql = packet['sql']
    keys(sql, ('resource', 'connectionName', 'createTime', 'databaseOID', 'maxConnections', 'observedAt', 'evidenceSHA256'))
    need(sql['resource'] == SQL and sql['connectionName'] == SQL_CONNECTION and sql['createTime'] == SQL_CREATED, 'wrong-sql-identity')
    integer(sql['databaseOID'], 1, 4294967295)
    need(type(sql['maxConnections']) is int and sql['maxConnections'] == 150, 'wrong-sql-limit')
    route = packet['route']
    keys(route, ('vip', 'namespaceUID', 'jobUID', 'podUID', 'serviceAccountUID', 'serviceAccountEmail', 'observedAt', 'evidenceSHA256'))
    need(route['vip'] in VIPS and route['serviceAccountEmail'] == GSA, 'wrong-private-route')
    for field in ('namespaceUID', 'jobUID', 'podUID', 'serviceAccountUID'): native_uid(route[field])
    for observation in (api, sql, route):
        digest(observation['evidenceSHA256'])
        age = now - stamp(observation['observedAt'])
        need(timedelta(0) <= age <= timedelta(minutes=15), 'native-receipt-stale-or-future')
    keys(packet['approvals'], (*APPROVALS, 'maximumExperimentUsd'))
    for field in APPROVALS: digest(packet['approvals'][field])
    match(packet['approvals']['maximumExperimentUsd'], r'(?:0|[1-9][0-9]{0,3})(?:\.[0-9]{1,6})?')
    need(0 < Decimal(packet['approvals']['maximumExperimentUsd']) <= 450, 'funding-ceiling-out-of-bounds')
    keys(packet['window'], ('startsAt', 'expiresAt'))
    start, end = (stamp(packet['window'][key]) for key in ('startsAt', 'expiresAt'))
    need(timedelta(0) < end - start <= timedelta(hours=4), 'invalid-absolute-lifetime')
    if executing: need(start <= now < end, 'outside-approved-window')
    limits = packet['limits']
    keys(limits, ('maxRequests', 'concurrency', 'requestsPerSecond', 'perRequestSeconds', 'maxResponseBytes', 'trafficSeconds', 'cleanupReserveSeconds'))
    for field, low, high in [('maxRequests', 1, 1000000), ('concurrency', 1, 160), ('perRequestSeconds', 1, 15), ('maxResponseBytes', 1, MAX_BODY), ('trafficSeconds', 1, 3600), ('cleanupReserveSeconds', 9, 3600)]:
        integer(limits[field], low, high)
    rps = rate(limits['requestsPerSecond'])
    need(limits['trafficSeconds'] + limits['cleanupReserveSeconds'] <= (end - start).total_seconds(), 'lifetime-cannot-cover-cleanup')
    selectors = packet['selectors']
    need(type(selectors) is list and 1 <= len(selectors) <= 10000, 'invalid-selector-count')
    selected, semantic = {}, {}
    for selector in selectors:
        keys(selector, ('id', 'path', 'evidenceSHA256', 'expected'))
        identifier(selector['id']); digest(selector['evidenceSHA256'])
        need(selector['id'] not in selected, 'duplicate-selector-id')
        route_path, semantic_key = checked_path(selector['path'])
        expect = selector['expected']
        keys(expect, ('rows', 'asOf', 'hasMore', 'nextCursor'))
        need(type(expect['rows']) is list and 1 <= len(expect['rows']) <= (100 if route_path == '/listings/page' else 500), 'nonempty-expected-rows-required')
        for row in expect['rows']:
            expected_row(row)
            if route_path == '/listings/page': need(row['chain'] == 'cardano', 'feed-chain-required')
        need(len({row['id'] for row in expect['rows']}) == len(expect['rows']), 'duplicate-expected-row')
        if route_path == '/listings/page':
            integer(expect['asOf'], 0, 9007199254740991)
            need(str(expect['asOf']) == dict(semantic_key)['asOf'] and type(expect['hasMore']) is bool, 'page-envelope-mismatch')
            need(expect['nextCursor'] is None or type(expect['nextCursor']) is str and re.fullmatch(r'[A-Za-z0-9_-]{1,2048}', expect['nextCursor']), 'invalid-expected-cursor')
            need(expect['hasMore'] == (expect['nextCursor'] is not None), 'page-envelope-mismatch')
            need(len(expect['rows']) <= int(dict(semantic_key)['limit']), 'expected-page-too-large')
        else:
            need(all(expect[field] is None for field in ('asOf', 'hasMore', 'nextCursor')), 'wallet-envelope-mismatch')
        selected[selector['id']] = selector; semantic[selector['id']] = (route_path, semantic_key)
    phases = packet['phases']
    need(type(phases) is list and len(phases) == len(KINDS), 'all-distinct-phases-required')
    need([phase.get('kind') for phase in phases if type(phase) is dict] == list(KINDS), 'phase-order-required')
    total, seconds, used = 0, 0, set()
    for phase_index, phase in enumerate(phases):
        keys(phase, ('kind', 'requests', 'maxSeconds', 'selectors'))
        integer(phase['requests'], 1, 1000000); integer(phase['maxSeconds'], 1, 3600)
        ids = phase['selectors']
        need(type(ids) is list and ids and len(ids) == len(set(ids)) and all(key in selected for key in ids), 'invalid-phase-selectors')
        need(phase['requests'] >= len(ids), 'unused-phase-selectors')
        if phase['kind'] == 'unique':
            need(phase['requests'] == len(ids) and len({semantic[key] for key in ids}) == len(ids), 'unique-phase-repeats-semantic-key')
        for key in ids:
            need((semantic[key][0] == '/wallet/cardano/listings') == (phase['kind'] == 'wallet'), 'wrong-phase-route')
        if phase['kind'] == 'popular':
            need(set(ids) <= set(phases[0]['selectors']), 'popular-keys-not-warmed')
        # Global pacing survives each phase's drain; unused earlier time is not
        # transferred. Only the first phase can assume an immediate dispatch.
        intervals = phase['requests'] - (1 if phase_index == 0 else 0)
        need(Decimal(intervals) / rps + limits['perRequestSeconds'] <= phase['maxSeconds'], 'phase-budget-impossible')
        total += phase['requests']; seconds += phase['maxSeconds']; used.update(ids)
    warm_keys = {semantic[key] for phase in phases if phase['kind'] in ('warmup', 'popular') for key in phase['selectors']}
    unique_keys = {semantic[key] for phase in phases if phase['kind'] == 'unique' for key in phase['selectors']}
    need(not warm_keys & unique_keys, 'unique-phase-overlaps-warm-keys')
    need(total <= limits['maxRequests'] and seconds <= limits['trafficSeconds'] and used == set(selected), 'aggregate-budget-or-selector-mismatch')
    validate_parent(packet, proposal)
    return selected


def characterization_definition(value, require_policy):
    if value is None:
        return None
    keys(value, ('purpose', 'cachePolicySha256', 'marketTtlSeconds', 'perRequestSeconds', 'phases'))
    need(value['purpose'] == CHARACTERIZATION_PURPOSE, 'unsupported-characterization-purpose')
    if value['cachePolicySha256'] is not None:
        digest(value['cachePolicySha256'])
    else:
        need(not require_policy, 'characterization-policy-unknown')
    integer(value['marketTtlSeconds'], 5, 5); integer(value['perRequestSeconds'], 15, 15)
    need(type(value['phases']) is list and len(value['phases']) == len(CHARACTERIZATION_PHASES), 'characterization-phase-mismatch')
    for supplied, (kind, requests, seconds, distinct, group) in zip(value['phases'], CHARACTERIZATION_PHASES):
        keys(supplied, ('kind', 'requests', 'maxSeconds', 'distinctKeys', 'keyGroup'))
        expected = {'kind': kind, 'requests': requests, 'maxSeconds': seconds, 'distinctKeys': distinct, 'keyGroup': group}
        need(canonical(supplied) == canonical(expected), 'characterization-phase-mismatch')
    return value


def validate_characterization_packet(packet):
    selected = characterization_definition(packet.get('characterization'), require_policy=True)
    if selected is None:
        return None
    limits = packet['limits']
    need(rate(limits['requestsPerSecond']) == 1 and type(limits['concurrency']) is int and limits['concurrency'] == 1 and
         type(limits['perRequestSeconds']) is int and limits['perRequestSeconds'] == 15, 'characterization-envelope-mismatch')
    need(type(packet['phases']) is list and len(packet['phases']) == len(CHARACTERIZATION_PHASES), 'characterization-phase-mismatch')
    semantic = {selector['id']: checked_path(selector['path']) for selector in packet['selectors']}
    # One selector per semantic key prevents aliases from adding hidden key skew.
    need(len(semantic) == len(set(semantic.values())) == 34, 'characterization-key-count-mismatch')
    groups = {}
    for phase, (kind, requests, seconds, distinct, group) in zip(packet['phases'], CHARACTERIZATION_PHASES):
        keys(phase, ('kind', 'requests', 'maxSeconds', 'selectors'))
        need(canonical({key: phase[key] for key in ('kind', 'requests', 'maxSeconds')}) ==
             canonical({'kind': kind, 'requests': requests, 'maxSeconds': seconds}), 'characterization-phase-mismatch')
        ids = phase['selectors']
        need(type(ids) is list and len(ids) == distinct and len(set(ids)) == distinct and all(key in semantic for key in ids), 'characterization-key-count-mismatch')
        group_keys = {semantic[key] for key in ids}
        need(all((path == '/wallet/cardano/listings') == (group == 'wallet') for path, _ in group_keys), 'characterization-key-group-mismatch')
        if group in groups:
            need(groups[group] == group_keys, 'characterization-key-reuse-mismatch')
        else:
            need(not any(group_keys & known for known in groups.values()), 'characterization-key-group-overlap')
            groups[group] = group_keys
    return selected


def validate_parent(packet, proposal):
    need(type(proposal) is dict and proposal.get('schemaVersion') == 1 and proposal.get('kind') == 'AggroLaunchQualificationProposal' and proposal.get('execution') == 'not-authorized' and proposal.get('profileQualified') is False, 'invalid-parent-proposal')
    source = proposal['input']; limits = packet['limits']; workload = source['workload']
    need(source['release']['revision'] == packet['releaseRevision'] and source['release']['apiImage'] == packet['api']['image'], 'proposal-release-mismatch')
    need(source['sql']['resource'] == SQL and source['sql']['connectionName'] == SQL_CONNECTION and source['sql']['createTime'] == SQL_CREATED and source['apiObserved']['serviceUID'] == API_UID, 'proposal-target-mismatch')
    maximum, concurrency = source['proposal']['apiMaxInstances'], source['proposal']['apiConcurrency']
    integer(maximum, 1, 8); integer(concurrency, 1, 20)
    need(packet['api']['maxInstances'] == maximum and packet['api']['concurrency'] == concurrency and limits['concurrency'] <= maximum * concurrency, 'proposal-api-envelope-mismatch')
    for actual, key in [('maxRequests', 'maxRequests'), ('concurrency', 'maxConcurrency'), ('trafficSeconds', 'trafficSeconds')]:
        integer(workload[key], 1, 1000000); need(limits[actual] <= workload[key], 'execution-exceeds-proposal-workload')
    need(rate(limits['requestsPerSecond']) <= rate(workload['requestsPerSecond']), 'execution-exceeds-proposal-rate')
    need(workload['selectorEvidenceSha256'] == packet['approvals']['selectors'], 'proposal-selector-evidence-mismatch')
    integer(workload['totalSeconds'], 1, 14400)
    need((stamp(packet['window']['expiresAt']) - stamp(packet['window']['startsAt'])).total_seconds() <= workload['totalSeconds'] and stamp(packet['window']['expiresAt']) <= stamp(source['funding']['expiresAt']), 'execution-exceeds-proposal-lifetime')
    need(Decimal(packet['approvals']['maximumExperimentUsd']) <= Decimal(source['funding']['maximumExperimentUsd']) <= 450, 'execution-exceeds-proposal-funding')
    distinct = len({checked_path(selector['path']) for selector in packet['selectors']})
    integer(workload['distinctKeys'], 1, 10000); need(distinct <= workload['distinctKeys'], 'execution-exceeds-proposal-key-count')
    selected = validate_characterization_packet(packet)
    parent_selection = characterization_definition(workload.get('characterization'), require_policy=False)
    need(canonical(selected) == canonical(parent_selection), 'proposal-characterization-mismatch')
    if selected is not None:
        need(rate(workload['requestsPerSecond']) == 1 and type(workload['maxConcurrency']) is int and workload['maxConcurrency'] == 1, 'proposal-characterization-envelope-mismatch')


def validate_body(raw, selector):
    body = parse(raw)
    expect = selector['expected']
    if selector['path'].startswith('/listings/page?'):
        keys(body, ('items', 'asOf', 'hasMore', 'nextCursor'))
        need(type(body['asOf']) is int and body['asOf'] == expect['asOf'] and type(body['hasMore']) is bool and body['hasMore'] == expect['hasMore'] and body['nextCursor'] == expect['nextCursor'], 'response-page-envelope')
        rows = body['items']
    else:
        rows = body
    need(type(rows) is list and len(rows) == len(expect['rows']), 'response-row-count')
    for actual, expected in zip(rows, expect['rows']):
        need(type(actual) is dict and not {'nativePrice', 'priceAssets', 'marketOrder', 'projectionId', 'auction', 'cnftClose'} & set(actual), 'complex-economic-row-not-supported')
        need({field for field in ('priceScope', 'recoveryOnly') if field in actual} == {field for field in ('priceScope', 'recoveryOnly') if field in expected}, 'response-economic-marker-drift')
        for field, value in expected.items():
            if field == 'chain' and value is None:
                need('chain' not in actual, 'response-chain-drift')
            elif field in ('asset', 'utxo'):
                need(type(actual.get(field)) is dict and set(actual[field]) == set(value) and all(type(actual[field].get(key)) is type(item) and actual[field].get(key) == item for key, item in value.items()), 'response-asset-or-source-drift')
            else:
                need(type(actual.get(field)) is type(value) and actual.get(field) == value, 'response-identity-or-economic-drift')


class Clock:
    def now(self): return datetime.now(timezone.utc)
    def mono(self): return time.monotonic()


def reject_tls_keylogging():
    # The default TLS factory may open a key-log file as soon as it sees this
    # setting. Refuse presence, including an empty value, before calling it.
    need('SSLKEYLOGFILE' not in os.environ, 'tls-keylogging-forbidden')


def verify_tls_context(context):
    reject_tls_keylogging()
    # Some SSL runtimes do not implement key logging. If supported, only its
    # disabled state is acceptable; no silent clearing of a configured log.
    need(getattr(context, 'keylog_filename', None) is None, 'tls-keylogging-forbidden')
    need(context.check_hostname is True and context.verify_mode == ssl.CERT_REQUIRED, 'tls-peer-verification-required')


def token_from_fd(fd, uri, now):
    reject_tls_keylogging()
    integer(fd, 3, 1048575)
    info = os.fstat(fd)
    need(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid() and info.st_mode & 0o077 == 0 and 0 < info.st_size <= MAX_TOKEN, 'unsafe-credential-fd')
    need(fcntl.fcntl(fd, fcntl.F_GETFL) & os.O_ACCMODE == os.O_RDONLY, 'credential-fd-must-be-readonly')
    raw = os.pread(fd, MAX_TOKEN + 1, 0); after = os.fstat(fd)
    need(len(raw) == info.st_size and (info.st_size, info.st_mtime_ns, info.st_ctime_ns) == (after.st_size, after.st_mtime_ns, after.st_ctime_ns), 'credential-changed')
    need(re.fullmatch(rb'[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+', raw) is not None, 'invalid-token-format')
    header, payload, _ = raw.split(b'.')
    decode = lambda value: parse(base64.urlsafe_b64decode(value + b'=' * (-len(value) % 4)))
    header, claims = decode(header), decode(payload)
    need(type(header) is dict and header.get('alg') in ('RS256', 'ES256') and type(claims) is dict, 'invalid-token-claims')
    need(claims.get('aud') == uri and claims.get('email') == GSA and claims.get('email_verified') is True and claims.get('iss') in ('https://accounts.google.com', 'accounts.google.com'), 'token-audience-or-principal-mismatch')
    integer(claims.get('exp'), 1, 9999999999); integer(claims.get('iat'), 1, 9999999999)
    need(claims['iat'] <= now.timestamp() < claims['exp'], 'token-expired-or-future')
    if 'nbf' in claims:
        integer(claims['nbf'], 1, 9999999999); need(claims['nbf'] <= now.timestamp(), 'token-not-yet-valid')
    # No signature verification or identity assertion here; only the target verifies IAM.
    return raw.decode('ascii'), claims['exp']


class HeaderReader:
    def __init__(self, stream): self.stream, self.used = stream, 0
    def readline(self, limit=-1):
        line = self.stream.readline(min(MAX_HEADERS + 1 - self.used, limit) if limit >= 0 else MAX_HEADERS + 1 - self.used)
        self.used += len(line); need(self.used <= MAX_HEADERS, 'response-headers-too-large')
        return line
    def close(self): self.stream.close()


class BoundedResponse(http.client.HTTPResponse):
    def begin(self):
        original = self.fp; self.fp = HeaderReader(original)
        try:
            super().begin()
        finally:
            if self.fp is not None: self.fp = original


class PinnedConnection(http.client.HTTPSConnection):
    response_class = BoundedResponse
    def __init__(self, hostname, vip, timeout, active):
        reject_tls_keylogging()
        context = ssl.create_default_context(); verify_tls_context(context)
        context.minimum_version = ssl.TLSVersion.TLSv1_2
        super().__init__(hostname, 443, timeout=timeout, context=context)
        self.vip, self.active = vip, active
    def connect(self):
        verify_tls_context(self._context)
        raw = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.sock = raw; self.active(raw)
        raw.settimeout(self.timeout); raw.connect((self.vip, 443))
        wrapped = self._context.wrap_socket(raw, server_hostname=self.host, do_handshake_on_connect=False)
        self.sock = wrapped; self.active(wrapped)
        wrapped.do_handshake()


class AttemptError(Refused):
    def __init__(self, category, status, size):
        super().__init__(category); self.status, self.size = status, size


class PrivateTransport:
    """One direct TLS connection per attempt. No DNS, proxy, redirect or retry path."""
    def __init__(self, runner): self.runner = runner
    def get(self, path, kind, until):
        runner = self.runner; connection = None; sockets = []; status = 0; body = bytearray()
        def active(sock):
            sockets.append(sock); runner.register(sock, until)
        try:
            reject_tls_keylogging()
            connection = PinnedConnection(urlsplit(runner.packet['api']['uri']).hostname, runner.packet['route']['vip'], runner.remaining(until), active)
            headers = {'Accept': 'application/json', 'Accept-Encoding': 'identity', 'X-Serverless-Authorization': 'Bearer ' + runner.token}
            if kind == 'private-authorization': headers['Authorization'] = 'Bearer nft273-cache-bypass-only'
            if kind == 'private-cookie': headers['Cookie'] = 'nft273_cache_bypass=1'
            connection.request('GET', path, body=None, headers=headers)
            runner.remaining(until)
            response = connection.getresponse()
            status = response.status
            # Never read or retain error bodies, redirect destinations, cookies or arbitrary headers.
            if status != 200: return status, {}, b''
            cache = response.getheader('Cache-Control', '')
            need(len(cache) <= 1024 and response.getheader('Content-Encoding', 'identity') == 'identity', 'unsupported-response-encoding')
            need(response.getheader('Content-Type', '').split(';')[0].strip().lower() == 'application/json', 'response-not-json')
            maximum = runner.packet['limits']['maxResponseBytes']
            while True:
                remaining = runner.remaining(until)
                if connection.sock is not None: connection.sock.settimeout(remaining)
                chunk = response.read1(min(8192, maximum + 1 - len(body)))
                if not chunk: break
                body.extend(chunk); need(len(body) <= maximum, 'response-body-too-large')
            runner.remaining(until)
            return status, {'cache-control': cache}, bytes(body)
        except Exception as error:
            category = str(error) if isinstance(error, Refused) else 'transport-timeout' if isinstance(error, (TimeoutError, socket.timeout)) else 'transport-or-response-error'
            raise AttemptError(category, status, len(body)) from None
        finally:
            if connection is not None: connection.close()
            for sock in sockets: runner.unregister(sock)


class Runner:
    def __init__(self, packet, packet_sha, selected, token, expiry, directory, clock=None, transport_factory=PrivateTransport):
        self.packet, self.packet_sha, self.selected = packet, packet_sha, selected
        self.clock = clock or Clock(); self.token, self.expiry, self.directory = token, expiry, directory
        self.stopped = threading.Event(); self.lock = threading.Lock(); self.pace_lock = threading.Lock(); self.sockets = {}; self.failure = None; self.interrupted = False
        self.start_mono = self.clock.mono(); now = self.clock.now()
        self.token_until = self.start_mono + max(0, expiry - now.timestamp())
        self.until = self.start_mono + min(packet['limits']['trafficSeconds'], (stamp(packet['window']['expiresAt']) - now).total_seconds() - packet['limits']['cleanupReserveSeconds'])
        self.transport = transport_factory(self); self.attempted = 0; self.next_dispatch = self.start_mono; self.next_http_dispatch = self.start_mono

    def request_interruption(self):
        # Python signal handlers may interrupt the main thread inside any lock.
        # A plain assignment is also safe for repeated signals during shutdown.
        self.interrupted = True

    def stop(self, category):
        with self.lock:
            if self.failure is None: self.failure = category
            self.stopped.set(); active = list(self.sockets)
        for sock in active:
            self.close_socket(sock)

    @staticmethod
    def close_socket(sock):
        try: sock.shutdown(socket.SHUT_RDWR)
        except OSError: pass
        try: sock.close()
        except OSError: pass

    def register(self, sock, until):
        with self.lock: self.sockets[sock] = until
        try: self.remaining(until)
        except Refused:
            self.close_socket(sock); raise

    def unregister(self, sock):
        with self.lock: self.sockets.pop(sock, None)

    def remaining(self, until=None):
        if self.interrupted: raise Refused('interrupted')
        if self.stopped.is_set(): raise Refused(self.failure or 'interrupted')
        now = self.clock.now()
        if now.timestamp() >= self.expiry or self.clock.mono() >= self.token_until: raise Refused('token-expired')
        seconds = min(self.until, self.token_until, until if until is not None else self.until) - self.clock.mono()
        seconds = min(seconds, (stamp(self.packet['window']['expiresAt']) - now).total_seconds() - self.packet['limits']['cleanupReserveSeconds'], self.expiry - now.timestamp())
        need(seconds > 0, 'deadline-expired')
        return seconds

    def watch(self, finished):
        while not finished.wait(0.01):
            try: self.remaining()
            except Refused as error:
                self.stop(str(error)); return
            with self.lock: active = list(self.sockets.items())
            for sock, until in active:
                if self.clock.mono() >= until: self.close_socket(sock)

    def one(self, selector_id, kind, phase_until):
        started = self.clock.mono(); status, size, category = 0, 0, None
        try:
            with self.lock:
                need(self.attempted < self.packet['limits']['maxRequests'], 'request-budget-exhausted')
                self.attempted += 1
            self.remaining(phase_until)
            with self.pace_lock:
                while self.clock.mono() < self.next_http_dispatch:
                    self.remaining(phase_until)
                    self.stopped.wait(min(0.01, self.next_http_dispatch - self.clock.mono()))
                self.remaining(phase_until)
                self.next_http_dispatch = self.clock.mono() + 1 / float(rate(self.packet['limits']['requestsPerSecond']))
            started = self.clock.mono()
            until = min(phase_until, started + self.packet['limits']['perRequestSeconds'])
            status, headers, body = self.transport.get(self.selected[selector_id]['path'], kind, until)
            integer(status, 100, 599)
            need(status == 200, 'http-status')
            need(type(body) is bytes and len(body) <= self.packet['limits']['maxResponseBytes'], 'response-body-too-large')
            size = len(body)
            if kind in ('private-authorization', 'private-cookie', 'wallet'):
                need(headers.get('cache-control') == 'no-store', 'private-cache-policy')
            validate_body(body, self.selected[selector_id])
            self.remaining(until)
        except AttemptError as error: status, size, category = error.status, error.size, str(error)
        except Refused as error: category = str(error)
        except (TimeoutError, socket.timeout): category = 'transport-timeout'
        except Exception: category = 'transport-or-response-error'
        if category: self.stop(category)
        return status, size, max(0, int((self.clock.mono() - started) * 1000000)), category

    def phase(self, phase):
        out = {'kind': phase['kind'], 'startedAt': utc(self.clock.now()), 'endedAt': None,
               'planned': phase['requests'], 'attempted': 0, 'valid': 0, 'statusCounts': {}, 'errors': {}, 'responseBytes': 0,
               'distinctSelectors': len(phase['selectors']), 'p50Microseconds': None, 'p95Microseconds': None,
               'cachedOnlyP95Microseconds': None, 'uncachedOnlyP95Microseconds': None, 'popularCacheHitMillionths': None}
        save(self.directory, phase['kind'] + '-start.json', {'runId': self.packet['runId'], 'packetSHA256': self.packet_sha, 'phase': phase['kind'], 'startedAt': out['startedAt']})
        values = array('Q'); start = self.clock.mono(); phase_until = min(self.until, start + phase['maxSeconds'])
        outstanding, index = set(), 0
        step = 1 / float(rate(self.packet['limits']['requestsPerSecond']))
        with ThreadPoolExecutor(max_workers=self.packet['limits']['concurrency']) as executor:
            while outstanding or index < phase['requests']:
                if not self.stopped.is_set():
                    try: self.remaining(phase_until)
                    except Refused as error: self.stop(str(error))
                now = self.clock.mono()
                if not self.stopped.is_set() and index < phase['requests'] and len(outstanding) < self.packet['limits']['concurrency'] and now >= self.next_dispatch:
                    selector_id = phase['selectors'][index % len(phase['selectors'])]
                    self.next_dispatch = now + step
                    outstanding.add(executor.submit(self.one, selector_id, phase['kind'], phase_until)); index += 1
                    continue
                if outstanding:
                    done, outstanding = wait(outstanding, timeout=0.01, return_when=FIRST_COMPLETED)
                    for future in done:
                        status, size, duration, category = future.result()
                        out['attempted'] += 1; out['responseBytes'] += size; values.append(duration)
                        key = str(status); out['statusCounts'][key] = out['statusCounts'].get(key, 0) + 1
                        if category: out['errors'][category] = out['errors'].get(category, 0) + 1
                        else: out['valid'] += 1
                elif self.stopped.is_set(): break
                else: self.stopped.wait(min(0.01, max(0, self.next_dispatch - self.clock.mono())))
                if self.stopped.is_set() and not outstanding: break
        if values:
            ordered = sorted(values)
            out['p50Microseconds'] = ordered[math.ceil(len(ordered) * .5) - 1]
            out['p95Microseconds'] = ordered[math.ceil(len(ordered) * .95) - 1]
        out['endedAt'] = utc(self.clock.now()); save(self.directory, phase['kind'] + '-end.json', out)
        return out

    def run(self):
        result = {'schemaVersion': 1, 'kind': 'PrivateLaunchReadTraffic', 'runId': self.packet['runId'], 'packetSHA256': self.packet_sha,
                  'driverSHA256': self.packet['driverSHA256'], 'targetFingerprint': fingerprint({'api': self.packet['api'], 'sql': self.packet['sql'], 'route': self.packet['route'], 'releaseRevision': self.packet['releaseRevision']}),
                  'startedAt': utc(self.clock.now()), 'completedAt': None, 'phases': [], 'attempted': 0,
                  'trafficComplete': False, 'failureCategory': None, 'cacheAttribution': 'unknown', 'qualificationPassed': False,
                  'nativeIdentityOrApprovalVerifiedByDriver': False, 'tokenSignatureVerifiedByDriver': False,
                  'providerCallsOrSQLMutation': False, 'controllerPublication': None, 'cutoverAuthorized': False}
        finished = threading.Event(); watcher = threading.Thread(target=self.watch, args=(finished,), daemon=True); watcher.start()
        try:
            for phase in self.packet['phases']:
                if self.stopped.is_set(): break
                result['phases'].append(self.phase(phase))
            result['trafficComplete'] = self.failure is None and not self.interrupted and len(result['phases']) == len(KINDS) and all(row['valid'] == row['planned'] and row['attempted'] == row['planned'] for row in result['phases'])
        except Exception:
            self.stop('local-execution-or-receipt-error')
        finally:
            finished.set(); self.stop(self.failure or ('interrupted' if self.interrupted else 'traffic-ended')); watcher.join(timeout=1)
            self.token = None
            result['attempted'] = self.attempted; result['completedAt'] = utc(self.clock.now())
            result['failureCategory'] = None if result['trafficComplete'] else self.failure
            save(self.directory, 'result.json', result)
        return result


def validate_result(packet, packet_sha, result):
    keys(result, ('schemaVersion', 'kind', 'runId', 'packetSHA256', 'driverSHA256', 'targetFingerprint', 'startedAt', 'completedAt', 'phases', 'attempted', 'trafficComplete', 'failureCategory', 'cacheAttribution', 'qualificationPassed', 'nativeIdentityOrApprovalVerifiedByDriver', 'tokenSignatureVerifiedByDriver', 'providerCallsOrSQLMutation', 'controllerPublication', 'cutoverAuthorized'))
    need(type(result['schemaVersion']) is int and result['schemaVersion'] == 1 and result['kind'] == 'PrivateLaunchReadTraffic', 'invalid-result-kind')
    need(result['runId'] == packet['runId'] and result['packetSHA256'] == packet_sha and result['driverSHA256'] == packet['driverSHA256'], 'invalid-result-binding')
    need(result['targetFingerprint'] == fingerprint({'api': packet['api'], 'sql': packet['sql'], 'route': packet['route'], 'releaseRevision': packet['releaseRevision']}), 'invalid-result-target')
    need(result['qualificationPassed'] is False and result['controllerPublication'] is None and result['cutoverAuthorized'] is False and result['cacheAttribution'] == 'unknown', 'invalid-result-authority')
    for field in ('nativeIdentityOrApprovalVerifiedByDriver', 'tokenSignatureVerifiedByDriver', 'providerCallsOrSQLMutation'):
        need(result[field] is False, 'invalid-result-provenance')
    start, end = stamp(result['startedAt']), stamp(result['completedAt'])
    need(stamp(packet['window']['startsAt']) <= start <= end <= stamp(packet['window']['expiresAt']), 'invalid-result-window')
    selected = validate_characterization_packet(packet)
    selected_rate = rate(packet['limits']['requestsPerSecond']) if selected is not None else None
    need(type(result['phases']) is list and 0 <= len(result['phases']) <= len(KINDS), 'invalid-result-phases')
    need([row.get('kind') for row in result['phases']] == list(KINDS[:len(result['phases'])]), 'invalid-result-order')
    total, previous = 0, start
    for phase, planned in zip(result['phases'], packet['phases']):
        keys(phase, ('kind', 'startedAt', 'endedAt', 'planned', 'attempted', 'valid', 'statusCounts', 'errors', 'responseBytes', 'distinctSelectors', 'p50Microseconds', 'p95Microseconds', 'cachedOnlyP95Microseconds', 'uncachedOnlyP95Microseconds', 'popularCacheHitMillionths'))
        need(phase['planned'] == planned['requests'] and type(phase['planned']) is int and phase['distinctSelectors'] == len(planned['selectors']), 'invalid-result-plan')
        integer(phase['attempted'], 0, planned['requests']); integer(phase['valid'], 0, phase['attempted']); integer(phase['responseBytes'], 0, phase['attempted'] * (packet['limits']['maxResponseBytes'] + 1))
        phase_start, phase_end = stamp(phase['startedAt']), stamp(phase['endedAt'])
        need(previous <= phase_start <= phase_end <= end, 'invalid-phase-window'); previous = phase_end
        if selected_rate is not None:
            need(Decimal(elapsed_microseconds(phase_start, phase_end)) * selected_rate >=
                 max(0, phase['attempted'] - 1) * 1000000, 'selected-phase-duration-impossible')
        need(type(phase['statusCounts']) is dict and type(phase['errors']) is dict, 'invalid-result-counts')
        for key, count in phase['statusCounts'].items():
            match(key, r'(?:0|[1-5][0-9]{2})'); integer(count, 0, phase['attempted'])
        for key, count in phase['errors'].items():
            match(key, r'[a-z-]{1,80}'); integer(count, 0, phase['attempted'])
        need(sum(phase['statusCounts'].values()) == phase['attempted'] and sum(phase['errors'].values()) + phase['valid'] == phase['attempted'], 'invalid-result-counts')
        need(phase['valid'] <= phase['statusCounts'].get('200', 0), 'invalid-result-success-count')
        for field in ('p50Microseconds', 'p95Microseconds'):
            if phase['attempted']:
                integer(phase[field], 0, 4 * 3600 * 1000000)
            else: need(phase[field] is None, 'invalid-empty-latency')
        need(all(phase[field] is None for field in ('cachedOnlyP95Microseconds', 'uncachedOnlyP95Microseconds', 'popularCacheHitMillionths')), 'unreviewed-result-cache-claim')
        total += phase['attempted']
    integer(result['attempted'], 0, packet['limits']['maxRequests']); need(result['attempted'] == total, 'invalid-total-attempts')
    if selected_rate is not None:
        minimum_intervals_micros = max(0, total - 1) * 1000000
        need(Decimal(elapsed_microseconds(start, end)) * selected_rate >= minimum_intervals_micros, 'selected-total-duration-impossible')
        if result['phases']:
            traffic_start, traffic_end = stamp(result['phases'][0]['startedAt']), stamp(result['phases'][-1]['endedAt'])
            need(Decimal(elapsed_microseconds(traffic_start, traffic_end)) * selected_rate >=
                 minimum_intervals_micros, 'selected-traffic-duration-impossible')
    complete = len(result['phases']) == len(KINDS) and all(row['valid'] == row['planned'] for row in result['phases'])
    need(type(result['trafficComplete']) is bool and result['trafficComplete'] == complete and ((result['failureCategory'] is None) == complete), 'invalid-traffic-completion')


def assess_cache(packet, packet_sha, result, evidence, result_sha):
    # Provenance/collection is reviewed outside this process, never inferred from hashes.
    keys(evidence, ('runSHA256', 'packetSHA256', 'reviewSHA256', 'phases'))
    digest(evidence['runSHA256']); digest(evidence['reviewSHA256'])
    need(evidence['runSHA256'] == result_sha, 'counter-result-hash-mismatch')
    validate_result(packet, packet_sha, result)
    need(evidence['packetSHA256'] == packet_sha and result.get('packetSHA256') == packet_sha and result.get('runId') == packet['runId'] and result.get('driverSHA256') == packet['driverSHA256'], 'cache-run-binding-mismatch')
    need(type(evidence['phases']) is list and len(evidence['phases']) <= len(KINDS), 'invalid-counter-phases')
    selected = validate_characterization_packet(packet)
    supplied = {}; gaps = []; assessed = []
    if selected is None:
        gaps.append('workload definition unknown; legacy traffic cannot establish sustained acceptance')
    for row in evidence['phases']:
        keys(row, ('kind', 'startedAt', 'endedAt', 'allInstancesCovered', 'noOtherTraffic', 'boundaryReviewSHA256', 'instances'))
        need(row['kind'] in KINDS and row['kind'] not in supplied, 'duplicate-or-invalid-counter-phase'); supplied[row['kind']] = row
    actual = result['phases']; previous_samples = {}
    for phase in actual:
        kind = phase['kind']; output = {
            'kind': kind, 'attempted': phase['attempted'], 'valid': phase['valid'],
            'allAttemptP95Microseconds': phase['p95Microseconds'], 'reviewedCounterDeltas': None,
            'popularHitNumerator': None, 'popularAttemptedDenominator': None, 'popularValidRequests': None,
            'cacheHitMillionths': None, 'cachedOnlyP95Microseconds': None, 'uncachedOnlyP95Microseconds': None,
            'status': 'unknown'}
        observation = supplied.get(kind)
        try:
            need(observation is not None and phase['attempted'] == phase['planned'] == phase['valid'] and phase['attempted'] > 0, 'phase-incomplete-or-counters-unknown')
            need(observation['startedAt'] == phase['startedAt'] and observation['endedAt'] == phase['endedAt'] and observation['allInstancesCovered'] is True and observation['noOtherTraffic'] is True, 'counter-window-or-traffic-unknown')
            digest(observation['boundaryReviewSHA256'])
            instances = observation['instances']; need(type(instances) is list and 1 <= len(instances) <= 256, 'counter-instances-unknown')
            total = {key: 0 for key in COUNTERS}; seen = set(); next_samples = {}
            for instance in instances:
                keys(instance, ('revision', 'revisionUID', 'instanceID', 'before', 'after'))
                need(instance['revision'] == packet['api']['revision'] and instance['revisionUID'] == packet['api']['revisionUID'], 'counter-revision-mismatch')
                match(instance['instanceID'], r'[A-Za-z0-9_-]{1,256}'); need(instance['instanceID'] not in seen, 'duplicate-counter-instance'); seen.add(instance['instanceID'])
                for side in ('before', 'after'):
                    sample = instance[side]; keys(sample, ('observedAt', 'resetID', *COUNTERS)); digest(sample['resetID'])
                    for counter in COUNTERS: integer(sample[counter], 0, 2**63 - 1)
                before, after = instance['before'], instance['after']
                need(before['resetID'] == after['resetID'] and stamp(before['observedAt']) <= stamp(phase['startedAt']) <= stamp(phase['endedAt']) <= stamp(after['observedAt']), 'counter-reset-or-window-mismatch')
                prior = previous_samples.get(instance['instanceID'])
                if prior is not None:
                    need(prior['resetID'] == before['resetID'] and stamp(prior['observedAt']) <= stamp(before['observedAt']) and all(prior[key] <= before[key] for key in COUNTERS), 'counter-window-reused-or-reset')
                for counter in COUNTERS:
                    delta = after[counter] - before[counter]; need(delta >= 0, 'counter-decreased'); total[counter] += delta
                next_samples[instance['instanceID']] = after
            need(sum(total.values()) == phase['attempted'], 'counter-denominator-mismatch')
            # A rejected cache read returns429; it cannot belong to an all-valid200 phase.
            need(total['rejected'] == 0, 'counter-status-contradiction')
            if kind in ('private-authorization', 'private-cookie', 'wallet'):
                need(total['bypasses'] == phase['attempted'], 'private-bypass-not-established')
            output['reviewedCounterDeltas'] = total
            if kind == 'popular':
                output['popularHitNumerator'] = total['hits']
                output['popularAttemptedDenominator'] = phase['attempted']
                output['popularValidRequests'] = phase['valid']
                output['cacheHitMillionths'] = total['hits'] * 1000000 // phase['attempted']
            if total['hits'] == phase['attempted']: output['cachedOnlyP95Microseconds'] = phase['p95Microseconds']
            if total['misses'] + total['bypasses'] == phase['attempted']: output['uncachedOnlyP95Microseconds'] = phase['p95Microseconds']
            output['status'] = 'reviewed-counter-bound'; previous_samples.update(next_samples)
        except (Refused, ValueError, TypeError, KeyError):
            gaps.append(kind + ': cache attribution unknown or inconsistent')
        assessed.append(output)
    need({row.get('kind') for row in actual} <= set(KINDS), 'invalid-result-phases')
    if {row['kind'] for row in actual} != set(KINDS) or result.get('trafficComplete') is not True: gaps.append('traffic incomplete')
    if selected is not None:
        # Preserve raw overrun/interruption receipts; they cannot establish a
        # characterization within the selected traffic/phase/cleanup bounds.
        for phase, planned in zip(actual, packet['phases']):
            if elapsed_microseconds(stamp(phase['startedAt']), stamp(phase['endedAt'])) > planned['maxSeconds'] * 1000000:
                gaps.append(phase['kind'] + ': recorded duration exceeds selected phase budget')
        if actual:
            traffic_start, traffic_end = stamp(actual[0]['startedAt']), stamp(actual[-1]['endedAt'])
            if elapsed_microseconds(traffic_start, traffic_end) > packet['limits']['trafficSeconds'] * 1000000:
                gaps.append('recorded traffic exceeds selected aggregate time budget')
            if elapsed_microseconds(stamp(result['startedAt']), traffic_end) > packet['limits']['trafficSeconds'] * 1000000:
                gaps.append('recorded traffic from result start exceeds selected aggregate time budget')
            if traffic_end > stamp(packet['window']['expiresAt']) - timedelta(seconds=packet['limits']['cleanupReserveSeconds']):
                gaps.append('recorded traffic exceeds absolute cleanup boundary')
    characterization_gaps = list(gaps)
    characterization_complete = selected is not None and not characterization_gaps
    if selected is not None:
        gaps.append('selected low-rate characterization does not establish sustained popular acceptance')
    popular = next((row for row in assessed if row['kind'] == 'popular'), {})
    if popular.get('cacheHitMillionths') is None or popular['cacheHitMillionths'] < 950000: gaps.append('popular cache hit target unestablished or failed')
    if popular.get('cachedOnlyP95Microseconds') is None or popular['cachedOnlyP95Microseconds'] > 300000: gaps.append('cached-only p95 unestablished or failed')
    unique = next((row for row in assessed if row['kind'] == 'unique'), {})
    if unique.get('uncachedOnlyP95Microseconds') is None or unique['uncachedOnlyP95Microseconds'] > 1000000: gaps.append('uncached-only p95 unestablished or failed')
    return {'schemaVersion': 1, 'kind': 'PrivateLaunchReadCounterAssessment', 'packetSHA256': packet_sha, 'runSHA256': evidence['runSHA256'], 'reviewSHA256': evidence['reviewSHA256'],
            'workloadPurpose': None if selected is None else selected['purpose'],
            'characterizationComplete': characterization_complete, 'characterizationGaps': characterization_gaps,
            'phases': assessed, 'gaps': gaps, 'sustainedPopularAcceptanceEstablished': False,
            'httpCriteriaEstablishedBySuppliedReviewedEvidence': False,
            'nativeProvenanceVerifiedByDriver': False, 'qualificationPassed': False, 'controllerPublication': None, 'cutoverAuthorized': False}


class SafeParser(argparse.ArgumentParser):
    def error(self, message):
        raise Refused('invalid-cli-arguments')


def main(argv=None):
    parser = SafeParser(description=__doc__)
    parser.add_argument('--packet', type=Path, required=True); parser.add_argument('--packet-sha256', required=True)
    parser.add_argument('--proposal', type=Path, required=True, help='Exact raw parent proposal; its SHA256 is in the execution packet')
    parser.add_argument('--out', type=Path, required=True, help='New private output directory; never reused')
    modes = parser.add_mutually_exclusive_group(); modes.add_argument('--execute', action='store_true'); modes.add_argument('--assess-cache', type=Path)
    parser.add_argument('--token-fd', type=int); parser.add_argument('--result', type=Path); parser.add_argument('--result-sha256'); parser.add_argument('--counters-sha256')
    try:
        args = parser.parse_args(argv)
        if args.execute: reject_tls_keylogging()
        need(args.out.name not in ('', '.', '..') and not args.out.exists() and not args.out.is_symlink(), 'new-output-directory-required')
        packet = read_regular(args.packet, args.packet_sha256)
        historical_result = read_regular(args.result, args.result_sha256) if args.assess_cache and args.result and args.result_sha256 else None
        proposal = read_regular(args.proposal, packet['proposalSHA256'])
        selected = validate(packet, stamp(historical_result['startedAt']) if historical_result else Clock().now(), proposal, executing=args.execute)
        need(args.execute or args.token_fd is None, 'credential-only-in-execute-mode')
        need(bool(args.assess_cache) == bool(args.result) == bool(args.result_sha256) == bool(args.counters_sha256), 'cache-assessment-inputs-required')
        args.out.mkdir(mode=0o700)
        if args.assess_cache:
            result = historical_result
            evidence = read_regular(args.assess_cache, args.counters_sha256)
            need(evidence.get('runSHA256') == args.result_sha256, 'counter-result-hash-mismatch')
            assessment = assess_cache(packet, args.packet_sha256, result, evidence, args.result_sha256); save(args.out, 'assessment.json', assessment)
            return 0 if assessment['httpCriteriaEstablishedBySuppliedReviewedEvidence'] else 2
        if not args.execute:
            save(args.out, 'validation.json', {'kind': 'PrivateLaunchReadPacketValidation', 'packetSHA256': args.packet_sha256, 'schemaValid': True, 'execution': 'not-performed', 'nativeIdentityOrApprovalVerifiedByDriver': False, 'qualificationPassed': False})
            return 0
        integer(args.token_fd, 3, 1048575)
        save(args.out, 'attempt.json', {'runId': packet['runId'], 'packetSHA256': args.packet_sha256, 'driverSHA256': packet['driverSHA256'], 'dispatchPending': True, 'observedAt': utc(Clock().now())})
        try:
            token, expiry = token_from_fd(args.token_fd, packet['api']['uri'], Clock().now())
        finally:
            os.close(args.token_fd)
        runner = Runner(packet, args.packet_sha256, selected, token, expiry, args.out)
        old = {}
        try:
            for signum in (signal.SIGINT, signal.SIGTERM): old[signum] = signal.signal(signum, lambda *_: runner.request_interruption())
            result = runner.run()
        finally:
            token = None
            for signum, handler in old.items(): signal.signal(signum, handler)
        return 2 if result['trafficComplete'] else 1
    except Exception:
        print('Private launch reads refused or stopped; raw inputs, credentials and errors withheld. Reconcile the exclusive output before any new attempt.', file=__import__('sys').stderr)
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
