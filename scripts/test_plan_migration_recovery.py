"""Offline plan binding tests; no cloud clients or target observations."""
import copy
from datetime import datetime,timezone
import importlib.util
from pathlib import Path
import unittest

spec=importlib.util.spec_from_file_location('recovery_plan',Path(__file__).with_name('plan-migration-recovery.py'))
plan=importlib.util.module_from_spec(spec);spec.loader.exec_module(plan)
class PlanTests(unittest.TestCase):
 def fixture(self):
  budget={'roles':[{'role':n,'connectionLimit':v} for n,v in plan.ROLE_CAPS.items()], 'reservedConnections':10,'maxConnections':125,'instanceConnectionName':'ben-gcloud:us-central1:localfixture-sql'}
  platform={'schemaVersion':1,'kind':'AggroOfflineCloudRunPlan','execution':'not-authorized','configSha256':'a'*64,
   'target':{'project':'ben-gcloud','region':'us-central1','resourcePrefix':'localfixture','idStatus':'proposed','sourceRevision':'b'*40},
   'resources':[{'key':'sql','body':{'name':'localfixture-sql','databaseVersion':'POSTGRES_16','settings':{'edition':'ENTERPRISE','backupConfiguration':{'enabled':True,'pointInTimeRecoveryEnabled':True,'transactionLogRetentionDays':7}}}}],
   'roleBudget':budget,'budget':{'createdAt':'2026-01-01T00:00:00Z','expiresAt':'2026-01-08T00:00:00Z','costEvidenceAt':'2026-01-01T00:00:00Z','cleanupOwner':'local-reviewer','approvalRef':None}}
  source={'schemaVersion':1,'observedAt':'2026-01-01T00:00:00Z','clusterResource':'projects/ben-gcloud/locations/us-central1/clusters/localfixture','primaryUID':'00000000-0000-4000-8000-000000000192','database':'aggro','databaseOID':16384,'schemaSha256':'c'*64,'writers':[{'resource':'localfixture-worker','sqlRole':'aggro_indexer'}]}
  return platform,source
 def build(self,p,s,forecast='5.00',maximum='25.00',hours=4):return plan.build(p,s,'d'*64,'e'*64,forecast,maximum,hours,datetime(2026,1,1,tzinfo=timezone.utc))
 def test_named_plan_binds_inputs_without_authorizing_execution(self):
  p,s=self.fixture();r=self.build(p,s)
  self.assertEqual(r['target']['resource'],'projects/ben-gcloud/instances/localfixture-sql')
  self.assertEqual(r['temporaryRecovery']['resource'],'projects/ben-gcloud/instances/localfixture-restore-dddddddd')
  self.assertEqual(r['execution'],'not-authorized');self.assertTrue(all(v is None for v in r['approvalReceipts'].values()))
  self.assertFalse(r['recoveryDefinition']['targetEvidenceVerified'])
 def test_budget_and_lifetime_refuse_unbounded_recovery(self):
  p,s=self.fixture()
  for forecast,maximum,hours in [('26','25',4),('1','25',5),('1','25',0),('NaN','25',4)]:
   with self.assertRaises(ValueError):self.build(p,s,forecast,maximum,hours)
 def test_stale_wrong_target_or_missing_role_cannot_bind(self):
  p,s=self.fixture();mutations=[lambda x:x['target'].update(project='wrong'),lambda x:x['roleBudget']['roles'].pop(),lambda x:x['roleBudget'].update(maxConnections=100),lambda x:x['budget'].update(expiresAt='2025-01-01T00:00:00Z'),lambda x:x['resources'][0]['body']['settings']['backupConfiguration'].update(pointInTimeRecoveryEnabled=False)]
  for change in mutations:
   value=copy.deepcopy(p);change(value)
   with self.assertRaises(ValueError):self.build(value,s)
 def test_unscoped_or_duplicate_source_writers_are_rejected(self):
  p,s=self.fixture();s['writers'].append(dict(s['writers'][0]))
  with self.assertRaises(ValueError):self.build(p,s)
  p,s=self.fixture();s['primaryUID']='-'*36
  with self.assertRaises(ValueError):self.build(p,s)

if __name__=='__main__':unittest.main()
