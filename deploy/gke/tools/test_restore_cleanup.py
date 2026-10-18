"""Temporary restore lifecycle tests; every cloud subprocess is mocked."""
import contextlib
import copy
import io
import json
import unittest
from types import SimpleNamespace
from unittest.mock import patch

import operations
from test_resources import arguments
from test_operations import result


class RestoreCleanupTests(unittest.TestCase):
    def setUp(self):
        self.a=arguments()
        self.name='aggro-restore-123-aaaaaaaa'
        self.run_id='a'*32
        self.cluster={'metadata':{'name':self.name,'namespace':'postgres','uid':'restore-uid','labels':{'aggro.pro/restore-run':self.run_id}}}
        self.claim={'metadata':{'name':self.name+'-1','uid':'claim-uid','ownerReferences':[{'kind':'Cluster','uid':'restore-uid'}]},'spec':{'volumeName':'recovery-volume'}}
        self.volume={'spec':{'claimRef':{'uid':'claim-uid','namespace':'postgres'},'persistentVolumeReclaimPolicy':'Delete'}}
        self.member=f'serviceAccount:ben-gcloud.svc.id.goog[postgres/{self.name}]'
        self.policy={'bindings':[{'role':'roles/iam.workloadIdentityUser','members':[self.member,'unrelated-member']}]}
        self.process=patch.object(operations.subprocess,'run',side_effect=AssertionError('unexpected real subprocess'))
        self.process.start();self.addCleanup(self.process.stop)

    def test_invalid_restore_timeout_fails_before_backup_or_resource_access(self):
        for timeout in [0,-1,86401,True,False,'3600',1.5,None]:
            self.a.restore_timeout_seconds=timeout
            with self.subTest(timeout=timeout),patch.object(operations,'verify_context') as verify,patch.object(operations,'backup_check') as backup,patch.object(operations,'run') as execute,patch.object(operations,'apply') as apply,patch.object(operations,'cleanup_restore') as cleanup,self.assertRaisesRegex(ValueError,'RESTORE_TIMEOUT_SECONDS'):
                operations.restore_check(self.a)
            for operation in [verify,backup,execute,apply,cleanup]: operation.assert_not_called()

    def test_default_and_boundary_restore_readiness_budgets_preserve_failure_cleanup(self):
        for timeout in [None,1,86400]:
            if timeout is not None: self.a.restore_timeout_seconds=timeout
            elif hasattr(self.a,'restore_timeout_seconds'): del self.a.restore_timeout_seconds
            def execute(argv,**kwargs):
                if 'wait' in argv: raise RuntimeError('readiness deadline exceeded')
                return result(json.dumps({'metadata':{'uid':'created-uid'}}) if 'create' in argv else '')
            with self.subTest(timeout=timeout),patch.object(operations,'verify_context'),patch.object(operations,'backup_check',return_value='backup'),patch.object(operations.time,'time',return_value=123),patch.object(operations.uuid,'uuid4',return_value=SimpleNamespace(hex=self.run_id)),patch.object(operations,'run',side_effect=execute) as run,patch.object(operations,'cleanup_restore') as cleanup,patch.object(operations,'apply') as apply,self.assertRaisesRegex(RuntimeError,'readiness deadline exceeded'):
                operations.restore_check(self.a)
            wait=next(call.args[0] for call in run.call_args_list if 'wait' in call.args[0])
            self.assertEqual(wait[-1],f'--timeout={3600 if timeout is None else timeout}s')
            cleanup.assert_called_once_with(self.a,self.name,self.run_id,'created-uid')
            apply.assert_not_called()

    def test_cleanup_uses_uid_precondition_waits_for_volumes_and_removes_only_exact_member(self):
        retained=copy.deepcopy(self.volume);retained['spec']['claimRef']['name']=self.name+'-1'
        reads=[{'items':[self.claim]},self.volume,{'items':[self.claim]},{'items':[retained]},{'items':[]},{'items':[]},self.policy]
        responses=[result(json.dumps(self.cluster)),result(),result('cluster/'+self.name),result(),result()]
        with patch.object(operations,'run',side_effect=responses) as execute,patch.object(operations,'value',side_effect=reads),patch.object(operations.time,'sleep') as sleep,contextlib.redirect_stdout(io.StringIO()):
            operations.cleanup_restore(self.a,self.name,self.run_id)
        deletion=execute.call_args_list[1]
        self.assertEqual(json.loads(deletion.kwargs['data'])['preconditions'],{'uid':'restore-uid'})
        self.assertEqual(deletion.args[0][-3:],['/apis/postgresql.cnpg.io/v1/namespaces/postgres/clusters/'+self.name,'-f','-'])
        self.assertIn('--context',deletion.args[0])
        self.assertNotIn('--force',deletion.args[0])
        sleep.assert_called_once_with(2)
        revoke=execute.call_args_list[-1].args[0]
        self.assertIn('remove-iam-policy-binding',revoke)
        self.assertEqual(revoke[revoke.index('--member')+1],self.member)
        self.assertIn('--condition=None',revoke)
        self.assertNotIn('unrelated-member',revoke)
        for call in execute.call_args_list:
            self.assertGreater(call.kwargs['timeout'],0)
            self.assertLessEqual(call.kwargs['timeout'],30)

    def test_same_marker_on_replacement_cannot_override_created_uid(self):
        with patch.object(operations,'run',return_value=result(json.dumps(self.cluster))) as execute,self.assertRaisesRegex(ValueError,'identity differs'):
            operations.cleanup_restore(self.a,self.name,self.run_id,'original-uid')
        self.assertEqual(execute.call_count,1)

    def test_absent_cluster_still_waits_for_late_volume_reclamation(self):
        late={'spec':{'claimRef':{'namespace':'postgres','name':self.name+'-1','uid':'late-claim'}}}
        unrelated={'spec':{'claimRef':{'namespace':'postgres','name':'aggro-pg-1'}}}
        reads=[{'items':[]},{'items':[late,unrelated]},{'items':[]},{'items':[unrelated]},{}]
        with patch.object(operations,'run',return_value=result()) as execute,patch.object(operations,'value',side_effect=reads),patch.object(operations.time,'sleep') as sleep,contextlib.redirect_stdout(io.StringIO()):
            operations.cleanup_restore(self.a,self.name,self.run_id)
        sleep.assert_called_once_with(2)
        self.assertFalse(any('delete' in call.args[0] for call in execute.call_args_list))

    def test_lost_delete_response_requires_observed_absence_or_same_uid_deleting(self):
        deleting=copy.deepcopy(self.cluster);deleting['metadata']['deletionTimestamp']='2026-10-15T16:00:00Z'
        for after in ['',json.dumps(deleting)]:
            responses=[result(json.dumps(self.cluster)),RuntimeError('lost delete response'),result(after),result()]
            with self.subTest(after=after),patch.object(operations,'run',side_effect=responses),patch.object(operations,'value',side_effect=[{'items':[]},{'items':[]},{'items':[]},{}]),contextlib.redirect_stdout(io.StringIO()):
                operations.cleanup_restore(self.a,self.name,self.run_id)
        for changed,exception in [(self.cluster,RuntimeError),({'metadata':{'uid':'replacement'}},ValueError)]:
            responses=[result(json.dumps(self.cluster)),RuntimeError('delete failed'),result(json.dumps(changed))]
            with self.subTest(changed=changed),patch.object(operations,'run',side_effect=responses),patch.object(operations,'value',return_value={'items':[]}),self.assertRaises(exception):
                operations.cleanup_restore(self.a,self.name,self.run_id)

    def test_cleanup_refuses_primary_invalid_identity_and_foreign_marker(self):
        for name,run_id in [('aggro-pg',self.run_id),(self.name,'invalid')]:
            with self.subTest(name=name,run_id=run_id),patch.object(operations,'run') as execute,self.assertRaises(ValueError):
                operations.cleanup_restore(self.a,name,run_id)
            execute.assert_not_called()
        for field,value in [('uid',''),('namespace','public'),('name','aggro-pg'),('labels',{})]:
            cluster=copy.deepcopy(self.cluster);cluster['metadata'][field]=value
            with self.subTest(field=field),patch.object(operations,'run',return_value=result(json.dumps(cluster))) as execute,self.assertRaises(ValueError):
                operations.cleanup_restore(self.a,self.name,self.run_id)
            self.assertEqual(execute.call_count,1)

    def test_cleanup_refuses_foreign_claim_and_retained_or_foreign_volume(self):
        foreign=copy.deepcopy(self.claim);foreign['metadata']['ownerReferences'][0]['uid']='primary-uid'
        cases=[([{'items':[foreign]}],'PVC ownership')]
        for field,value in [('persistentVolumeReclaimPolicy','Retain'),('claimRef',{'uid':'primary-claim','namespace':'postgres'})]:
            volume=copy.deepcopy(self.volume);volume['spec'][field]=value
            cases.append(([{'items':[self.claim]},volume],'volume ownership'))
        for reads,message in cases:
            with self.subTest(message=message),patch.object(operations,'run',return_value=result(json.dumps(self.cluster))) as execute,patch.object(operations,'value',side_effect=reads),self.assertRaisesRegex(ValueError,message):
                operations.cleanup_restore(self.a,self.name,self.run_id)
            self.assertEqual(execute.call_count,1)

    def test_cleanup_reports_failure_instead_of_success_if_volume_remains(self):
        clock=[0]
        def elapsed(_): clock[0]=181
        with patch.object(operations,'run',side_effect=[result(json.dumps(self.cluster)),result(),result()]),patch.object(operations,'value',side_effect=[{'items':[self.claim]},self.volume,{'items':[self.claim]},{'items':[]}]),patch.object(operations.time,'monotonic',side_effect=lambda: clock[0]),patch.object(operations.time,'sleep',side_effect=elapsed),contextlib.redirect_stdout(io.StringIO()) as output,self.assertRaisesRegex(RuntimeError,'cleanup timed out'):
            operations.cleanup_restore(self.a,self.name,self.run_id)
        self.assertEqual(output.getvalue(),'')

    def test_absent_cluster_and_absent_or_conditional_binding_are_idempotent(self):
        for policy in [{},{'bindings':[{'role':'roles/iam.workloadIdentityUser','members':[self.member],'condition':{'expression':'false'}}]}]:
            with self.subTest(policy=policy),patch.object(operations,'run',return_value=result()) as execute,patch.object(operations,'value',side_effect=[{'items':[]},{'items':[]},policy]),contextlib.redirect_stdout(io.StringIO()):
                operations.cleanup_restore(self.a,self.name,self.run_id)
            self.assertEqual(execute.call_count,2)

    def test_failed_create_or_readiness_always_cleans_up_without_publishing_proof(self):
        for failing in ['add-iam-policy-binding','create','wait']:
            def execute(argv,**kwargs):
                if failing in argv: raise RuntimeError('injected '+failing+' failure')
                return result(json.dumps({'metadata':{'uid':'created-uid'}}) if 'create' in argv else '')
            with self.subTest(failing=failing),patch.object(operations,'verify_context'),patch.object(operations,'backup_check',return_value='backup'),patch.object(operations.time,'time',return_value=123),patch.object(operations.uuid,'uuid4',return_value=SimpleNamespace(hex=self.run_id)),patch.object(operations,'run',side_effect=execute),patch.object(operations,'cleanup_restore') as cleanup,patch.object(operations,'apply') as apply,self.assertRaisesRegex(RuntimeError,'injected'):
                operations.restore_check(self.a)
            cleanup.assert_called_once_with(self.a,self.name,self.run_id,'created-uid' if failing=='wait' else None)
            apply.assert_not_called()

    def test_cleanup_failure_prevents_success_report_even_after_recorded_proof(self):
        def execute(argv,**kwargs):
            return result(json.dumps({'metadata':{'uid':'created-uid'}}) if 'create' in argv else '16|6|10|0' if 'psql' in argv else '')
        with patch.object(operations,'verify_context'),patch.object(operations,'backup_check',return_value='backup'),patch.object(operations,'run',side_effect=execute),patch.object(operations,'value',side_effect=[{'items':[{'metadata':{'name':'restore-1'}}]},{'metadata':{'uid':'primary'}}]),patch.object(operations,'restored_schema_fingerprint',return_value='schema'),patch.object(operations,'apply') as apply,patch.object(operations,'cleanup_restore',side_effect=RuntimeError('cleanup failed')),contextlib.redirect_stdout(io.StringIO()) as output,self.assertRaisesRegex(RuntimeError,'cleanup failed'):
            operations.restore_check(self.a)
        self.assertEqual(apply.call_args.args[1][0]['kind'],'ConfigMap')
        self.assertNotIn('Restore verified',output.getvalue())


if __name__=='__main__': unittest.main()
