#!/usr/bin/env python3
"""Offline reconciliation tests: synthetic metadata and rates, no credentials or cloud."""
from copy import deepcopy
from decimal import Decimal, localcontext
from fractions import Fraction
import importlib.util
import io
import json
import os
from pathlib import Path
import stat
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('backup_costs', Path(__file__).with_name('reconcile-backup-costs.py'))
costs = importlib.util.module_from_spec(spec)
spec.loader.exec_module(costs)
AT = '2026-10-27T05:00:00Z'
UNTIL = '2026-10-27T06:00:00Z'
HASH = 'a' * 64
GIB = 1024 ** 3


def backup(identifier='1', size=GIB, **changes):
    value = {'id': identifier, 'instance': 'aggro-run-sql', 'status': 'SUCCESSFUL',
             'type': 'AUTOMATED', 'maxChargeableBytes': None if size is None else str(size),
             'location': 'us', 'startTime': '2026-10-27T03:00:00Z', 'endTime': '2026-10-27T03:05:00Z'}
    value.update(changes)
    return value


def snapshot(backups=None, **changes):
    value = {'schemaVersion': 1, 'kind': 'CloudSQLBackupSnapshot', 'instance': costs.INSTANCE,
             'createTime': costs.CREATED, 'observedAt': AT, 'evidenceSha256': HASH,
             'source': 'imported', 'status': 'observed', 'complete': True, 'identityMatched': True,
             'policy': {'pitrDays': 7, 'retainedBackups': 8},
             'backups': [backup()] if backups is None else backups}
    value.update(changes)
    return value


def rate(location='us', amount='0.1', start='2026-10-27T00:00:00Z', end='2026-10-28T00:00:00Z'):
    return {'backupLocation': location, 'usdPerGiBHour': amount, 'effectiveFrom': start, 'effectiveUntil': end,
            'source': {'url': 'https://cloud.google.com/sql/pricing', 'retrievedAt': '2026-10-26T00:00:00Z'}}


def rates(items=None):
    return {'schemaVersion': 1, 'kind': 'CloudSQLBackupRateSchedule', 'region': 'us-central1',
            'currency': 'USD', 'unit': 'GiB-hour', 'rates': [rate()] if items is None else items}


def build(document=None, schedule=None, as_of=AT, age=21600, until=None):
    return costs.build(snapshot() if document is None else document, rates() if schedule is None else schedule,
                       HASH, 'b' * 64, as_of, age, until)


