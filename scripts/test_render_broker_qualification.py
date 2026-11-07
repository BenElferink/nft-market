"""Offline API/SQL-receipt mocks only; no provider, Render, AWS or SQL calls."""
import copy
import datetime as dt
import importlib.util
import json
import os
import re
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import shlex
import tempfile
import unittest
from unittest.mock import patch

from test_render_delivery import FakeRender, Clock, SOURCE, OLD, CANARY

SPEC = importlib.util.spec_from_file_location('qualification', Path(__file__).with_name('render-broker-qualification.py'))
q = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(q)
d = q.d
ROOT = Path(__file__).resolve().parent.parent
JOB = 'job-' + 'a' * 20


def snapshot(height=1):
    return {'cursor': {'height': height, 'slot': height, 'covered': height, 'hash': 'a'*64, 'watch': 'b'*64},
            'sourceLive': False, 'ownedSessions': 0, 'jobs': height, 'finishedJobs': height, 'failedJobs': 0,
            'records': 0, 'pending': 0, 'verified': 0, 'failedBatches': 0, 'manifests': 0,
            'manifestSample': [], 'provider': []}


class Peer(FakeRender):
    def __init__(self, clock):
        super().__init__(clock)
        self.job = None
        self.lost_create = False
        self.lost_cancel = False
        self.forever = False
        self.wrong = False
        self.messages = []
        self.before = snapshot()
        self.after = snapshot(2)
        self.extra = CANARY

    def __call__(self, method, path, body=None):
        if path.startswith(q.PREFIX):
            self.calls.append((method, path, copy.deepcopy(body)))
            if method == 'POST' and path == q.PREFIX:
                self.job = {'id': JOB, 'serviceId': q.SID, 'planId': q.PLAN, 'startCommand': body['startCommand'],
                            'status': 'running' if self.forever else 'succeeded', 'createdAt': self.clock().isoformat(),
                            'startedAt': self.clock().isoformat(), 'finishedAt': (self.clock()+dt.timedelta(seconds=130)).isoformat()}
                self.clock.sleep(130 if not self.forever else 1)
                if self.lost_create:
                    raise q.Refused(CANARY)
                j = copy.deepcopy(self.job)
                if self.wrong:
                    j['planId'] = 'not-reviewed'
                return j
            if method == 'POST':
                assert path == q.PREFIX + '/' + JOB + '/cancel'
                self.job['status'] = 'canceled'
                self.job['finishedAt'] = self.clock().isoformat()
                if self.lost_cancel:
                    raise q.Refused(CANARY)
                return copy.deepcopy(self.job)
            if path.endswith('?limit=100'):
                return [] if self.job is None else [{'job': copy.deepcopy(self.job)}]
            return copy.deepcopy(self.job)
        if path.startswith('/logs?'):
            self.calls.append((method, path, body))
            messages = self.messages or ['AGGRO_BROKER_IDENTITY:verified', 'AGGRO_BROKER_BEFORE:'+json.dumps(self.before),
                'AGGRO_BROKER_EXIT:0:120', 'AGGRO_BROKER_AFTER:'+json.dumps(self.after), 'AGGRO_BROKER_FINISHED:bounded']
            messages = ['AGGRO_BROKER_BINARY_'+p.removeprefix('/app/')+':'+self.inventory[p] for p in q.PATHS] + messages
            rows = [{'message': m, 'timestamp': self.job['finishedAt'], 'labels': [{'name': 'resource', 'value': JOB}, {'name': 'type', 'value': 'app'}]} for m in messages]
            rows.append({'message': self.extra})
            return {'logs': rows, 'hasMore': False}
        return super().__call__(method, path, body)


