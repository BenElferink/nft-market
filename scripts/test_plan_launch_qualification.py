"""Synthetic offline proposal cases; no target measurements, auth or network."""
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

SCRIPT = Path(__file__).with_name('plan-launch-qualification.py')
spec = importlib.util.spec_from_file_location('launch_proposal', SCRIPT)
plan = importlib.util.module_from_spec(spec)
spec.loader.exec_module(plan)
NOW = datetime(2026, 10, 25, 12, tzinfo=timezone.utc)
SHA = 'a' * 64


def stamp(value):
    return value.isoformat().replace('+00:00', 'Z')


def fixture(now=NOW):
    """Complete input shape with synthetic refs and deliberately unknown results."""
    return {
        'schemaVersion': 1,
        'release': {'revision': 'b' * 40,
                    'apiImage': 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/public-api@sha256:' + SHA,
                    'workerImage': 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/continuous-worker@sha256:' + SHA},
        'source': {'observedAt': stamp(now), 'evidenceSha256': SHA,
                   'primaryUID': '00000000-0000-4000-8000-000000000197', 'databaseOID': 16385,
                   'sourceDatabaseBytes': 55_890_451_479, 'dumpBytes': None,
                   'migrationSetSha256': SHA, 'schemaSha256': None, 'indexSetSha256': None},
        'sql': {'resource': plan.SQL_RESOURCE, 'connectionName': plan.SQL_CONNECTION, 'createTime': plan.SQL_CREATED,
                'observedAt': stamp(now), 'evidenceSha256': SHA, 'databaseOID': None,
                'observedMaxConnections': 150, 'migrationSetSha256': SHA, 'schemaSha256': None, 'indexSetSha256': None},
        'apiObserved': {'observedAt': stamp(now), 'evidenceSha256': SHA, 'serviceUID': plan.API_UID,
                        'readyRevision': plan.API_RESOURCE + '/revisions/aggro-run-api-00001-fixture',
                        'minInstances': 0, 'maxInstances': 1, 'concurrency': 1, 'poolSize': 2},
        'workerObserved': {'observedAt': None, 'evidenceSha256': None, 'uid': None, 'readyRevision': None},
        'proposal': {'apiMaxInstances': None, 'apiConcurrency': None},
        'dataPlan': {'method': 'full-logical-restore-then-migrate', 'receivingDatabase': 'aggro',
                     'coldTargetDisposition': 'replace-exact-cold-database-after-separate-approval',
                     'physical': {name: None for name in ('capacityBytes', 'baseUsedBytes', 'additionalWalPeakBytes',
                                 'additionalIndexPeakBytes', 'additionalRestoreScratchPeakBytes', 'observedAt', 'evidenceSha256')}},
        'workload': {name: None for name in ('totalSeconds', 'trafficSeconds', 'maxRequests', 'maxConcurrency',
                     'distinctKeys', 'coldStartSamples', 'idleObservationSeconds', 'interruptions', 'requestsPerSecond', 'selectorEvidenceSha256')},
        'provider': {'mode': 'unchanged-reviewed-source', 'maximumExtraRequests': None, 'maximumExtraSessions': None,
                     'identityEvidenceSha256': None, 'meterEvidenceSha256': None},
        'funding': {'maximumExperimentUsd': None, 'experimentComponentsUsdMicros': dict.fromkeys(plan.COSTS),
                    'monthlyGrossComponentsUsdMicros': dict.fromkeys(plan.COSTS), 'costEvidenceAt': None,
                    'expiresAt': None, 'cleanupOwner': None},
        'evidence': dict.fromkeys(plan.GATES),
    }


def selected_workload():
    value = fixture()
    value['proposal'].update(apiMaxInstances=1, apiConcurrency=1)
    value['workload'].update(totalSeconds=14400, trafficSeconds=900, maxRequests=1000,
                             maxConcurrency=1, distinctKeys=64, coldStartSamples=5,
                             idleObservationSeconds=1800, interruptions=1, requestsPerSecond='1')
    policy = SCRIPT.resolve().parents[1] / 'backend/internal/api/cache-policy.json'
    value['workload']['characterization'] = {
        'purpose': 'sustained-low-rate-characterization',
        'cachePolicySha256': hashlib.sha256(policy.read_bytes()).hexdigest(),
        'marketTtlSeconds': 5, 'perRequestSeconds': 15,
        'phases': [dict(zip(('kind', 'requests', 'maxSeconds', 'distinctKeys', 'keyGroup'), row)) for row in (
            ('warmup', 1, 15, 1, 'shared-feed'), ('popular', 700, 715, 1, 'shared-feed'),
            ('unique', 32, 47, 32, 'unique-feeds'), ('private-authorization', 25, 40, 1, 'shared-feed'),
            ('private-cookie', 25, 40, 1, 'shared-feed'), ('wallet', 25, 40, 1, 'wallet'))],
    }
    return value


class ProposalTests(unittest.TestCase):
    def build(self, value=None):
        return plan.build(fixture() if value is None else value, SHA, NOW)

    def refuse(self, change):
        value = fixture()
        change(value)
        with self.assertRaises(ValueError):
            self.build(value)

    def test_partial_proposal_is_prepared_without_experiment_results(self):
        result = self.build()
        self.assertEqual(result['execution'], 'not-authorized')
        self.assertFalse(result['profileQualified'])
        self.assertFalse(result['targetEvidenceVerified'])
        self.assertFalse(result['automaticSelectionAllowed'])
        self.assertIsNone(result['controllerPublication'])
        self.assertTrue(all(x is None for x in result['acceptanceMetrics'].values()))
        self.assertEqual(result['profile']['workers'], 1)
        self.assertEqual(result['profile']['sqlTier'], 'db-custom-1-3840')

    def test_selected_characterization_binds_exact_work_without_qualifying_it(self):
        value = selected_workload()
        original = copy.deepcopy(value)
        result = self.build(value)
        review = result['workloadReview']
        self.assertEqual(review['purpose'], 'sustained-low-rate-characterization')
        self.assertEqual(review['definitionStatus'], 'selected-review-only')
        self.assertEqual((review['httpAttempts'], review['maximumPhaseSeconds'], review['distinctSemanticKeys']), (808, 897, 34))
        self.assertEqual(review['requestsIncludingSeparateColdSamples'], 813)
        popular = review['popularMeasurement']
        self.assertEqual(popular['plannedAttempts'], 700)
        self.assertEqual(popular['minimumHitsForUnchanged95PercentTarget'], 665)
        self.assertEqual(popular['minimumFirstToLastDispatchSeconds'], 699)
        self.assertEqual(popular['maximumPhaseSeconds'], 715)
        for field in ('actualHits', 'actualAttempts', 'actualHitMillionths', 'actualCachedOnlyP95Microseconds'):
            self.assertIsNone(popular[field])
        self.assertFalse(review['sustainedPopularAcceptanceEstablished'])
        self.assertIn('workload.sustainedPopularAcceptance', {row['code'] for row in result['gaps']})
        self.assertEqual(result['acceptanceTargets']['popularCacheHitMillionths'], 950000)
        self.assertFalse(result['profileQualified'])
        self.assertEqual(value, original)
        self.assertEqual(result['input'], original)

    def test_legacy_and_null_selections_remain_unknown(self):
        for explicit_null in (False, True):
            value = fixture()
            if explicit_null:
                value['workload']['characterization'] = None
            result = self.build(value)
            self.assertIsNone(result['workloadReview']['purpose'])
            self.assertIn('workload.characterization', {row['code'] for row in result['gaps']})
            self.assertIsNone(result['workloadReview']['httpAttempts'])
            self.assertFalse(result['workloadReview']['sustainedPopularAcceptanceEstablished'])

    def test_changed_characterization_cannot_hide_under_same_purpose(self):
        changes = (
            lambda c: c.update(purpose='sustained-popular-acceptance'),
            lambda c: c.update(marketTtlSeconds=6),
            lambda c: c.update(perRequestSeconds=14),
            lambda c: c['phases'][0].update(requests=True),
            lambda c: c['phases'][1].update(requests=699),
            lambda c: c['phases'][1].update(maxSeconds=714),
            lambda c: c['phases'][2].update(distinctKeys=31),
            lambda c: c['phases'][3].update(keyGroup='other-feed'),
            lambda c: c.update(phases=c['phases'][::-1]),
            lambda c: c.update(extra='unsupported'),
        )
        for change in changes:
            value = selected_workload()
            change(value['workload']['characterization'])
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.build(value)

    def test_characterization_respects_parent_budget_and_global_pacing(self):
        for change in ({'requestsPerSecond': '2'}, {'maxConcurrency': 2}, {'maxRequests': 812},
                       {'trafficSeconds': 896}, {'distinctKeys': 33}):
            value = selected_workload(); value['workload'].update(change)
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.build(value)
        value = selected_workload(); value['workload']['maxRequests'] = 813
        self.assertEqual(self.build(value)['workloadReview']['requestsIncludingSeparateColdSamples'], 813)

    def test_unknown_bounds_are_not_filled_from_the_selection(self):
        value = selected_workload()
        for field in ('coldStartSamples', 'maxRequests', 'distinctKeys', 'trafficSeconds', 'maxConcurrency', 'requestsPerSecond'):
            value['workload'][field] = None
        result = self.build(value)
        self.assertIsNone(result['workloadReview']['requestsIncludingSeparateColdSamples'])
        self.assertIsNone(result['input']['workload']['requestsPerSecond'])
        self.assertIsNone(result['input']['workload']['distinctKeys'])
        self.assertFalse(result['profileQualified'])

    def test_cache_binding_is_source_only_and_unknown_is_not_a_match(self):
        value = selected_workload()
        review = self.build(value)['workloadReview']
        self.assertIn('deployed-runtime-unverified', review['cachePolicyScope'])
        value['workload']['characterization']['cachePolicySha256'] = None
        result = self.build(value)
        self.assertIn('workload.characterization.cachePolicySha256', {row['code'] for row in result['gaps']})
        self.assertIsNone(result['input']['workload']['characterization']['cachePolicySha256'])
        value['workload']['characterization']['cachePolicySha256'] = 'f' * 64
        with self.assertRaises(ValueError):
            self.build(value)

    def test_cost_worksheet_keeps_unknowns_and_retention_liabilities(self):
        result = self.build()
        rows = {row['component']: row for row in result['costInputWorksheet']}
        self.assertEqual(set(rows), set(plan.COSTS))
        self.assertTrue(all(row['experimentUsdMicros'] is None and row['monthlyGrossUsdMicros'] is None for row in rows.values()))
        self.assertIn('retained backup', rows['backupRetained']['liabilityHorizon'])
        self.assertIn('source rollback', rows['stackOverlap']['liabilityHorizon'])
        self.assertIn('after experiment', rows['collectorRegistry']['liabilityHorizon'])
        self.assertIsNone(result['costArithmetic']['experimentComponentsUsdMicros']['totalUsdMicros'])
        self.assertFalse(result['maximumIsApproved'])

    def test_runner_requirements_cannot_reuse_consumed_stage_authority(self):
        result = self.build()
        execution = result['executionRequirements']
        self.assertEqual(execution['maximumAutomaticRetries'], 0)
        self.assertIsNone(execution['runnerImage'])
        self.assertIsNone(execution['resourceLimitsEvidenceSha256'])
        self.assertEqual(execution['runnerResources'], {'cpuMilli': None, 'memoryMiB': None})
        self.assertFalse(execution['existingRetainedStageJobAllowanceApplicable'])
        driver = SCRIPT.with_name('run-private-launch-reads.py')
        self.assertEqual(execution['driverSha256'], hashlib.sha256(driver.read_bytes()).hexdigest())
        self.assertEqual(result['execution'], 'not-authorized')

    def test_real_planner_output_binds_to_private_runner_contract(self):
        # Synthetic native/selector fixtures stay tests; no execution is performed.
        spec = importlib.util.spec_from_file_location('read_contract_fixtures', SCRIPT.with_name('test_run_private_launch_reads.py'))
        fixtures = importlib.util.module_from_spec(spec); spec.loader.exec_module(fixtures)
        packet, _ = fixtures.characterization_fixture()
        value = fixture(now=fixtures.NOW)
        value['proposal'].update(apiMaxInstances=1, apiConcurrency=1)
        value['workload'] = selected_workload()['workload']
        value['release'].update(revision=packet['releaseRevision'], apiImage=packet['api']['image'])
        value['workload']['selectorEvidenceSha256'] = packet['approvals']['selectors']
        value['funding'].update(maximumExperimentUsd='2', expiresAt=stamp(fixtures.NOW + timedelta(hours=5)))
        proposal = plan.build(value, SHA, fixtures.NOW)
        packet['characterization'] = copy.deepcopy(value['workload']['characterization'])
        packet['proposalSHA256'] = hashlib.sha256(fixtures.driver.canonical(proposal)).hexdigest()
        selected = fixtures.driver.validate(packet, fixtures.NOW, proposal)
        self.assertEqual(len(selected), 34)
        self.assertFalse(proposal['profileQualified'])
        self.assertTrue(all(gate['evidenceSha256'] is None for gate in proposal['gates']))
        packet['phases'][1]['requests'] -= 1
        with self.assertRaises(ValueError):
            fixtures.driver.validate(packet, fixtures.NOW, proposal)

    def test_planning_residual_is_not_actual_free_headroom_or_dump_size(self):
        result = self.build()
        storage = result['storageArithmetic']
        self.assertEqual(storage['seventyPercentEnvelopeBytes'], 75_161_927_680)
        self.assertEqual(storage['planningResidualBytes'], 19_271_476_201)
        self.assertIn('includes existing indexes', storage['sourceFootprintMetric'])
        self.assertFalse(storage['actualFreeHeadroomProved'])
        self.assertIsNone(storage['reportedPeakBudgetBytes'])
        self.assertIsNone(result['input']['source']['dumpBytes'])

    def test_source_footprint_exhausting_envelope_is_a_gap_not_a_resize(self):
        value = fixture()
        value['source']['sourceDatabaseBytes'] = plan.DISK_BYTES
        result = self.build(value)
        self.assertLess(result['storageArithmetic']['planningResidualBytes'], 0)
        self.assertIn('planning.noResidual', {g['code'] for g in result['gaps']})
        self.assertEqual(result['profile']['declaredDiskGiB'], 100)

    def test_connection_budget_counts_all_fixed_roles_and_reserve(self):
        result = self.build()['connectionArithmetic']
        self.assertEqual(len(result['roleCaps']), 8)
        self.assertEqual(sum(result['roleCaps'].values()), 76)
        self.assertEqual(result['allocatedIncludingReserve'], 86)
        self.assertEqual(result['minimumMaxConnections'], 123)
        self.assertEqual(result['allowanceAt70Percent'], 105)
        self.assertFalse(result['qualificationProved'])
        self.refuse(lambda v: v['sql'].update(observedMaxConnections=200))
        self.refuse(lambda v: v['sql'].update(observedMaxConnections=True))

    def test_cold_stage_is_distinct_from_proposed_api_bounds(self):
        value = fixture()
        value['proposal'].update(apiMaxInstances=2, apiConcurrency=4)
        result = self.build(value)
        self.assertEqual(result['input']['apiObserved']['maxInstances'], 1)
        self.assertEqual(result['profile']['api']['maxInstances'], 2)
        self.assertFalse(result['profileQualified'])
        self.refuse(lambda v: v['apiObserved'].update(concurrency=20))
        self.refuse(lambda v: v['proposal'].update(apiMaxInstances=9))

    def test_worker_publication_is_not_a_measured_worker_identity(self):
        result = self.build()
        gaps = {g['code']: g for g in result['gaps']}
        self.assertEqual(gaps['workerObserved.uid']['phase'], 'acceptance')
        self.assertEqual(gaps['workerObserved.observedAt']['phase'], 'acceptance')
        self.assertIsNone(result['input']['workerObserved']['uid'])
        self.refuse(lambda v: v['workerObserved'].update(uid='00000000-0000-4000-8000-000000000197'))

    def test_exact_target_incarnation_api_and_worker_revisions(self):
        mutations = (lambda v: v['sql'].update(resource='projects/ben-gcloud/instances/production'),
                     lambda v: v['sql'].update(connectionName='ben-gcloud:us-central1:other'),
                     lambda v: v['sql'].update(createTime='2026-10-24T16:24:17.039Z'),
                     lambda v: v['apiObserved'].update(serviceUID='another-uid'),
                     lambda v: v['apiObserved'].update(readyRevision=plan.WORKER_RESOURCE+'/revisions/test'),
                     lambda v: v['source'].update(databaseOID=True))
        for change in mutations:
            self.refuse(change)

    def test_images_are_exact_immutable_component_pins(self):
        for image in ('api:latest', 'https://example.test/api', 'us-central1-docker.pkg.dev/other/project/api@sha256:'+SHA):
            self.refuse(lambda v: v['release'].update(apiImage=image))
        self.refuse(lambda v: v['release'].update(workerImage=v['release']['apiImage']))
        self.refuse(lambda v: v['release'].update(revision='main'))

    def test_historical_observations_remain_dated_gaps_without_refresh(self):
        value = fixture()
        original = stamp(NOW - timedelta(days=2))
        value['source']['observedAt'] = original
        result = self.build(value)
        self.assertEqual(result['input']['source']['observedAt'], original)
        self.assertIn('source.observedAt.stale', {g['code'] for g in result['gaps']})
        self.refuse(lambda v: v['source'].update(observedAt=stamp(NOW+timedelta(seconds=1))))
        self.refuse(lambda v: v['sql'].update(observedAt='2026-10-23T00:00:00Z'))

    def test_empty_destination_and_data_disposition_stay_explicit(self):
        result = self.build()
        gates = {g['gate']: g for g in result['gates']}
        self.assertEqual(gates['dataAndDispositionApproval']['status'], 'missing')
        self.assertEqual(gates['emptyDestination']['status'], 'missing')
        self.refuse(lambda v: v['dataPlan'].update(method='data-only-merge'))
        self.refuse(lambda v: v['dataPlan'].update(receivingDatabase='new-database'))
        self.refuse(lambda v: v['dataPlan'].update(coldTargetDisposition='approved'))

    def test_physical_unknown_and_exact_thirty_percent_boundary(self):
        value = fixture()
        physical = value['dataPlan']['physical']
        physical.update(capacityBytes=plan.DISK_BYTES, baseUsedBytes=plan.DISK_BYTES*7//10,
                         additionalWalPeakBytes=0, additionalIndexPeakBytes=0, additionalRestoreScratchPeakBytes=0)
        result = self.build(value)
        self.assertNotIn('physical.below30PercentFree', {g['code'] for g in result['gaps']})
        self.assertFalse(result['storageArithmetic']['actualFreeHeadroomProved'])
        physical['additionalWalPeakBytes'] = 1
        self.assertIn('physical.below30PercentFree', {g['code'] for g in self.build(value)['gaps']})

    def test_physical_contradictions_do_not_hide_behind_other_unknowns(self):
        self.refuse(lambda v: v['dataPlan']['physical'].update(capacityBytes=100, baseUsedBytes=101))
        self.refuse(lambda v: v['dataPlan']['physical'].update(capacityBytes=plan.DISK_BYTES+1))
        self.refuse(lambda v: v['dataPlan']['physical'].update(additionalWalPeakBytes=-1))
        self.refuse(lambda v: v['dataPlan']['physical'].update(baseUsedBytes=False))

    def test_partial_physical_lower_bound_keeps_complete_totals_unknown(self):
        for base, wal, fails in ((701, None, True), (600, 200, True), (700, None, False), (600, 100, False)):
            with self.subTest(base=base, wal=wal):
                value = fixture()
                value['dataPlan']['physical'].update(capacityBytes=1000, baseUsedBytes=base, additionalWalPeakBytes=wal)
                result = self.build(value)
                self.assertEqual('physical.below30PercentFree' in {g['code'] for g in result['gaps']}, fails)
                self.assertEqual(result['storageArithmetic']['knownPeakLowerBoundBytes'], base + (0 if wal is None else wal))
                self.assertIsNone(result['storageArithmetic']['reportedPeakBudgetBytes'])
                self.assertIsNone(result['storageArithmetic']['reportedFreeBudgetBytes'])
                self.assertIsNone(result['input']['dataPlan']['physical']['additionalIndexPeakBytes'])
        value = fixture()
        value['dataPlan']['physical'].update(baseUsedBytes=600, additionalWalPeakBytes=200)
        result = self.build(value)
        self.assertEqual(result['storageArithmetic']['knownPeakLowerBoundBytes'], 800)
        self.assertNotIn('physical.below30PercentFree', {g['code'] for g in result['gaps']})
        self.assertIsNone(result['storageArithmetic']['reportedFreeBudgetBytes'])
        self.assertIsNone(self.build()['storageArithmetic']['knownPeakLowerBoundBytes'])
        value['dataPlan']['physical'].update(baseUsedBytes=0, additionalWalPeakBytes=None)
        self.assertEqual(self.build(value)['storageArithmetic']['knownPeakLowerBoundBytes'], 0)
        self.assertIsNone(self.build(value)['storageArithmetic']['reportedPeakBudgetBytes'])

    def test_bounded_low_traffic_proposal_needs_no_growth_workload(self):
        value = fixture()
        value['proposal'].update(apiMaxInstances=1, apiConcurrency=1)
        value['workload'].update(totalSeconds=60, trafficSeconds=3, idleObservationSeconds=3,
                                 maxRequests=4, maxConcurrency=1, distinctKeys=2, coldStartSamples=2,
                                 interruptions=1, requestsPerSecond='0.5', selectorEvidenceSha256=SHA)
        result = self.build(value)
        self.assertEqual(result['input']['workload']['requestsPerSecond'], '0.5')
        self.assertNotIn('growth', result['input'])
        self.assertFalse(result['httpSafetyRequirements']['targetDriverImplementedByThisPlanner'])
        value['workload']['maxRequests'] = 3
        with self.assertRaises(ValueError):
            self.build(value)

    def test_duration_concurrency_request_and_interruption_bounds(self):
        mutations = (lambda v: v['workload'].update(totalSeconds=14401),
                     lambda v: v['workload'].update(maxRequests=1_000_001),
                     lambda v: v['workload'].update(maxConcurrency=True),
                     lambda v: v['workload'].update(interruptions=2),
                     lambda v: v['workload'].update(requestsPerSecond='NaN'),
                     lambda v: v['workload'].update(totalSeconds=60, trafficSeconds=30, idleObservationSeconds=30))
        for change in mutations:
            self.refuse(change)
        value = fixture()
        value['proposal'].update(apiMaxInstances=1, apiConcurrency=1)
        value['workload']['maxConcurrency'] = 2
        with self.assertRaises(ValueError):
            self.build(value)

    def test_partial_workload_bounds_refuse_already_impossible_proposals(self):
        changes = (
            lambda v: v['workload'].update(totalSeconds=50, trafficSeconds=60),
            lambda v: v['workload'].update(totalSeconds=50, idleObservationSeconds=60),
            lambda v: v['workload'].update(requestsPerSecond='1000', trafficSeconds=3600),
            lambda v: v['workload'].update(requestsPerSecond='1000', maxRequests=2),
            lambda v: v['workload'].update(maxRequests=1, coldStartSamples=2),
            lambda v: v['workload'].update(totalSeconds=2),
            lambda v: (v['proposal'].update(apiMaxInstances=1), v['workload'].update(maxConcurrency=21)),
            lambda v: (v['proposal'].update(apiConcurrency=1), v['workload'].update(maxConcurrency=9)),
        )
        for index, change in enumerate(changes):
            with self.subTest(case=index):
                self.refuse(change)
        value = fixture()
        value['workload'].update(requestsPerSecond='1000', maxRequests=1001)
        result = self.build(value)
        self.assertIsNone(result['input']['workload']['trafficSeconds'])
        self.assertIsNone(result['input']['workload']['coldStartSamples'])

    def test_provider_unchanged_and_zero_is_not_unknown_or_ingestion_proof(self):
        self.refuse(lambda v: v['provider'].update(mode='adder'))
        self.refuse(lambda v: v['provider'].update(mode='dingo'))
        self.refuse(lambda v: v['provider'].update(maximumExtraSessions=9))
        value = fixture()
        value['provider'].update(maximumExtraRequests=0, maximumExtraSessions=0)
        result = self.build(value)
        self.assertIn('provider.noIngestionBudget', {g['code'] for g in result['gaps']})
        self.assertFalse(result['profileQualified'])

    def test_cost_unknown_zero_and_full_totals_are_distinct(self):
        value = fixture()
        result = self.build(value)
        key = 'experimentComponentsUsdMicros'
        self.assertIsNone(result['costArithmetic'][key]['knownSubtotalUsdMicros'])
        value['funding'][key]['provider'] = 0
        result = self.build(value)
        self.assertEqual(result['costArithmetic'][key]['knownSubtotalUsdMicros'], 0)
        self.assertIsNone(result['costArithmetic'][key]['totalUsdMicros'])
        value['funding'][key] = dict.fromkeys(plan.COSTS, 100)
        self.assertEqual(self.build(value)['costArithmetic'][key]['totalUsdMicros'], 1900)

    def test_budget_pressure_unknown_ttl_and_no_billing_or_approval_claim(self):
        self.refuse(lambda v: v['funding'].update(maximumExperimentUsd='451'))
        self.refuse(lambda v: v['funding'].update(maximumExperimentUsd='-1'))
        self.refuse(lambda v: v['funding']['experimentComponentsUsdMicros'].update(provider=True))
        value = fixture()
        value['funding'].update(maximumExperimentUsd='1')
        value['funding']['experimentComponentsUsdMicros']['worker'] = 1_000_001
        with self.assertRaises(ValueError):
            self.build(value)
        value = fixture()
        value['funding']['monthlyGrossComponentsUsdMicros']['worker'] = 450_000_001
        result = self.build(value)
        self.assertIn('funding.monthlyAbove450', {g['code'] for g in result['gaps']})
        self.assertFalse(result['maximumIsApproved'])
        self.assertFalse(result['billingCapEnforced'])

    def test_partial_experiment_cost_hard_cap_with_unknown_selected_ceiling(self):
        value = fixture()
        value['funding']['experimentComponentsUsdMicros']['worker'] = 450_000_000
        result = self.build(value)
        costs = result['costArithmetic']['experimentComponentsUsdMicros']
        self.assertEqual(costs['knownSubtotalUsdMicros'], 450_000_000)
        self.assertIsNone(costs['totalUsdMicros'])
        self.assertIsNone(result['input']['funding']['maximumExperimentUsd'])
        self.assertIsNone(result['input']['funding']['experimentComponentsUsdMicros']['provider'])
        for worker, sql in ((450_000_001, None), (100_000_000, 350_000_001)):
            with self.subTest(worker=worker, sql=sql):
                value['funding']['experimentComponentsUsdMicros'].update(worker=worker, sqlCompute=sql)
                with self.assertRaises(ValueError):
                    self.build(value)

    def test_expiry_and_cost_freshness(self):
        self.refuse(lambda v: v['funding'].update(expiresAt=stamp(NOW)))
        self.refuse(lambda v: v['funding'].update(expiresAt=stamp(NOW+timedelta(days=32))))
        self.refuse(lambda v: v['funding'].update(costEvidenceAt=stamp(NOW+timedelta(seconds=1))))
        value = fixture()
        value['funding']['costEvidenceAt'] = stamp(NOW-timedelta(hours=49))
        self.assertIn('funding.costEvidenceAt.stale', {g['code'] for g in self.build(value)['gaps']})

    def test_gates_separate_pre_execution_from_later_acceptance(self):
        result = self.build()
        stages = {g['gate']: g['phase'] for g in result['gates']}
        self.assertEqual(stages['sourceSafety'], 'pre-execution')
        self.assertEqual(stages['fundingAndExecutionApproval'], 'pre-execution')
        for name in ('nativeRecovery', 'recovery', 'workerFreshness', 'coldStartAndScaleZero', 'meteredCosts'):
            if name in stages:
                self.assertEqual(stages[name], 'acceptance')
        self.assertNotIn('retirement', stages)
        self.assertNotIn('adder', stages)

    def test_all_supplied_refs_are_unverified_and_never_publish_or_activate(self):
        value = fixture()
        value['evidence'] = dict.fromkeys(plan.GATES, SHA)
        result = self.build(value)
        self.assertTrue(all(g['status']=='supplied-unverified' for g in result['gates']))
        self.assertFalse(result['profileQualified'])
        self.assertFalse(result['cutoverAuthorized'])
        self.assertFalse(result['registryReactivationAuthorized'])
        self.assertIsNone(result['controllerPublication'])
        self.assertEqual(result['execution'], 'not-authorized')

    def test_input_preserves_nulls_and_does_not_mutate_caller(self):
        value = fixture()
        original = copy.deepcopy(value)
        result = self.build(value)
        self.assertEqual(value, original)
        result['input']['source']['dumpBytes'] = 1
        self.assertEqual(value, original)
        self.assertEqual(result['plannerSha256'], hashlib.sha256(SCRIPT.read_bytes()).hexdigest())

    def test_no_extra_authority_credential_urls_or_growth_fields(self):
        self.refuse(lambda v: v.update(approved=True))
        self.refuse(lambda v: v['proposal'].update(workers=2))
        self.refuse(lambda v: v['proposal'].update(sqlTier='db-custom-4-16384'))
        self.refuse(lambda v: v['provider'].update(url='https://not-an-input.test'))
        self.refuse(lambda v: v['release'].update(password='not-an-input'))

    def test_reader_rejects_duplicate_nonfinite_fractional_and_oversized_json(self):
        with tempfile.TemporaryDirectory() as directory:
            p = Path(directory)/'input.json'
            for raw in (b'{"x":1,"x":2}', b'{"x":NaN}', b'{"x":1e400}', b'{"x":1.5}', b' '*1_048_577, b'\xff', b'['*2000):
                p.write_bytes(raw)
                with self.assertRaises(ValueError):
                    plan.read(p)

    def test_no_auth_network_or_child_process_needed(self):
        with tempfile.TemporaryDirectory() as directory:
            p, out = Path(directory)/'input.json', Path(directory)/'output.json'
            p.write_text(json.dumps(fixture(datetime.now(timezone.utc))))
            with patch.object(sys, 'argv', [str(SCRIPT), '--input', str(p), '--out', str(out)]), \
                    patch('socket.socket', side_effect=AssertionError('network prohibited')), \
                    patch('subprocess.run', side_effect=AssertionError('process prohibited')), \
                    patch('subprocess.Popen', side_effect=AssertionError('process prohibited')):
                runpy.run_path(str(SCRIPT), run_name='__main__')
            self.assertEqual(json.loads(out.read_text())['execution'], 'not-authorized')


class CliTests(unittest.TestCase):
    def cli(self, *args):
        return subprocess.run([sys.executable, '-B', str(SCRIPT), *map(str,args)], text=True,
                              capture_output=True, timeout=10, env=dict(os.environ,PYTHONDONTWRITEBYTECODE='1'))

    def test_cli_private_exclusive_output_and_reject_execution_switches(self):
        with tempfile.TemporaryDirectory() as directory:
            p, out = Path(directory)/'input.json', Path(directory)/'output.json'
            p.write_text(json.dumps(fixture(datetime.now(timezone.utc))))
            args = ('--input',p,'--out',out)
            result = self.cli(*args)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(stat.S_IMODE(out.stat().st_mode), 0o600)
            before = out.read_bytes()
            self.assertNotEqual(self.cli(*args).returncode, 0)
            self.assertEqual(out.read_bytes(), before)
            for option in ('--execute','--approve','--now'):
                self.assertNotEqual(self.cli(*args,option).returncode, 0)
            link = Path(directory)/'link.json'
            link.symlink_to(p)
            self.assertNotEqual(self.cli('--input',p,'--out',link).returncode,0)

    def test_cli_refusal_does_not_echo_values_or_leave_output(self):
        with tempfile.TemporaryDirectory() as directory:
            p, out = Path(directory)/'input.json', Path(directory)/'output.json'
            value = fixture(datetime.now(timezone.utc))
            value['source']['evidenceSha256'] = 'must-not-print-credential'
            p.write_text(json.dumps(value))
            result = self.cli('--input',p,'--out',out)
            self.assertNotEqual(result.returncode,0)
            self.assertNotIn('must-not-print-credential',result.stderr+result.stdout)
            self.assertFalse(out.exists())


if __name__ == '__main__':
    unittest.main()
