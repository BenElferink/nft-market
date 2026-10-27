#!/usr/bin/env python3
"""Reconcile supplied Cloud SQL backup metadata offline; never meter or mutate SQL."""
import argparse
import calendar
from datetime import datetime, timezone
from decimal import Decimal
from fractions import Fraction
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys

INSTANCE = 'projects/ben-gcloud/instances/aggro-run-sql'
CREATED = '2026-10-24T16:24:16.039Z'
REGION = 'us-central1'
MAX_INPUT_BYTES = 4 * 1024 * 1024
MAX_OUTPUT_BYTES = 8 * 1024 * 1024
NANOSECOND = 1_000_000_000
HOUR_NS = 3600 * NANOSECOND
GIB = 1024 ** 3
MAX_INT64 = 2 ** 63 - 1
SHA = re.compile(r'[0-9a-f]{64}')
ENUM = re.compile(r'[A-Z][A-Z0-9_]{0,63}')
LOCATION = re.compile(r'[a-z][a-z0-9-]{0,62}')
SQL_NAME = re.compile(r'projects/[a-z][a-z0-9-]{0,62}/instances/[a-z][a-z0-9-]{0,62}')
SUCCESS = 'SUCCESSFUL'
KNOWN_TYPES = {'AUTOMATED', 'ON_DEMAND', 'FINAL'}
SNAPSHOT_FIELDS = ('schemaVersion', 'kind', 'instance', 'createTime', 'observedAt',
                   'evidenceSha256', 'source', 'status', 'complete', 'identityMatched',
                   'policy', 'backups')
BACKUP_FIELDS = ('id', 'instance', 'status', 'type', 'maxChargeableBytes', 'location',
                 'startTime', 'endTime')


class ReconciliationError(ValueError):
    """Fixed-label diagnostics must never echo untrusted data or file contents."""


def need(condition, label):
    if not condition:
        raise ReconciliationError(label)


def keys(value, fields, label):
    need(type(value) is dict and set(value) == set(fields), label + ': unsupported or missing fields')


def integer(value, low, high, label):
    need(type(value) is int and low <= value <= high, label + ': bounded integer required')


def unsigned(value, label, high=MAX_INT64):
    need(type(value) is str and re.fullmatch(r'0|[1-9][0-9]{0,18}', value) is not None,
         label + ': bounded canonical decimal string required')
    number = int(value)
    need(number <= high, label + ': integer exceeds bound')
    return number


def stamp(value):
    """UTC RFC3339 to epoch nanoseconds without datetime's fractional truncation."""
    need(type(value) is str, 'UTC nanosecond timestamp required')
    match = re.fullmatch(r'(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?Z', value)
    need(match is not None, 'UTC nanosecond timestamp required')
    try:
        base = datetime.strptime(match[1], '%Y-%m-%dT%H:%M:%S').replace(tzinfo=timezone.utc)
        need(base.year >= 2000, 'timestamp predates supported evidence period')
        seconds = calendar.timegm(base.utctimetuple())
    except (ValueError, OverflowError):
        raise ReconciliationError('invalid UTC timestamp') from None
    return seconds * NANOSECOND + int((match[2] or '').ljust(9, '0'))


def maybe_stamp(value):
    return None if value is None else stamp(value)


def digest(value, nullable=False):
    need((nullable and value is None) or (type(value) is str and SHA.fullmatch(value) is not None),
         'SHA-256 required')


def pairs(items):
    result = {}
    for key, value in items:
        need(key not in result, 'duplicate JSON field')
        result[key] = value
    return result


def _parent(path):
    """Open each directory without symlinks; callers close the returned fd."""
    need('..' not in Path(path).parts, 'parent traversal in file path unsupported')
    target = Path(os.path.abspath(os.fspath(path)))
    need(target.name not in ('', '.', '..'), 'file path required')
    fd = os.open('/', os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        for part in target.parts[1:-1]:
            following = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=fd)
            os.close(fd)
            fd = following
        return fd, target.name
    except BaseException:
        os.close(fd)
        raise


