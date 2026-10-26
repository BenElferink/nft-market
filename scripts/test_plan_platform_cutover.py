"""Offline cutover packet tests. Every identity and receipt here is synthetic."""
import copy
from datetime import datetime, timedelta, timezone
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import runpy
import stat
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

SCRIPT = Path(__file__).with_name('plan-platform-cutover.py')
spec = importlib.util.spec_from_file_location('platform_cutover', SCRIPT)
plan = importlib.util.module_from_spec(spec)
spec.loader.exec_module(plan)
NOW = datetime(2026, 1, 1, 12, tzinfo=timezone.utc)
SHA = 'a' * 64
IMAGE = 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/api@sha256:' + SHA


def stamp(value):
    return value.isoformat().replace('+00:00', 'Z')


def fixture(now=NOW):
    common = {'observedAt': stamp(now), 'database': 'aggro', 'databaseOID': 16385, 'schemaSha256': SHA,
              'migrationSetSha256': SHA, 'indexSetSha256': SHA, 'evidenceSha256': SHA}
    return {
        'schemaVersion': 1, 'observedAt': stamp(now),
        'release': {'revision': 'b' * 40, 'schemaSha256': SHA, 'migrationSetSha256': SHA,
                    'indexSetSha256': SHA, 'images': dict(api=IMAGE, worker=IMAGE, console=IMAGE, authorizer=None, controller=None)},
        'source': dict(common, clusterResource='projects/ben-gcloud/locations/us-central1/clusters/localfixture',
                       primaryUID='00000000-0000-4000-8000-000000000198', checkpoint=None),
        'target': dict(common, resource='projects/ben-gcloud/instances/localfixture-sql',
                       createTime=stamp(now - timedelta(hours=1)), connectionName='ben-gcloud:us-central1:localfixture-sql',
                       dataState='qualification-fixture'),
        'writers': {family: {side: {'state': 'unknown', 'resources': [], 'evidenceSha256': None}
                            for side in ('source', 'target')} for family in plan.FAMILIES},
        'transfer': {'method': 'full-logical-restore-then-migrate', 'destinationPreparation': 'replace-exact-cold-database',
                     'destinationApprovalEvidenceSha256': None, 'emptyDestinationEvidenceSha256': None,
                     'dumpEvidenceSha256': None, 'postRestoreEvidenceSha256': None},
        'rollback': {'targetWriteState': 'unknown', 'handoffAt': None, 'handoffEvidenceSha256': None,
                     'firstTargetWriteAt': None, 'observationEvidenceSha256': None},
        'budget': {'costEvidenceAt': stamp(now), 'reviewExpiresAt': stamp(now + timedelta(hours=12)),
                   'overlapExpiresAt': stamp(now + timedelta(days=8)), 'maximumUsd': '35.00',
                   'overlapCostsUsd': {name: '1.00' for name in plan.COSTS},
                   'retainedTargetMonthlyUsd': '66.31', 'retainedSourceMonthlyUsd': None, 'cleanupOwner': 'local-reviewer'},
        'evidence': {gate: None for gate in plan.GATES},
    }


def resource(family='api', name='api', role=None):
    return {'resource': 'projects/ben-gcloud/locations/us-central1/services/' + name,
            'sqlRole': role or plan.FAMILIES[family], 'image': IMAGE, 'startAuthority': 'request', 'state': 'stopped'}


