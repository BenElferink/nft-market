"""Offline controller tests. Never native Render, provider, AWS or GitHub calls."""
import copy
import datetime as dt
import importlib.util
import json
import os
from pathlib import Path
import re
import tempfile
import unittest
from unittest.mock import patch

from test_render_delivery import FakeRender, Clock, CANARY, SOURCE

spec = importlib.util.spec_from_file_location('qualification', Path(__file__).with_name('render-backup-qualification.py'))
b = importlib.util.module_from_spec(spec)
spec.loader.exec_module(b)


class Native(FakeRender):
    def __init__(self, clock):
        super().__init__(clock)
        self.lost_patch = self.lost_trigger = self.lost_restore = False
        self.patch_applied = self.trigger_applied = self.restore_applied = True
        self.deploy_on_patch = self.extra_event = self.no_terminal = False
        self.receipt_change = None
        self.logs_change = None
        self.secret_content = CANARY
        self.after_patch = None
        self.receipt_copies = 1
        self.unknown_log = False
        self.read_logs = 0
        self.fail_log_reads = 0
        self.run_id = b.SID + '-1794070000'
        self.started = self.ended = None

    def __call__(self, method, path, body=None):
        if method == 'PATCH' and path == b.BASE:
            self.calls.append((method, path, copy.deepcopy(body)))
            command = body['serviceDetails']['envSpecificDetails']['dockerCommand']
            assert set(body) == {'serviceDetails'} and set(body['serviceDetails']) == {'envSpecificDetails'}
            assert set(body['serviceDetails']['envSpecificDetails']) == {'dockerCommand'}
            assert command in (b.ORIGINAL, b.COMMAND)
            restore = command == b.ORIGINAL
            if self.restore_applied if restore else self.patch_applied:
                self.services['backup']['serviceDetails']['envSpecificDetails']['dockerCommand'] = command
            if self.deploy_on_patch and not restore:
                self.deploys['backup']['id'] = 'dep-' + '9' * 20
            if self.after_patch and not restore:
                self.after_patch(self)
            if self.lost_restore if restore else self.lost_patch:
                raise TimeoutError('DO_NOT_RETAIN_RAW_SECRET')
            return copy.deepcopy(self.services['backup'])
        if method == 'POST' and path == b.RUNS:
            self.calls.append((method, path, body))
            if self.trigger_applied:
                self.started = self.clock().isoformat()
                self.clock.sleep(2)
                self.ended = self.clock().isoformat()
                self.events.append({'id': 'evt-start1', 'serviceId': b.SID, 'type': 'cron_job_run_started',
                                    'timestamp': self.started, 'details': {'cronJobRunId': self.run_id}})
                if not self.no_terminal:
                    self.events.append({'id': 'evt-end1', 'serviceId': b.SID, 'type': 'cron_job_run_ended',
                                        'timestamp': self.ended, 'details': {'cronJobRunId': self.run_id, 'status': 'successful'}})
            if self.lost_trigger:
                raise TimeoutError('DO_NOT_RETAIN_RAW_SECRET')
            return {'id': self.run_id, 'status': 'pending'}
        if path.endswith('/secret-files?limit=100'):
            self.calls.append((method,path,body))
            return [{'secretFile':{'name':'service.key','content':self.secret_content}}]
        if path.startswith('/logs?'):
            self.calls.append((method, path, body));self.read_logs += 1
            if self.read_logs <= self.fail_log_reads:
                raise TimeoutError('DO_NOT_RETAIN_RAW_SECRET')
            receipt = {'id': b.QUALIFICATION_ID, 'alreadyComplete': False,
                       'manifest': {'bucket': 'aggro-backup-374315430813-us-east-2',
                                    'key': 'database/qualification/' + b.QUALIFICATION_ID + '/manifest.json',
                                    'versionId': 'opaque+version', 'sha256': 'a' * 64, 'size': 651},
                       'sourceReferences': 2, 'dumpBytes': 4096, 'chunks': 1, 'newReferences': 2, 'referenceSegments': 1,
                       'verifySeconds': 0.4, 'verifiedReferences': 2, 'sweepCycleDays': 1,
                       'qualification': {'snapshotAt': self.started, 'chunks': 1, 'sourceReferences': 2, 'pins': 5}}
            if self.receipt_change:
                self.receipt_change(receipt)
            rows = [{'message': json.dumps(receipt), 'timestamp': self.ended,
                     'labels': [{'name': 'resource', 'value': b.SID}, {'name': 'type', 'value': 'app'},
                                {'name': 'instance', 'value': b.SID + '-abc12'}]} for _ in range(self.receipt_copies)]
            if self.unknown_log:
                rows.append({'message':CANARY,'timestamp':self.ended,'labels':[{'name':'resource','value':b.SID},{'name':'type','value':'app'}]})
            if self.logs_change:
                self.logs_change(rows)
            return {'hasMore': False, 'logs': rows}
        if path.endswith('/events?limit=100'):
            self.calls.append((method, path, body))
            return [{'event':copy.deepcopy(e)} for e in self.events] if path == b.BASE + '/events?limit=100' else []
        return super().__call__(method, path, body)