def read_json(path):
    fd = parent = None
    try:
        parent, name = _parent(path)
        fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
        info = os.fstat(fd)
        need(stat.S_ISREG(info.st_mode) and info.st_size <= MAX_INPUT_BYTES,
             'bounded regular JSON input required')
        with os.fdopen(fd, 'rb') as stream:
            fd = None
            raw = stream.read(MAX_INPUT_BYTES + 1)
        need(len(raw) <= MAX_INPUT_BYTES, 'JSON input exceeds size bound')
        value = json.loads(raw, object_pairs_hook=pairs,
                           parse_float=lambda _: (_ for _ in ()).throw(ReconciliationError('fractional JSON numbers unsupported')),
                           parse_constant=lambda _: (_ for _ in ()).throw(ReconciliationError('nonfinite JSON unsupported')))
        return value, hashlib.sha256(raw).hexdigest()
    except (OSError, UnicodeError, json.JSONDecodeError, RecursionError, ValueError) as error:
        if isinstance(error, ReconciliationError):
            raise
        raise ReconciliationError('unable to read bounded non-symlink JSON input') from None
    finally:
        if fd is not None:
            os.close(fd)
        if parent is not None:
            os.close(parent)


def write_json(path, value):
    raw = (json.dumps(value, indent=2, sort_keys=True, allow_nan=False) + '\n').encode()
    need(len(raw) <= MAX_OUTPUT_BYTES, 'output exceeds size bound')
    parent = None
    try:
        parent, name = _parent(path)
        fd = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=parent)
        with os.fdopen(fd, 'wb') as stream:
            os.fchmod(stream.fileno(), 0o600)
            stream.write(raw)
    except (OSError, ValueError) as error:
        if isinstance(error, ReconciliationError):
            raise
        raise ReconciliationError('unable to create new mode0600 non-symlink output') from None
    finally:
        if parent is not None:
            os.close(parent)


def extract_snapshots(value):
    if type(value) is list:
        snapshots = value
    elif type(value) is dict and value.get('kind') == 'CloudSQLBackupSnapshot':
        snapshots = [value]
    elif type(value) is dict and value.get('kind') == 'CloudSQLBackupSnapshotSeries':
        keys(value, ('schemaVersion', 'kind', 'snapshots'), 'snapshot series')
        integer(value['schemaVersion'], 1, 1, 'snapshot series version')
        snapshots = value['snapshots']
    elif (type(value) is dict and type(value.get('schemaVersion')) is int and value['schemaVersion'] == 1
          and value.get('kind') == 'QualificationEvidenceCollection' and 'backupSnapshot' in value):
        # Only this allowlisted nested object is consumed or copied to the report.
        # The producer's other readiness claims are deliberately not inherited.
        snapshots = [value['backupSnapshot']]
    else:
        raise ReconciliationError('unsupported backup evidence document')
    need(type(snapshots) is list and 1 <= len(snapshots) <= 128, 'bounded nonempty snapshot list required')
    return snapshots


