#!/usr/bin/env python3
"""Prepare an offline Ogmios qualification review; never connect, execute or qualify."""
from datetime import datetime, timezone
import argparse
import copy
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys
import time

NS = 1_000_000_000
MAX_INPUT = 256 * 1024
MAX_OUTPUT = 512 * 1024
MAX_ATTEMPTS = 16
MAX_SECONDS = 900
MAX_CLEANUP_SECONDS = 120
BASELINE_IDENTITY = 'aggro-render-v1'
PHASES = ('identity', 'crash-recovery', 'frozen-holder', 'partitioned-holder', 'accounting-retirement')
MIN_ATTEMPTS = dict(zip(PHASES, (1, 2, 3, 3, 3)))
KINDS = ('connection-attempt', 'logical-expiry', 'local-eof', 'replacement-ready',
         'provider-admission', 'provider-revocation', 'accounting-retirement', 'cleanup')
SHA = re.compile(r'[0-9a-f]{64}')
STAMP = re.compile(r'([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?Z')


class Refused(ValueError):
    pass


def need(condition):
    if not condition:
        raise Refused('invalid-provider-preparation')


def keys(value, names):
    need(type(value) is dict and set(value) == set(names))


def integer(value, low, high):
    need(type(value) is int and low <= value <= high)


def optional(value, check):
    if value is not None:
        check(value)


def boolean(value):
    need(type(value) is bool)


def digest(value):
    need(type(value) is str and SHA.fullmatch(value) is not None)


def reference(value, prefix):
    need(type(value) is str and re.fullmatch(prefix + r'-[0-9a-f]{32}', value) is not None)


def stamp_ns(value):
    need(type(value) is str and STAMP.fullmatch(value) is not None)
    match = STAMP.fullmatch(value)
    try:
        base = datetime.strptime(match[1], '%Y-%m-%dT%H:%M:%S').replace(tzinfo=timezone.utc)
    except ValueError:
        raise Refused('invalid-provider-preparation') from None
    delta = base - datetime(1970, 1, 1, tzinfo=timezone.utc)
    return (delta.days * 86400 + delta.seconds) * NS + int((match[2] or '').ljust(9, '0'))


def now_stamp():
    seconds, fraction = divmod(time.time_ns(), NS)
    return datetime.fromtimestamp(seconds, timezone.utc).strftime('%Y-%m-%dT%H:%M:%S') + f'.{fraction:09d}Z'


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False).encode()


def fingerprint(value):
    return hashlib.sha256(canonical(value)).hexdigest()


def parse(raw):
    def pairs(items):
        result = {}
        for key, value in items:
            need(key not in result)
            result[key] = value
        return result

    def unsupported(_):
        raise Refused('invalid-provider-preparation')
    try:
        need(type(raw) is bytes)
        return json.loads(raw.decode('utf-8'), object_pairs_hook=pairs, parse_float=unsupported, parse_constant=unsupported)
    except (ValueError, UnicodeError, RecursionError):
        raise Refused('invalid-provider-preparation') from None


def safe_parent(path):
    path = Path(path)
    need(path.is_absolute() and '..' not in path.parts and len(str(path)) <= 4096 and path.name)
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


def read_regular(path, expected):
    digest(expected)
    parent, name = safe_parent(path)
    try:
        descriptor = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
    finally:
        os.close(parent)
    with os.fdopen(descriptor, 'rb') as stream:
        before = os.fstat(stream.fileno())
        need(stat.S_ISREG(before.st_mode) and 0 < before.st_size <= MAX_INPUT)
        raw = stream.read(MAX_INPUT + 1)
        after = os.fstat(stream.fileno())
        need(len(raw) == before.st_size <= MAX_INPUT and
             (before.st_size, before.st_mtime_ns, before.st_ctime_ns) ==
             (after.st_size, after.st_mtime_ns, after.st_ctime_ns))
    actual = hashlib.sha256(raw).hexdigest()
    need(actual == expected)
    return parse(raw), actual


def write_new(path, value):
    raw = canonical(value) + b'\n'
    need(len(raw) <= MAX_OUTPUT)
    parent, name = safe_parent(path)
    try:
        descriptor = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=parent)
        with os.fdopen(descriptor, 'wb') as stream:
            os.fchmod(stream.fileno(), 0o600)
            stream.write(raw)
            stream.flush()
            os.fsync(stream.fileno())
        os.fsync(parent)
    finally:
        os.close(parent)


