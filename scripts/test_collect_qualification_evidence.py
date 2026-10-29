"""Synthetic metadata/transport fixtures; never access cloud credentials or services."""
import copy
import importlib.util
import io
import json
import os
from pathlib import Path
import stat
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

SCRIPT = Path(__file__).with_name('collect-qualification-evidence.py')
SPEC = importlib.util.spec_from_file_location('qualification_collector', SCRIPT)
collector = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(collector)
NOW = '2026-10-27T06:00:00.123456789Z'
AT = '2026-10-27T05:59:00.123456789Z'
SHA = 'a' * 64


def read(body, at=AT, status=200):
    return {'observedAt': at, 'httpStatus': status, 'body': body}


def backup(backup_id='1792983600000'):
    return {'kind': 'sql#backupRun', 'id': backup_id, 'instance': collector.SQL_NAME,
            'status': 'SUCCESSFUL', 'type': 'AUTOMATED', 'maxChargeableBytes': '1073741824',
            'location': 'us', 'startTime': '2026-10-26T04:06:00.415Z',
            'endTime': '2026-10-26T04:07:31.770Z'}


def fixture():
    item = backup()
    instance = {'project': 'ben-gcloud', 'name': collector.SQL_NAME,
                'connectionName': collector.SQL_CONNECTION, 'createTime': collector.SQL_CREATED,
                'state': 'RUNNABLE', 'settings': {'activationPolicy': 'ALWAYS',
                    'deletionProtectionEnabled': True,
                    'databaseFlags': [{'name': 'max_connections', 'value': '150'}],
                    'backupConfiguration': {'enabled': True, 'pointInTimeRecoveryEnabled': True,
                        'transactionLogRetentionDays': 7, 'transactionalLogStorageState': 'CLOUD_STORAGE',
                        'backupRetentionSettings': {'retentionUnit': 'COUNT', 'retainedBackups': 8}}}}
    return {'schemaVersion': 1, 'kind': 'QualificationCapturedInputs', 'claimedOrigin': 'native',
            'sql': {'instance': read(instance),
                    'recovery': read({'kind': 'sql#getLatestRecoveryTime',
                        'earliestRecoveryTime': '2026-10-24T16:28:58.446Z',
                        'latestRecoveryTime': '2026-10-27T05:50:04.498851698Z'}),
                    'backupPages': [dict(read({'kind': 'sql#backupRunsList', 'items': [item]}), pageToken=None)],
                    'backupDetails': [dict(read(copy.deepcopy(item)), id=item['id'])]},
            'platform': None}


def normalize(value=None, now=NOW):
    return collector.normalize(fixture() if value is None else value, SHA, now=now)