class Fixture:
    def __init__(self, directory):
        self.clock = Clock()
        self.api = Native(self.clock)
        self.a = json.loads(b.ADMISSION.read_text())
        self.a.update(executionApproved=True, expiresAt=(self.clock()+dt.timedelta(hours=1)).isoformat(),
                      notBeforeSnapshot=(self.clock()-dt.timedelta(minutes=1)).isoformat())
        self.a['budget'].update(priorLedgerCents=3000, incrementalMaxCents=100, ledgerSHA256='b'*64,
                                pricingVerifiedAt=self.clock().isoformat())
        for role in b.d.ROLES:
            state = b.State(self.api).state(role)
            self.a['roles'][role] = {'image': state['image'], 'platform': self.api.deploys[role]['image']['sha'],
                                    'deployId': self.api.deploys[role]['id'], 'config': state['config']}
        self.api.calls.clear()
        self.start = self.clock()
        self.x = b.Exercise(b.approved(self.a, self.clock()), SOURCE, Path(directory)/'receipts', self.api,
                            clock=self.clock, monotonic=lambda: (self.clock()-self.start).total_seconds(),
                            sleep=self.clock.sleep, current_main=lambda source: None, dispatch=lambda source, run: None, ci=lambda source: None)

    def execute(self):
        return self.x.execute()

    def mutations(self):
        return [(m,p,body) for m,p,body in self.api.calls if m != 'GET']

    def cleanup(self):
        return self.x.cleanup()

    def read(self, name):
        return json.loads((self.x.root/(name+'.json')).read_text())