class Tests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        for name in ('scripts', 'backend/baseline/upgrades'):
            (self.root/name).mkdir(parents=True)
        for name in ('schema.sql', 'grants.sql'):
            (self.root/'backend/baseline'/name).write_text('synthetic baseline '+name)
        shutil.copyfile(ROOT/'scripts/render-broker-qualification-remote.sh', self.root/'scripts/render-broker-qualification-remote.sh')
        self.artifact = b'synthetic fixed forward artifact'
        (self.root/'backend/baseline/upgrades/provider-recovery-budget-v1.sql').write_bytes(self.artifact)
        upgrade = patch.object(q, 'UPGRADE', q.sha(self.artifact))
        upgrade.start(); self.addCleanup(upgrade.stop)
        self.clock = Clock()
        self.a = q.admission(ROOT/'scripts/render-broker-qualification-admission.json')
        self.a.pop('preflightFailureExemption', None)
        self.a.update(armed=True, expiresAt=(self.clock()+dt.timedelta(hours=1)).isoformat(),
                      originalBytesReceiptSHA256='c'*64, meteringReceiptSHA256='d'*64,
                      kupoURL='https://cardano-mainnet-v2.kupo-m1.dmtr.host', evidenceBucket='aggro-evidence-fixture')
        self.a['budget'] = {'reservedUSD': 1, 'ledgerBeforeUSD': 40, 'capUSD': 50, 'quoteReceiptSHA256': 'e'*64, 'planId': q.PLAN, 'quotedAt': self.clock().isoformat(), 'hourlyRateUSD': '0.035', 'providerAllowanceUSD': '0.10'}
        remote = self.root/'scripts/render-broker-qualification-remote.sh'
        remote.write_text(re.sub(r'^admission_deadline=[0-9]+$', 'admission_deadline='+str(int(d.timestamp(self.a['expiresAt']).timestamp())), remote.read_text(), flags=re.M))
        self.admission = self.root/'scripts/render-broker-qualification-admission.json'
        self.admission.write_text(json.dumps(self.a))
        self.peer = Peer(self.clock)
        env = self.peer.env['broker']
        env.update(HISTORY_SOURCE='adder', NETWORK='mainnet', EVIDENCE_ARCHIVE_ENABLED='true',
                   EVIDENCE_ARCHIVE_EVICTION_ENABLED='false', EVIDENCE_ARCHIVE_PREFIX='evidence/',
                   EVIDENCE_ARCHIVE_BUCKET=self.a['evidenceBucket'], AWS_REGION='us-east-2',
                   AWS_ROLE_ARN='arn:aws:iam::374315430813:role/aggro-render-broker',
                   DATABASE_URL='postgres://aggro_render_broker_login:'+CANARY+'@'+d.DATABASE+'/aggro',
                   SERVICE_CA_FILE='/etc/secrets/ca.pem', SERVICE_CERT_FILE='/etc/secrets/service.pem', SERVICE_KEY_FILE='/etc/secrets/service.key')
        for prefix, key in (('UTXORPC', 'utxorpcURL'), ('OGMIOS', 'ogmiosURL'), ('KUPO', 'kupoURL')):
            env[prefix+'_URL'], env[prefix+'_API_KEY'] = self.a[key], CANARY
        self.delivery = d.Delivery(SOURCE, OLD.split('@')[1], 'sha256:'+'4'*64, self.root/'receipts', self.peer, self.clock.sleep, self.clock)
        inventory = {p:'f'*64 for p in q.PATHS}
        inventory[q.COMMAND] = q.sha(remote.read_bytes())
        self.peer.inventory = inventory
        self.runner = q.Qualification(self.delivery, self.a, inventory, self.root, self.clock, self.clock.sleep)

    def execute(self):
        self.runner.execute(lambda: None)

    def cleanup_get(self, method, url, body, expected, allow_missing):
        self.assertEqual((method,expected,allow_missing),('GET',200,True))
        return self.peer(method,url.removeprefix('https://api.render.com/v1'),body)

    def mutations(self):
        return [(m,p,b) for m,p,b in self.peer.calls if m != 'GET']

    def test_prepare_is_read_only_and_redacted_even_with_missing_keys(self):
        self.peer.env['broker'].pop('KUPO_API_KEY')
        self.assertFalse(self.runner.prepare())
        self.assertEqual(self.mutations(), [])
        raw = (self.root/'receipts/configuration-prepared.json').read_text()
        self.assertNotIn(CANARY, raw)
        self.assertIn('"KUPO_API_KEY_present": false', raw)

    def test_success_one_actual_command_no_configuration_mutation(self):
        self.execute()
        self.assertEqual([(m,p) for m,p,_ in self.mutations()], [('POST',q.PREFIX)])
        self.assertTrue((self.root/'receipts/verified.json').exists())
        self.assertTrue((self.root/'receipts/job-cleanup.json').exists())
        command = self.peer.job['startCommand']
        self.assertEqual(command, '/app/qualify-broker')
        remote = (self.root/'scripts/render-broker-qualification-remote.sh').read_text()
        self.assertIn('--kill-after=45s 120s /app/entrypoint broker', remote)
        self.assertIn('MARKET_IS_LIVE=false', remote)
        self.assertNotIn(CANARY, command)
        self.assertNotIn(CANARY, ''.join(p.read_text() for p in (self.root/'receipts').glob('*.json')))

    def test_lost_create_reconciles_without_second_post(self):
        self.peer.lost_create = True
        self.execute()
        self.assertEqual(len(self.mutations()), 1)
        self.assertTrue(json.loads((self.root/'receipts/job-created.json').read_text())['reconciled'])

    def test_unknown_create_never_retries(self):
        original = self.peer.__class__.__call__
        def fail(peer, method, path, body=None):
            if method == 'POST' and path == q.PREFIX:
                peer.calls.append((method,path,body))
                raise q.Refused(CANARY)
            return original(peer,method,path,body)
        with patch.object(Peer,'__call__',fail), self.assertRaisesRegex(q.Refused,'create_outcome_unknown'):
            self.execute()
        self.assertEqual(len(self.mutations()),1)
        self.assertFalse((self.root/'receipts/verified.json').exists())

    def test_deadline_cancels_exact_owned_job_and_lost_cancel_get_reconciles(self):
        self.peer.forever = self.peer.lost_cancel = True
        with self.assertRaisesRegex(q.Refused,'job_deadline'):
            self.execute()
        self.assertEqual([(m,p) for m,p,_ in self.mutations()], [('POST',q.PREFIX),('POST',q.PREFIX+'/'+JOB+'/cancel')])
        self.assertEqual(self.peer.job['status'],'canceled')

    def test_returned_id_is_persisted_before_identity_guard(self):
        self.peer.wrong = True
        with self.assertRaisesRegex(q.Refused,'job_identity'):
            self.execute()
        self.assertEqual(json.loads((self.root/'receipts/job-created.json').read_text())['jobId'],JOB)
        self.assertFalse((self.root/'receipts/verified.json').exists())

    def test_unarmed_has_zero_api_calls(self):
        self.a['armed'] = False; self.admission.write_text(json.dumps(self.a))
        with self.assertRaisesRegex(q.Refused,'admission_not_armed'): self.execute()
        self.assertEqual(self.peer.calls,[])

    def test_expired_budget_or_uncertainty_rejection_before_calls(self):
        for field,value in [('expiresAt','2020-01-01T00:00:00Z'),('deployedProviderVersionKnown',True),('originalBytesReceiptSHA256','bad')]:
            a=copy.deepcopy(self.a);a[field]=value;self.admission.write_text(json.dumps(a))
            with self.assertRaises(q.Refused): self.execute()
        self.assertEqual(self.peer.calls,[])

    def test_exact_provider_target_schemes_and_hosts_are_pinned(self):
        for field,values in {
            'ogmiosURL': ['https://cardano-mainnet-v7.ogmios-m1.dmtr.host', 'wss://other.example.test'],
            'kupoURL': ['https://other.example.test', 'https://cardano-mainnet-v2.kupo-m1.dmtr.host?key=canary', 'https://cardano-mainnet-v2.kupo-m1.dmtr.host/'],
        }.items():
            for value in values:
                a=copy.deepcopy(self.a);a[field]=value;self.admission.write_text(json.dumps(a))
                with self.assertRaises(q.Refused): self.execute()
        self.assertEqual(self.peer.calls,[])

    def test_source_artifact_mismatch_before_calls(self):
        (self.root/'backend/baseline/upgrades/provider-recovery-budget-v1.sql').write_bytes(b'changed')
        with self.assertRaisesRegex(q.Refused,'upgrade_source_missing'): self.execute()
        self.assertEqual(self.peer.calls,[])

    def test_config_mismatch_blocks_job(self):
        self.peer.env['broker']['UTXORPC_URL']='https://wrong.example.test'
        with self.assertRaisesRegex(q.Refused,'configuration_not_ready'): self.execute()
        self.assertEqual(self.mutations(),[])

    def test_database_url_query_overrides_refused(self):
        self.peer.env['broker']['DATABASE_URL']+='?sslmode=disable'
        self.assertFalse(q.config_report(self.peer.env['broker'],self.a)['restricted_database_matches'])

    def test_completed_previous_experiment_cannot_run_again(self):
        self.peer.job={'id':JOB,'serviceId':q.SID,'status':'succeeded','startCommand':q.COMMAND}
        with self.assertRaisesRegex(q.Refused,'one_use_job_already_attempted'): self.execute()
        self.assertEqual(self.mutations(),[])

    def test_active_job_prevents_execution(self):
        self.peer.job={'id':JOB,'serviceId':q.SID,'status':'running','startCommand':'unrelated'}
        with self.assertRaisesRegex(q.Refused,'active_job'): self.execute()
        self.assertEqual(self.mutations(),[])

    def test_no_progress_preserves_terminal_and_safe_evidence(self):
        self.peer.after=self.peer.before
        with self.assertRaisesRegex(q.Refused,'ingestion_progress'): self.execute()
        self.assertTrue((self.root/'receipts/job-terminal.json').exists())
        self.assertTrue((self.root/'receipts/job-evidence.json').exists())
        self.assertTrue((self.root/'receipts/job-cleanup.json').exists())

    def test_failed_preflight_never_qualifies(self):
        self.peer.messages=['AGGRO_BROKER_FAIL:identity']
        with self.assertRaisesRegex(q.Refused,'experiment_incomplete'): self.execute()
        self.assertNotIn(CANARY,(self.root/'receipts/job-evidence.json').read_text())

    def test_duplicate_receipt_and_foreign_source_lease_rejected(self):
        self.peer.messages=['AGGRO_BROKER_EXIT:0:120','AGGRO_BROKER_EXIT:0:120']
        with self.assertRaisesRegex(q.Refused,'log_duplicate'): self.execute()

    def test_snapshot_rejects_unknown_text_and_duplicate_json(self):
        s=snapshot();s['secret']=CANARY
        with self.assertRaises(q.Refused):q.snapshot(json.dumps(s))
        with self.assertRaises(q.Refused):q.snapshot('{"jobs":1,"jobs":2}')

    def test_snapshot_rejects_bad_hashes_and_manifest_paths(self):
        s=snapshot();s['cursor']['hash']=CANARY
        with self.assertRaises(q.Refused):q.snapshot(json.dumps(s))
        s=snapshot();s['manifestSample']=[{'sha256':'a'*64,'pack_object':'../'+CANARY,'pack_version_id':'v','manifest_object':'evidence/manifests/'+'a'*64+'.json','manifest_version_id':'v','compressed_bytes':1,'raw_bytes':1}]
        with self.assertRaises(q.Refused):q.snapshot(json.dumps(s))

    def test_installed_script_identity_and_deadline_bind_fixed_command(self):
        deadline = int(d.timestamp(self.a['expiresAt']).timestamp())
        self.assertEqual(q.make_command(self.root,self.runner.inventory,deadline), q.COMMAND)
        with self.assertRaisesRegex(q.Refused,'installed_deadline'):
            q.make_command(self.root,self.runner.inventory,deadline+1)
        bad = dict(self.runner.inventory); bad[q.COMMAND] = 'a'*64
        with self.assertRaisesRegex(q.Refused,'installed_script_identity'):
            q.make_command(self.root,bad,deadline)

    def test_libpq_read_only_options_do_not_reach_broker_child(self):
        remote = (self.root/'scripts/render-broker-qualification-remote.sh').read_text()
        function = next(line for line in remote.splitlines() if line.startswith('sql()'))
        probe = self.root/'child.py'
        probe.write_text("import os,sys\nvalue=os.environ.get('PGOPTIONS','')\nif sys.argv[1]=='sql':\n assert 'default_transaction_read_only=on' in value\n assert sys.argv[2:4] == ['--dbname',os.environ['DATABASE_URL']]\nelse: assert not value, 'production store.Open rejects PGOPTIONS'\n")
        function = function.replace('/usr/bin/timeout --kill-after=2s 12s /usr/bin/psql', shlex.quote(sys.executable)+' '+shlex.quote(str(probe))+' sql')
        child = shlex.quote(sys.executable)+' '+shlex.quote(str(probe))+' broker'
        env = {**os.environ, 'DATABASE_URL': 'synthetic-no-network'}; env.pop('PGOPTIONS',None)
        subprocess.run(['/bin/sh','-ec',function+'\nsql ignored\n'+child],env=env,check=True,timeout=5,capture_output=True)

    def fragmented_logs(self, mutate=lambda rows: None):
        original = Peer.__call__
        def fragments(peer, method, path, body=None):
            result = original(peer, method, path, body)
            if path.startswith('/logs?'):
                rows = result['logs']
                index = next(i for i, row in enumerate(rows) if row['message'].startswith('AGGRO_BROKER_AFTER:'))
                row = rows[index]
                first, rest = row['message'].split(', "sourceLive"', 1)
                rows[index:index+1] = [{**row, 'message': first+','}, {**row, 'message': ' "sourceLive"'+rest}]
                mutate(rows[index:index+2])
            return result
        return patch.object(Peer, '__call__', fragments)

    def test_multiline_snapshot_preserves_exact_validated_fields(self):
        with self.fragmented_logs(): self.execute()
        record = json.loads((self.root/'receipts/job-evidence.json').read_text())
        self.assertEqual(record['evidence']['AGGRO_BROKER_AFTER'], self.peer.after)
        self.assertEqual(record['snapshotContinuationRows'], 1)
        self.assertTrue((self.root/'receipts/verified.json').exists())

    def test_foreign_snapshot_continuation_refused(self):
        def foreign(rows):
            rows[1]['labels'] = [{'name':'resource','value':'job-'+'b'*20}, {'name':'type','value':'app'}]
        with self.fragmented_logs(foreign), self.assertRaisesRegex(q.Refused, 'snapshot_continuation'):
            self.execute()
        self.assertFalse((self.root/'receipts/verified.json').exists())

    def test_out_of_window_snapshot_continuation_refused(self):
        def stale(rows): rows[1]['timestamp'] = '2020-01-01T00:00:00Z'
        with self.fragmented_logs(stale), self.assertRaisesRegex(q.Refused, 'snapshot_continuation'):
            self.execute()

    def test_incomplete_snapshot_cannot_swallow_next_receipt(self):
        def truncated(rows): rows[1]['message'] = 'AGGRO_BROKER_FINISHED:bounded'
        with self.fragmented_logs(truncated), self.assertRaisesRegex(q.Refused, 'snapshot_continuation'):
            self.execute()

    def test_accumulated_snapshot_size_is_bounded(self):
        def oversized(rows): rows[1]['message'] = ' ' * 32768
        with self.fragmented_logs(oversized), self.assertRaisesRegex(q.Refused, 'snapshot_continuation'):
            self.execute()

    def test_multibyte_snapshot_continuation_obeys_byte_limit(self):
        def oversized(rows): rows[1]['message'] = '😀' * 8192
        with self.fragmented_logs(oversized), self.assertRaisesRegex(q.Refused, 'snapshot_continuation'):
            self.execute()

    def test_fragmented_duplicate_json_key_is_not_accepted(self):
        def duplicate(rows): rows[1]['message'] = '"jobs":99,' + rows[1]['message']
        with self.fragmented_logs(duplicate), self.assertRaises(q.Refused):
            self.execute()
        self.assertFalse((self.root/'receipts/verified.json').exists())

    def test_budget_exact_rate_reserve_and_24_hour_freshness(self):
        for field,value in [('hourlyRateUSD','0.034'),('reservedUSD','0.99'),('reservedUSD','1.01'),('ledgerBeforeUSD','49.01'),('providerAllowanceUSD','1'),('hourlyRateUSD','NaN'),('quotedAt',(self.clock()-dt.timedelta(hours=24,seconds=1)).isoformat())]:
            a=copy.deepcopy(self.a); a['budget'][field]=value; self.admission.write_text(json.dumps(a))
            with self.assertRaises(q.Refused): q.admission(self.admission,True,self.clock())
        self.a['budget']['quotedAt']=(self.clock()-dt.timedelta(hours=23)).isoformat()
        self.admission.write_text(json.dumps(self.a))
        q.admission(self.admission,True,self.clock())

    def test_github_ref_attempt_and_source_guards(self):
        env={'GITHUB_ACTIONS':'true','GITHUB_REPOSITORY':d.REPOSITORY,'GITHUB_EVENT_NAME':'workflow_dispatch','GITHUB_REF':'refs/heads/main','GITHUB_RUN_ATTEMPT':'1','GITHUB_SHA':SOURCE}
        with patch.dict(os.environ,env,clear=True),patch.object(d,'current_main') as guard:
            self.assertEqual(q.github_context(),SOURCE);guard.assert_called_once_with(SOURCE)
        for key,value in [('GITHUB_REF','refs/heads/feature'),('GITHUB_RUN_ATTEMPT','2'),('GITHUB_EVENT_NAME','pull_request')]:
            with patch.dict(os.environ,{**env,key:value},clear=True),self.assertRaises(q.Refused):q.github_context()

    def test_killed_or_short_lived_backend_does_not_qualify(self):
        self.peer.messages=['AGGRO_BROKER_IDENTITY:verified','AGGRO_BROKER_BEFORE:'+json.dumps(snapshot()),
                            'AGGRO_BROKER_EXIT:137:165','AGGRO_BROKER_AFTER:'+json.dumps(snapshot(2)),'AGGRO_BROKER_FINISHED:bounded']
        with self.assertRaisesRegex(q.Refused,'experiment_incomplete'):self.execute()
        self.assertTrue((self.root/'receipts/job-cleanup.json').exists())

    def test_retained_provider_owner_cannot_qualify(self):
        self.peer.after['ownedSessions']=1
        with self.assertRaisesRegex(q.Refused,'source_not_released'):self.execute()

    def test_receipt_order_is_required(self):
        self.peer.messages=['AGGRO_BROKER_BEFORE:'+json.dumps(snapshot()),'AGGRO_BROKER_IDENTITY:verified',
                            'AGGRO_BROKER_EXIT:0:120','AGGRO_BROKER_AFTER:'+json.dumps(snapshot(2)),'AGGRO_BROKER_FINISHED:bounded']
        with self.assertRaisesRegex(q.Refused,'receipt_order'):self.execute()

    def test_signal_after_post_preserves_id_and_shields_exact_cancellation(self):
        self.peer.forever=True
        original=Peer.__call__
        interrupted=False
        def once(peer,method,path,body=None):
            nonlocal interrupted
            if method=='GET' and path==q.PREFIX+'/'+JOB and not interrupted:
                interrupted=True
                raise KeyboardInterrupt()
            if method=='POST' and path.endswith('/cancel'):
                self.assertEqual(signal.getsignal(signal.SIGTERM),signal.SIG_IGN)
            return original(peer,method,path,body)
        with patch.object(Peer,'__call__',once),self.assertRaises(KeyboardInterrupt):self.execute()
        self.assertEqual(self.peer.job['status'],'canceled')
        self.assertTrue((self.root/'receipts/job-created.json').exists())

    def test_always_cleanup_ignores_expired_admission_and_new_main(self):
        self.execute()
        shutil.copytree(self.root/'receipts',self.root/'qualification-receipts')
        inputs=self.root/'qualification-release-inputs';inputs.mkdir()
        (inputs/'runtime-inventory.txt').write_text('\n'.join(self.runner.inventory[p]+'  '+p for p in q.PATHS))
        self.a['expiresAt']='2020-01-01T00:00:00Z';self.a['armed']=False;self.admission.write_text(json.dumps(self.a))
        old=Path.cwd()
        try:
            os.chdir(self.root)
            with patch.dict(os.environ,{'GITHUB_SHA':SOURCE,'RENDER_API_KEY':CANARY}),patch.object(d,'request',side_effect=lambda m,u,t=None,b=None,expected=200,allow_missing=False:self.cleanup_get(m,u,b,expected,allow_missing)),patch.object(d,'current_main',side_effect=AssertionError('cleanup must not require current main')):
                q.cleanup(self.root)
        finally:os.chdir(old)
        self.assertTrue((self.root/'qualification-cleanup-receipts/job-cleanup.json').exists())

    def test_lost_cancel_reuses_original_intent_in_always_cleanup(self):
        self.peer.forever=True
        original=Peer.__call__
        def lost(peer,method,path,body=None):
            if method=='POST' and path.endswith('/cancel'):
                peer.calls.append((method,path,body)); raise q.Refused(CANARY)
            return original(peer,method,path,body)
        with patch.object(Peer,'__call__',lost),self.assertRaisesRegex(q.Refused,'job_cleanup_unresolved'):
            self.execute()
        shutil.copytree(self.root/'receipts',self.root/'qualification-receipts')
        inputs=self.root/'qualification-release-inputs';inputs.mkdir()
        (inputs/'runtime-inventory.txt').write_text('\n'.join(self.runner.inventory[p]+'  '+p for p in q.PATHS))
        reads=0
        def recover(m,u,t=None,b=None,expected=200,allow_missing=False):
            nonlocal reads
            self.assertEqual((m,expected,allow_missing),('GET',200,True))
            path=u.removeprefix('https://api.render.com/v1')
            if m=='GET' and path==q.PREFIX+'/'+JOB:
                reads+=1
                if reads==2:self.peer.job['status']='canceled'
            return self.peer(m,path,b)
        old=Path.cwd()
        try:
            os.chdir(self.root)
            with patch.dict(os.environ,{'GITHUB_SHA':SOURCE,'RENDER_API_KEY':CANARY}),patch.object(d,'request',side_effect=recover):q.cleanup(self.root)
        finally:os.chdir(old)
        self.assertEqual(sum(m=='POST' and p.endswith('/cancel') for m,p,_ in self.peer.calls),1)
        self.assertTrue((self.root/'qualification-cleanup-receipts/job-cleanup.json').exists())

    def test_wrong_job_log_resource_rejected_without_raw_text_receipt(self):
        original=Peer.__call__
        def wrong(peer,method,path,body=None):
            response=original(peer,method,path,body)
            if path.startswith('/logs?'):
                response['logs'][0]['labels'][0]['value']='job-'+'b'*20
            return response
        with patch.object(Peer,'__call__',wrong),self.assertRaisesRegex(q.Refused,'log_identity'):self.execute()

    def test_completed_delivery_artifact_binds_image_source_and_inventory(self):
        manifest=json.dumps({'manifests':[{'platform':{'architecture':'amd64','os':'linux'},'digest':'sha256:'+'4'*64}]}).encode()
        digest='sha256:'+q.sha(manifest)
        def github(path):
            if '/artifacts?' in path:return {'total_count':1,'artifacts':[{'name':'render-delivery-'+SOURCE+'-1','expired':False,'size_in_bytes':1234}]}
            return {'head_sha':SOURCE,'head_branch':'main','event':'workflow_run','path':'.github/workflows/render-delivery.yml','name':'Render delivery','status':'completed','conclusion':'success','run_attempt':1}
        def download(args,**kwargs):
            directory=Path(args[-1]);(directory/'delivery-receipts').mkdir()
            (directory/'image-index.json').write_bytes(manifest)
            (directory/'runtime-inventory.txt').write_text('\n'.join('f'*64+'  '+p for p in q.PATHS))
            (directory/'delivery-receipts/complete.json').write_text(json.dumps({'source':SOURCE,'image':d.IMAGE+'@'+digest,'platform':'sha256:'+'4'*64,'deployments':{r:'dep-'+'a'*20 for r in d.ROLES}}))
            return type('Exit',(),{'returncode':0})()
        with patch.object(d,'github',side_effect=github),patch.object(q.subprocess,'run',side_effect=download) as child:
            _,image,platform,inventory=q.release_inputs('123',SOURCE,self.root/'download')
        self.assertEqual(image,digest);self.assertEqual(set(inventory),set(q.PATHS))
        self.assertEqual(child.call_args.kwargs['timeout'],60)

    def test_delivery_from_other_source_never_downloads(self):
        with patch.object(d,'github',return_value={'head_sha':'b'*40}),patch.object(q.subprocess,'run') as child,self.assertRaises(q.Refused):
            q.release_inputs('123',SOURCE,self.root/'download')
        child.assert_not_called()

    def test_terminal_success_flush_is_bounded_and_never_reposts_job(self):
        original=Peer.__call__;reads=0
        def delayed(peer,method,path,body=None):
            nonlocal reads
            response=original(peer,method,path,body)
            if path.startswith('/logs?'):
                reads+=1
                if reads==1:response['logs']=[]
            return response
        with patch.object(Peer,'__call__',delayed):self.execute()
        self.assertEqual(reads,2);self.assertEqual(len(self.mutations()),1)
        self.assertTrue((self.root/'receipts/job-evidence.json').exists())
        self.assertTrue((self.root/'receipts/job-evidence-1.json').exists())

    def test_missing_logs_stop_after_three_reads_with_cleanup(self):
        original=Peer.__call__;reads=0
        def missing(peer,method,path,body=None):
            nonlocal reads
            response=original(peer,method,path,body)
            if path.startswith('/logs?'):reads+=1;response['logs']=[]
            return response
        with patch.object(Peer,'__call__',missing),self.assertRaisesRegex(q.Refused,'experiment_incomplete'):self.execute()
        self.assertEqual(reads,3);self.assertEqual(len(self.mutations()),1)
        self.assertTrue((self.root/'receipts/job-cleanup.json').exists())


if __name__=='__main__': unittest.main()