class NormalizerTests(unittest.TestCase):
    def test_exact_contract_preserves_unqualified_import_and_maximum_bytes(self):
        value = fixture()
        original = copy.deepcopy(value)
        result = normalize(value)
        self.assertEqual(value, original)
        self.assertEqual(result['kind'], 'QualificationEvidenceCollection')
        snapshot = result['backupSnapshot']
        self.assertEqual(set(snapshot), {'schemaVersion', 'kind', 'instance', 'createTime', 'observedAt',
            'evidenceSha256', 'source', 'status', 'complete', 'identityMatched', 'policy', 'backups'})
        self.assertEqual(snapshot['source'], 'imported')
        self.assertEqual(snapshot['policy'], {'pitrDays': 7, 'retainedBackups': 8})
        self.assertTrue(snapshot['identityMatched'])
        self.assertTrue(snapshot['complete'])
        self.assertEqual(snapshot['backups'][0]['maxChargeableBytes'], '1073741824')
        for field in ('importedAuthenticityVerified', 'nativeAttestation', 'profileQualified',
                      'coverageQualified', 'cutoverAuthorized', 'mutations'):
            self.assertIs(result[field], False)
        self.assertFalse(result['recovery']['productionRecoveryProven'])

    def test_wrong_instance_fields_never_pass_identity(self):
        for field, value in (('project', 'another'), ('name', 'source'), ('connectionName', 'ben-gcloud:us-central1:old'),
                             ('createTime', '2026-10-24T16:24:16.040Z'), ('createTime', None)):
            capture = fixture()
            capture['sql']['instance']['body'][field] = value
            snapshot = normalize(capture)['backupSnapshot']
            self.assertFalse(snapshot['identityMatched'])
            self.assertFalse(snapshot['complete'])
            self.assertEqual(snapshot['status'], 'unavailable')

    def test_equivalent_create_time_does_not_lose_precision(self):
        capture = fixture()
        capture['sql']['instance']['body']['createTime'] = '2026-10-24T16:24:16.039000000Z'
        self.assertTrue(normalize(capture)['backupSnapshot']['identityMatched'])
        capture['sql']['instance']['body']['createTime'] = '2026-10-24T16:24:16.039000001Z'
        self.assertFalse(normalize(capture)['backupSnapshot']['identityMatched'])

    def test_denial_and_billing_reason_are_sanitized(self):
        capture = fixture()
        capture['sql']['instance'] = read({'error': {'message': 'SECRET response https://untrusted',
            'details': [{'reason': 'BILLING_DISABLED', 'metadata': {'token': 'SECRET'}}]}}, status=403)
        result = normalize(capture)
        self.assertIn('sql.instance.billing-disabled', result['gaps'])
        self.assertNotIn('SECRET', json.dumps(result))
        self.assertNotIn('https://untrusted', json.dumps(result))
        self.assertIsNone(result['sql']['state'])
        self.assertEqual(result['backupSnapshot']['status'], 'unavailable')

    def test_missing_reads_are_missing_not_empty_success(self):
        capture = fixture()
        capture['sql'].update(instance=None, recovery=None, backupPages=[], backupDetails=[])
        result = normalize(capture)
        self.assertEqual(result['backupSnapshot']['status'], 'missing')
        self.assertFalse(result['backupSnapshot']['complete'])
        self.assertIsNone(result['backupSnapshot']['observedAt'])
        self.assertIsNone(result['recovery']['reportedWindowNanoseconds'])

    def test_missing_latest_recovery_can_return_and_disappear_without_carry_forward(self):
        capture = fixture()
        settings_at = '2026-10-29T05:59:00.000000001Z'
        assessed_at = '2026-10-29T18:03:00.000000009Z'
        earliest = '2026-10-27T00:00:00.000000001Z'
        latest = '2026-10-29T12:00:00.000000003Z'
        for value in [capture['sql']['instance'], *capture['sql']['backupPages'], *capture['sql']['backupDetails']]:
            value['observedAt'] = settings_at
        observations = (
            ('2026-10-29T06:01:00.000000005Z', None, None, None),
            ('2026-10-29T12:01:00.000000007Z', latest, '216000000000002', '60000000004'),
            ('2026-10-29T18:01:00.000000008Z', None, None, None),
        )
        results = []
        for observed_at, returned_latest, span, lag in observations:
            with self.subTest(observed_at=observed_at):
                capture['sql']['recovery'] = read({'earliestRecoveryTime': earliest,
                    'latestRecoveryTime': returned_latest}, at=observed_at)
                original = copy.deepcopy(capture)
                result = normalize(capture, now=assessed_at)
                results.append(result)
                self.assertEqual(capture, original)
                self.assertEqual(result['sql']['observedAt'], settings_at)
                self.assertEqual(result['recovery'], {
                    'observedAt': observed_at, 'earliestRecoveryTime': earliest,
                    'latestRecoveryTime': returned_latest, 'reportedWindowNanoseconds': span,
                    'latestLagNanoseconds': lag, 'sevenDayWindowReported': False,
                    'productionRecoveryProven': False})
                self.assertEqual('sql.recovery.latest.missing' in result['gaps'], returned_latest is None)
                self.assertIn('sql.recovery.seven-day-window-unestablished', result['gaps'])
                self.assertEqual(result['sql']['policy'], {'pitrDays': 7, 'retainedBackups': 8})
                for field in ('importedAuthenticityVerified', 'nativeAttestation', 'profileQualified',
                              'coverageQualified', 'cutoverAuthorized', 'mutations'):
                    self.assertIs(result[field], False)
        self.assertIsNone(results[0]['recovery']['latestRecoveryTime'])
        self.assertEqual(results[1]['recovery']['latestRecoveryTime'], latest)
        self.assertIsNone(results[2]['recovery']['latestRecoveryTime'])

    def test_unknown_policy_health_and_flags_do_not_inherit_defaults(self):
        capture = fixture()
        capture['sql']['instance']['body']['settings'] = {}
        result = normalize(capture)
        self.assertEqual(result['backupSnapshot']['policy'], {'pitrDays': None, 'retainedBackups': None})
        self.assertIsNone(result['sql']['maxConnections'])
        self.assertIsNone(result['sql']['activationPolicy'])
        self.assertIn('sql.health-or-policy.unknown-or-drift', result['gaps'])

    def test_stale_future_and_invalid_observations_are_unusable(self):
        for value, gap in (('2026-10-25T05:59:00Z', 'stale'),
                           ('2026-10-27T06:00:00.123456790Z', 'future'),
                           ('2026-10-27T06:00:00+00:00', 'unknown-time'), (None, 'unknown-time')):
            capture = fixture()
            capture['sql']['instance']['observedAt'] = value
            result = normalize(capture)
            self.assertIn('sql.instance.' + gap, result['gaps'])
            self.assertFalse(result['backupSnapshot']['identityMatched'])
            self.assertFalse(result['backupSnapshot']['complete'])

    def test_snapshot_uses_oldest_settings_page_and_detail_observation(self):
        capture = fixture()
        capture['sql']['instance']['observedAt'] = '2026-10-27T05:00:00Z'
        result = normalize(capture)
        self.assertEqual(result['backupSnapshot']['observedAt'], '2026-10-27T05:00:00Z')
        self.assertEqual(result['sql']['observedAt'], '2026-10-27T05:00:00Z')
        capture['sql']['backupDetails'][0]['observedAt'] = '2026-10-27T04:00:00.000000001Z'
        self.assertEqual(normalize(capture)['backupSnapshot']['observedAt'], '2026-10-27T04:00:00.000000001Z')

    def test_nanosecond_window_is_exact_and_is_only_reported_metadata(self):
        capture = fixture()
        recovery = capture['sql']['recovery']['body']
        result = normalize(capture)
        expected = collector.stamp_ns(recovery['latestRecoveryTime']) - collector.stamp_ns(recovery['earliestRecoveryTime'])
        self.assertEqual(result['recovery']['reportedWindowNanoseconds'], str(expected))
        self.assertTrue(result['recovery']['reportedWindowNanoseconds'].endswith('052851698'))
        self.assertFalse(result['recovery']['sevenDayWindowReported'])
        at = '2026-11-01T06:00:00Z'
        for read_value in [capture['sql']['instance'], capture['sql']['recovery'], *capture['sql']['backupPages'], *capture['sql']['backupDetails']]:
            read_value['observedAt'] = at
        recovery.update(earliestRecoveryTime='2026-10-24T16:28:58.446Z', latestRecoveryTime='2026-11-01T05:59:59.999999999Z')
        result = normalize(capture, now=at)
        self.assertTrue(result['recovery']['sevenDayWindowReported'])
        self.assertFalse(result['coverageQualified'])

    def test_future_reversed_and_precreation_recovery_windows_stay_unknown(self):
        for field, value in (('latestRecoveryTime', NOW),
                             ('earliestRecoveryTime', '2026-10-27T05:58:59Z'),
                             ('earliestRecoveryTime', '2026-10-24T16:24:16.038999999Z')):
            capture = fixture()
            capture['sql']['recovery']['body'][field] = value
            result = normalize(capture)
            self.assertIsNone(result['recovery']['reportedWindowNanoseconds'])
            self.assertIn('sql.recovery.invalid-window', result['gaps'])

    def test_paginated_inventory_and_detail_only_maximum_bytes(self):
        capture = fixture()
        first = capture['sql']['backupPages'][0]
        first['body']['items'][0].pop('maxChargeableBytes')
        first['body']['nextPageToken'] = 'page-two'
        second = backup('1793070000000')
        capture['sql']['backupPages'].append(dict(read({'items': [second]}), pageToken='page-two'))
        capture['sql']['backupDetails'].append(dict(read(second), id=second['id']))
        result = normalize(capture)
        self.assertTrue(result['backupSnapshot']['complete'])
        self.assertEqual([x['maxChargeableBytes'] for x in result['backupSnapshot']['backups']], ['1073741824'] * 2)

    def test_partial_pagination_and_denied_page_stay_incomplete(self):
        for second in (None, dict(read({'error': {'message': 'SECRET'}}, status=403), pageToken='page-two')):
            capture = fixture()
            capture['sql']['backupPages'][0]['body']['nextPageToken'] = 'page-two'
            if second:
                capture['sql']['backupPages'].append(second)
            result = normalize(capture)
            self.assertFalse(result['backupSnapshot']['complete'])
            self.assertIn('sql.backups.inventory-incomplete', result['gaps'])
            self.assertNotIn('SECRET', json.dumps(result))

    def test_pagination_chain_duplicate_and_unlisted_details_are_not_complete(self):
        changes = (
            lambda c: c['sql']['backupPages'][0].update(pageToken='wrong-first'),
            lambda c: c['sql']['backupPages'].append(copy.deepcopy(c['sql']['backupPages'][0])),
            lambda c: c['sql']['backupPages'][0]['body']['items'].append(backup()),
            lambda c: c['sql']['backupDetails'].append(dict(read(backup('42')), id='42')),
        )
        for change in changes:
            capture = fixture()
            change(capture)
            self.assertFalse(normalize(capture)['backupSnapshot']['complete'])

    def test_missing_denied_stale_or_wrong_detail_never_borrows_list_bytes(self):
        mutations = (
            lambda c: c['sql'].update(backupDetails=[]),
            lambda c: c['sql']['backupDetails'][0].update(httpStatus=403),
            lambda c: c['sql']['backupDetails'][0].update(observedAt='2026-10-25T00:00:00Z'),
            lambda c: c['sql']['backupDetails'][0]['body'].update(instance='source'),
            lambda c: c['sql']['backupDetails'][0]['body'].update(id='42'),
            lambda c: c['sql']['backupPages'][0]['body']['items'][0].update(instance='source'),
        )
        for change in mutations:
            capture = fixture()
            # Separate native list/detail objects to avoid fixture aliasing.
            capture = copy.deepcopy(json.loads(json.dumps(capture)))
            change(capture)
            result = normalize(capture)
            self.assertFalse(result['backupSnapshot']['complete'])
            self.assertIsNone(result['backupSnapshot']['backups'][0]['maxChargeableBytes'])
            self.assertIsNone(result['backupSnapshot']['backups'][0]['instance'])

    def test_missing_bytes_is_unknown_even_with_complete_get_inventory(self):
        capture = fixture()
        capture['sql']['backupDetails'][0]['body'].pop('maxChargeableBytes')
        result = normalize(capture)
        self.assertTrue(result['backupSnapshot']['complete'])
        self.assertIsNone(result['backupSnapshot']['backups'][0]['maxChargeableBytes'])
        self.assertIn('sql.backups.maxChargeableBytes.unknown', result['gaps'])

    def test_string_byte_precision_and_unknown_enum(self):
        capture = fixture()
        capture['sql']['backupDetails'][0]['body']['maxChargeableBytes'] = '9007199254740993'
        result = normalize(capture)
        self.assertEqual(result['backupSnapshot']['backups'][0]['maxChargeableBytes'], '9007199254740993')
        capture['sql']['backupDetails'][0]['body']['status'] = 'SECRET'
        result = normalize(capture)
        self.assertEqual(result['backupSnapshot']['backups'][0]['status'], 'UNRECOGNIZED')
        self.assertFalse(result['backupSnapshot']['complete'])
        self.assertNotIn('SECRET', json.dumps(result))

    def test_negative_numeric_fractional_or_too_large_bytes_are_unknown(self):
        for value in (-1, 12, '-1', '1.25', '1' * 20, '01', str(2**63)):
            capture = fixture()
            capture['sql']['backupDetails'][0]['body']['maxChargeableBytes'] = value
            self.assertIsNone(normalize(capture)['backupSnapshot']['backups'][0]['maxChargeableBytes'])

    def test_native_int64_maximum_size_and_id_survive_without_rounding(self):
        capture = fixture()
        maximum = str(2**63 - 1)
        capture['sql']['backupPages'][0]['body']['items'][0].update(id=maximum)
        capture['sql']['backupDetails'][0].update(id=maximum)
        capture['sql']['backupDetails'][0]['body'].update(id=maximum, maxChargeableBytes=maximum)
        result = normalize(capture)
        self.assertTrue(result['backupSnapshot']['complete'])
        self.assertEqual(result['backupSnapshot']['backups'][0]['id'], maximum)
        self.assertEqual(result['backupSnapshot']['backups'][0]['maxChargeableBytes'], maximum)
        self.assertTrue(collector.endpoint('backup-detail', backup_id=maximum)[1].endswith('/' + maximum))

    def test_invalid_native_ids_are_skipped_or_refused_at_every_boundary(self):
        for value in (str(2**63), '1' * 20, '-1', '01', 1):
            capture = fixture()
            capture['sql']['backupPages'][0]['body']['items'][0]['id'] = value
            capture['sql']['backupDetails'] = []
            result = normalize(capture)
            self.assertEqual(result['backupSnapshot']['backups'], [])
            self.assertFalse(result['backupSnapshot']['complete'])
            capture = fixture()
            capture['sql']['backupDetails'][0]['id'] = value
            with self.assertRaises(collector.Refused):
                normalize(capture)
            with self.assertRaises(collector.Refused):
                collector.endpoint('backup-detail', backup_id=value)

    def test_produced_native_integer_boundaries_validate_in_cost_consumer(self):
        spec = importlib.util.spec_from_file_location('collector_cost_contract', SCRIPT.with_name('reconcile-backup-costs.py'))
        costs = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(costs)
        for value in (str(2**63 - 1), str(2**63), '1' * 20, '-1'):
            capture = fixture()
            capture['sql']['backupDetails'][0]['body']['maxChargeableBytes'] = value
            snapshot = normalize(capture)['backupSnapshot']
            costs.validate_snapshot(snapshot)
            expected = value if value == str(2**63 - 1) else None
            self.assertEqual(snapshot['backups'][0]['maxChargeableBytes'], expected)

    def test_invalid_policy_bounds_become_unknown_for_cost_consumer(self):
        for pitr, count in ((0, 8), (36, 8), (365, 8), (7, 0), (7, 366), (-1, 8)):
            capture = fixture()
            policy = capture['sql']['instance']['body']['settings']['backupConfiguration']
            policy['transactionLogRetentionDays'] = pitr
            policy['backupRetentionSettings']['retainedBackups'] = count
            result = normalize(capture)
            self.assertEqual(result['backupSnapshot']['policy']['pitrDays'], pitr if 1 <= pitr <= 35 else None)
            self.assertEqual(result['backupSnapshot']['policy']['retainedBackups'], count if 1 <= count <= 365 else None)

    def test_nested_nonstring_enums_are_unknown_not_parser_crashes(self):
        capture = fixture()
        capture['sql']['backupDetails'][0]['body'].update(status=['SECRET'], type={'SECRET': True})
        result = normalize(capture)
        self.assertEqual(result['backupSnapshot']['backups'][0]['status'], 'UNRECOGNIZED')
        self.assertEqual(result['backupSnapshot']['backups'][0]['type'], 'UNRECOGNIZED')
        self.assertNotIn('SECRET', json.dumps(result))

    def test_secret_fields_and_arbitrary_urls_are_not_copied(self):
        capture = fixture()
        capture['sql']['instance']['body']['settings']['password'] = 'SECRET'
        capture['sql']['backupDetails'][0]['body'].update(description='SECRET', selfLink='https://SECRET')
        capture['platform'] = {'api': read({'name': collector.API, 'uid': collector.API_UID,
            'template': {'containers': [{'image': collector.REGISTRY + 'public-api@sha256:' + SHA,
                                        'env': [{'name': 'TOKEN', 'value': 'SECRET'}]}]}}), 'worker': None, 'gke': None}
        result = normalize(capture)
        self.assertNotIn('SECRET', json.dumps(result))
        self.assertEqual(result['platform']['api']['imageReferences'], [collector.REGISTRY + 'public-api@sha256:' + SHA])
        self.assertFalse(result['platform']['api']['registryPublicationVerified'])

    def test_platform_resource_uid_tag_and_denial_cannot_become_publication(self):
        capture = fixture()
        capture['platform'] = {'api': read({'name': collector.API, 'uid': 'other', 'template': {'containers': [{'image': collector.REGISTRY + 'public-api:latest'}]}}),
                               'worker': read({'name': 'wrong', 'uid': 'anything'}),
                               'gke': read({'error': {'message': 'SECRET'}}, status=403)}
        result = normalize(capture)
        self.assertFalse(result['platform']['api']['frozenUidMatched'])
        self.assertEqual(result['platform']['api']['imageReferences'], [])
        self.assertFalse(result['platform']['worker']['resourceMatched'])
        self.assertTrue(result['backupSnapshot']['complete'])
        self.assertIn('platform.gke.permission-denied', result['gaps'])

    def test_input_fields_counts_ids_and_types_are_bounded(self):
        for change in (
            lambda c: c.update(url='https://attacker'),
            lambda c: c.update(schemaVersion=True),
            lambda c: c['sql'].update(backupPages=c['sql']['backupPages'] * 9),
            lambda c: c['sql']['backupDetails'].append(copy.deepcopy(c['sql']['backupDetails'][0])),
            lambda c: c['sql']['instance'].update(httpStatus=True),
            lambda c: c['sql']['backupPages'][0].update(pageToken='https://attacker'),
        ):
            capture = fixture()
            change(capture)
            with self.assertRaises(collector.Refused):
                normalize(capture)


