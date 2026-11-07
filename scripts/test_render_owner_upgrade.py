"""Offline only: exact lifecycle, lost responses and secret-safe evidence."""
import copy
import datetime as dt
import importlib.util
import io
import json
import os
from pathlib import Path
import signal
import tempfile
import unittest
from unittest.mock import patch

import render_owner_upgrade as u

spec = importlib.util.spec_from_file_location('delivery_upgrade_tests', Path(__file__).with_name('render-delivery.py'))
d = importlib.util.module_from_spec(spec)
spec.loader.exec_module(d)
SECRET = 'OWNER_SECRET_DO_NOT_PERSIST'
OLD = u.IMAGE + '1' * 64
NEW = u.IMAGE + '2' * 64
PLATFORM = 'sha256:' + '3' * 64
SID = 'crn-' + 'a' * 20
DEP = 'dep-' + 'b' * 20
RUN = SID + '-1794050000'
ARTIFACT = b'-- synthetic review fixture; never executable\n'


class Fake:
    def __init__(self, root):
        self.now = dt.datetime(2026, 11, 7, 14, tzinfo=dt.timezone.utc)
        self.root, self.image, self.platform = root, NEW, PLATFORM
        self.before = {'broker': {'image': OLD, 'platform': 'sha256:' + '4' * 64, 'name': 'nft-market-broker', 'deployId': 'dep-' + 'c' * 20}}
        self.calls, self.checked = [], 0
        self.service = self.body = None
        self.triggered = self.removed = False
        self.fault = None
        self.log_rows = None
        self.created_time = self.now.isoformat()
        self.created_get_time = self.created_time
        self.latest_status = 'live'
        self.status = 'successful'
        self.post_calls = self.deletes = self.triggers = 0

    def clock(self): return self.now
    def sleep(self, seconds): self.now += dt.timedelta(seconds=seconds)
    def unchanged_database(self): self.checked += 1
    def unchanged(self, *args): self.checked += 1
    def latest(self, *args): return {'status': 'live'}
    def receipt(self, name, value): d.write_receipt(self.root / (name + '.json'), value)

    def rows(self):
        def row(message, instance=True):
            labels = [{'name': 'resource', 'value': SID}, {'name': 'type', 'value': 'app'}]
            if instance: labels.append({'name': 'instance', 'value': SID + '-abc12'})
            return {'message': message, 'timestamp': self.now.isoformat(), 'labels': labels}
        receipt = {'upgrade': u.UPGRADE, 'artifactSHA256': self.admission['artifactSHA256'], 'applied': True, 'baseIdentity': 'aggro-render-v1', 'tradingEnabled': False}
        return [row(u.START, False), row(json.dumps(receipt)), row(u.END, False)]

    def events(self):
        if not self.triggered: return []
        return [{'event': {'serviceId': SID, 'type': kind, 'timestamp': self.now.isoformat(), 'details': {'cronJobRunId': RUN, 'status': self.status}}} for kind in ('cron_job_run_started', 'cron_job_run_ended')]

    def api(self, method, path, body=None):
        self.calls.append((method, path))  # Never retain raw secret-bearing requests.
        if path.startswith('/services?'):
            return [] if self.service is None else [{'service': copy.deepcopy(self.service)}]
        if path.startswith('/env-groups?'): return []
        if path == '/postgres/' + u.DATABASE + '/connection-info':
            return {'internalConnectionString': 'postgresql://aggro_owner:' + SECRET + '@' + u.DATABASE + '/aggro', 'password': SECRET, 'externalConnectionString': SECRET}
        if path == '/services' and method == 'POST':
            self.post_calls += 1
            self.body = copy.deepcopy(body)  # Only in the in-memory mock transport.
            self.service = {'id': SID, 'name': body['name'], 'ownerId': body['ownerId'], 'environmentId': body['environmentId'], 'createdAt': self.created_time, 'type': body['type'], 'imagePath': body['image']['imagePath'], 'registryCredential': {'id': u.REGISTRY}, 'autoDeployTrigger': 'off', 'serviceDetails': copy.deepcopy(body['serviceDetails'])}
            if self.fault == 'create-absent': self.service = None
            if self.fault in ('create-lost', 'create-absent'): raise RuntimeError(SECRET)
            return {'service': copy.deepcopy(self.service), 'deployId': DEP}
        if path == '/services/' + SID:
            if method == 'DELETE':
                self.deletes += 1
                if self.fault != 'delete-retained': self.service = None
                if self.fault in ('delete-lost', 'delete-retained'): raise RuntimeError(SECRET)
                return None
            result = copy.deepcopy(self.service)
            if result: result['createdAt'] = self.created_get_time
            return result
        if path.startswith('/services/' + SID + '/env-vars'):
            values = copy.deepcopy(self.body['envVars'])
            if self.fault == 'extra-env': values.append({'key': 'RENDER_API_KEY', 'value': SECRET})
            return [{'envVar': x} for x in values]
        if path.startswith('/services/' + SID + '/secret-files'):
            files = copy.deepcopy(self.body['secretFiles'])
            if self.fault == 'secret-drift': files[0]['content'] = files[0]['content'].replace(SECRET, 'CHANGED')
            return [{'secretFile': x} for x in files]
        if path.startswith('/services/' + SID + '/deploys'):
            dep = {'id': DEP, 'status': self.latest_status, 'createdAt': self.created_time, 'image': {'ref': '', 'sha': PLATFORM}}
            return [{'deploy': dep}] if '?' in path else dep
        if path.startswith('/services/' + SID + '/events'):
            return self.events()
        if path == '/cron-jobs/' + SID + '/runs':
            if method == 'POST':
                self.triggers += 1
                self.triggered = self.fault != 'trigger-absent'
                if self.fault in ('trigger-lost', 'trigger-absent'): raise RuntimeError(SECRET)
                return {'id': RUN}
            return None
        if path.startswith('/logs?'):
            return {'hasMore': False, 'logs': self.log_rows if self.log_rows is not None else self.rows()}
        raise AssertionError((method, path))


class UpgradeTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.out = self.root / 'receipts'; self.out.mkdir()
        self.fake = Fake(self.out)
        self.env = patch.dict(os.environ, {'GITHUB_RUN_ID': '1234567', 'GITHUB_RUN_ATTEMPT': '1'})
        self.env.start(); self.addCleanup(self.env.stop)
        self.admission = {'upgrade': u.UPGRADE, 'artifactPath': u.ARTIFACT, 'artifactSHA256': u.hashlib.sha256(ARTIFACT).hexdigest(), 'previousImage': OLD, 'previousPlatform': 'sha256:' + '4' * 64, 'budget': {'quotedAt': self.fake.now.isoformat(), 'priorUSD': '40', 'reservationUSD': '2', 'starterHourlyUSD': '0.0097'}}
        self.fake.admission = self.admission

    def prepare(self):
        p = self.root / u.ARTIFACT; p.parent.mkdir(parents=True); p.write_bytes(ARTIFACT)
        p = self.root / 'scripts/render-owner-upgrade-admission.json'; p.parent.mkdir(); p.write_text(json.dumps(self.admission))

    def run_stage(self):
        u.stage(self.fake, d.require, d.timestamp, d.strict_json, self.root)

    def assert_redacted(self):
        for p in self.out.glob('*.json'):
            self.assertNotIn(SECRET, p.read_text())
            self.assertNotIn('postgresql://', p.read_text())

    def test_absent_is_dormant_without_native_access(self):
        self.run_stage(); self.assertEqual(self.fake.calls, [])
        self.assertFalse(json.loads((self.out / 'owner-upgrade-dormant.json').read_text())['ownerAccessed'])

    def test_exact_success_cleanup_and_no_production_mutations(self):
        self.prepare(); self.run_stage()
        self.assertEqual((self.fake.post_calls, self.fake.triggers, self.fake.deletes), (1, 1, 1))
        self.assertIsNone(self.fake.service)
        self.assertTrue(all(method == 'GET' or path in ('/services', '/services/' + SID, '/cron-jobs/' + SID + '/runs') for method, path in self.fake.calls))
        self.assertGreaterEqual(self.fake.checked, 6)
        self.assertEqual(self.fake.body['serviceDetails']['envSpecificDetails']['dockerCommand'], u.COMMAND)
        self.assertNotIn('RENDER_API_KEY', str(self.fake.body))
        self.assertEqual(set(x['name'] for x in self.fake.body['secretFiles']), {'database-owner.url'})
        self.assertTrue(json.loads((self.out / 'owner-upgrade-cleanup.json').read_text())['complete'])
        self.assertTrue((self.out / 'owner-upgrade-sql-accepted.json').exists())
        self.assert_redacted()

    def test_present_unarmed_wrong_hash_prior_or_budget_refuse_before_owner_access(self):
        for field, value in [('artifactSHA256', None), ('artifactSHA256', 'f' * 64), ('previousImage', u.IMAGE + '9' * 64), ('previousPlatform', None), ('budget', None)]:
            with self.subTest(field=field, value=value), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp); (root / u.ARTIFACT).parent.mkdir(parents=True); (root / u.ARTIFACT).write_bytes(ARTIFACT)
                (root / 'scripts').mkdir(); a = copy.deepcopy(self.admission); a[field] = value
                (root / 'scripts/render-owner-upgrade-admission.json').write_text(json.dumps(a))
                with self.assertRaises(d.Refused): u.stage(self.fake, d.require, d.timestamp, d.strict_json, root)
                self.assertEqual(self.fake.calls, [])

    def test_stale_or_excess_budget_refuses(self):
        self.admission['budget']['priorUSD'] = '49'; self.prepare()
        with self.assertRaisesRegex(d.Refused, 'upgrade_budget'): self.run_stage()
        self.assertEqual(self.fake.calls, [])

    def test_create_lost_response_reconciles_owned_deletion_without_retry(self):
        self.prepare(); self.fake.fault = 'create-lost'
        with self.assertRaises(RuntimeError): self.run_stage()
        self.assertEqual((self.fake.post_calls, self.fake.triggers, self.fake.deletes), (1, 0, 1)); self.assert_redacted()

    def test_unknown_create_absence_is_not_confirmed_cleanup(self):
        self.prepare(); self.fake.fault = 'create-absent'
        with self.assertRaisesRegex(d.Refused, 'upgrade_create_unresolved'): self.run_stage()
        self.assertFalse(json.loads((self.out / 'owner-upgrade-cleanup.json').read_text())['complete'])
        self.assertEqual(self.fake.post_calls, 1)

    def test_trigger_lost_response_reconciles_unique_run_and_preserves_receipt(self):
        self.prepare(); self.fake.fault = 'trigger-lost'; self.run_stage()
        self.assertEqual(self.fake.triggers, 1)
        self.assertTrue((self.out / 'owner-upgrade-trigger-reconciled.json').exists()); self.assert_redacted()

    def test_trigger_unresolved_is_not_retried(self):
        self.prepare(); self.fake.fault = 'trigger-absent'
        with self.assertRaisesRegex(d.Refused, 'upgrade_trigger_unresolved'): self.run_stage()
        self.assertEqual((self.fake.triggers, self.fake.deletes), (1, 1))
        self.assertFalse((self.out / 'owner-upgrade-sql-accepted.json').exists())

    def test_lost_delete_response_requires_absence_without_repeating_delete(self):
        self.prepare(); self.fake.fault = 'delete-lost'; self.run_stage()
        self.assertEqual(self.fake.deletes, 1)
        self.assertTrue(json.loads((self.out / 'owner-upgrade-cleanup.json').read_text())['complete'])

    def test_delete_failure_blocks_delivery(self):
        self.prepare(); self.fake.fault = 'delete-retained'
        with self.assertRaisesRegex(d.Refused, 'upgrade_delete_unresolved'): self.run_stage()
        self.assertFalse(json.loads((self.out / 'owner-upgrade-cleanup.json').read_text())['complete'])
        self.assertEqual(self.fake.deletes, 1)

    def test_environment_and_secret_drift_refuse_before_trigger_but_cleanup(self):
        for fault in ('extra-env', 'secret-drift'):
            with self.subTest(fault=fault):
                controller = u.Controller(self.fake, self.admission, d.require, d.timestamp, d.strict_json)
                self.fake.fault = fault
                with self.assertRaises(d.Refused): controller.run()
                self.assertEqual(self.fake.triggers, 0); self.assertIsNone(self.fake.service)
                for p in self.out.glob('*.json'): p.unlink()

    def test_pending_deploy_is_bounded_and_removed(self):
        self.prepare(); self.fake.latest_status = 'build_in_progress'
        with self.assertRaisesRegex(d.Refused, 'upgrade_deployment_timeout'): self.run_stage()
        self.assertEqual(self.fake.triggers, 0); self.assertIsNone(self.fake.service)

    def test_failed_run_retains_safe_terminal_before_cleanup(self):
        self.prepare(); self.fake.status = 'unsuccessful'
        with self.assertRaisesRegex(d.Refused, 'upgrade_run_or_log_failure'): self.run_stage()
        self.assertTrue((self.out / 'owner-upgrade-terminal.json').exists())
        self.assertTrue((self.out / 'owner-upgrade-log-observation-0.json').exists())
        self.assertIsNone(self.fake.service); self.assert_redacted()

    def test_unknown_canary_log_is_not_retained_or_accepted(self):
        self.prepare(); self.fake.log_rows = self.fake.rows(); self.fake.log_rows[1]['message'] = SECRET
        with self.assertRaisesRegex(d.Refused, 'upgrade_run_or_log_failure'): self.run_stage()
        self.assertFalse((self.out / 'owner-upgrade-sql-accepted.json').exists()); self.assert_redacted()

    def test_wrong_receipt_identity_or_attribution_refuses(self):
        self.prepare(); self.fake.log_rows = self.fake.rows()
        self.fake.log_rows[1]['labels'][0]['value'] = 'crn-' + 'z' * 20
        with self.assertRaisesRegex(d.Refused, 'upgrade_log_attribution'): self.run_stage()
        self.assertIsNone(self.fake.service); self.assert_redacted()

    def test_nanosecond_create_rounding_binds_exact_microsecond(self):
        self.prepare(); self.fake.created_time = '2026-11-07T14:00:00.132504925Z'; self.fake.created_get_time = '2026-11-07T14:00:00.132505Z'
        self.run_stage()

    def test_recreated_timestamp_does_not_authorize_deletion(self):
        self.prepare(); self.fake.created_get_time = '2026-11-07T14:00:00.000001Z'
        with self.assertRaisesRegex(d.Refused, 'upgrade_resource_replaced'): self.run_stage()
        self.assertEqual(self.fake.deletes, 0)

    def test_signal_after_create_cleans_owned_resource(self):
        self.prepare(); original = self.fake.api
        def signal_after_create(method, path, body=None):
            value = original(method, path, body)
            if method == 'POST' and path == '/services': os.kill(os.getpid(), signal.SIGTERM)
            return value
        self.fake.api = signal_after_create
        with self.assertRaisesRegex(d.Refused, 'upgrade_interrupted'): self.run_stage()
        self.assertIsNone(self.fake.service); self.assertEqual(self.fake.deletes, 1)

    def test_stale_budget_never_reads_owner(self):
        self.admission['budget']['quotedAt'] = (self.fake.now - dt.timedelta(hours=2)).isoformat()
        self.prepare()
        with self.assertRaisesRegex(d.Refused, 'upgrade_budget_stale'): self.run_stage()
        self.assertEqual(self.fake.calls, [])

    def test_cross_target_owner_url_refuses_before_create(self):
        self.prepare(); original = self.fake.api
        def wrong_target(method, path, body=None):
            value = original(method, path, body)
            if path.endswith('/connection-info'):
                value['internalConnectionString'] = value['internalConnectionString'].replace(u.DATABASE, 'other-host')
            return value
        self.fake.api = wrong_target
        with self.assertRaisesRegex(d.Refused, 'upgrade_owner_identity'): self.run_stage()
        self.assertEqual(self.fake.post_calls, 0); self.assert_redacted()

    def test_duplicate_receipt_and_modified_wrappers_are_rejected(self):
        self.prepare(); self.fake.log_rows = self.fake.rows()
        self.fake.log_rows.insert(2, copy.deepcopy(self.fake.log_rows[1]))
        with self.assertRaisesRegex(d.Refused, 'upgrade_duplicate_receipt'): self.run_stage()
        self.assertIsNone(self.fake.service)

    def test_lost_trigger_ambiguous_runs_are_not_replayed(self):
        self.prepare(); self.fake.fault = 'trigger-lost'; events = self.fake.events
        def ambiguous():
            rows = events()
            if rows: rows[1]['event']['details']['cronJobRunId'] = SID + '-123'
            return rows
        self.fake.events = ambiguous
        with self.assertRaisesRegex(d.Refused, 'upgrade_trigger_ambiguous'): self.run_stage()
        self.assertEqual((self.fake.triggers, self.fake.deletes), (1, 1))

    def test_delivery_main_redacts_unexpected_upgrade_exception(self):
        failure = type('Failure', (), {'completed': {}, 'receipt': lambda *a: None,
            'run': lambda *a: (_ for _ in ()).throw(RuntimeError(SECRET))})()
        with patch.object(d, 'context'), patch.object(d, 'ci_gate'), patch.object(d, 'manifest', return_value=PLATFORM), patch.object(d, 'Delivery', return_value=failure), patch('sys.argv', ['delivery', 'deploy', '--source', 'a'*40, '--digest', 'sha256:'+'2'*64, '--manifest', 'unused']), patch('sys.stderr', new_callable=io.StringIO) as output:
            self.assertEqual(d.main(), 1)
            self.assertNotIn(SECRET, output.getvalue())
            self.assertIn('unexpected_failure', output.getvalue())

    def test_previous_owned_upgrade_blocks_a_new_attempt(self):
        self.prepare(); original = self.fake.api
        def stranded(method, path, body=None):
            if path.startswith('/services?') and 'name=' not in path:
                return [{'service': {'name': 'nft-market-owner-upgrade-1111-1'}}]
            return original(method, path, body)
        self.fake.api = stranded
        with self.assertRaisesRegex(d.Refused, 'upgrade_previous_resource_requires_cleanup'): self.run_stage()
        self.assertEqual(self.fake.post_calls, 0)
        self.assertFalse(any(path.endswith('/connection-info') for _, path in self.fake.calls))

    def test_request_accepts_empty_204_and_only_get_404(self):
        response = unittest.mock.MagicMock(); response.__enter__.return_value = response
        response.status = 204; response.read.return_value = b''
        with patch.object(d.urllib.request, 'build_opener') as opener:
            opener.return_value.open.return_value = response
            self.assertIsNone(d.request('DELETE', 'https://example.invalid', expected=204))
        error = d.urllib.error.HTTPError('https://example.invalid', 404, '', {}, io.BytesIO(b''))
        with patch.object(d.urllib.request, 'build_opener') as opener:
            opener.return_value.open.side_effect = error
            self.assertIsNone(d.request('GET', 'https://example.invalid', allow_missing=True))


if __name__ == '__main__': unittest.main()
