"""Synthetic local packet tests; all network/auth/subprocess paths are denied."""
from contextlib import redirect_stdout, redirect_stderr
import copy
from datetime import datetime, timedelta, timezone
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import unittest
import urllib.request
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('retirement_plan', Path(__file__).with_name('plan-gke-retirement.py'))
p = importlib.util.module_from_spec(spec)
spec.loader.exec_module(p)
NOW = datetime(2026, 2, 20, tzinfo=timezone.utc)
AT = '2026-02-20T00:00:00Z'
CLUSTER_UID = '00000000-0000-4000-8000-000000000001'
DEP = 'k8s/public/Deployment/api'
POD = 'k8s/public/Pod/api-pod'
SQL = 'gcp/sql/ben-gcloud:us-central1:aggro-run-sql'


def kube(kind, name, value, namespace='public', **extra):
    return {'kind': kind, 'metadata': {'name': name, 'namespace': namespace,
            'uid': '00000000-0000-4000-8000-' + str(value).zfill(12), 'ownerReferences': []}, **extra}


def fixture():
    reads = {key: {'status': 'observed', 'observedAt': AT,
                  'data': {'items': []} if key in {'workloads', 'postgres', 'storage', 'routing'} else []}
             for key in p.READS}
    deployment, pod = kube('Deployment', 'api', 2), kube('Pod', 'api-pod', 3)
    deployment['pod'] = {'containers': [{'image': 'example.invalid/api@sha256:' + 'f' * 64}]}
    pod['metadata']['ownerReferences'] = [{'uid': deployment['metadata']['uid'], 'kind': 'Deployment', 'name': 'api'}]
    reads['workloads']['data']['items'] = [deployment, pod]
    reads['sqlInstances']['data'] = [{'name': 'aggro-run-sql', 'connectionName': 'ben-gcloud:us-central1:aggro-run-sql',
                                      'createTime': '2026-02-01T00:00:00Z', 'settings': {'deletionProtectionEnabled': True}}]
    inventory = {'schemaVersion': 1, 'kind': 'P-NFT-13-safe-preparation-inventory', 'project': 'ben-gcloud',
                 'context': p.CONTEXT, 'observedAt': AT, 'reads': reads}
    cutover = {'clusterUID': CLUSTER_UID, 'completedAt': '2026-02-01T00:00:00Z', 'receiptSHA256': 'c' * 64,
               'stableSince': '2026-02-01T00:00:00Z', 'stableThrough': AT, 'stabilitySHA256': 'c' * 64,
               'writerInventorySHA256': 'c' * 64, 'recoverySHA256': 'c' * 64,
               'rollbackClosedAt': '2026-02-09T00:00:00Z', 'retirementAuthoritySHA256': 'c' * 64,
               'imagePinsSHA256': 'c' * 64, 'recoveryClosureSHA256': 'c' * 64, 'registryPrunerDisabled': True,
               'registryOverlapInventorySHA256': 'c' * 64, 'sharedPublisherLockSHA256': 'c' * 64, 'imagePins': {}}
    evidence = {'schemaVersion': 1, 'inventorySHA256': 'a' * 64,
                'clusterIdentity': {'resource': p.CLUSTER, 'expectedUID': CLUSTER_UID, 'observedUID': CLUSTER_UID, 'receiptSHA256': 'c' * 64},
                'inventoryComplete': True, 'scopeCoverage': sorted(p.COVERAGE), 'dependencyInventorySHA256': 'c' * 64,
                'cutover': cutover, 'billing': None}
    refresh_records(inventory, evidence)
    return inventory, evidence


def refresh_records(inventory, evidence):
    rows, _ = p.inventory_rows(inventory, CLUSTER_UID)
    records, authority = [], {}
    for key, row in rows.items():
        protected = row['kind'] == 'CloudSQL'
        records.append({'id': key, 'expectedUID': row['observedUID'], 'ownership': 'shared' if protected else 'dedicated',
                        'ownershipSHA256': 'c' * 64, 'superseded': not protected, 'dependsOn': [], 'activeReferences': [],
                        'referencesComplete': True, 'obligations': [], 'writer': key == DEP, 'frozen': True,
                        'freezeSHA256': 'c' * 64, 'freezeObservedAt': AT})
        if not protected:
            authority[key] = row['observedUID']
    evidence['records'] = records
    evidence['cutover']['authorityResourceUIDs'] = authority