class FileAndCliTests(unittest.TestCase):
    def test_offline_cli_cannot_acquire_credentials_or_network(self):
        with tempfile.TemporaryDirectory(dir='/private/tmp') as directory:
            source, output = Path(directory) / 'input.json', Path(directory) / 'output.json'
            source.write_bytes(collector.canonical(fixture()))
            with patch.object(collector, 'access_token', side_effect=AssertionError('credential access')), \
                 patch.object(collector, 'NativeTransport', side_effect=AssertionError('network')), \
                 patch.object(collector, 'now_stamp', return_value=NOW), patch('sys.stdout', new_callable=io.StringIO):
                self.assertEqual(collector.main(['--input', str(source), '--out', str(output)]), 0)
            self.assertEqual(stat.S_IMODE(output.stat().st_mode), 0o600)
            result = json.loads(output.read_bytes())
            self.assertEqual(result['inputOrigin'], 'imported')
            self.assertFalse(result['importedAuthenticityVerified'])
            self.assertEqual(result['evidenceSha256'], collector.hashlib.sha256(source.read_bytes()).hexdigest())
            with patch('sys.stderr', new_callable=io.StringIO):
                self.assertEqual(collector.main(['--input', str(source), '--out', str(output)]), 2)

    def test_symlink_inputs_outputs_and_parent_components_are_refused(self):
        with tempfile.TemporaryDirectory(dir='/private/tmp') as directory:
            base = Path(directory)
            source = base / 'actual.json'
            source.write_bytes(collector.canonical(fixture()))
            (base / 'link.json').symlink_to(source)
            (base / 'parent-link').symlink_to(base, target_is_directory=True)
            for name in ('link.json', 'parent-link/actual.json'):
                with self.assertRaises((OSError, collector.Refused)):
                    collector.read_regular(base / name)
            for name in ('link.json', 'parent-link/out.json'):
                with self.assertRaises((OSError, collector.Refused)):
                    collector.new_output(base / name)

    def test_fifo_and_nonregular_input_are_refused_without_blocking(self):
        with tempfile.TemporaryDirectory(dir='/private/tmp') as directory:
            path = Path(directory) / 'fifo'
            os.mkfifo(path)
            with self.assertRaises(collector.Refused):
                collector.read_regular(path)

    def test_hash_duplicates_floats_nonfinite_and_oversize_are_refused(self):
        for raw in (b'{"a":1,"a":2}', b'{"a":1.2}', b'{"a":NaN}', b'{broken'):
            with self.assertRaises(collector.Refused):
                collector.parse(raw)
        with tempfile.TemporaryDirectory(dir='/private/tmp') as directory:
            path = Path(directory) / 'input.json'
            path.write_bytes(b'{}')
            with self.assertRaises(collector.Refused):
                collector.read_regular(path, SHA)
            path.write_bytes(b'x' * (collector.MAX_INPUT + 1))
            with self.assertRaises(collector.Refused):
                collector.read_regular(path)

    def test_native_existing_output_and_keylogging_fail_before_credentials(self):
        with tempfile.TemporaryDirectory(dir='/private/tmp') as directory:
            path = Path(directory) / 'existing.json'
            path.write_text('preserve')
            with patch.object(collector, 'access_token', side_effect=AssertionError('must not run')), patch('sys.stderr', new_callable=io.StringIO):
                self.assertEqual(collector.main(['--capture-native', '--out', str(path)]), 2)
            with patch.dict(os.environ, {'SSLKEYLOGFILE': 'SECRET'}), \
                 patch.object(collector, 'access_token', side_effect=AssertionError('must not run')), \
                 patch.object(collector.ssl, 'create_default_context', side_effect=AssertionError('must not run')), \
                 patch('sys.stderr', new_callable=io.StringIO) as errors:
                self.assertEqual(collector.main(['--capture-native', '--out', str(Path(directory) / 'fresh.json')]), 2)
                self.assertNotIn('SECRET', errors.getvalue())
                with self.assertRaises(collector.Refused):
                    collector.NativeTransport('synthetic-token', time.monotonic() + 10)

    def test_cli_argument_errors_do_not_echo_values(self):
        with patch('sys.stderr', new_callable=io.StringIO) as errors, self.assertRaises(SystemExit):
            collector.main(['--token', 'SECRET'])
        self.assertNotIn('SECRET', errors.getvalue())