def build(value, input_sha, now=None):
    """Assess supplied comparisons only. No input, hash or native claim is authenticated."""
    digest(input_sha)
    now = now or now_stamp()
    current = stamp_ns(now)
    keys(value, ('schemaVersion', 'kind', 'plan', 'receipts'))
    need(type(value['schemaVersion']) is int and value['schemaVersion'] == 2 and
         value['kind'] == 'ProviderQualificationPreparation')
    plan = value['plan']
    keys(plan, ('preparedAt', 'reviewExpiresAt', 'target', 'release', 'inventory',
                'contract', 'bounds', 'phases', 'cleanup', 'authorization'))
    prepared, expires = stamp_ns(plan['preparedAt']), stamp_ns(plan['reviewExpiresAt'])
    need(prepared <= current < expires <= prepared + 86400 * NS)
    plan_sha = fingerprint(plan)
    preparation, blockers, acceptance = set(), set(), set()

    def missing(obj, fields, prefix, destination=preparation):
        for field in fields:
            if obj[field] is None:
                destination.add(prefix + '.' + field + '-unknown')

    def fresh(at, prefix, destination=preparation):
        if at is None:
            destination.add(prefix + '.observation-missing')
        else:
            age = current - stamp_ns(at)
            if age < 0:
                destination.add(prefix + '.observation-future')
            elif age > 86400 * NS:
                destination.add(prefix + '.observation-stale')

    target = plan['target']
    keys(target, ('provider', 'network', 'networkMagic', 'accountRef', 'portRef', 'admissionScopeRef'))
    need(target['provider'] == 'ogmios' and target['network'] == 'cardano-mainnet')
    integer(target['networkMagic'], 764824073, 764824073)
    for field, prefix in [('accountRef', 'account'), ('portRef', 'port')]:
        reference(target[field], prefix)
    optional(target['admissionScopeRef'], lambda x: reference(x, 'scope'))
    missing(target, ('admissionScopeRef',), 'target')
    release = plan['release']
    keys(release, ('sourceCommit', 'runtimeInputSHA256', 'baselineIdentity', 'baselineSHA256'))
    optional(release['sourceCommit'], lambda x: need(type(x) is str and re.fullmatch(r'[0-9a-f]{40}', x)))
    optional(release['baselineIdentity'], lambda x: need(type(x) is str and x == BASELINE_IDENTITY))
    for field in ('runtimeInputSHA256', 'baselineSHA256'):
        optional(release[field], digest)
    missing(release, tuple(release), 'release')

    inventory = plan['inventory']
    keys(inventory, ('complete', 'observedAt', 'evidenceSHA256', 'consumers'))
    optional(inventory['complete'], boolean)
    optional(inventory['evidenceSHA256'], digest)
    need(type(inventory['consumers']) is list and len(inventory['consumers']) <= 16)
    fresh(inventory['observedAt'], 'inventory')
    missing(inventory, ('evidenceSHA256',), 'inventory')
    if inventory['complete'] is not True:
        preparation.add('inventory.account-port-consumers-incomplete')
    refs, qualification = set(), 0
    for consumer in inventory['consumers']:
        keys(consumer, ('ref', 'role', 'state', 'accountRef', 'portRef', 'admissionScopeRef', 'observedAt', 'evidenceSHA256'))
        reference(consumer['ref'], 'consumer')
        need(consumer['ref'] not in refs)
        refs.add(consumer['ref'])
        need(consumer['role'] in ('source', 'qualification', 'target', 'other') and
             consumer['state'] in ('active', 'stopped', 'planned', 'unknown') and
             consumer['accountRef'] == target['accountRef'] and consumer['portRef'] == target['portRef'])
        qualification += consumer['role'] == 'qualification'
        optional(consumer['admissionScopeRef'], lambda x: reference(x, 'scope'))
        optional(consumer['evidenceSHA256'], digest)
        fresh(consumer['observedAt'], 'consumer')
        missing(consumer, ('admissionScopeRef', 'evidenceSHA256'), 'consumer')
        if consumer['state'] == 'unknown':
            preparation.add('consumer.state-unknown')
        if consumer['admissionScopeRef'] is not None and consumer['admissionScopeRef'] != target['admissionScopeRef']:
            preparation.add('inventory.independent-admission-stores')
    need(qualification <= 1)
    if qualification != 1:
        preparation.add('inventory.qualification-consumer-missing')
    if not any(c['role'] == 'source' for c in inventory['consumers']):
        preparation.add('inventory.source-consumer-unaccounted')

    contract = plan['contract']
    keys(contract, ('evidenceSHA256', 'observedAt', 'validThrough', 'freeEligible',
                    'maximumAccountSessions', 'admissionEnforced', 'revocationAvailable', 'accountingRetirementBoundSeconds'))
    optional(contract['evidenceSHA256'], digest)
    for field in ('freeEligible', 'admissionEnforced', 'revocationAvailable'):
        optional(contract[field], boolean)
    optional(contract['maximumAccountSessions'], lambda x: integer(x, 1, 1))
    optional(contract['accountingRetirementBoundSeconds'], lambda x: integer(x, 0, 86400))
    fresh(contract['observedAt'], 'contract')
    missing(contract, ('evidenceSHA256', 'maximumAccountSessions', 'freeEligible', 'validThrough', 'accountingRetirementBoundSeconds'), 'contract')
    if contract['validThrough'] is not None:
        end = stamp_ns(contract['validThrough'])
        need(contract['observedAt'] is None or end >= stamp_ns(contract['observedAt']))
        if end < expires:
            preparation.add('contract.validity-does-not-cover-review')
    if contract['freeEligible'] is not True:
        blockers.add('contract.current-free-entitlement-unverified')
    if contract['admissionEnforced'] is not True and contract['revocationAvailable'] is not True:
        blockers.add('contract.provider-enforcement-or-revocation-unestablished')

    bounds = plan['bounds']
    keys(bounds, ('maximumAttempts', 'maximumConcurrentDials', 'maximumTrialSeconds', 'cleanupSeconds', 'sessionHoldMilliseconds',
                  'reconnectGraceMilliseconds', 'throttleCooldownSeconds'))
    for field, low, high in [('maximumAttempts', 1, MAX_ATTEMPTS), ('maximumConcurrentDials', 1, 1), ('maximumTrialSeconds', 1, MAX_SECONDS),
                             ('cleanupSeconds', 1, MAX_CLEANUP_SECONDS), ('sessionHoldMilliseconds', 100, 8000),
                             ('reconnectGraceMilliseconds', 2000, 5000), ('throttleCooldownSeconds', 30, 300)]:
        optional(bounds[field], lambda x, lo=low, hi=high: integer(x, lo, hi))
    missing(bounds, tuple(bounds), 'bounds')
    need(type(plan['phases']) is list and [p.get('name') if type(p) is dict else None for p in plan['phases']] == list(PHASES))
    phases, minimum_seconds = {}, {}
    for phase in plan['phases']:
        keys(phase, ('name', 'maximumAttempts', 'maximumSeconds'))
        name = phase['name']
        optional(phase['maximumAttempts'], lambda x: integer(x, MIN_ATTEMPTS[name], MAX_ATTEMPTS))
        optional(phase['maximumSeconds'], lambda x: integer(x, 1, MAX_SECONDS))
        missing(phase, ('maximumAttempts', 'maximumSeconds'), 'phase.' + name)
        phases[name] = phase
        lease_seconds = ((bounds['sessionHoldMilliseconds'] or 100) + (bounds['reconnectGraceMilliseconds'] or 2000) + 999) // 1000
        minimum_seconds[name] = {'identity': 1, 'crash-recovery': lease_seconds,
                                 'frozen-holder': lease_seconds + (bounds['throttleCooldownSeconds'] or 30),
                                 'partitioned-holder': lease_seconds + (bounds['throttleCooldownSeconds'] or 30),
                                 'accounting-retirement': bounds['throttleCooldownSeconds'] or 30}[name]
        if phase['maximumSeconds'] is not None:
            need(phase['maximumSeconds'] >= minimum_seconds[name])
    attempt_floor = sum(p['maximumAttempts'] if p['maximumAttempts'] is not None else MIN_ATTEMPTS[p['name']] for p in phases.values())
    time_floor = sum(p['maximumSeconds'] if p['maximumSeconds'] is not None else minimum_seconds[p['name']] for p in phases.values()) + (bounds['cleanupSeconds'] or 1)
    need(attempt_floor <= (bounds['maximumAttempts'] or MAX_ATTEMPTS) and time_floor <= (bounds['maximumTrialSeconds'] or MAX_SECONDS))
    cleanup = plan['cleanup']
    keys(cleanup, ('ownerRef', 'scope'))
    optional(cleanup['ownerRef'], lambda x: reference(x, 'operator'))
    need(cleanup['scope'] == 'owned-local-processes-and-sockets-only')
    missing(cleanup, ('ownerRef',), 'cleanup')

    authorization = plan['authorization']
    keys(authorization, ('approvalRef', 'evidenceSHA256', 'approvedAt', 'expiresAt'))
    optional(authorization['approvalRef'], lambda x: reference(x, 'approval'))
    optional(authorization['evidenceSHA256'], digest)
    for field in ('approvedAt', 'expiresAt'):
        optional(authorization[field], stamp_ns)
    missing(authorization, tuple(authorization), 'authorization', blockers)
    if authorization['approvedAt'] is not None and authorization['expiresAt'] is not None:
        need(stamp_ns(authorization['approvedAt']) <= stamp_ns(authorization['expiresAt']))
        if stamp_ns(authorization['approvedAt']) > current or stamp_ns(authorization['expiresAt']) < expires:
            blockers.add('authorization.reported-period-invalid-for-review')
    blockers.update(('external-operator-approval-verification-required', 'native-account-consumer-contract-verification-required',
                     'native-physical-and-accounting-assessment-required'))
    blockers.update(preparation)

    imported = value['receipts']
    keys(imported, ('complete', 'observations'))
    optional(imported['complete'], boolean)
    need(type(imported['observations']) is list and len(imported['observations']) <= 64)
    observations, seen, events, connections, attempts, holders, cleaned, clocks = [], set(), set(), {}, set(), set(), set(), {}
    counts = {kind: 0 for kind in KINDS}
    meaningful = {name: set() for name in PHASES}
    phase_intervals = {name: {} for name in PHASES}
    cleanup_ns = 0
    for row in imported['observations']:
        keys(row, ('ref', 'planSHA256', 'accountRef', 'portRef', 'admissionScopeRef', 'runtimeInputSHA256',
                   'baselineIdentity', 'baselineSHA256', 'phase', 'attempt', 'kind', 'holderRef', 'clockRef', 'startedAt',
                   'finishedAt', 'observedAt', 'evidenceSHA256', 'claimedOrigin', 'data'))
        reference(row['ref'], 'receipt')
        need(row['ref'] not in seen and row['planSHA256'] == plan_sha and row['phase'] in PHASES and row['kind'] in KINDS)
        seen.add(row['ref'])
        need(row['accountRef'] == target['accountRef'] and row['portRef'] == target['portRef'] and
             row['admissionScopeRef'] == target['admissionScopeRef'])
        for field in ('runtimeInputSHA256', 'baselineSHA256'):
            optional(row[field], digest)
            need(row[field] == release[field])
        optional(row['baselineIdentity'], lambda x: need(type(x) is str and x == BASELINE_IDENTITY))
        need(row['baselineIdentity'] == release['baselineIdentity'])
        reference(row['holderRef'], 'holder')
        reference(row['clockRef'], 'clock')
        digest(row['evidenceSHA256'])
        need(row['claimedOrigin'] in ('imported', 'native'))
        name, kind = row['phase'], row['kind']
        integer(row['attempt'], 1, phases[name]['maximumAttempts'] or MAX_ATTEMPTS)
        event = (name, row['attempt'], kind)
        need(event not in events)
        events.add(event)
        start, end, observed = (stamp_ns(row[k]) for k in ('startedAt', 'finishedAt', 'observedAt'))
        need(start <= end <= observed)
        fresh(row['observedAt'], 'receipt', acceptance)
        if start < prepared:
            acceptance.add('receipt.predates-preparation')
        if end > expires:
            acceptance.add('receipt.outside-review-period')
        key = (name, row['attempt'])
        attempts.add(key)
        clock_rows = clocks.setdefault(row['clockRef'], [])
        clock_rows.append((start, end))
        if kind != 'cleanup':
            phase_intervals[name].setdefault(row['clockRef'], []).append((start, end))
        data = row['data']
        reported = False
        if kind == 'connection-attempt':
            keys(data, ('result',))
            need(data['result'] in ('accepted', 'capacity-rejected', 'rate-limited', 'auth-denied', 'unavailable') and key not in connections)
            connections[key] = row
            holders.add((name, row['holderRef']))
            reported = True
            if data['result'] in ('auth-denied', 'unavailable'):
                acceptance.add('receipt.connection-failure-reported')
        elif kind == 'replacement-ready':
            keys(data, ('sameSocketProof', 'networkMagic', 'currentSQLFence'))
            for field in ('sameSocketProof', 'currentSQLFence'):
                optional(data[field], boolean)
            optional(data['networkMagic'], lambda x: integer(x, 764824073, 764824073))
            reported = data['sameSocketProof'] is True and data['currentSQLFence'] is True and data['networkMagic'] == 764824073
        elif kind == 'provider-admission':
            keys(data, ('enforcedAccountLimit', 'capacityRejectionReported'))
            optional(data['enforcedAccountLimit'], lambda x: integer(x, 1, 1))
            optional(data['capacityRejectionReported'], boolean)
            reported = data['enforcedAccountLimit'] == 1 and data['capacityRejectionReported'] is True
        elif kind == 'cleanup':
            keys(data, ('processStopped', 'localSocketClosed'))
            for field in data:
                optional(data[field], boolean)
            reported = data['processStopped'] is True and data['localSocketClosed'] is True
            cleanup_ns += end - start
        else:
            field = {'logical-expiry': 'expired', 'local-eof': 'eofObserved',
                     'provider-revocation': 'acknowledged', 'accounting-retirement': 'retired'}[kind]
            keys(data, (field,))
            optional(data[field], boolean)
            reported = data[field] is True
        if reported:
            meaningful[name].add(kind)
        else:
            acceptance.add('receipt.' + name + '.' + kind + '-unestablished')
        counts[kind] += 1
        observations.append(copy.deepcopy(row))

    need(len(attempts) <= (bounds['maximumAttempts'] or MAX_ATTEMPTS) and cleanup_ns <= (bounds['cleanupSeconds'] or MAX_CLEANUP_SECONDS) * NS)
    for name, by_clock in phase_intervals.items():
        for intervals in by_clock.values():
            span = max(x[1] for x in intervals) - min(x[0] for x in intervals)
            need(span <= (phases[name]['maximumSeconds'] or MAX_SECONDS) * NS)
        if len(by_clock) > 1:
            acceptance.add('receipt.' + name + '.cross-clock-duration-unknown')
    spans = [max(x[1] for x in intervals) - min(x[0] for x in intervals) for intervals in clocks.values()]
    lower_elapsed = max(spans) if spans else None
    need(lower_elapsed is None or lower_elapsed <= (bounds['maximumTrialSeconds'] or MAX_SECONDS) * NS)
    if len(clocks) != 1:
        acceptance.add('receipt.aggregate-duration-unknown')
    for row in observations:
        key = (row['phase'], row['attempt'])
        if key not in connections:
            acceptance.add('receipt.connection-attempt-missing')
        else:
            connection = connections[key]
            need(connection['holderRef'] == row['holderRef'])
            if row['kind'] != 'connection-attempt':
                if row['clockRef'] == connection['clockRef']:
                    need(stamp_ns(row['startedAt']) >= stamp_ns(connection['finishedAt']))
                else:
                    acceptance.add('receipt.linked-observation-order-cross-clock-unknown')
            if row['kind'] == 'provider-admission' and row['data']['capacityRejectionReported'] is True:
                need(connection['data']['result'] == 'capacity-rejected')
            if row['kind'] == 'replacement-ready' and row['data']['currentSQLFence'] is True:
                need(connection['data']['result'] == 'accepted')
            if row['kind'] == 'cleanup' and all(v is True for v in row['data'].values()):
                owned = [r for r in observations if r['phase'] == row['phase'] and
                         r['holderRef'] == row['holderRef'] and r['kind'] != 'cleanup']
                comparable = [r for r in owned if r['clockRef'] == row['clockRef']]
                need(not comparable or stamp_ns(row['startedAt']) >= max(stamp_ns(r['finishedAt']) for r in comparable))
                if len(comparable) == len(owned):
                    cleaned.add((row['phase'], row['holderRef']))
                else:
                    acceptance.add('receipt.cleanup-order-cross-clock-unknown')
    ordered = sorted(connections.values(), key=lambda r: (PHASES.index(r['phase']), r['attempt']))
    for clock in clocks:
        comparable = [r for r in ordered if r['clockRef'] == clock]
        need(all(stamp_ns(left['finishedAt']) <= stamp_ns(right['startedAt']) for left, right in zip(comparable, comparable[1:])))
        phase_windows = [(min(stamp_ns(r['startedAt']) for r in observations if r['clockRef'] == clock and r['phase'] == name),
                          max(stamp_ns(r['finishedAt']) for r in observations if r['clockRef'] == clock and r['phase'] == name))
                         for name in PHASES if any(r['clockRef'] == clock and r['phase'] == name for r in observations)]
        need(all(left[1] <= right[0] for left, right in zip(phase_windows, phase_windows[1:])))
    for left, right in zip(ordered, ordered[1:]):
        if left['clockRef'] != right['clockRef']:
            acceptance.add('receipt.connection-order-cross-clock-unknown')
    for index, left in enumerate(ordered):
        if left['data']['result'] in ('capacity-rejected', 'rate-limited'):
            # A phase change or an intervening independent clock cannot reset a
            # shared account/port cooldown. Keep every still-comparable constraint.
            for right in ordered[index + 1:]:
                if left['clockRef'] == right['clockRef']:
                    need(stamp_ns(right['startedAt']) - stamp_ns(left['finishedAt']) >= (bounds['throttleCooldownSeconds'] or 30) * NS)
                else:
                    acceptance.add('receipt.cooldown-cross-clock-unknown')
    if holders - cleaned:
        acceptance.add('receipt.owned-local-cleanup-incomplete')
    if cleaned - holders:
        acceptance.add('receipt.cleanup-without-owned-attempt')
    if imported['complete'] is not True:
        acceptance.add('receipt.inventory-incomplete')
    for name in PHASES:
        actual = {attempt for phase, attempt in connections if phase == name}
        if actual and actual != set(range(1, max(actual) + 1)):
            acceptance.add('receipt.attempt-sequence-incomplete')
        required = {'connection-attempt', 'replacement-ready', 'cleanup'}
        if name != 'identity':
            required.add('logical-expiry' if name != 'accounting-retirement' else 'local-eof')
        if name == 'crash-recovery':
            required.add('local-eof')
        if name == 'accounting-retirement':
            required.add('accounting-retirement')
        for kind in required - meaningful[name]:
            acceptance.add('receipt.' + name + '.' + kind + '-missing')
        if name in ('frozen-holder', 'partitioned-holder', 'accounting-retirement') and not meaningful[name] & {'provider-admission', 'provider-revocation'}:
            acceptance.add('receipt.' + name + '.provider-boundary-missing')
        if len(actual) < MIN_ATTEMPTS[name]:
            acceptance.add('receipt.' + name + '.attempts-insufficient')
    acceptance.add('imported-observations-require-independent-native-review')
    return {
        'schemaVersion': 2, 'kind': 'ProviderQualificationReview', 'generatedAt': now,
        'inputSHA256': input_sha, 'planSHA256': plan_sha, 'plan': copy.deepcopy(plan),
        'source': 'imported', 'authenticityVerified': False,
        'readyForReview': not preparation, 'preparationGaps': sorted(preparation),
        'preExecutionBlockers': sorted(blockers),
        'receiptAssessment': {'inventoryClaimedComplete': imported['complete'], 'observations': observations,
                              'countsByKind': counts, 'knownConnectionAttempts': len(connections),
                              'referencedAttemptLowerBound': len(attempts),
                              'knownElapsedLowerBoundNanoseconds': str(lower_elapsed) if lower_elapsed is not None else None,
                              'observedTrialNanoseconds': str(lower_elapsed) if len(clocks) == 1 else None,
                              'ownedLocalCleanupReported': holders <= cleaned if holders else None,
                              'acceptanceGaps': sorted(acceptance)},
        'proposedPreparationLimits': {'maximumAttempts': MAX_ATTEMPTS, 'maximumConcurrentDials': 1, 'maximumTrialSeconds': MAX_SECONDS,
                                      'maximumCleanupSeconds': MAX_CLEANUP_SECONDS},
        'executionAuthorized': False, 'operatorApprovalVerified': False,
        'physicalClosureProved': False, 'accountingRetirementProved': False,
        'nativeQualificationPassed': False, 'profileQualified': False, 'cutoverAuthorized': False,
        'sourceMutationAuthorized': False,
    }


class Arguments(argparse.ArgumentParser):
    def error(self, message):
        self.exit(2, 'Provider qualification preparation refused: invalid arguments; supplied values withheld.\n')


def main(argv=None):
    parser = Arguments(description=__doc__)
    parser.add_argument('--input', required=True, type=Path)
    parser.add_argument('--input-sha256', required=True)
    parser.add_argument('--out', required=True, type=Path)
    args = parser.parse_args(argv)
    try:
        value, sha = read_regular(args.input, args.input_sha256)
        result = build(value, sha)
        write_new(args.out, result)
        print('Provider qualification review prepared; execution and native qualification remain gated.')
        return 0
    except (Refused, OSError, ValueError, RecursionError):
        print('Provider qualification preparation refused; raw inputs and errors withheld.', file=sys.stderr)
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