class InventoryTests(unittest.TestCase):
    def test_sum_incrementals_once_not_retained_full_copies(self):
        result = build(snapshot([backup('1', 100 * GIB), backup('2', 3 * GIB), backup('3', 2 * GIB)]), until=UNTIL)
        current = result['snapshots'][0]
        self.assertEqual(current['knownListedMaximumBytesSubtotal'], str(105 * GIB))
        self.assertEqual(current['completeListedMaximumBytesSum'], str(105 * GIB))
        self.assertEqual(result['forecast']['completeFixedInventoryReserveUsd'], '10.500000')
        self.assertEqual(current['policy'], {'pitrDays': 7, 'retainedBackups': 8})
        self.assertTrue(current['selectedPolicyMatches'])
        self.assertEqual(current['listedBackups'], 3)  # History is still building; policy count is not a minimum inventory.

    def test_zero_is_known_missing_is_not_zero(self):
        zero = build(snapshot([backup(size=0)]), until=UNTIL)
        self.assertEqual(zero['snapshots'][0]['completeListedMaximumBytesSum'], '0')
        self.assertEqual(zero['forecast']['completeFixedInventoryReserveUsd'], '0.000000')
        missing = build(snapshot([backup('1', 5), backup('2', None)]), until=UNTIL)
        self.assertEqual(missing['snapshots'][0]['knownListedMaximumBytesSubtotal'], '5')
        self.assertIsNone(missing['snapshots'][0]['completeListedMaximumBytesSum'])
        self.assertIsNone(missing['forecast']['completeFixedInventoryReserveUsd'])
        self.assertEqual(missing['forecast']['backups'][1]['knownFixedInventoryReserveUsd'], None)

    def test_empty_observed_complete_inventory_is_selected_zero_only(self):
        result = build(snapshot([]), until=UNTIL)
        self.assertEqual(result['snapshots'][0]['completeListedMaximumBytesSum'], '0')
        self.assertEqual(result['forecast']['completeFixedInventoryReserveUsd'], '0.000000')
        self.assertFalse(result['actualBillReconciled'])
        self.assertIsNone(result['actualBackupCostUsd'])

    def test_int64_size_and_upward_rounding_do_not_use_float(self):
        value = build(snapshot([backup(size=costs.MAX_INT64)]),
                      rates([rate(amount='0.000000000000000001')]),
                      until='2026-10-27T05:00:00.000000001Z')
        self.assertEqual(value['snapshots'][0]['completeListedMaximumBytesSum'], str(costs.MAX_INT64))
        self.assertEqual(value['forecast']['completeFixedInventoryReserveUsd'], '0.000001')

    def test_large_sum_is_exact_even_with_small_decimal_context(self):
        with localcontext() as context:
            context.prec = 6
            value = build(snapshot([backup(str(i), costs.MAX_INT64) for i in range(8)]),
                          rates([rate(amount='999999.999999999999999999')]), until=UNTIL)
        term = Fraction(costs.MAX_INT64, GIB) * Fraction(Decimal('999999.999999999999999999'))
        micros = costs._ceil_micros(term) * 8
        self.assertEqual(value['forecast']['completeFixedInventoryReserveUsd'], costs._money(micros))
        self.assertEqual(value['snapshots'][0]['knownListedMaximumBytesSubtotal'], str(8 * costs.MAX_INT64))

    def test_manual_and_final_backups_are_not_omitted(self):
        value = build(snapshot([backup('1', GIB), backup('2', 2 * GIB, type='ON_DEMAND'),
                                backup('3', 3 * GIB, type='FINAL')]), until=UNTIL)
        self.assertEqual(value['forecast']['completeFixedInventoryReserveUsd'], '0.600000')
        self.assertEqual([row['type'] for row in value['snapshots'][0]['backups']], ['AUTOMATED', 'ON_DEMAND', 'FINAL'])

    def test_pending_deleted_failed_and_unknown_have_unresolved_residual(self):
        for status in ('ENQUEUED', 'OVERDUE', 'RUNNING', 'FAILED', 'SKIPPED', 'DELETION_PENDING',
                       'DELETION_FAILED', 'DELETED', 'UNRECOGNIZED', 'FUTURE_PROVIDER_STATE'):
            with self.subTest(status=status):
                value = build(snapshot([backup(status=status)]), until=UNTIL)
                self.assertEqual(value['snapshots'][0]['knownListedMaximumBytesSubtotal'], str(GIB))
                self.assertIsNone(value['snapshots'][0]['completeListedMaximumBytesSum'])
                self.assertEqual(value['forecast']['knownFixedInventoryReserveUsd'], '0.100000')
                self.assertIsNone(value['forecast']['completeFixedInventoryReserveUsd'])
                self.assertFalse(value['snapshots'][0]['residualBillingReconciled'])

    def test_successful_missing_lifecycle_times_preserve_partial_size_and_price(self):
        for fields in ({'startTime': None}, {'endTime': None}, {'startTime': None, 'endTime': None}):
            with self.subTest(fields=fields):
                value = build(snapshot([backup(**fields)]), until=UNTIL)
                current, modeled = value['snapshots'][0], value['forecast']
                self.assertEqual(current['knownListedMaximumBytesSubtotal'], str(GIB))
                self.assertIsNone(current['completeListedMaximumBytesSum'])
                self.assertEqual(modeled['knownFixedInventoryReserveUsd'], '0.100000')
                self.assertIsNone(modeled['completeFixedInventoryReserveUsd'])
                self.assertEqual(modeled['backups'][0]['knownFixedInventoryReserveUsd'], '0.100000')
                self.assertIsNone(modeled['backups'][0]['completeFixedInventoryReserveUsd'])
                self.assertFalse(modeled['completeForSelectedScenario'])
                for field in fields:
                    label = 'successful-backup-' + ('start' if field == 'startTime' else 'end') + '-time-missing'
                    self.assertIn(label, current['backups'][0]['problems'])

    def test_unrecognized_type_and_location_are_unknown(self):
        value = build(snapshot([backup(type='SQL_BACKUP_RUN_TYPE_UNSPECIFIED', location=None)]), until=UNTIL)
        row = value['snapshots'][0]['backups'][0]
        self.assertIn('backup-type-unrecognized', row['problems'])
        self.assertIn('backup-location-missing', row['problems'])
        self.assertIsNone(value['forecast']['completeFixedInventoryReserveUsd'])

    def test_wrong_identity_never_sums_or_prices_wrong_instance(self):
        changes = [dict(instance='projects/another-project/instances/aggro-run-sql'),
                   dict(createTime='2026-10-25T16:24:16.039Z'), dict(identityMatched=False)]
        for change in changes:
            with self.subTest(change=change):
                value = build(snapshot(**change), until=UNTIL)
                self.assertIsNone(value['snapshots'][0]['knownListedMaximumBytesSubtotal'])
                self.assertIsNone(value['forecast']['knownFixedInventoryReserveUsd'])
                self.assertIsNone(value['forecast']['completeFixedInventoryReserveUsd'])

    def test_backup_wrong_instance_excluded_but_valid_known_subtotal_retained(self):
        value = build(snapshot([backup('1'), backup('2', instance='wrong-sql')]), until=UNTIL)
        self.assertEqual(value['snapshots'][0]['knownListedMaximumBytesSubtotal'], str(GIB))
        self.assertIsNone(value['snapshots'][0]['completeListedMaximumBytesSum'])
        self.assertEqual(value['forecast']['knownFixedInventoryReserveUsd'], '0.100000')

    def test_unavailable_and_missing_cannot_be_zero_cost(self):
        for status in ('unavailable', 'missing'):
            value = build(snapshot([], status=status, complete=False, observedAt=None), until=UNTIL)
            self.assertIsNone(value['snapshots'][0]['knownListedMaximumBytesSubtotal'])
            self.assertIsNone(value['forecast']['knownFixedInventoryReserveUsd'])
            self.assertIsNone(value['forecast']['completeFixedInventoryReserveUsd'])

    def test_incomplete_inventory_preserves_partial_subtotal(self):
        value = build(snapshot(complete=False), until=UNTIL)
        self.assertEqual(value['snapshots'][0]['knownListedMaximumBytesSubtotal'], str(GIB))
        self.assertIsNone(value['snapshots'][0]['completeListedMaximumBytesSum'])
        self.assertIsNone(value['forecast']['completeFixedInventoryReserveUsd'])

    def test_source_hash_missing_never_fills_in_provenance(self):
        value = build(snapshot(evidenceSha256=None))
        self.assertIsNone(value['snapshots'][0]['completeListedMaximumBytesSum'])
        self.assertIn('source-evidence-hash-missing', value['snapshots'][0]['problems'])

    def test_imported_native_source_labels_do_not_verify_origin(self):
        for source in ('imported', 'native'):
            value = build(snapshot(source=source))
            self.assertFalse(value['provenance']['inputOriginIndependentlyVerified'])
            self.assertFalse(value['snapshots'][0]['sourceOriginIndependentlyVerified'])

    def test_selected_retention_policy_mismatch_is_unknown_without_mutation(self):
        for policy in ({'pitrDays': 7, 'retainedBackups': 3}, {'pitrDays': 3, 'retainedBackups': 8},
                       {'pitrDays': None, 'retainedBackups': None}):
            original = snapshot(policy=policy)
            before = deepcopy(original)
            value = build(original)
            self.assertFalse(value['snapshots'][0]['selectedPolicyMatches'])
            self.assertIsNone(value['snapshots'][0]['completeListedMaximumBytesSum'])
            self.assertEqual(original, before)
            self.assertFalse(value['retentionChangeAuthorized'])

    def test_collector_wrapper_only_extracts_snapshot_not_readiness_or_secret(self):
        document = {'schemaVersion': 1, 'kind': 'QualificationEvidenceCollection',
                    'backupSnapshot': snapshot(), 'profileQualified': True,
                    'sensitiveUnsupportedWrapperData': 'must-not-appear-in-output'}
        result = build(document)
        self.assertFalse(result['nativeQualification'])
        self.assertNotIn('must-not-appear-in-output', json.dumps(result))
        for value in ({'schemaVersion': 1, 'kind': 'Unknown', 'backupSnapshot': snapshot()},
                      {'schemaVersion': True, 'kind': 'QualificationEvidenceCollection', 'backupSnapshot': snapshot()}):
            with self.assertRaises(costs.ReconciliationError):
                build(value)