def validate_snapshot(value):
    keys(value, SNAPSHOT_FIELDS, 'backup snapshot')
    integer(value['schemaVersion'], 1, 1, 'snapshot version')
    need(value['kind'] == 'CloudSQLBackupSnapshot', 'unsupported snapshot kind')
    need(type(value['instance']) is str and SQL_NAME.fullmatch(value['instance']) is not None,
         'bounded SQL resource required')
    stamp(value['createTime'])
    observed = maybe_stamp(value['observedAt'])
    digest(value['evidenceSha256'], nullable=True)
    need(value['source'] in ('imported', 'native'), 'unsupported snapshot source')
    need(value['status'] in ('observed', 'unavailable', 'missing'), 'unsupported snapshot status')
    for field in ('complete', 'identityMatched'):
        need(type(value[field]) is bool, 'snapshot boolean required')
    keys(value['policy'], ('pitrDays', 'retainedBackups'), 'retention policy')
    for field, maximum in (('pitrDays', 35), ('retainedBackups', 365)):
        if value['policy'][field] is not None:
            integer(value['policy'][field], 1, maximum, 'retention policy')
    need(type(value['backups']) is list and len(value['backups']) <= 4096, 'bounded backup list required')
    identifiers = set()
    for backup in value['backups']:
        keys(backup, BACKUP_FIELDS, 'backup record')
        unsigned(backup['id'], 'backup identifier')
        need(backup['id'] not in identifiers, 'duplicate backup identifier within snapshot')
        identifiers.add(backup['id'])
        need(backup['instance'] is None or (type(backup['instance']) is str and
             re.fullmatch(r'[a-z][a-z0-9-]{0,62}', backup['instance']) is not None), 'bounded backup instance required')
        for field in ('status', 'type'):
            need(type(backup[field]) is str and ENUM.fullmatch(backup[field]) is not None, 'bounded provider enum required')
        if backup['maxChargeableBytes'] is not None:
            unsigned(backup['maxChargeableBytes'], 'maximum chargeable bytes')
        need(backup['location'] is None or (type(backup['location']) is str and LOCATION.fullmatch(backup['location']) is not None),
             'bounded backup location required')
        start, end = maybe_stamp(backup['startTime']), maybe_stamp(backup['endTime'])
        need(start is None or end is None or start <= end, 'backup timestamps out of order')
    return observed


def validate_rates(value, as_of):
    keys(value, ('schemaVersion', 'kind', 'region', 'currency', 'unit', 'rates'), 'rate schedule')
    integer(value['schemaVersion'], 1, 1, 'rate schedule version')
    need(value['kind'] == 'CloudSQLBackupRateSchedule', 'unsupported rate schedule kind')
    need(value['region'] == REGION and value['currency'] == 'USD' and value['unit'] == 'GiB-hour',
         'explicit target region, USD and GiB-hour required')
    need(type(value['rates']) is list and 1 <= len(value['rates']) <= 128, 'bounded rate list required')
    result = []
    for index, row in enumerate(value['rates']):
        keys(row, ('backupLocation', 'usdPerGiBHour', 'effectiveFrom', 'effectiveUntil', 'source'), 'rate')
        need(type(row['backupLocation']) is str and LOCATION.fullmatch(row['backupLocation']) is not None,
             'exact backup rate location required')
        need(type(row['usdPerGiBHour']) is str and re.fullmatch(r'(?:0|[1-9][0-9]{0,5})(?:\.[0-9]{1,18})?', row['usdPerGiBHour']) is not None,
             'bounded nonnegative USD decimal string required')
        amount = Decimal(row['usdPerGiBHour'])
        begin, end = stamp(row['effectiveFrom']), stamp(row['effectiveUntil'])
        need(begin < end, 'rate effective interval must be positive')
        keys(row['source'], ('url', 'retrievedAt'), 'rate source')
        need(type(row['source']['url']) is str and len(row['source']['url']) <= 200, 'bounded primary rate source URL required')
        need(re.fullmatch(r'https://(?:docs\.)?cloud\.google\.com/sql/(?:pricing|docs/postgres/backup-recovery/[a-z-]+)/?',
                          row['source']['url']) is not None, 'primary Cloud SQL rate source URL required')
        need(stamp(row['source']['retrievedAt']) <= as_of, 'rate source retrieval is in the future')
        for previous in result:
            need(previous['location'] != row['backupLocation'] or end <= previous['begin'] or begin >= previous['end'],
                 'overlapping rates for one backup location')
        result.append({'ordinal': index, 'location': row['backupLocation'], 'amount': Fraction(amount),
                       'begin': begin, 'end': end})
    return sorted(result, key=lambda row: (row['location'], row['begin']))


