"""Credential-free CLI integration: captured metadata to incremental-size review."""
from datetime import datetime, timedelta, timezone
import importlib.util
import json
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location(
    'collector_pipeline_fixtures', ROOT / 'test_collect_qualification_evidence.py')
FIXTURES = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(FIXTURES)


class QualificationBackupPipelineTests(unittest.TestCase):
    def pipeline(self, change=None):
        now = datetime.now(timezone.utc) - timedelta(seconds=2)
        observed = now.isoformat().replace('+00:00', 'Z')
        capture = FIXTURES.fixture()
        for name in ('instance', 'recovery'):
            capture['sql'][name]['observedAt'] = observed
        for name in ('backupPages', 'backupDetails'):
            for read in capture['sql'][name]:
                read['observedAt'] = observed
        capture['sql']['recovery']['body']['latestRecoveryTime'] = observed
        if change is not None:
            change(capture)
        # Rates and source timestamps are synthetic input, not a checked price.
        rates = {'schemaVersion': 1, 'kind': 'CloudSQLBackupRateSchedule',
                 'region': 'us-central1', 'currency': 'USD', 'unit': 'GiB-hour',
                 'rates': [{'backupLocation': 'us', 'usdPerGiBHour': '1',
                            'effectiveFrom': '2020-01-01T00:00:00Z',
                            'effectiveUntil': '2099-01-01T00:00:00Z',
                            'source': {'url': 'https://cloud.google.com/sql/pricing',
                                       'retrievedAt': observed}}]}
        with tempfile.TemporaryDirectory(prefix='qualification-backup-pipeline-') as temporary:
            directory = Path(temporary).resolve()
            source, price = directory / 'capture.json', directory / 'rates.json'
            collected, reconciled = directory / 'collected.json', directory / 'costs.json'
            source.write_text(json.dumps(capture))
            price.write_text(json.dumps(rates))
            first = subprocess.run(
                [sys.executable, '-B', str(ROOT / 'collect-qualification-evidence.py'),
                 '--input', str(source), '--out', str(collected)],
                capture_output=True, text=True, timeout=10)
            self.assertEqual(first.returncode, 0, first.stderr)
            evidence = json.loads(collected.read_bytes())
            second = subprocess.run(
                [sys.executable, '-B', str(ROOT / 'reconcile-backup-costs.py'),
                 '--input', str(collected), '--rates', str(price),
                 '--as-of', evidence['assessedAt'], '--max-age-seconds', '3600',
                 '--out', str(reconciled)],
                capture_output=True, text=True, timeout=10)
            self.assertEqual(second.returncode, 0, second.stderr)
            for output in (collected, reconciled):
                self.assertEqual(stat.S_IMODE(output.stat().st_mode), 0o600)
            result = json.loads(reconciled.read_bytes())
            return evidence, result

    def assert_gates_remain_open(self, evidence, result):
        self.assertEqual(evidence['inputOrigin'], 'imported')
        for key in ('nativeAttestation', 'profileQualified', 'coverageQualified',
                    'cutoverAuthorized', 'mutations'):
            self.assertFalse(evidence[key])
        for key in ('nativeQualification', 'fundingApproved', 'executionAuthorized',
                    'actualBillReconciled', 'retentionChangeAuthorized'):
            self.assertFalse(result[key])
        self.assertIsNone(result['actualBackupCostUsd'])
        self.assertIsNone(result['actualChargedByteHours'])
        self.assertIsNone(result['forecast'])

    def test_imported_increment_is_not_multiplied_by_retention_count(self):
        evidence, result = self.pipeline()
        snapshot = result['snapshots'][0]
        self.assertEqual(snapshot['policy'], {'pitrDays': 7, 'retainedBackups': 8})
        self.assertEqual(snapshot['completeListedMaximumBytesSum'], '1073741824')
        self.assertEqual(snapshot['listedBackups'], 1)
        self.assert_gates_remain_open(evidence, result)

    def test_missing_native_size_survives_both_clis_as_unknown(self):
        def remove_size(capture):
            capture['sql']['backupPages'][0]['body']['items'][0].pop('maxChargeableBytes')
            capture['sql']['backupDetails'][0]['body'].pop('maxChargeableBytes')
        evidence, result = self.pipeline(remove_size)
        snapshot = result['snapshots'][0]
        self.assertIsNone(snapshot['completeListedMaximumBytesSum'])
        self.assertIsNone(snapshot['backups'][0]['maxChargeableBytes'])
        self.assertIn('maximum-byte-size-missing', snapshot['backups'][0]['problems'])
        self.assert_gates_remain_open(evidence, result)

    def test_billing_denial_does_not_resurrect_cached_backup_evidence(self):
        def deny_instance(capture):
            capture['sql']['instance']['httpStatus'] = 403
            capture['sql']['instance']['body'] = {'error': {
                'message': 'SECRET_SENTINEL', 'details': [{'reason': 'BILLING_DISABLED'}]}}
        evidence, result = self.pipeline(deny_instance)
        snapshot = result['snapshots'][0]
        self.assertIsNone(snapshot['knownListedMaximumBytesSubtotal'])
        self.assertIsNone(snapshot['completeListedMaximumBytesSum'])
        self.assertIn('sql.instance.billing-disabled', evidence['gaps'])
        self.assertNotIn('SECRET_SENTINEL', json.dumps([evidence, result]))
        self.assert_gates_remain_open(evidence, result)


if __name__ == '__main__':
    unittest.main()