def fact(evidence, key):
    return next(row for row in evidence['records'] if row['id'] == key)


def report(inventory, evidence):
    return p.build(inventory, evidence, 'a' * 64, 'b' * 64, NOW)


def by_id(packet, key):
    return next(row for row in packet['resources'] if row['id'] == key)


def billing_fixture(inventory, evidence):
    before = '2026-02-10T00:00:00Z'
    inventory['observedAt'] = before
    for section in inventory['reads'].values():
        section['observedAt'] = before
    def window(start):
        at = p.stamp(start)
        return {'startUTC': start, 'endUTC': (at + timedelta(days=7)).isoformat(),
                'fullyIngestedDays': [(at + timedelta(days=i)).date().isoformat() for i in range(7)],
                'ingestedThroughUTC': AT, 'evidenceSHA256': 'd' * 64, 'basis': 'billed-export',
                'currency': 'USD', 'scopeSHA256': 'e' * 64, 'costCategories': sorted(p.COSTS), 'attributionComplete': True}
    evidence['billing'] = {'retirement': {'clusterUID': CLUSTER_UID, 'completedAt': '2026-02-10T12:00:00Z',
                           'receiptSHA256': 'd' * 64, 'afterInventorySHA256': 'e' * 64, 'residualsReconciled': True,
                           'removed': [{'id': p.CLUSTER, 'uid': CLUSTER_UID}]},
                           'baseline': window('2026-01-25T00:00:00Z'), 'post': window('2026-02-11T00:00:00Z'),
                           'comparisonSHA256': 'f' * 64, 'loadComparabilitySHA256': 'f' * 64, 'adjustmentsSeparated': True}