def _money(micros):
    # Do not let the process-wide Decimal context round a large int64 inventory.
    return str(micros // 1_000_000) + '.' + str(micros % 1_000_000).zfill(6)


def _ceil_micros(value):
    return (value.numerator * 1_000_000 + value.denominator - 1) // value.denominator


def summarize(snapshot, observed, as_of, max_age_ns):
    problems = []
    identity = (snapshot['instance'] == INSTANCE and stamp(snapshot['createTime']) == stamp(CREATED)
                and snapshot['identityMatched'])
    if not identity:
        problems.append('instance-identity-unverified-or-mismatched')
    if snapshot['status'] != 'observed':
        problems.append('inventory-' + snapshot['status'])
    if not snapshot['complete']:
        problems.append('incomplete-inventory')
    if observed is None:
        problems.append('observation-time-missing')
    elif observed < stamp(CREATED):
        problems.append('observation-before-instance-creation')
    elif observed > as_of:
        problems.append('observation-in-future')
    elif as_of - observed > max_age_ns:
        problems.append('stale-observation')
    if snapshot['evidenceSha256'] is None:
        problems.append('source-evidence-hash-missing')
    policy_match = snapshot['policy'] == {'pitrDays': 7, 'retainedBackups': 8}
    if not policy_match:
        problems.append('selected-seven-day-eight-backup-policy-unverified-or-mismatched')
    rows, known = [], 0
    usable_identity = identity and snapshot['status'] == 'observed'
    for backup in snapshot['backups']:
        row_problems = []
        if backup['instance'] != 'aggro-run-sql':
            row_problems.append('backup-instance-unverified-or-mismatched')
        if backup['status'] != SUCCESS:
            row_problems.append('lifecycle-or-residual-billing-unresolved')
        if backup['type'] not in KNOWN_TYPES:
            row_problems.append('backup-type-unrecognized')
        if backup['maxChargeableBytes'] is None:
            row_problems.append('maximum-byte-size-missing')
        if backup['location'] is None:
            row_problems.append('backup-location-missing')
        for field in ('startTime', 'endTime'):
            at = maybe_stamp(backup[field])
            if backup['status'] == SUCCESS and at is None:
                row_problems.append('successful-backup-' + ('start' if field == 'startTime' else 'end') + '-time-missing')
            if at is not None and (observed is None or at > observed or at < stamp(CREATED)):
                row_problems.append('backup-time-outside-observation-or-instance-lifetime')
        row_usable = usable_identity and backup['instance'] == 'aggro-run-sql'
        amount = None if backup['maxChargeableBytes'] is None or not row_usable else int(backup['maxChargeableBytes'])
        if amount is not None:
            known += amount
        rows.append({**backup, 'includedInKnownSubtotal': amount is not None,
                     'problems': sorted(set(row_problems))})
    if any(row['problems'] for row in rows):
        problems.append('backup-records-have-unresolved-evidence')
    return {'observedAt': snapshot['observedAt'], 'source': snapshot['source'],
            'evidenceSha256': snapshot['evidenceSha256'], 'sourceOriginIndependentlyVerified': False,
            'identityConsistentWithSelectedMetadata': identity, 'inventoryStatus': snapshot['status'],
            'inventoryDeclaredComplete': snapshot['complete'], 'policy': snapshot['policy'],
            'selectedPolicyMatches': policy_match, 'listedBackups': len(rows),
            'knownListedMaximumBytesSubtotal': str(known) if usable_identity else None,
            'completeListedMaximumBytesSum': str(known) if not problems else None,
            'actualBillableBytes': None, 'residualBillingReconciled': False,
            'problems': problems, 'backups': rows}


def forecast(summary, rates, as_of, until):
    need(as_of < until <= as_of + 366 * 24 * HOUR_NS, 'forecast must be positive and at most366days')
    rows, known_micros, all_complete = [], 0, not summary['problems']
    for backup in summary['backups']:
        row = {'id': backup['id'], 'status': backup['status'], 'type': backup['type'],
               'maxChargeableBytes': backup['maxChargeableBytes'], 'location': backup['location'],
               'pricedNanoseconds': '0', 'unpricedNanoseconds': str(until - as_of),
               'knownFixedInventoryReserveUsd': None, 'completeFixedInventoryReserveUsd': None,
               'rateTerms': []}
        complete = backup['includedInKnownSubtotal'] and backup['location'] is not None
        if complete:
            amount, priced, subtotal = int(backup['maxChargeableBytes']), 0, 0
            for rate in rates:
                if rate['location'] != backup['location']:
                    continue
                begin, end = max(as_of, rate['begin']), min(until, rate['end'])
                if begin >= end:
                    continue
                duration = end - begin
                micros = _ceil_micros(Fraction(amount * duration, GIB * HOUR_NS) * rate['amount'])
                priced += duration
                subtotal += micros
                row['rateTerms'].append({'rateOrdinal': rate['ordinal'], 'durationNanoseconds': str(duration),
                                         'reserveUsdRoundedUp': _money(micros)})
            row.update(pricedNanoseconds=str(priced), unpricedNanoseconds=str(until - as_of - priced),
                       knownFixedInventoryReserveUsd=_money(subtotal))
            complete = priced == until - as_of and not backup['problems']
            if complete:
                row['completeFixedInventoryReserveUsd'] = _money(subtotal)
            known_micros += subtotal
        all_complete = all_complete and complete
        rows.append(row)
    return {'scenario': 'explicit-fixed-listed-maximum-inventory', 'basisObservationAt': summary['observedAt'],
            'forecastDurationNanoseconds': str(until - as_of),
            'assumptions': ['Every included listed maximum byte count stays unchanged for the selected horizon.',
                            'No additions, resizing, rebasing, pruning, pending deletion completion or new backups are modeled.',
                            'Maximum metadata byte counts are not observed metered usage or an actual bill cap.'],
            'knownFixedInventoryReserveUsd': _money(known_micros) if summary['knownListedMaximumBytesSubtotal'] is not None else None,
            'completeFixedInventoryReserveUsd': _money(known_micros) if all_complete else None,
            'completeForSelectedScenario': all_complete, 'actualCostUsd': None, 'billCapUsd': None,
            'retentionExpiryEstablished': False, 'tailLiabilityAfterHorizon': 'unresolved',
            'tailLiabilityOwner': None, 'deletionAuthorized': False, 'backups': rows}


def build(document, rate_document, input_sha, rates_sha, as_of, max_age_seconds, forecast_until=None):
    digest(input_sha); digest(rates_sha)
    integer(max_age_seconds, 0, 31 * 24 * 3600, 'maximum observation age seconds')
    now = stamp(as_of)
    rates = validate_rates(rate_document, now)
    snapshots = extract_snapshots(document)
    summaries, seen, last_at = [], set(), None
    for value in snapshots:
        observed = validate_snapshot(value)
        semantic_hash = hashlib.sha256(json.dumps(value, sort_keys=True, separators=(',', ':')).encode()).hexdigest()
        need(semantic_hash not in seen, 'duplicate snapshot')
        seen.add(semantic_hash)
        if observed is not None:
            need(last_at is None or observed > last_at, 'duplicate or unordered snapshot observation')
            last_at = observed
        summary = summarize(value, observed, now, max_age_seconds * NANOSECOND)
        summary['normalizedSnapshotSha256'] = semantic_hash
        summaries.append(summary)
    transitions = []
    for previous, current in zip(summaries, summaries[1:]):
        before = {row['id']: row for row in previous['backups']}
        after = {row['id']: row for row in current['backups']}
        trusted_endpoints = (previous['identityConsistentWithSelectedMetadata'] and current['identityConsistentWithSelectedMetadata']
                             and previous['inventoryStatus'] == current['inventoryStatus'] == 'observed')
        transitions.append({'fromObservedAt': previous['observedAt'], 'toObservedAt': current['observedAt'],
                            'endpointIdentityConsistent': trusted_endpoints,
                            'appearedInSuppliedList': sorted(after.keys() - before.keys(), key=int) if trusted_endpoints else None,
                            'absentFromLaterSuppliedList': sorted(before.keys() - after.keys(), key=int) if trusted_endpoints else None,
                            'changedMaximumByteCounts': [{'id': key, 'from': before[key]['maxChargeableBytes'],
                                                         'to': after[key]['maxChargeableBytes']}
                                                        for key in sorted(before.keys() & after.keys(), key=int)
                                                        if before[key]['maxChargeableBytes'] != after[key]['maxChargeableBytes']] if trusted_endpoints else None,
                            'betweenObservations': 'unknown-not-interpolated', 'actualChargedByteHours': None,
                            'pruningProven': False, 'deletionOrPhysicalCleanupProven': False})
    result = {'schemaVersion': 1, 'kind': 'CloudSQLBackupCostReconciliation', 'mode': 'offline-metadata-review',
              'asOf': as_of, 'maximumObservationAgeSeconds': max_age_seconds, 'instance': INSTANCE, 'createTime': CREATED,
              'region': REGION, 'selectedPolicy': {'pitrDays': 7, 'retainedBackups': 8},
              'provenance': {'inputSha256': input_sha, 'rateDocumentSha256': rates_sha,
                             'inputOriginIndependentlyVerified': False, 'rateSourceIndependentlyVerified': False},
              'rateSchedule': rate_document, 'snapshots': summaries, 'endpointTransitions': transitions,
              'historicalIntegration': 'not-performed-samples-do-not-establish-charged-byte-hours',
              'observationCoverage': 'point-samples-only-no-continuous-interval-is-proven',
              'unobservedSinceLastSample': None,
              'forecast': None, 'actualBackupCostUsd': None, 'actualChargedByteHours': None,
              'nativeQualification': False, 'fundingApproved': False, 'executionAuthorized': False,
              'retentionChangeAuthorized': False, 'actualBillReconciled': False, 'billCapUsd': None,
              'conservativeFullCopyScenarios': 'NFT-303-separate-unchanged',
              'limitations': ['Backup maximum sizes are summed once per listed backup, never multiplied by the retention count.',
                              'An absent ID or deleted status does not prove pruning, physical erasure or settled residual billing.',
                              'Sampled endpoints establish no continuous inventory, metered byte-hours or missing-interval cost.',
                              'Retained backups and unresolved lifecycle liabilities can continue beyond any forecast horizon.']}
    latest = maybe_stamp(summaries[-1]['observedAt'])
    if latest is not None and latest < now:
        result['unobservedSinceLastSample'] = {'from': summaries[-1]['observedAt'], 'until': as_of,
                                               'durationNanoseconds': str(now - latest),
                                               'actualCostUsd': None, 'inventoryUnchanged': None}
    if forecast_until is not None:
        result['forecast'] = forecast(summaries[-1], rates, now, stamp(forecast_until))
        result['forecast'].update(forecastFrom=as_of, forecastUntil=forecast_until)
    return result


class Arguments(argparse.ArgumentParser):
    def error(self, message):
        self.exit(2, 'Backup reconciliation refused: invalid arguments; supplied values withheld.\n')


def main(argv=None):
    parser = Arguments(description=__doc__)
    parser.add_argument('--input', required=True, type=Path, help='Collector JSON, exact snapshot, or ordered snapshot series')
    parser.add_argument('--rates', required=True, type=Path, help='Explicit dated region/location rate schedule; no default prices')
    parser.add_argument('--as-of', required=True, help='Review timestamp, UTC RFC3339 with at most9fractional digits')
    parser.add_argument('--max-age-seconds', required=True, type=int, help='Explicit allowed observation age, at most31days')
    parser.add_argument('--forecast-until', help='Opt-in unchanged-inventory scenario; not a deletion deadline or bill cap')
    parser.add_argument('--out', required=True, type=Path, help='New mode0600 report; existing files and symlinks refused')
    args = parser.parse_args(argv)
    try:
        document, input_sha = read_json(args.input)
        rates, rates_sha = read_json(args.rates)
        result = build(document, rates, input_sha, rates_sha, args.as_of, args.max_age_seconds, args.forecast_until)
        write_json(args.out, result)
    except ReconciliationError as error:
        print('Backup reconciliation refused: ' + str(error), file=sys.stderr)
        return 2
    print('Offline backup metadata review written; native qualification, metered cost and funding remain unestablished.')
    return 0


if __name__ == '__main__':
    sys.exit(main())