class Qualification(unittest.TestCase):
    def fixture(self):
        temporary = tempfile.TemporaryDirectory();self.addCleanup(temporary.cleanup)
        return Fixture(temporary.name)

    def test_success_changes_only_command_and_one_trigger(self):
        f=self.fixture();self.assertTrue(f.execute())
        self.assertEqual([(m,p) for m,p,_ in f.mutations()],[('PATCH',b.BASE),('POST',b.RUNS),('PATCH',b.BASE)])
        self.assertEqual(f.api.services['backup']['serviceDetails']['envSpecificDetails']['dockerCommand'],b.ORIGINAL)
        result=f.read('complete');self.assertTrue(result['qualificationBackupVerified']);self.assertFalse(result['recoveryVerified'])
        all_text=''.join(p.read_text() for p in f.x.root.glob('*.json'))
        self.assertNotIn(CANARY,all_text);self.assertNotIn('DO_NOT_RETAIN_RAW_SECRET',all_text)
        self.assertEqual(f.read('qualification-receipt')['receipt']['id'],b.QUALIFICATION_ID)

    def test_uncertain_command_patch_never_triggers_and_restores(self):
        for applied in (True,False):
            with self.subTest(applied=applied):
                f=self.fixture();f.api.lost_patch=True;f.api.patch_applied=applied
                self.assertFalse(f.execute());self.assertFalse(any(m=='POST' for m,_,_ in f.mutations()))
                self.assertTrue(f.read('cleanup-observation-0')['commandRestored'])
                self.assertEqual(sum(m=='PATCH' for m,_,_ in f.mutations()),2 if applied else 1)

    def test_uncertain_trigger_reconciles_without_post_retry(self):
        f=self.fixture();f.api.lost_trigger=True
        self.assertTrue(f.execute());self.assertEqual(sum(m=='POST' for m,_,_ in f.mutations()),1)
        self.assertEqual(f.read('trigger-response')['outcome'],'unknown')

    def test_uncertain_trigger_absence_stays_unknown(self):
        f=self.fixture();f.api.lost_trigger=True;f.api.trigger_applied=False
        self.assertFalse(f.execute());self.assertEqual(sum(m=='POST' for m,_,_ in f.mutations()),1)
        clean=f.read('cleanup-observation-0');self.assertTrue(clean['commandRestored']);self.assertEqual(clean['runState'],'unknown');self.assertFalse(clean['complete'])

    def test_active_run_timeout_is_not_claimed_clean(self):
        f=self.fixture();f.api.no_terminal=True
        self.assertFalse(f.execute());self.assertEqual(f.read('cleanup-observation-0')['runState'],'unknownActive')

    def test_unknown_restore_is_read_only_on_retry(self):
        f=self.fixture();f.api.lost_restore=True;f.api.restore_applied=False
        self.assertFalse(f.execute());before=len(f.mutations())
        self.assertFalse(f.cleanup()['complete']);self.assertEqual(len(f.mutations()),before)
        f.api.services['backup']['serviceDetails']['envSpecificDetails']['dockerCommand']=b.ORIGINAL
        self.assertTrue(f.cleanup()['complete']);self.assertEqual(len(f.mutations()),before)

    def test_unknown_restore_response_with_readback_is_complete(self):
        f=self.fixture();f.api.lost_restore=True
        self.assertTrue(f.execute())

    def test_early_cleanup_permanently_disarms_forward_execution(self):
        f=self.fixture();self.assertTrue(f.cleanup()['complete'])
        with self.assertRaises(b.d.Refused):f.execute()
        self.assertEqual(f.mutations(),[])

    def test_active_cron_refuses_before_patch(self):
        f=self.fixture();f.api.events.append({'id':'evt-active','serviceId':b.SID,'type':'cron_job_run_started','timestamp':f.clock().isoformat(),'details':{'cronJobRunId':b.SID+'-1'}})
        self.assertFalse(f.execute());self.assertEqual(f.mutations(),[])

    def test_schedule_guard_refuses_before_patch(self):
        f=self.fixture();f.clock.value=f.clock.value.replace(hour=2,minute=15)
        self.assertFalse(f.execute());self.assertEqual(f.mutations(),[])

    def test_same_id_cannot_be_executed_twice(self):
        f=self.fixture();self.assertTrue(f.execute());before=len(f.mutations())
        with self.assertRaises(b.d.Refused):f.execute()
        self.assertEqual(len(f.mutations()),before)

    def test_surprise_deploy_stops_and_restores(self):
        f=self.fixture();f.api.deploy_on_patch=True
        self.assertFalse(f.execute());self.assertFalse(any(m=='POST' for m,_,_ in f.mutations()))
        self.assertTrue(f.read('cleanup-observation-0')['commandRestored'])

    def test_env_secret_image_and_other_role_drift_refused(self):
        mutations=[lambda a:a.env['backup'].update(UNRELATED='changed'),
                   lambda a:a.env['broker'].update(UTXORPC_METERING_VERIFIED='true'),
                   lambda a:a.services['backup'].update(imagePath=b.d.IMAGE+'@sha256:'+'9'*64),
                   lambda a:a.services['authorizer']['serviceDetails'].update(plan='standard'),
                   lambda a:setattr(a,'secret_content','changed-secret'),
                   lambda a:a.deploys['backup']['image'].update(sha='sha256:'+'9'*64)]
        for mutate in mutations:
            f=self.fixture();mutate(f.api);self.assertFalse(f.execute());self.assertEqual(f.mutations(),[])

    def test_post_patch_env_drift_does_not_trigger(self):
        f=self.fixture();f.api.after_patch=lambda a:a.env['backup'].update(UNRELATED='changed')
        self.assertFalse(f.execute());self.assertFalse(any(m=='POST' for m,_,_ in f.mutations()))
        self.assertTrue(f.read('cleanup-observation-0')['commandRestored'])

    def test_wrong_or_extra_receipt_fails_but_restores(self):
        changes=[lambda x:x.update(id='00000000-0000-4000-8000-000000000000'),lambda x:x.update(alreadyComplete=True),
                 lambda x:x['manifest'].update(key='database/daily/manifest.json'),lambda x:x['qualification'].update(sourceReferences=0),
                 lambda x:x['qualification'].update(pins=True),lambda x:x['qualification'].update(snapshotAt='2020-01-01T00:00:00Z'),
                 lambda x:x.update(extra='secret'),lambda x:x.pop('newReferences'),lambda x:x.update(chunks=2),
                 lambda x:x.update(sourceReferences=3),lambda x:x.update(newReferences=3),lambda x:x.update(referenceSegments=0),
                 lambda x:x.update(referenceSegments=3),lambda x:x.update(dumpBytes=0),lambda x:x.update(newReferences=True),
                 lambda x:x['qualification'].update(pins=4),lambda x:x['qualification'].update(pins=6),
                 lambda x:x.pop('verifySeconds'),lambda x:x.update(verifySeconds=-1),lambda x:x.update(verifySeconds=True),
                 lambda x:x.update(verifySeconds='0.4'),lambda x:x.update(verifiedReferences=1),lambda x:x.update(verifiedReferences=2.0),
                 lambda x:x.update(sweepCycleDays=2),lambda x:x.update(sweepCycleDays=True),lambda x:x.pop('sweepCycleDays')]
        for mutate in changes:
            f=self.fixture();f.api.receipt_change=mutate
            self.assertFalse(f.execute());self.assertTrue(f.read('cleanup-observation-0')['commandRestored']);self.assertFalse((f.x.root/'complete.json').exists())
        f=self.fixture();f.api.receipt_copies=2;self.assertFalse(f.execute())

    def test_manifest_bounds_match_backup(self):
        source = (Path(__file__).parent.parent/'backend/internal/backup/backup.go').read_text()
        shift = re.search(r'^const MaxManifestBytes = (\d+) << (\d+)$', source, re.M)
        limit = int(shift[1]) << int(shift[2])
        count = int(re.search(r'^const maxReferencesV2 = ([\d_]+)$', source, re.M)[1].replace('_', ''))
        self.assertEqual((count, limit), (b.MAX_REFERENCES, b.MAX_MANIFEST_BYTES))
        self.assertEqual(int(re.search(r'^const maxReferenceSegments = (\d+)$', source, re.M)[1]), b.MAX_SEGMENTS)
        f=self.fixture();f.a['minimumSourceReferences']=count
        self.assertIs(b.approved(f.a,f.clock()),f.a)
        f.a['minimumSourceReferences']=count+1
        with self.assertRaisesRegex(Exception,'output_scope'):
            b.approved(f.a,f.clock())
        for size, references, accepted in ((limit, count, True), (limit+1, count, False), (limit, count+1, False)):
            with self.subTest(size=size, references=references):
                f=self.fixture()
                f.api.receipt_change=lambda x:(x['manifest'].update(size=size),x.update(sourceReferences=references,newReferences=references,verifiedReferences=references),
                                               x['qualification'].update(sourceReferences=references,pins=references+3))
                self.assertEqual(f.execute(),accepted)

    def test_bad_log_attribution_refuses(self):
        for mutate in [lambda rows:rows[0]['labels'][0].update(value='foreign'),
                       lambda rows:rows[0]['labels'][2].update(value='foreign-instance'),
                       lambda rows:rows[0].update(timestamp='2020-01-01T00:00:00Z')]:
            f=self.fixture();f.api.logs_change=mutate;self.assertFalse(f.execute())
            self.assertTrue(f.read('cleanup-observation-0')['commandRestored'])

    def test_platform_wrapper_allows_only_observed_labels(self):
        def wrapper(f,extra):
            return {'message':'\x1b[0;32m\x1b[1m==> \x1b[0m\x1b[1mCron job run finished successfully\x1b[0m',
                    'timestamp':f.api.ended,'labels':[{'name':'resource','value':b.SID},{'name':'type','value':'app'}]+extra}
        f=self.fixture();f.api.logs_change=lambda rows:rows.append(wrapper(f,[]));self.assertTrue(f.execute())
        f=self.fixture();f.api.logs_change=lambda rows:rows.append(wrapper(f,[{'name':'unobserved','value':'anything'}]));self.assertFalse(f.execute())

    def test_final_drift_retains_explicit_failure_after_cleanup(self):
        f=self.fixture();original=f.x.snapshot
        def snapshot(command,initial=False):
            if command==b.ORIGINAL and f.x.saved('restore-intent'):
                raise b.d.Refused('configuration_drift')
            return original(command,initial)
        f.x.snapshot=snapshot;self.assertFalse(f.execute())
        self.assertEqual(f.read('failed')['phase'],'post_cleanup')
        self.assertTrue(f.read('cleanup-observation-0')['commandRestored'])

    def test_delayed_log_read_is_bounded(self):
        f=self.fixture();f.api.fail_log_reads=2;self.assertTrue(f.execute());self.assertEqual(f.api.read_logs,3)
        f=self.fixture();f.api.fail_log_reads=4;self.assertFalse(f.execute());self.assertEqual(f.api.read_logs,3)

    def test_unexpected_event_before_trigger_stops(self):
        f=self.fixture();f.api.after_patch=lambda a:a.events.append({'id':'evt-other','serviceId':b.SID,'type':'deploy_started','timestamp':f.clock().isoformat(),'details':{}})
        self.assertFalse(f.execute());self.assertFalse(any(m=='POST' for m,_,_ in f.mutations()))

    def test_foreign_command_never_overwritten(self):
        f=self.fixture();f.api.after_patch=lambda a:a.services['backup']['serviceDetails']['envSpecificDetails'].update(dockerCommand='foreign')
        self.assertFalse(f.execute());self.assertEqual(sum(m=='PATCH' for m,_,_ in f.mutations()),1)
        self.assertFalse(f.read('cleanup-observation-0')['complete'])

    def test_cleanup_ignores_external_expiry_and_preserves_signal_handlers(self):
        f=self.fixture();self.assertTrue(f.execute());f.a['expiresAt']='2000-01-01T00:00:00Z'
        before={s:b.signal.getsignal(s) for s in (b.signal.SIGINT,b.signal.SIGTERM,b.signal.SIGHUP)}
        self.assertTrue(f.cleanup()['complete'])
        self.assertEqual(before,{s:b.signal.getsignal(s) for s in before})

    def test_admission_dormant_budget_and_pins(self):
        f=self.fixture()
        changes=[lambda a:a.update(executionApproved=False),lambda a:a['budget'].update(priorLedgerCents=5000),
                 lambda a:a['budget'].update(incrementalMaxCents=0),lambda a:a['roles']['backup'].update(platform=None)]
        for mutate in changes:
            a=copy.deepcopy(f.a);mutate(a)
            with self.assertRaises((b.d.Refused,TypeError)):b.approved(a,f.clock())

    def test_unknown_log_refuses_and_is_not_retained(self):
        f=self.fixture();f.api.unknown_log=True;self.assertFalse(f.execute())
        self.assertNotIn(CANARY,''.join(p.read_text() for p in f.x.root.glob('*.json')))
        self.assertTrue(f.read('cleanup-observation-0')['commandRestored'])

    def test_prior_same_source_dispatch_refuses(self):
        run={'id':123,'head_sha':SOURCE,'head_branch':'main','event':'workflow_dispatch','path':'.github/workflows/render-backup-qualification.yml','run_attempt':1}
        b.one_dispatch(SOURCE,'123',lambda path:{'total_count':1,'workflow_runs':[run]})
        for reply in [{'total_count':2,'workflow_runs':[run,dict(run,id=124,head_sha='f'*40)]}, {'total_count':1,'workflow_runs':[dict(run,id=124)]}]:
            with self.assertRaises(b.d.Refused):b.one_dispatch(SOURCE,'123',lambda path:reply)
        f=self.fixture();f.x.dispatch=lambda source, run:b.one_dispatch(source,'123',lambda path:{'total_count':2,'workflow_runs':[]})
        self.assertFalse(f.execute());self.assertEqual(f.mutations(),[])

    def test_ci_requires_exact_merged_source_and_latest_success(self):
        pull={'merged_at':'2026-11-07T00:00:00Z','merge_commit_sha':SOURCE,'base':{'ref':'main','repo':{'full_name':b.d.REPOSITORY}}}
        run={'id':1,'workflow_id':1,'run_number':1,'run_attempt':1,'name':'Deploy tooling','path':'.github/workflows/deploy-tools.yml',
             'head_sha':SOURCE,'head_branch':'main','event':'push','status':'completed','conclusion':'success'}
        def reader(runs,pulls=None):
            return lambda path:([pull] if pulls is None else pulls) if '/pulls?' in path else {'total_count':len(runs),'workflow_runs':runs}
        b.ci_ready(SOURCE,reader([run]))
        variants=[[],[dict(run,status='in_progress',conclusion=None)],[dict(run,conclusion='failure')],
                  [run,dict(run,workflow_id=2,name='Other',status='in_progress',conclusion=None)],
                  [run,dict(run,workflow_id=2,name='Other',conclusion='failure')],
                  [run,dict(run,run_attempt=2,status='in_progress',conclusion=None)],
                  [run,dict(run,run_attempt=2,conclusion='failure')],[dict(run,head_sha='f'*40)],[run]*100]
        for rows in variants:
            with self.assertRaises(b.d.Refused):b.ci_ready(SOURCE,reader(rows))
        with self.assertRaises(b.d.Refused):b.ci_ready(SOURCE,reader([run],[]))

    def test_exact_github_dispatch_identity(self):
        env={'GITHUB_ACTIONS':'true','GITHUB_REPOSITORY':b.d.REPOSITORY,'GITHUB_EVENT_NAME':'workflow_dispatch','GITHUB_REF':'refs/heads/main',
             'GITHUB_RUN_ATTEMPT':'1','GITHUB_SHA':SOURCE,'GITHUB_RUN_ID':'123',
             'GITHUB_WORKFLOW_REF':b.d.REPOSITORY+'/.github/workflows/render-backup-qualification.yml@refs/heads/main'}
        self.assertEqual(b.trusted(env),SOURCE)
        for key in env:
            changed=dict(env);changed[key]='wrong'
            with self.assertRaises(b.d.Refused):b.trusted(changed)


if __name__=='__main__':unittest.main()