class RetirementTests(unittest.TestCase):
    def setUp(self):
        self.guards = [patch.object(subprocess, 'run', side_effect=AssertionError('No subprocess/auth')),
                       patch.object(urllib.request, 'urlopen', side_effect=AssertionError('No cloud HTTP')),
                       patch.object(socket, 'create_connection', side_effect=AssertionError('No network'))]
        for guard in self.guards:
            guard.start()
        self.i, self.e = fixture()

    def tearDown(self):
        for guard in reversed(self.guards):
            guard.stop()

    def test_candidate_order_is_review_only_and_protected_sql_never_a_candidate(self):
        result = report(self.i, self.e)
        self.assertEqual(result['stages'][0]['candidateReviewOrder'], [POD, DEP, p.CLUSTER])
        self.assertEqual(by_id(result, SQL)['classification'], 'retain')
        self.assertFalse(result['authorizesRetirement'] or result['automaticDeletion'] or result['realizedSavingsClaimed'])
        self.assertEqual(result['execution'], 'not-authorized')
        def walk(obj):
            if isinstance(obj, dict):
                self.assertFalse({'argv', 'method', 'url', 'command'} & set(obj))
                for value in obj.values(): walk(value)
            elif isinstance(obj, list):
                for value in obj: walk(value)
        walk(result)

    def test_missing_actual_cutover_or_authority_never_yields_candidates(self):
        for key in ['completedAt', 'receiptSHA256', 'retirementAuthoritySHA256', 'writerInventorySHA256', 'recoverySHA256']:
            evidence = copy.deepcopy(self.e); evidence['cutover'][key] = None
            with self.subTest(key=key):
                self.assertFalse(report(self.i, evidence)['stages'][0]['candidateReviewOrder'])

    def test_exact_seven_stable_days_and_rollback_closure_are_required(self):
        for key, value in [('stableSince', '2026-02-13T00:00:01Z'), ('stableSince', '2026-01-31T23:59:59Z'),
                           ('stableThrough', '2026-02-21T00:00:00Z'), ('rollbackClosedAt', '2026-02-02T00:00:00Z')]:
            evidence = copy.deepcopy(self.e); evidence['cutover'][key] = value
            with self.subTest(key=key, value=value):
                self.assertFalse(report(self.i, evidence)['stages'][0]['candidateReviewOrder'])
        self.e['cutover']['stableSince'] = '2026-02-13T00:00:00Z'
        self.assertEqual(len(report(self.i, self.e)['stages'][0]['candidateReviewOrder']), 3)

    def test_uid_change_or_missing_freeze_blocks_parent_cluster(self):
        for key, value in [('expectedUID', 'replaced-uid'), ('frozen', False), ('freezeSHA256', None), ('freezeObservedAt', '2026-02-01T00:00:00Z')]:
            evidence = copy.deepcopy(self.e); fact(evidence, DEP)[key] = value
            with self.subTest(key=key):
                self.assertEqual(by_id(report(self.i, evidence), p.CLUSTER)['classification'], 'defer')

    def test_shared_obligation_active_reference_and_unknown_dependencies_preserve_providers(self):
        for key, value in [('ownership', 'shared'), ('obligations', ['rollback']), ('activeReferences', ['external/consumer']),
                           ('dependsOn', ['missing/resource']), ('referencesComplete', False)]:
            evidence = copy.deepcopy(self.e); fact(evidence, POD)[key] = value
            with self.subTest(key=key):
                result = report(self.i, evidence)
                self.assertNotEqual(by_id(result, POD)['classification'], 'candidate-for-review')
                self.assertEqual(by_id(result, p.CLUSTER)['classification'], 'defer')

    def test_cyclic_children_cannot_leave_parent_cluster_a_candidate(self):
        fact(self.e, DEP)['dependsOn'] = [POD]
        result = report(self.i, self.e)
        self.assertFalse(result['stages'][0]['candidateReviewOrder'])
        self.assertTrue(any('cyclic' in reason for reason in by_id(result, DEP)['reasons']))

    def test_registry_lock_recovery_pins_and_pruner_gates_are_independent(self):
        for key, value in [('registryPrunerDisabled', False), ('sharedPublisherLockSHA256', None),
                           ('registryOverlapInventorySHA256', None), ('imagePinsSHA256', None), ('recoveryClosureSHA256', None)]:
            evidence = copy.deepcopy(self.e); evidence['cutover'][key] = value
            with self.subTest(key=key): self.assertFalse(report(self.i, evidence)['stages'][0]['candidateReviewOrder'])

    def test_observed_enabled_pruner_overrides_an_operator_disabled_claim(self):
        cron = kube('CronJob', 'registry-retention', 8, 'registry-cleanup', suspend=False)
        self.i['reads']['workloads']['data']['items'].append(cron); refresh_records(self.i, self.e)
        result = report(self.i, self.e)
        self.assertTrue(any('native snapshot' in gap for gap in result['retirementGaps']))
        self.assertFalse(result['stages'][0]['candidateReviewOrder'])

    def test_newer_uid_bound_suspension_is_preparation_not_a_cutover_gate(self):
        cron = kube('CronJob', 'registry-retention', 8, 'registry-cleanup', suspend=False)
        self.i['reads']['workloads']['data']['items'].append(cron); refresh_records(self.i, self.e)
        self.e['preparation'] = {'registrySuspension': {'id': p.PRUNER, 'uid': cron['metadata']['uid'],
                                'observedAt': AT, 'receiptSHA256': 'a' * 64, 'suspended': True, 'idleVerified': True},
                                'imageClosure': {'receiptSHA256': 'b' * 64, 'roots': 9, 'digests': 45,
                                                 'completeRunGKEOverlap': False, 'sharedPublisherLockQualified': False}}
        self.e['cutover'] = None
        result = report(self.i, self.e)
        self.assertTrue(result['newerUIDBoundPrunerSuspensionSupplied'])
        self.assertFalse(result['stages'][0]['candidateReviewOrder'])
        self.assertTrue(any('actual NFT198' in gap for gap in result['retirementGaps']))
        self.e['preparation']['registrySuspension']['uid'] = 'replacement'
        with self.assertRaises(ValueError): report(self.i, self.e)

    def test_tagged_images_need_explicit_immutable_digest_pins(self):
        self.i['reads']['workloads']['data']['items'][0]['pod']['containers'][0]['image'] = 'example.invalid/api:v1'
        result = report(self.i, self.e)
        self.assertTrue(any('digest pins' in gap for gap in result['retirementGaps']))
        self.e['cutover']['imagePins']['example.invalid/api:v1'] = 'example.invalid/api@sha256:' + 'f' * 64
        self.assertTrue(report(self.i, self.e)['stages'][0]['candidateReviewOrder'])

    def test_shared_gateway_remains_blocked_by_console_and_api_routes(self):
        gateway = kube('Gateway', 'api', 10)
        api = kube('HTTPRoute', 'api', 11, spec={'parentRefs': [{'name': 'api'}]})
        console = kube('HTTPRoute', 'admin', 12, 'console', spec={'parentRefs': [{'name': 'api', 'namespace': 'public'}]})
        self.i['reads']['routing']['data']['items'] = [gateway, api, console]; refresh_records(self.i, self.e)
        fact(self.e, 'k8s/console/HTTPRoute/admin')['ownership'] = 'shared'
        result = report(self.i, self.e)
        row = by_id(result, 'k8s/public/Gateway/api')
        self.assertEqual(row['classification'], 'defer')
        self.assertEqual(row['nativeActiveReferences'], ['k8s/console/HTTPRoute/admin', 'k8s/public/HTTPRoute/api'])
        self.assertEqual(by_id(result, p.CLUSTER)['classification'], 'defer')

    def test_reclaim_delete_storage_chain_stays_together_while_disk_has_a_user(self):
        claim = kube('PersistentVolumeClaim', 'primary', 20, 'postgres', volumeName='pv-primary')
        volume = kube('PersistentVolume', 'pv-primary', 21, None, claimRef={'name': 'primary', 'namespace': 'postgres', 'uid': claim['metadata']['uid']},
                      csi={'volumeHandle': 'projects/ben-gcloud/zones/us-central1-c/disks/source'}, persistentVolumeReclaimPolicy='Delete')
        disk = {'selfLink': 'https://www.googleapis.com/compute/v1/projects/ben-gcloud/zones/us-central1-c/disks/source',
                'id': '123456789', 'users': ['https://www.googleapis.com/compute/v1/projects/ben-gcloud/zones/us-central1-c/instances/node']}
        self.i['reads']['storage']['data']['items'] = [claim, volume]; self.i['reads']['disks']['data'] = [disk]
        refresh_records(self.i, self.e)
        result = report(self.i, self.e)
        for key in ['k8s/postgres/PersistentVolumeClaim/primary', 'k8s/_cluster/PersistentVolume/pv-primary', p.compute_id(disk['selfLink'])]:
            self.assertEqual(by_id(result, key)['classification'], 'defer')
        self.assertEqual(by_id(result, 'k8s/_cluster/PersistentVolume/pv-primary')['providerCascadePolicy'], 'Delete')
        self.assertEqual(by_id(result, p.CLUSTER)['classification'], 'defer')

    def test_cloud_sql_authority_scope_is_always_refused(self):
        self.e['cutover']['authorityResourceUIDs'][SQL] = 'fake-uid'
        result = report(self.i, self.e)
        self.assertEqual(by_id(result, SQL)['classification'], 'retain')
        self.assertTrue(any('protected SQL' in gap for gap in result['retirementGaps']))
        self.assertFalse(result['stages'][0]['candidateReviewOrder'])

    def test_missing_record_incomplete_coverage_and_unknown_kind_fail_closed(self):
        self.e['records'].pop()
        self.assertFalse(report(self.i, self.e)['stages'][0]['candidateReviewOrder'])
        self.i, self.e = fixture(); self.e['scopeCoverage'].remove('external-consumers')
        self.assertFalse(report(self.i, self.e)['stages'][0]['candidateReviewOrder'])
        self.i, self.e = fixture(); self.i['reads']['workloads']['data']['items'].append(kube('UnreviewedFutureKind', 'new', 99)); refresh_records(self.i, self.e)
        self.assertEqual(by_id(report(self.i, self.e), 'k8s/public/UnreviewedFutureKind/new')['classification'], 'defer')

    def test_wrong_target_duplicate_uid_unknown_record_and_input_hash_are_rejected(self):
        self.i['context'] = 'another-cluster'
        with self.assertRaises(ValueError): report(self.i, self.e)
        self.i, self.e = fixture(); self.i['reads']['workloads']['data']['items'][1]['metadata']['uid'] = self.i['reads']['workloads']['data']['items'][0]['metadata']['uid']
        with self.assertRaises(ValueError): report(self.i, self.e)
        self.i, self.e = fixture(); self.e['records'].append({'id': 'unknown'})
        with self.assertRaises(ValueError): report(self.i, self.e)
        self.i, self.e = fixture(); self.e['inventorySHA256'] = 'd' * 64
        with self.assertRaises(ValueError): report(self.i, self.e)

    def test_conflicting_snapshot_views_or_owner_uid_names_never_qualify(self):
        altered = copy.deepcopy(self.i['reads']['workloads']['data']['items'][0])
        altered['metadata']['ownerReferences'] = [{'uid': 'unseen', 'kind': 'Other', 'name': 'other'}]
        self.i['reads']['routing']['data']['items'].append(altered)
        self.assertEqual(by_id(report(self.i, self.e), DEP)['classification'], 'defer')
        self.i, self.e = fixture()
        self.i['reads']['workloads']['data']['items'][1]['metadata']['ownerReferences'][0]['name'] = 'replacement'
        self.assertEqual(by_id(report(self.i, self.e), POD)['classification'], 'defer')

    def test_fully_ingested_comparable_billing_is_separate_from_retirement_readiness(self):
        billing_fixture(self.i, self.e)
        result = report(self.i, self.e)
        self.assertEqual(result['billingReviewStatus'], 'supplied-evidence-consistent')
        self.assertTrue(result['retirementGaps'])  # Historical before inventory is deliberately not fresh for destructive review.
        self.assertFalse(result['realizedSavingsClaimed'] or result['authorizesRetirement'])

    def test_billing_estimates_lag_holes_partial_days_and_incomparable_scope_do_not_qualify(self):
        billing_fixture(self.i, self.e)
        for mutation in [lambda b: b['post'].update(basis='estimate'), lambda b: b['post'].update(ingestedThroughUTC='2026-02-17T23:59:59Z'),
                         lambda b: b['post']['fullyIngestedDays'].pop(2), lambda b: b['post'].update(startUTC='2026-02-11T00:00:01Z'),
                         lambda b: b['post'].update(currency='ILS'), lambda b: b['post'].update(scopeSHA256='a' * 64),
                         lambda b: b['post']['costCategories'].remove('storage-soft-delete'), lambda b: b.update(adjustmentsSeparated=False)]:
            evidence = copy.deepcopy(self.e); mutation(evidence['billing'])
            self.assertTrue(report(self.i, evidence)['billingGaps'])

    def test_nft267_actual_cutover_receipt_is_required_for_billing_baseline_order(self):
        billing_fixture(self.i, self.e)
        for key in ['completedAt', 'receiptSHA256', 'clusterUID']:
            evidence = copy.deepcopy(self.e); evidence['cutover'][key] = None
            with self.subTest(key=key):
                self.assertTrue(any('cutover receipt required' in gap for gap in report(self.i, evidence)['billingGaps']))
        self.e['cutover'] = None
        self.assertTrue(any('cutover receipt required' in gap for gap in report(self.i, self.e)['billingGaps']))

    def test_nft267_identical_and_overlapping_windows_are_rejected_independently(self):
        billing_fixture(self.i, self.e)
        for actual_cutover in [True, False]:
            for start in ['2026-02-11T00:00:00Z', '2026-02-05T00:00:00Z']:
                evidence = copy.deepcopy(self.e)
                at = p.stamp(start)
                baseline = evidence['billing']['baseline']
                baseline['startUTC'] = start
                baseline['endUTC'] = (at + timedelta(days=7)).isoformat()
                baseline['fullyIngestedDays'] = [(at + timedelta(days=i)).date().isoformat() for i in range(7)]
                if not actual_cutover: evidence['cutover'] = None
                with self.subTest(actual_cutover=actual_cutover, start=start):
                    gaps = report(self.i, evidence)['billingGaps']
                    self.assertIn('baseline and post billing windows overlap', gaps)
                    if not actual_cutover:
                        self.assertTrue(any('cutover receipt required' in gap for gap in gaps))

    def test_nft335_billing_rejects_retirement_before_stability_and_rollback_closure(self):
        billing_fixture(self.i, self.e)
        # Use a genuinely older before-inventory, so UID-presence ordering
        # cannot incidentally hide the independent cutover chronology defect.
        self.i['observedAt'] = '2026-01-30T00:00:00Z'
        for section in self.i['reads'].values():
            section['observedAt'] = self.i['observedAt']
        mutations = [
            ('before-cutover', lambda e: e['billing']['retirement'].update(completedAt='2026-01-31T12:00:00Z')),
            ('before-seven-days', lambda e: e['billing']['retirement'].update(completedAt='2026-02-05T12:00:00Z')),
            ('before-rollback-close', lambda e: e['billing']['retirement'].update(completedAt='2026-02-08T12:00:00Z')),
            ('missing-rollback', lambda e: e['cutover'].update(rollbackClosedAt=None)),
            ('late-rollback', lambda e: e['cutover'].update(rollbackClosedAt='2026-02-11T00:00:00Z')),
            ('short-stable-interval', lambda e: e['cutover'].update(stableSince='2026-02-04T00:00:00Z')),
            ('stable-before-cutover', lambda e: e['cutover'].update(stableSince='2026-01-31T23:59:59Z')),
            ('stable-observation-before-retirement', lambda e: e['cutover'].update(stableThrough='2026-02-10T11:59:59Z')),
            ('future-stable-observation', lambda e: e['cutover'].update(stableThrough='2026-02-21T00:00:00Z')),
            ('missing-stability-proof', lambda e: e['cutover'].update(stabilitySHA256=None)),
        ]
        for label, mutation in mutations:
            evidence = copy.deepcopy(self.e)
            mutation(evidence)
            with self.subTest(case=label):
                result = report(self.i, evidence)
                self.assertIn('retirement requires seven stable post-cutover days and closed rollback window', result['billingGaps'])
                self.assertNotEqual(result['billingReviewStatus'], 'supplied-evidence-consistent')
                self.assertFalse(result['authorizesRetirement'] or result['automaticDeletion'] or result['realizedSavingsClaimed'])

    def test_nft335_exact_stable_retirement_boundary_keeps_historical_billing_review(self):
        billing_fixture(self.i, self.e)
        self.i['observedAt'] = '2026-02-07T00:00:00Z'
        for section in self.i['reads'].values():
            section['observedAt'] = self.i['observedAt']
        self.e['cutover'].update(rollbackClosedAt='2026-02-08T00:00:00Z', stableThrough='2026-02-08T00:00:00Z')
        self.e['billing']['retirement']['completedAt'] = '2026-02-08T00:00:00Z'
        result = report(self.i, self.e)
        self.assertEqual(result['billingReviewStatus'], 'supplied-evidence-consistent')
        self.assertEqual(result['billingGaps'], [])
        self.assertTrue(result['retirementGaps'])
        self.assertFalse(result['authorizesRetirement'] or result['automaticDeletion'] or result['realizedSavingsClaimed'])

    def test_billing_requires_post_retirement_days_and_exact_removed_identity_absence(self):
        billing_fixture(self.i, self.e)
        self.e['billing']['retirement']['completedAt'] = '2026-02-12T00:00:00Z'
        self.assertTrue(any('after actual retirement' in gap for gap in report(self.i, self.e)['billingGaps']))
        self.e['billing']['retirement']['completedAt'] = '2026-02-09T00:00:00Z'
        self.assertTrue(any('still present' in gap for gap in report(self.i, self.e)['billingGaps']))
        self.e['billing']['retirement']['removed'][0]['uid'] = 'replacement'
        self.assertTrue(any('unaccounted' in gap for gap in report(self.i, self.e)['billingGaps']))

    def test_json_duplicate_nan_symlink_and_nonregular_inputs_are_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); path = root / 'bad.json'
            for raw in ['{"x":1,"x":2}', '{"x":NaN}']:
                path.write_text(raw)
                with self.assertRaises(ValueError): p.read(path)
            link = root / 'link'; link.symlink_to(path)
            with self.assertRaises(ValueError): p.read(link)
            with self.assertRaises(ValueError): p.read(root)

    def test_cli_review_gaps_private_exclusive_output_and_redacted_errors(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp); inventory = root / 'inventory.json'; output = root / 'packet.json'
            inventory.write_text(json.dumps(self.i))
            self.assertEqual(p.main(['--inventory', str(inventory), '--now', AT, '--out', str(output)]), 2)
            self.assertEqual(output.stat().st_mode & 0o777, 0o600)
            original = output.read_bytes()
            with redirect_stderr(io.StringIO()):
                self.assertEqual(p.main(['--inventory', str(inventory), '--out', str(output)]), 1)
            self.assertEqual(output.read_bytes(), original)
            evidence = root / 'evidence.json'; self.e['inventorySHA256'] = hashlib.sha256(inventory.read_bytes()).hexdigest()
            self.e['password'] = 'SENTINEL_PRIVATE_PAYLOAD'; evidence.write_text(json.dumps(self.e))
            stdout, stderr = io.StringIO(), io.StringIO()
            with redirect_stdout(stdout), redirect_stderr(stderr):
                self.assertEqual(p.main(['--inventory', str(inventory), '--evidence', str(evidence), '--now', AT]), 1)
            self.assertNotIn('SENTINEL_PRIVATE_PAYLOAD', stdout.getvalue() + stderr.getvalue())
            with redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                p.main(['--inventory', str(inventory), '--apply'])


if __name__ == '__main__':
    unittest.main(verbosity=2)