class Response:
    def __init__(self, body, status=200, headers=()):
        self.body = io.BytesIO(body)
        self.status = status
        self.headers = list(headers)

    def read(self, size):
        return self.body.read(size)

    def getheaders(self):
        return self.headers

    def getheader(self, key, default=None):
        return dict(self.headers).get(key, default)


class Connection:
    def __init__(self, response, calls, host):
        self.response = response
        self.calls = calls
        self.host = host
        self.sock = None

    def request(self, method, path, headers):
        self.calls.append((self.host, method, path, headers))

    def getresponse(self):
        return self.response

    def close(self):
        pass


class NativeTransportTests(unittest.TestCase):
    def make_transport(self, response):
        calls = []
        transport = collector.NativeTransport('synthetic-token', time.monotonic() + 30,
            connection_factory=lambda host, **_: Connection(response, calls, host))
        return transport, calls

    def test_fixed_gets_and_query_encoding_no_arbitrary_endpoint(self):
        transport, calls = self.make_transport(Response(b'{}'))
        result = transport.get('backup-list', page_token='opaque+/=')
        self.assertEqual(result['body'], {})
        self.assertEqual(calls[0][0], 'sqladmin.googleapis.com')
        self.assertEqual(calls[0][1], 'GET')
        self.assertTrue(calls[0][2].endswith('backupRuns?maxResults=50&pageToken=opaque%2B%2F%3D'))
        self.assertNotIn('synthetic-token', json.dumps(result))
        for params in (('https://attacker', None, None), ('backup-detail', '../other', None),
                       ('instance', None, 'unexpected'), ('backup-list', None, 'https://attacker')):
            with self.assertRaises(collector.Refused):
                collector.endpoint(*params)

    def test_no_redirect_or_encoded_body_is_followed(self):
        for response in (Response(b'{"SECRET":1}', 302, [('Location', 'https://SECRET')]),
                         Response(b'{"SECRET":1}', headers=[('Content-Encoding', 'gzip')])):
            transport, calls = self.make_transport(response)
            result = transport.get('instance')
            self.assertIsNone(result['body'])
            self.assertEqual(len(calls), 1)
            self.assertNotIn('SECRET', json.dumps(result))

    def test_body_total_request_and_time_bounds(self):
        transport, _ = self.make_transport(Response(b'x' * (collector.MAX_BODY + 1)))
        self.assertIsNone(transport.get('instance')['body'])
        transport, calls = self.make_transport(Response(b'{}'))
        transport.total_bytes = collector.MAX_TOTAL_BODY
        self.assertIsNone(transport.get('instance')['body'])
        transport.requests = collector.MAX_REQUESTS
        self.assertIsNone(transport.get('instance')['httpStatus'])
        self.assertEqual(len(calls), 1)
        transport, calls = self.make_transport(Response(b'{}'))
        transport.deadline = time.monotonic() - 1
        self.assertIsNone(transport.get('instance')['httpStatus'])
        self.assertEqual(calls, [])

    def test_wall_clock_deadline_interrupts_slow_headers(self):
        class Slow(Connection):
            def getresponse(self):
                time.sleep(0.2)  # Fake adapter only; no socket or service is involved.
                return self.response

        calls = []
        transport = collector.NativeTransport('synthetic-token', time.monotonic() + 30,
            connection_factory=lambda host, **_: Slow(Response(b'{}'), calls, host))
        started = time.monotonic()
        with patch.object(collector, 'PER_REQUEST_SECONDS', 0.01):
            result = transport.get('instance')
        self.assertLess(time.monotonic() - started, 0.15)
        self.assertIsNone(result['httpStatus'])
        self.assertEqual(collector.signal.getitimer(collector.signal.ITIMER_REAL), (0.0, 0.0))

    def test_global_deadline_interrupts_slow_status_and_body(self):
        class SlowStatus(Connection):
            def request(self, method, path, headers):
                time.sleep(0.2)

        class SlowBody(Response):
            def read(self, size):
                time.sleep(0.2)
                return super().read(size)

        for factory in (
            lambda host, **_: SlowStatus(Response(b'{}'), [], host),
            lambda host, **_: Connection(SlowBody(b'{}'), [], host),
        ):
            transport = collector.NativeTransport('synthetic-token', time.monotonic() + 0.01,
                connection_factory=factory)
            started = time.monotonic()
            result = transport.get('instance')
            self.assertLess(time.monotonic() - started, 0.15)
            self.assertIsNone(result['body'])

    def test_token_acquisition_receives_and_obeys_remaining_capture_deadline(self):
        class Process:
            stdout = io.BytesIO(b'not-read')

            def poll(self):
                return 0

        waits = []

        class Selector:
            def register(self, *_):
                pass

            def select(self, timeout):
                waits.append(timeout)
                time.sleep(timeout)
                return []

            def close(self):
                pass

        with patch.object(collector.subprocess, 'Popen', return_value=Process()) as process, \
             patch.object(collector.selectors, 'DefaultSelector', return_value=Selector()):
            started = time.monotonic()
            with self.assertRaises(collector.Refused):
                collector.access_token(time.monotonic() + 0.01)
            self.assertLess(time.monotonic() - started, 0.15)
            self.assertEqual(process.call_args.args[0], [collector.GCLOUD, 'auth', 'print-access-token', '--quiet'])
            self.assertTrue(0 < waits[0] <= 0.01)

    def test_active_alarm_and_nonmain_thread_are_refused_without_replacing_timer(self):
        transport, calls = self.make_transport(Response(b'{}'))
        handler = collector.signal.getsignal(collector.signal.SIGALRM)
        try:
            collector.signal.setitimer(collector.signal.ITIMER_REAL, 0.5)
            result = transport.get('instance')
            self.assertIsNone(result['httpStatus'])
            self.assertEqual(collector.signal.getsignal(collector.signal.SIGALRM), handler)
            self.assertTrue(0 < collector.signal.getitimer(collector.signal.ITIMER_REAL)[0] <= 0.5)
        finally:
            collector.signal.setitimer(collector.signal.ITIMER_REAL, 0)
        results = []
        thread = threading.Thread(target=lambda: results.append(transport.get('instance')))
        thread.start()
        thread.join(timeout=1)
        self.assertFalse(thread.is_alive())
        self.assertIsNone(results[0]['httpStatus'])
        self.assertEqual(calls, [])

    def test_capture_full_pages_gets_every_detail_and_defaults_sql_only(self):
        responses = fixture()['sql']
        calls = []
        second = backup('1793070000000')
        first_page = copy.deepcopy(responses['backupPages'][0])
        first_page['body']['nextPageToken'] = 'page-two'

        class Fake:
            def get(self, kind, backup_id=None, page_token=None):
                calls.append((kind, backup_id, page_token))
                if kind in ('instance', 'recovery'):
                    return responses[kind]
                if kind == 'backup-list':
                    return {k: v for k, v in first_page.items() if k != 'pageToken'} if page_token is None else read({'items': [second]})
                return read(backup(backup_id))

        capture = collector.capture_native(Fake())
        result = collector.normalize(capture, collector.fingerprint(capture), source='native', now=NOW)
        self.assertTrue(result['backupSnapshot']['complete'])
        self.assertEqual([x[0] for x in calls], ['instance', 'recovery', 'backup-list', 'backup-list', 'backup-detail', 'backup-detail'])
        self.assertIsNone(capture['platform'])
        self.assertFalse(result['nativeAttestation'])

    def test_instance_denial_stops_sql_and_platform_requires_separate_opt_in(self):
        calls = []

        class Fake:
            def get(self, kind, **_):
                calls.append(kind)
                return read({'error': {'message': 'SECRET'}}, status=403)

        collector.capture_native(Fake())
        self.assertEqual(calls, ['instance'])
        calls.clear()
        collector.capture_native(Fake(), include_platform=True)
        self.assertEqual(calls, ['instance', 'api', 'worker', 'gke'])

    def test_native_list_invalid_ids_never_reach_detail_get(self):
        for invalid in (str(2**63), '1' * 20, '-1', '01', 1):
            bodies = fixture()['sql']
            calls = []

            class Fake:
                def get(self, kind, backup_id=None, **_):
                    calls.append((kind, backup_id))
                    if kind in ('instance', 'recovery'):
                        return bodies[kind]
                    if kind == 'backup-list':
                        return read({'items': [backup(invalid), backup(str(2**63 - 1))]})
                    return read(backup(backup_id))

            capture = collector.capture_native(Fake())
            details = [backup_id for kind, backup_id in calls if kind == 'backup-detail']
            self.assertEqual(details, [str(2**63 - 1)])
            self.assertEqual([d['id'] for d in capture['sql']['backupDetails']], details)
            self.assertFalse(collector.normalize(capture, SHA, now=NOW)['backupSnapshot']['complete'])


if __name__ == '__main__':
    unittest.main()