class TimeAndRateTests(unittest.TestCase):
    def test_nanosecond_timestamps_preserve_one_nanosecond(self):
        self.assertEqual(costs.stamp(AT.replace('Z', '.000000001Z')) - costs.stamp(AT), 1)
        for invalid in ('2026-10-27T05:00:00+00:00', '2026-10-27T05:00:00.0000000001Z',
                        '2026-02-30T00:00:00Z', '2026-10-27T05:00:60Z'):
            with self.assertRaises(costs.ReconciliationError):
                costs.stamp(invalid)

    def test_exact_age_boundary_and_future_observations(self):
        okay = build(as_of='2026-10-27T11:00:00Z')['snapshots'][0]
        self.assertNotIn('stale-observation', okay['problems'])
        stale = build(as_of='2026-10-27T11:00:00.000000001Z')['snapshots'][0]
        self.assertIn('stale-observation', stale['problems'])
        future = build(as_of='2026-10-27T04:59:59.999999999Z')['snapshots'][0]
        self.assertIn('observation-in-future', future['problems'])
        self.assertIsNone(future['completeListedMaximumBytesSum'])

    def test_future_or_precreation_backup_times_are_unresolved(self):
        for start, end in [('2026-10-27T06:00:00Z', None), ('2026-10-23T06:00:00Z', None)]:
            value = build(snapshot([backup(startTime=start, endTime=end)]))
            self.assertIn('backup-time-outside-observation-or-instance-lifetime', value['snapshots'][0]['backups'][0]['problems'])

    def test_observation_cannot_predate_instance_even_with_empty_list(self):
        value = build(snapshot([], observedAt='2026-10-24T16:24:16.038999999Z'), age=31 * 24 * 3600)
        self.assertIn('observation-before-instance-creation', value['snapshots'][0]['problems'])
        self.assertIsNone(value['snapshots'][0]['completeListedMaximumBytesSum'])

    def test_rebase_and_missing_ids_do_not_prove_pruning_or_historical_cost(self):
        first = snapshot([backup('1', 100 * GIB), backup('2', 2 * GIB)])
        later = snapshot([backup('2', 100 * GIB), backup('3', 3 * GIB)], observedAt=UNTIL)
        value = build([first, later], as_of=UNTIL)
        transition = value['endpointTransitions'][0]
        self.assertEqual(transition['absentFromLaterSuppliedList'], ['1'])
        self.assertEqual(transition['appearedInSuppliedList'], ['3'])
        self.assertEqual(transition['changedMaximumByteCounts'], [{'id': '2', 'from': str(2 * GIB), 'to': str(100 * GIB)}])
        self.assertFalse(transition['pruningProven'])
        self.assertIsNone(transition['actualChargedByteHours'])
        self.assertIsNone(value['actualChargedByteHours'])
        self.assertIsNone(value['forecast'])

    def test_wrong_identity_endpoints_not_compared(self):
        value = build([snapshot(), snapshot(observedAt=UNTIL, identityMatched=False)], as_of=UNTIL)
        self.assertIsNone(value['endpointTransitions'][0]['appearedInSuppliedList'])

    def test_no_default_extrapolation_after_last_observation(self):
        value = build(as_of='2026-10-27T05:00:00.000000001Z')
        self.assertIsNone(value['forecast'])
        self.assertEqual(value['unobservedSinceLastSample']['durationNanoseconds'], '1')
        self.assertIsNone(value['unobservedSinceLastSample']['actualCostUsd'])
        self.assertIsNone(value['unobservedSinceLastSample']['inventoryUnchanged'])

    def test_duplicate_unordered_and_duplicate_ids_are_rejected(self):
        cases = [[snapshot(), snapshot()],
                 [snapshot(), snapshot(observedAt=AT, evidenceSha256='c' * 64)],
                 [snapshot(observedAt=UNTIL), snapshot()],
                 snapshot([backup(), backup()])]
        for value in cases:
            with self.subTest(value=value):
                with self.assertRaises(costs.ReconciliationError):
                    build(value, as_of=UNTIL)

    def test_series_envelope_is_supported(self):
        result = build({'schemaVersion': 1, 'kind': 'CloudSQLBackupSnapshotSeries', 'snapshots': [snapshot()]})
        self.assertEqual(len(result['snapshots']), 1)

    def test_rate_windows_split_with_per_term_upward_rounding(self):
        schedule = rates([rate(amount='0.1', end='2026-10-27T05:30:00Z'),
                          rate(amount='0.2', start='2026-10-27T05:30:00Z')])
        value = build(schedule=schedule, until=UNTIL)
        terms = value['forecast']['backups'][0]['rateTerms']
        self.assertEqual([term['reserveUsdRoundedUp'] for term in terms], ['0.050000', '0.100000'])
        self.assertEqual(value['forecast']['completeFixedInventoryReserveUsd'], '0.150000')

    def test_one_byte_cost_rounds_up_per_backup_and_rate_term(self):
        value = build(snapshot([backup('1', 1), backup('2', 1)]), until=UNTIL)
        self.assertEqual(value['forecast']['knownFixedInventoryReserveUsd'], '0.000002')

    def test_rate_gap_and_wrong_location_never_become_free(self):
        for schedule in (rates([rate(end='2026-10-27T05:30:00Z')]), rates([rate(location='eu')])):
            value = build(schedule=schedule, until=UNTIL)
            self.assertIsNone(value['forecast']['completeFixedInventoryReserveUsd'])
            self.assertNotEqual(value['forecast']['backups'][0]['unpricedNanoseconds'], '0')

    def test_overlap_wrong_region_currency_unit_and_future_source_rejected(self):
        cases = [rates([rate(), rate()])]
        for field, value in [('region', 'europe-west1'), ('currency', 'EUR'), ('unit', 'GB-month')]:
            changed = rates(); changed[field] = value; cases.append(changed)
        changed = rates(); changed['rates'][0]['source']['retrievedAt'] = UNTIL; cases.append(changed)
        for schedule in cases:
            with self.subTest(schedule=schedule):
                with self.assertRaises(costs.ReconciliationError):
                    build(schedule=schedule)

    def test_forecast_positive_bounded_and_opt_in(self):
        for until in (AT, '2026-10-27T04:00:00Z', '2028-10-27T04:00:00Z'):
            with self.assertRaises(costs.ReconciliationError):
                build(until=until)
        result = build(until=UNTIL)
        self.assertFalse(result['forecast']['deletionAuthorized'])
        self.assertFalse(result['forecast']['retentionExpiryEstablished'])
        self.assertEqual(result['forecast']['tailLiabilityAfterHorizon'], 'unresolved')
        self.assertIsNone(result['forecast']['tailLiabilityOwner'])
        self.assertIsNone(result['forecast']['billCapUsd'])

    def test_no_native_approval_actual_bill_or_full_copy_replacement_claim(self):
        result = build(until=UNTIL)
        for field in ('nativeQualification', 'fundingApproved', 'executionAuthorized',
                      'retentionChangeAuthorized', 'actualBillReconciled'):
            self.assertIs(result[field], False)
        self.assertIsNone(result['actualBackupCostUsd'])
        self.assertIsNone(result['forecast']['actualCostUsd'])
        self.assertEqual(result['conservativeFullCopyScenarios'], 'NFT-303-separate-unchanged')


class InputAndOutputTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory(dir='/private/tmp')
        self.path = Path(self.directory.name)

    def tearDown(self):
        self.directory.cleanup()

    def save(self, name, value):
        path = self.path / name
        path.write_text(json.dumps(value))
        return path

    def test_reject_extra_snapshot_fields_and_unsafe_values(self):
        cases = []
        value = snapshot(); value['credential'] = 'must-not-echo'; cases.append(value)
        for field, change in [('id', '01'), ('id', '-1'), ('id', 1),
                              ('maxChargeableBytes', str(2 ** 63)), ('maxChargeableBytes', '1e5'),
                              ('status', 'bad\nstate'), ('location', 'https://sensitive.invalid')]:
            value = snapshot(); value['backups'][0][field] = change; cases.append(value)
        for value in cases:
            with self.assertRaises(costs.ReconciliationError) as error:
                build(value)
            self.assertNotIn('must-not-echo', str(error.exception))

    def test_duplicate_json_nonfinite_float_and_deep_input_rejected(self):
        for raw in ('{"x":1,"x":2}', '{"x":NaN}', '{"x":0.1}', '[' * 2000 + '0' + ']' * 2000):
            path = self.path / 'bad.json'; path.write_text(raw)
            with self.assertRaises(costs.ReconciliationError):
                costs.read_json(path)

    def test_input_size_and_nonregular_input_rejected(self):
        path = self.path / 'large.json'; path.write_bytes(b' ' * (costs.MAX_INPUT_BYTES + 1))
        with self.assertRaises(costs.ReconciliationError):
            costs.read_json(path)
        fifo = self.path / 'fifo'; os.mkfifo(fifo)
        with self.assertRaises(costs.ReconciliationError):
            costs.read_json(fifo)

    def test_input_and_output_symlinks_and_parent_symlinks_rejected(self):
        source = self.save('source.json', snapshot())
        link = self.path / 'linked.json'; link.symlink_to(source)
        parent_link = self.path / 'directory-link'; parent_link.symlink_to(self.path, target_is_directory=True)
        for path in (link, parent_link / 'source.json'):
            with self.assertRaises(costs.ReconciliationError):
                costs.read_json(path)
        for path in (link, parent_link / 'out.json'):
            with self.assertRaises(costs.ReconciliationError):
                costs.write_json(path, build())

    def test_new_output_is_private_and_never_overwrites(self):
        output = self.path / 'out.json'
        costs.write_json(output, build())
        self.assertEqual(stat.S_IMODE(output.stat().st_mode), 0o600)
        original = output.read_bytes()
        with self.assertRaises(costs.ReconciliationError):
            costs.write_json(output, {'changed': True})
        self.assertEqual(output.read_bytes(), original)

    def test_parent_traversal_is_refused_before_normalization(self):
        with self.assertRaises(costs.ReconciliationError):
            costs.write_json(self.path / 'unused' / '..' / 'out.json', build())

    def test_input_hashes_are_actual_file_bytes_and_cli_is_offline(self):
        source = self.save('snapshot.json', snapshot())
        schedule = self.save('rates.json', rates())
        output = self.path / 'report.json'
        with patch('socket.socket', side_effect=AssertionError('network prohibited')), patch('sys.stdout', new=io.StringIO()):
            self.assertEqual(costs.main(['--input', str(source), '--rates', str(schedule), '--as-of', AT,
                                         '--max-age-seconds', '21600', '--out', str(output)]), 0)
        _, expected = costs.read_json(source)
        report = json.loads(output.read_text())
        self.assertEqual(report['provenance']['inputSha256'], expected)

    def test_cli_refusal_does_not_echo_bad_input(self):
        source = self.path / 'secret.json'; source.write_text('must-not-echo')
        schedule = self.save('rates.json', rates())
        with patch('sys.stderr', new=io.StringIO()) as error:
            code = costs.main(['--input', str(source), '--rates', str(schedule), '--as-of', AT,
                               '--max-age-seconds', '21600', '--out', str(self.path / 'report.json')])
        self.assertEqual(code, 2)
        self.assertNotIn('must-not-echo', error.getvalue())

    def test_cli_parse_errors_withhold_invalid_integer_unknown_option_and_missing_argument(self):
        base = ['--input', '/private/tmp/synthetic-input.json', '--rates', '/private/tmp/synthetic-rates.json',
                '--as-of', AT, '--max-age-seconds', '21600', '--out', '/private/tmp/synthetic-report.json']
        invalid_integer = list(base); invalid_integer[invalid_integer.index('21600')] = 'must-not-echo-invalid-integer'
        cases = [invalid_integer, base + ['--must-not-echo-option', 'must-not-echo-value'],
                 base + ['--input'], []]
        for arguments in cases:
            with self.subTest(arguments=arguments), patch('sys.stderr', new=io.StringIO()) as error, \
                    patch('sys.stdout', new=io.StringIO()) as output, patch.object(costs, 'read_json') as read:
                with self.assertRaises(SystemExit) as refusal:
                    costs.main(arguments)
                self.assertEqual(refusal.exception.code, 2)
                self.assertEqual(error.getvalue(), 'Backup reconciliation refused: invalid arguments; supplied values withheld.\n')
                self.assertEqual(output.getvalue(), '')
                self.assertNotIn('must-not-echo', error.getvalue())
                read.assert_not_called()

    def test_no_broad_or_secret_bearing_rate_source_urls(self):
        for url in ('https://evil.invalid/pricing', 'https://cloud.google.com/sql/pricing?key=sensitive',
                    'https://name:password@cloud.google.com/sql/pricing', 'https://cloud.google.com/arbitrary-sensitive-path',
                    'https://[bad', 'https://cloud.google.com/sql/pricing\n'):
            schedule = rates(); schedule['rates'][0]['source']['url'] = url
            with self.assertRaises(costs.ReconciliationError):
                build(schedule=schedule)


if __name__ == '__main__':
    unittest.main()
