"""Offline exceptional preflight proof; no provider, SQL, Render or AWS calls."""
import copy
import datetime as dt
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from urllib.parse import parse_qs, urlsplit

from test_render_delivery import FakeRender, Clock, SOURCE, OLD

SPEC = importlib.util.spec_from_file_location('preflight_controller', Path(__file__).with_name('render-broker-qualification.py'))
q = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(q)
d = q.d
ROOT = Path(__file__).resolve().parent.parent
NEW = 'job-' + 'f' * 20


class RetryTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.clock = Clock()
        self.clock.value = dt.datetime(2026, 11, 7, 20, tzinfo=dt.timezone.utc)
        self.fake = FakeRender(self.clock)
        self.a = q.read_json(ROOT/'scripts/render-broker-qualification-admission.json')
        binding = self.a['preflightFailureExemption']
        self.old = {'id': binding['jobId'], 'serviceId': q.SID, 'planId': q.PLAN,
            'startCommand': q.COMMAND, 'status': 'failed', 'createdAt': binding['createdAt'], 'finishedAt': binding['finishedAt']}
        messages = ['AGGRO_BROKER_BINARY_'+p.removeprefix('/app/')+':'+binding['inventory'][p] for p in q.PATHS]
        messages += ['AGGRO_BROKER_IDENTITY:verified', 'AGGRO_BROKER_FAIL:database']
        self.rows = [{'message': message, 'timestamp': binding['finishedAt'],
            'labels': [{'name':'resource','value':q.PREFLIGHT_JOB}, {'name':'type','value':'app'}]} for message in messages]
        self.detail = copy.deepcopy(self.old)
        self.prior = [self.old]
        self.new = None
        self.lost = False
        self.mutations = []
        self.has_more = False
        env = self.fake.env['broker']
        env.update(HISTORY_SOURCE='adder', NETWORK='mainnet', EVIDENCE_ARCHIVE_ENABLED='true',
            EVIDENCE_ARCHIVE_EVICTION_ENABLED='false', EVIDENCE_ARCHIVE_PREFIX='evidence/',
            EVIDENCE_ARCHIVE_BUCKET=self.a['evidenceBucket'], AWS_REGION='us-east-2',
            AWS_ROLE_ARN='arn:aws:iam::374315430813:role/aggro-render-broker',
            DATABASE_URL='postgres://aggro_render_broker_login:offline@'+d.DATABASE+'/aggro',
            SERVICE_CA_FILE='/etc/secrets/ca.pem', SERVICE_CERT_FILE='/etc/secrets/service.pem', SERVICE_KEY_FILE='/etc/secrets/service.key')
        for prefix, field in (('UTXORPC','utxorpcURL'), ('OGMIOS','ogmiosURL'), ('KUPO','kupoURL')):
            env[prefix+'_URL'], env[prefix+'_API_KEY'] = self.a[field], 'offline'
        inventory = {p: 'a'*64 for p in q.PATHS}
        inventory['/app/qualify-broker'] = q.sha((ROOT/'scripts/render-broker-qualification-remote.sh').read_bytes())
        self.delivery = d.Delivery(SOURCE, OLD.split('@')[1], 'sha256:'+'4'*64,
            Path(self.tmp.name)/'receipts', api=self.api, clock=self.clock, sleep=self.clock.sleep)
        self.worker = q.Qualification(self.delivery, self.a, inventory, ROOT, clock=self.clock, sleep=self.clock.sleep)

    def api(self, method, path, body=None):
        if method != 'GET':
            self.mutations.append((method,path,copy.deepcopy(body)))
            self.assertEqual((method,path,body), ('POST',q.PREFIX,{'startCommand':q.COMMAND,'planId':q.PLAN}))
            self.new = {**self.old, 'id': NEW, 'createdAt': self.clock().isoformat(),
                'finishedAt': self.clock().isoformat(), 'status': 'failed'}
            if self.lost:
                raise TimeoutError('suppressed')
            return copy.deepcopy(self.new)
        if path == q.PREFIX+'?limit=100':
            return [{'job':copy.deepcopy(job)} for job in self.prior + ([self.new] if self.new else [])]
        if path == q.PREFIX+'/'+q.PREFLIGHT_JOB:
            return copy.deepcopy(self.detail)
        if path == q.PREFIX+'/'+NEW:
            return copy.deepcopy(self.new)
        if path.startswith('/logs?'):
            resource = parse_qs(urlsplit(path).query)['resource'][0]
            return {'hasMore':self.has_more,'logs':copy.deepcopy(self.rows) if resource == q.PREFLIGHT_JOB else []}
        return self.fake(method,path,body)

    def reject_without_mutation(self):
        with self.assertRaises(Exception):
            self.worker.execute(lambda: None)
        self.assertEqual(self.mutations, [])
        self.assertIsNone(self.worker.exempted_preflight_job)

    def test_exact_old_failure_can_use_one_new_opportunity_but_failed_broker_is_not_success(self):
        with self.assertRaises(q.Refused):
            self.worker.execute(lambda: None)
        self.assertEqual(len(self.mutations), 1)
        self.assertEqual(self.worker.exempted_preflight_job, q.PREFLIGHT_JOB)
        self.assertEqual(self.old['status'], 'failed')
        self.assertFalse((self.delivery.root/'verified.json').exists())
        self.assertTrue((self.delivery.root/'prior-preflight-exempted.json').exists())

    def test_lost_post_reconciliation_ignores_only_verified_old_id(self):
        self.lost = True
        with self.assertRaises(q.Refused):
            self.worker.execute(lambda: None)
        self.assertEqual(len(self.mutations), 1)
        self.assertEqual(self.worker.job, NEW)
        created = q.read_json(self.delivery.root/'job-created.json')
        self.assertEqual(created['jobId'], NEW)
        self.assertTrue(created['reconciled'])

    def test_broker_failure_cannot_be_exempted(self):
        self.rows[-1]['message'] = 'AGGRO_BROKER_FAIL:broker'
        self.reject_without_mutation()

    def test_extra_nonreceipt_row_blocks(self):
        self.rows.append({**self.rows[-1], 'message':'unexpected'})
        self.reject_without_mutation()

    def test_wrong_hash_blocks(self):
        self.rows[0]['message'] = 'AGGRO_BROKER_BINARY_backend:'+'0'*64
        self.reject_without_mutation()

    def test_wrong_native_id_blocks(self):
        self.detail['id'] = NEW
        self.reject_without_mutation()

    def test_wrong_resource_blocks(self):
        self.rows[0]['labels'][0]['value'] = NEW
        self.reject_without_mutation()

    def test_wrong_timestamp_blocks(self):
        self.rows[0]['timestamp'] = '2026-11-07T18:31:00Z'
        self.reject_without_mutation()

    def test_incomplete_log_page_blocks(self):
        self.has_more = True
        self.reject_without_mutation()

    def test_duplicate_prior_id_blocks(self):
        self.prior.append(copy.deepcopy(self.old))
        self.reject_without_mutation()

    def test_second_attempt_blocks_even_when_terminal(self):
        self.prior.append({**self.old, 'id':NEW})
        self.reject_without_mutation()

    def test_unverified_old_is_not_ignored_during_reconciliation(self):
        self.worker.command = q.COMMAND
        self.worker.issued = self.clock()
        with self.assertRaises(q.Refused):
            self.worker.reconcile()
        self.assertEqual(self.mutations, [])
        self.assertIsNone(self.worker.job)

    def test_wrong_historical_script_descriptor_is_rejected_without_history_or_io(self):
        binding = copy.deepcopy(self.a['preflightFailureExemption'])
        binding['inventory']['/app/qualify-broker'] = '0'*64
        with self.assertRaises(q.Refused):
            q.preflight_failure_binding(binding)
        self.assertEqual(self.mutations, [])

    def test_previous_reserve_cannot_be_dropped(self):
        self.a['budget']['ledgerBeforeUSD'] = '46.2555575886'
        path = Path(self.tmp.name)/'bad-admission.json'
        path.write_text(json.dumps(self.a))
        with self.assertRaises(q.Refused):
            q.admission(path, True, self.clock())


if __name__ == '__main__':
    unittest.main()