class PlanTests(unittest.TestCase):
    def build(self, value=None):
        return plan.build(fixture() if value is None else value, SHA, NOW)

    def refuse(self, change):
        value = fixture()
        change(value)
        with self.assertRaises(ValueError):
            self.build(value)

    def test_review_packet_binds_source_without_authority_or_mutation(self):
        value = fixture()
        original = copy.deepcopy(value)
        result = self.build(value)
        self.assertEqual(value, original)
        self.assertEqual(result['inventorySha256'], SHA)
        self.assertEqual(result['generatorSha256'], hashlib.sha256(SCRIPT.read_bytes()).hexdigest())
        self.assertEqual(result['inventory']['source']['primaryUID'], value['source']['primaryUID'])
        self.assertEqual(result['execution'], 'not-authorized')
        self.assertEqual(result['preparation'], 'review-packet-only')
        self.assertFalse(result['readiness']['liveEvidenceVerified'])
        self.assertFalse(result['readiness']['launchQualified'])
        self.assertIn('gate.imageRetention', {g['code'] for g in result['missingEvidence']})
        result['inventory']['source']['databaseOID'] = 1
        self.assertEqual(value, original)

    def test_supplied_hashes_never_become_live_proof_or_approval(self):
        value = fixture()
        value['evidence'] = {gate: SHA for gate in plan.GATES}
        result = self.build(value)
        self.assertTrue(all(gate['status'] == 'supplied-unverified' for gate in result['gates']))
        self.assertEqual(result['readiness']['status'], 'not-established')
        self.assertFalse(result['readiness']['approvalVerified'])
        self.assertFalse(result['retirement']['authorized'])
        self.assertIsNone(result['retirement']['earliestRetirementAt'])

    def test_post_cutover_retirement_does_not_become_a_first_cutover_gate(self):
        result = self.build()
        phases = result['gatePhases']
        self.assertEqual(phases['rollback-only'], ['rollbackApproval'])
        self.assertEqual(phases['retirement-only'], ['retirement'])
        self.assertNotIn('retirement', phases['first-cutover'])
        self.assertNotIn('rollbackApproval', phases['first-cutover'])
        self.assertTrue({'cutoverApproval', 'nativeRecovery', 'targetCapacity', 'handoff'} <= set(phases['first-cutover']))
        self.assertEqual({g['gate'] for g in result['gates'] if g['phase'] == 'first-cutover'}, set(phases['first-cutover']))

    def test_cold_target_is_not_an_empty_transfer_destination(self):
        result = self.build()
        self.assertIn('transfer.destination', {g['code'] for g in result['missingEvidence']})
        self.assertFalse(result['transferBoundary']['databaseReplacementAuthorized'])
        self.assertFalse(result['transferBoundary']['sqlInstanceDeletionPlanned'])
        self.assertTrue(result['transferBoundary']['retainInstanceProtectionAndBackups'])
        self.refuse(lambda v: v['transfer'].update(emptyDestinationEvidenceSha256=SHA))
        self.refuse(lambda v: v['transfer'].update(destinationPreparation='use-verified-empty-database'))
        self.refuse(lambda v: v['target'].update(dataState='production'))
        self.refuse(lambda v: v['transfer'].update(method='data-only'))

    def test_empty_destination_still_has_unverified_gates(self):
        value = fixture()
        value['target']['dataState'] = 'empty'
        value['transfer'].update(destinationPreparation='use-verified-empty-database',
                                  emptyDestinationEvidenceSha256=SHA, dumpEvidenceSha256=SHA,
                                  postRestoreEvidenceSha256=SHA, destinationApprovalEvidenceSha256=SHA)
        result = self.build(value)
        self.assertNotIn('transfer.destination', {g['code'] for g in result['missingEvidence']})
        self.assertFalse(result['readiness']['liveEvidenceVerified'])

    def test_malformed_or_mutable_release_images_are_refused(self):
        for image in ('sha256:' + SHA, 'api:latest', IMAGE + ':tag', IMAGE.replace('/api@', '/../api@'), IMAGE.replace('ben-gcloud', 'another-project')):
            with self.subTest(image=image):
                self.refuse(lambda v: v['release']['images'].update(api=image))
        self.refuse(lambda v: v['release'].update(revision='main'))
        self.refuse(lambda v: v['release'].update(schemaSha256='x' * 64))

    def test_unpublished_api_and_console_are_gaps_not_local_image_pins(self):
        value = fixture()
        value['release']['images'].update(api=None, console=None)
        result = self.build(value)
        codes = {gap['code'] for gap in result['missingEvidence']}
        self.assertTrue({'release.images.api', 'release.images.console'} <= codes)
        self.assertIsNone(result['inventory']['release']['images']['api'])
        self.assertIsNone(result['inventory']['release']['images']['console'])
        self.assertEqual(result['execution'], 'not-authorized')
        self.assertFalse(result['readiness']['launchQualified'])
        for component in ('api', 'console'):
            for image in ('sha256:' + SHA, 'local/prepared:amd64', IMAGE.replace('ben-gcloud', 'other')):
                with self.subTest(component=component, image=image):
                    value['release']['images'][component] = image
                    with self.assertRaises(ValueError): self.build(value)
                    value['release']['images'][component] = None

    def test_historical_native_times_remain_stale_under_a_fresh_inventory(self):
        value = fixture()
        value['source']['observedAt'] = stamp(NOW - timedelta(hours=25))
        value['target'].update(observedAt=stamp(NOW - timedelta(hours=26)), createTime=stamp(NOW - timedelta(days=2)))
        original = copy.deepcopy(value)
        result = self.build(value)
        self.assertEqual(value, original)
        self.assertEqual(result['inventory'], original)
        codes = {gap['code'] for gap in result['missingEvidence']}
        self.assertTrue({'source.observedAt.stale', 'target.observedAt.stale'} <= codes)
        for side in ('source', 'target'):
            review = result['nativeObservationReview'][side]
            self.assertEqual(review['observedAt'], original[side]['observedAt'])
            self.assertEqual(review['status'], 'stale-supplied-unverified')
            self.assertFalse(review['ageWithin24Hours'])
            self.assertFalse(review['nativeIdentityVerified'])
        self.assertFalse(result['readiness']['liveEvidenceVerified'])
        self.assertFalse(result['readiness']['approvalVerified'])

    def test_native_age_boundary_does_not_verify_identity(self):
        value = fixture()
        value['source']['observedAt'] = stamp(NOW - timedelta(hours=24))
        value['target'].update(observedAt=stamp(NOW - timedelta(hours=24, microseconds=1)), createTime=stamp(NOW - timedelta(days=2)))
        result = self.build(value)
        self.assertTrue(result['nativeObservationReview']['source']['ageWithin24Hours'])
        self.assertEqual(result['nativeObservationReview']['source']['status'], 'supplied-unverified')
        self.assertFalse(result['nativeObservationReview']['target']['ageWithin24Hours'])
        self.assertFalse(result['nativeObservationReview']['source']['nativeIdentityVerified'])
        self.assertNotIn('source.observedAt.stale', {gap['code'] for gap in result['missingEvidence']})

    def test_separate_published_indexers_do_not_qualify_a_combined_worker(self):
        value = fixture()
        value['release']['images'].update(worker=None, chainIndexer=IMAGE, marketIndexer=IMAGE)
        result = self.build(value)
        self.assertIn('release.images.worker', {g['code'] for g in result['missingEvidence']})
        self.assertIsNone(result['inventory']['release']['images']['worker'])
        value['release']['images'].pop('marketIndexer')
        with self.assertRaises(ValueError):
            self.build(value)

    def test_exact_database_identity_and_unknown_schema_are_distinct(self):
        for change in (lambda v: v['source'].update(primaryUID=False),
                       lambda v: v['source'].update(databaseOID=True),
                       lambda v: v['target'].update(database='postgres'),
                       lambda v: v['target'].update(connectionName='ben-gcloud:us-central1:other'),
                       lambda v: v['target'].update(resource='projects/another-project/instances/localfixture-sql')):
            self.refuse(change)
        value = fixture()
        value['source']['schemaSha256'] = None
        value['target']['databaseOID'] = None
        result = self.build(value)
        codes = {gap['code'] for gap in result['missingEvidence']}
        self.assertIn('source.schemaSha256', codes)
        self.assertIn('source.schemaReconciliation', codes)
        self.assertIn('target.databaseOID', codes)

    def test_eight_families_and_consistent_presence_are_required(self):
        self.refuse(lambda v: v['writers'].pop('operator'))
        self.refuse(lambda v: v['writers']['api']['source'].update(state='present'))
        self.refuse(lambda v: v['writers']['api']['source'].update(state='absent', resources=[resource()]))
        self.refuse(lambda v: v['writers']['api']['source'].update(state='running'))
        self.refuse(lambda v: v['writers']['api']['target'].update(resources=[resource(role='postgres')]))

    def test_legacy_source_role_and_colocated_capabilities_remain_distinct(self):
        value = fixture()
        for family in ('indexer', 'collector'):
            value['writers'][family]['target'].update(state='present', resources=[resource(family, 'shared-worker')], evidenceSha256=SHA)
        value['writers']['api']['source'].update(state='present', resources=[resource(role='aggro_app')], evidenceSha256=SHA)
        result = self.build(value)
        self.assertEqual(result['inventory']['writers']['collector']['target']['resources'][0]['sqlRole'], 'aggro_console_collector')
        value['writers']['api']['source']['resources'] *= 2
        with self.assertRaises(ValueError):
            self.build(value)

    def test_missing_inventory_image_and_absence_proof_are_gaps(self):
        value = fixture()
        writer = resource()
        writer['image'] = None
        writer['sqlRole'] = None
        value['writers']['api']['source'].update(state='present', resources=[writer], evidenceSha256=SHA)
        value['writers']['controller']['target'].update(state='absent')
        result = self.build(value)
        codes = {gap['code'] for gap in result['missingEvidence']}
        self.assertIn('writers.api.source.image', codes)
        self.assertIn('writers.api.source.sqlRole', codes)
        self.assertIn('writers.controller.target', codes)

    def test_resource_and_total_cardinality_bounds(self):
        self.refuse(lambda v: v['writers']['api']['source'].update(resources=[resource(name=str(i)) for i in range(17)]))
        value = fixture()
        for family in plan.FAMILIES:
            value['writers'][family]['source'].update(resources=[resource(family, family + str(i)) for i in range(16)])
        self.build(value)
        value['writers']['api']['target']['resources'] = [resource()]
        with self.assertRaises(ValueError):
            self.build(value)

    def test_unknown_target_write_requires_post_write_reconciliation(self):
        result = self.build()
        self.assertEqual(result['rollbackBoundary']['selectedReviewPath'], 'preserve-both-and-reconcile')
        self.assertFalse(result['rollbackBoundary']['automaticSourceResume'])
        self.assertFalse(result['rollbackBoundary']['selectionIsVerified'])
        self.refuse(lambda v: v['rollback'].update(targetWriteState='none-since-handoff'))
        self.refuse(lambda v: v['rollback'].update(firstTargetWriteAt=stamp(NOW)))

    def test_none_since_handoff_requires_exact_references_and_no_first_write(self):
        value = fixture()
        value['rollback'].update(targetWriteState='none-since-handoff', handoffAt=stamp(NOW),
                                 handoffEvidenceSha256=SHA, observationEvidenceSha256=SHA)
        result = self.build(value)
        self.assertEqual(result['rollbackBoundary']['selectedReviewPath'], 'conditional-source-resume')
        self.assertFalse(result['rollbackBoundary']['automaticSourceResume'])
        value['rollback']['firstTargetWriteAt'] = stamp(NOW)
        with self.assertRaises(ValueError):
            self.build(value)

    def test_observed_writes_bind_order_and_preserve_both(self):
        value = fixture()
        value['rollback'].update(targetWriteState='writes-since-handoff', handoffAt=stamp(NOW - timedelta(minutes=1)),
                                 handoffEvidenceSha256=SHA, observationEvidenceSha256=SHA, firstTargetWriteAt=stamp(NOW))
        self.assertEqual(self.build(value)['rollbackBoundary']['selectedReviewPath'], 'preserve-both-and-reconcile')
        for timestamp in (stamp(NOW - timedelta(minutes=2)), stamp(NOW + timedelta(seconds=1)), None):
            value['rollback']['firstTargetWriteAt'] = timestamp
            with self.assertRaises(ValueError):
                self.build(value)

    def test_checkpoint_is_only_an_observation_and_age_is_not_native_window(self):
        value = fixture()
        value['source']['checkpoint'] = {'slot': 74954786, 'blockHash': SHA, 'observedAt': '2020-01-01T00:00:00Z', 'evidenceSha256': SHA}
        result = self.build(value)
        self.assertIn('Observation only', result['checkpointUse'])
        self.assertFalse(result['nativeWindow']['instanceAgeProvesRecoverableWindow'])
        self.assertEqual(result['nativeWindow']['sevenDayInstanceAgeAt'], stamp(NOW - timedelta(hours=1) + timedelta(days=7)))
        value['source']['checkpoint']['observedAt'] = stamp(NOW + timedelta(seconds=1))
        with self.assertRaises(ValueError):
            self.build(value)
        value['source']['checkpoint']['observedAt'] = stamp(NOW)
        value['source']['observedAt'] = stamp(NOW - timedelta(seconds=1))
        with self.assertRaises(ValueError):
            self.build(value)

    def test_expiry_and_freshness_do_not_accept_future_or_naive_observations(self):
        mutations = (lambda v: v.update(observedAt=stamp(NOW - timedelta(days=2))),
                     lambda v: v.update(observedAt=stamp(NOW + timedelta(seconds=1))),
                     lambda v: v.update(observedAt='2026-01-01T12:00:00'),
                     lambda v: v['target'].update(createTime=stamp(NOW + timedelta(seconds=1))),
                     lambda v: v['source'].update(observedAt=stamp(NOW + timedelta(seconds=1))),
                     lambda v: v['target'].update(observedAt=stamp(NOW + timedelta(seconds=1))),
                     lambda v: v['budget'].update(costEvidenceAt=stamp(NOW - timedelta(hours=49))),
                     lambda v: v['budget'].update(reviewExpiresAt=stamp(NOW)),
                     lambda v: v['budget'].update(reviewExpiresAt=stamp(NOW + timedelta(hours=25))),
                     lambda v: v['budget'].update(overlapExpiresAt=stamp(NOW + timedelta(days=32))))
        for mutation in mutations:
            self.refuse(mutation)

    def test_unknown_costs_do_not_become_a_total_or_billing_cap(self):
        value = fixture()
        value['budget']['overlapCostsUsd']['sourceHosting'] = None
        result = self.build(value)
        self.assertEqual(result['costReview']['knownOverlapSubtotalUsd'], '8.00')
        self.assertIsNone(result['costReview']['forecastTotalUsd'])
        self.assertFalse(result['costReview']['ceilingIsBillingCap'])
        self.assertFalse(result['costReview']['expiryCausesAutomaticDeletion'])
        for amount in ('NaN', '-1', '1e2', True, '451'):
            self.refuse(lambda v: v['budget'].update(maximumUsd=amount))
        self.refuse(lambda v: v['budget']['overlapCostsUsd'].update(targetSql='36'))

    def test_undecided_production_budget_and_catalog_remain_explicit_gaps(self):
        value = fixture()
        value['release'].update(schemaSha256=None, indexSetSha256=None)
        value['budget'].update(costEvidenceAt=None, overlapExpiresAt=None, maximumUsd=None,
                               cleanupOwner=None, retainedTargetMonthlyUsd=None)
        value['budget']['overlapCostsUsd'] = {name: None for name in plan.COSTS}
        result = self.build(value)
        codes = {gap['code'] for gap in result['missingEvidence']}
        self.assertTrue({'release.schemaSha256', 'release.indexSetSha256', 'budget.maximumUsd',
                         'budget.overlapExpiresAt', 'budget.cleanupOwner', 'budget.costEvidenceAt'} <= codes)
        self.assertIsNone(result['costReview']['knownOverlapSubtotalUsd'])
        self.assertIsNone(result['costReview']['forecastTotalUsd'])
        self.assertFalse(result['costReview']['maximumIsApproved'])
        self.refuse(lambda v: v['release'].update(migrationSetSha256=None))

    def test_unsupported_fields_and_claimed_approval_are_refused(self):
        self.refuse(lambda v: v.update(approved=True))
        self.refuse(lambda v: v['evidence'].update(secret='sensitive'))
        self.refuse(lambda v: v['source'].update(databaseUrl='postgres://sensitive'))
        self.refuse(lambda v: v['rollback'].update(sourceResumeApproved=True))

    def test_reader_rejects_duplicate_nonfinite_oversize_and_malformed_json(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'input.json'
            for raw in (b'{"schemaVersion":1,"schemaVersion":1}', b'{"value":NaN}', b'{"value":1e400}', b'{"value":1.25}',
                        b'{}' * (plan.MAX_BYTES // 2 + 1), b'\xff', b'[' * 2000):
                path.write_bytes(raw)
                with self.assertRaises(ValueError):
                    plan.read(path)
            raw = json.dumps(fixture()).encode()
            path.write_bytes(raw)
            value, fingerprint = plan.read(path)
            self.assertEqual(value, fixture())
            self.assertEqual(fingerprint, hashlib.sha256(raw).hexdigest())

    def test_offline_cli_path_requires_no_network_or_child_process(self):
        with tempfile.TemporaryDirectory() as directory:
            source, output = Path(directory) / 'input.json', Path(directory) / 'packet.json'
            source.write_text(json.dumps(fixture(datetime.now(timezone.utc))))
            with patch.object(sys, 'argv', [str(SCRIPT), '--inventory', str(source), '--out', str(output)]), \
                    patch('socket.socket', side_effect=AssertionError('network prohibited')), \
                    patch('subprocess.run', side_effect=AssertionError('child process prohibited')), \
                    patch('subprocess.Popen', side_effect=AssertionError('child process prohibited')):
                runpy.run_path(str(SCRIPT), run_name='__main__')
            self.assertEqual(json.loads(output.read_text())['execution'], 'not-authorized')


class CliTests(unittest.TestCase):
    def run_cli(self, *arguments):
        return subprocess.run([sys.executable, '-B', str(SCRIPT), *map(str, arguments)],
                              capture_output=True, text=True, timeout=10,
                              env=dict(os.environ, PYTHONDONTWRITEBYTECODE='1'))

    def test_cli_private_output_no_overwrite_or_symlink_follow(self):
        with tempfile.TemporaryDirectory() as directory:
            source, output = Path(directory) / 'input.json', Path(directory) / 'packet.json'
            source.write_text(json.dumps(fixture(datetime.now(timezone.utc))))
            args = ('--inventory', source, '--out', output)
            first = self.run_cli(*args)
            self.assertEqual(first.returncode, 0, first.stderr)
            self.assertEqual(stat.S_IMODE(output.stat().st_mode), 0o600)
            original = output.read_bytes()
            self.assertNotEqual(self.run_cli(*args).returncode, 0)
            self.assertEqual(output.read_bytes(), original)
            link = Path(directory) / 'link.json'
            link.symlink_to(source)
            self.assertNotEqual(self.run_cli('--inventory', source, '--out', link).returncode, 0)
            self.assertEqual(json.loads(source.read_text())['schemaVersion'], 1)

    def test_cli_failure_is_secret_free_and_creates_no_packet(self):
        with tempfile.TemporaryDirectory() as directory:
            source, output = Path(directory) / 'input.json', Path(directory) / 'packet.json'
            value = fixture(datetime.now(timezone.utc))
            value['target']['createTime'] = 'must-not-print-this-secret'
            source.write_text(json.dumps(value))
            result = self.run_cli('--inventory', source, '--out', output)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn('must-not-print-this-secret', result.stderr + result.stdout)
            self.assertFalse(output.exists())
            self.assertNotEqual(self.run_cli('--inventory', source, '--out', output, '--execute').returncode, 0)
            self.assertNotEqual(self.run_cli('--inventory', source, '--out', output, '--approve').returncode, 0)


if __name__ == '__main__':
    unittest.main()
