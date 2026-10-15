"""GET-only Lease diagnostics with saved fixtures; no live cluster dependency."""
import copy
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest

import operator_leases as leases
import operator_report
from test_operator_report import pod, replica, workload

BEFORE = '2026-10-15T10:00:00Z'
AFTER = '2026-10-15T10:05:00Z'


def lease():
    return {'kind': 'Lease', 'metadata': {'name': 'cert-manager-controller', 'namespace': 'cert-manager', 'uid': 'lease-uid',
                                         'annotations': {'private': 'never-print'}},
            'spec': {'holderIdentity': 'operator-new-uid', 'acquireTime': '2026-10-15T09:00:00Z',
                     'renewTime': BEFORE, 'leaseDurationSeconds': 60, 'leaseTransitions': 4,
                     'secret': 'never-print'}}


def resources():
    obj = pod()
    obj['metadata']['annotations'] = {'private': 'never-print'}
    obj['spec']['containers'][0]['env'] = [{'name': 'PRIVATE', 'value': 'never-print'}]
    obj['status']['conditions'] = [{'type': 'Ready', 'status': 'True'}]
    obj['status']['containerStatuses'] = [{'name': 'operator', 'ready': True, 'restartCount': 2,
        'lastState': {'terminated': {'reason': 'Error', 'exitCode': 1, 'finishedAt': BEFORE, 'message': 'never-print'}}}]
    result = operator_report.build_report([obj], workloads=[workload()], replicasets=[replica()])
    result['context'] = 'explicit-context'
    return result


def snapshot(at=BEFORE):
    return leases.build_report(resources(), {'cert-manager': [lease()], 'cnpg-system': []}, started_at=at, finished_at=at)


class ObservationTests(unittest.TestCase):
    def test_whitelisted_resources_health_leases_without_raw_specs_or_logs(self):
        result = snapshot()
        operator = result['operators'][0]
        self.assertEqual(operator['name'], 'cert-manager')
        self.assertEqual(operator['ready_pods'], 1)
        self.assertEqual(operator['pods'][0]['containers'][0]['restart_count'], 2)
        self.assertEqual(operator['pods'][0]['effective_requests']['cpu_milli'], 100)
        self.assertEqual(operator['pods'][0]['node'], 'worker')
        self.assertEqual(result['leases'][0]['holder_identity'], 'operator-new-uid')
        self.assertEqual(result['leases'][0]['renew_age_seconds'], 0)
        self.assertNotIn('never-print', json.dumps(result))
        self.assertIn('cnpg-controller-manager', {row['name'] for row in result['operators']})
        self.assertTrue(any('not API latency' in message for message in result['warnings']))

    def test_expected_lease_coverage_does_not_confuse_other_lease_or_no_election(self):
        result = snapshot()
        self.assertEqual(result['operators'][0]['lease_coverage'], 'observed')
        self.assertEqual(result['operators'][1]['lease_coverage'], 'unknown-expected-lease-missing')
        self.assertEqual(result['operators'][2]['lease_coverage'], 'not-applicable-no-leader-election')
        obj = lease()
        obj['metadata']['name'] = 'unrelated'
        obj['spec']['holderIdentity'] = 'never-print'
        result = leases.build_report(resources(), {'cert-manager': [obj], 'cnpg-system': None})
        self.assertEqual(result['leases'], [])
        self.assertEqual(result['operators'][0]['lease_coverage'], 'unknown-expected-lease-missing')
        self.assertEqual(result['operators'][-1]['lease_coverage'], 'unknown-lease-api-unavailable')
        self.assertNotIn('never-print', json.dumps(result))
        obj = lease()
        for field in ('holderIdentity', 'leaseDurationSeconds', 'renewTime'):
            incomplete = copy.deepcopy(obj)
            incomplete['spec'].pop(field)
            result = leases.build_report(resources(), {'cert-manager': [incomplete]}, finished_at=BEFORE)
            self.assertEqual(result['operators'][0]['lease_coverage'], 'unknown-incomplete-lease')

    def test_missing_deployment_replica_shortfall_zero_desired_are_coverage_gaps(self):
        result = snapshot()
        self.assertEqual(result['operators'][0]['sampling_coverage'], 'unknown-missing-runtime-coverage')
        self.assertIsNone(result['operators'][-1]['desired_replicas'])
        value = resources()
        value['workloads'][0]['desired_replicas'] = 1
        self.assertEqual(leases.build_report(value, {})['operators'][0]['sampling_coverage'], 'observed')
        value['workloads'][0]['desired_replicas'] = 0
        self.assertEqual(leases.build_report(value, {})['operators'][0]['sampling_coverage'], 'unknown-missing-runtime-coverage')

    def test_unusable_holder_identities_are_unknown_and_sanitized(self):
        for invalid in (None, '', ' \t\n', {}, {'private': 'never-print'}, [], 0, 42, True):
            with self.subTest(holder=invalid):
                obj = lease()
                obj['spec']['holderIdentity'] = invalid
                result = leases.build_report(resources(), {'cert-manager': [obj]}, finished_at=BEFORE)
                self.assertIsNone(result['leases'][0]['holder_identity'])
                self.assertEqual(result['operators'][0]['lease_coverage'], 'unknown-incomplete-lease')
                self.assertNotIn('never-print', json.dumps(result))

    def test_unavailable_empty_and_future_timestamp_are_unknown_not_healthy(self):
        value = lease()
        value['spec']['renewTime'] = AFTER
        result = leases.build_report(resources(), {'cert-manager': [value], 'cnpg-system': None}, finished_at=BEFORE)
        self.assertEqual(result['leases'][0]['timestamp_evidence'], 'future-timestamp')
        self.assertIsNone(result['leases'][0]['renew_age_seconds'])
        self.assertEqual(result['lease_api_coverage']['cnpg-system'], 'unavailable')
        self.assertEqual(snapshot()['lease_api_coverage']['cnpg-system'], 'empty-no-lease-evidence')
        for invalid in [None, '', 'junk', '2026-10-15T10:00:00',
                        '0001-01-01T00:00:00+23:00', '9999-12-31T23:59:59-23:00']:
            with self.subTest(timestamp=invalid):
                value['spec']['renewTime'] = invalid
                row = leases.lease_view(value, BEFORE)
                self.assertIsNone(row['renew_age_seconds'])
                self.assertEqual(row['timestamp_evidence'], 'missing-or-invalid-timestamp')

    def test_missing_container_status_readiness_and_count_are_unknown(self):
        result = resources()
        result['pods'][0]['ready'] = None
        result['pods'][0]['containers'][0]['status'] = None
        row = leases.build_report(result, {})['operators'][0]
        self.assertEqual(row['readiness_unknown_pods'], 1)
        self.assertIsNone(row['pods'][0]['containers'][0]['restart_count'])

    def test_incomplete_kubernetes_restart_status_does_not_invent_zero(self):
        self.assertIsNone(operator_report.container_health({'name': 'operator'})['restart_count'])

    def test_inputs_remain_unchanged(self):
        value, objects = resources(), {'cert-manager': [lease()]}
        original = copy.deepcopy((value, objects))
        leases.build_report(value, objects)
        self.assertEqual((value, objects), original)


class ComparisonTests(unittest.TestCase):
    def test_restart_and_transition_deltas_same_identity(self):
        before, after = snapshot(), snapshot(AFTER)
        after['operators'][0]['pods'][0]['containers'][0]['restart_count'] = 5
        after['leases'][0]['lease_transitions'] = 6
        after['leases'][0]['holder_identity'] = 'another-holder'
        after['leases'][0]['renew_time'] = AFTER
        result = leases.compare(after, before)
        self.assertEqual(result['sample_gap_seconds'], 300)
        self.assertEqual(result['pods'][0]['containers'][0]['restart_delta'], 3)
        self.assertEqual(result['leases'][0]['transition_delta'], 2)
        self.assertTrue(result['leases'][0]['holder_changed'])
        self.assertTrue(result['leases'][0]['renew_time_advanced'])

    def test_pod_uid_replacement_missing_uid_or_container_and_counter_reset_unknown(self):
        before = snapshot()
        for field, value, expected in [('uid', 'replacement', 'pod-replaced'), ('uid', None, 'pod-replaced')]:
            with self.subTest(value=value):
                after = snapshot(AFTER)
                after['operators'][0]['pods'][0][field] = value
                result = leases.compare(after, before)
                self.assertEqual(result['pods'][0]['comparison'], expected)
                self.assertIsNone(result['pods'][0]['containers'][0]['restart_delta'])
                self.assertEqual(len(result['no_longer_observed_pods']), 1)
        for value, expected in [(1, 'counter-reset'), (None, 'missing-counter')]:
            after = snapshot(AFTER)
            after['operators'][0]['pods'][0]['containers'][0]['restart_count'] = value
            row = leases.compare(after, before)['pods'][0]['containers'][0]
            self.assertEqual(row['comparison'], expected)
            self.assertIsNone(row['restart_delta'])
        before['operators'][0]['pods'][0]['containers'] = []
        self.assertEqual(leases.compare(snapshot(AFTER), before)['pods'][0]['containers'][0]['comparison'], 'missing-counter')

    def test_different_named_rollout_pod_never_reuses_old_counter(self):
        before, after = snapshot(), snapshot(AFTER)
        after['operators'][0]['pods'][0].update(name='operator-rollout', uid='rollout-uid')
        row = leases.compare(after, before)['pods'][0]
        self.assertEqual(row['comparison'], 'new-or-unobserved-pod')
        self.assertIsNone(row['containers'][0]['restart_delta'])

    def test_missing_lease_counter_reset_and_replacement_remain_unknown(self):
        before = snapshot()
        for field, value in [('uid', 'replaced'), ('lease_transitions', 2), ('lease_transitions', None)]:
            after = snapshot(AFTER)
            after['leases'][0][field] = value
            self.assertIsNone(leases.compare(after, before)['leases'][0]['transition_delta'])
        after = snapshot(AFTER)
        after['leases'] = []
        self.assertEqual(leases.compare(after, before)['no_longer_observed_leases'],
                         [{'namespace': 'cert-manager', 'name': 'cert-manager-controller'}])

    def test_clock_skew_overlapping_or_missing_snapshot_time_forbids_deltas(self):
        before = snapshot()
        for at in ['2026-10-15T09:59:00Z', BEFORE, None, 'invalid']:
            after = snapshot(AFTER)
            after['collection_started_at'] = at
            row = leases.compare(after, before)
            self.assertIsNone(row['sample_gap_seconds'])
            self.assertIsNone(row['pods'][0]['containers'][0]['restart_delta'])
            self.assertIsNone(row['leases'][0]['transition_delta'])
        after = snapshot(AFTER)
        before['collection_finished_at'] = AFTER
        self.assertIsNone(leases.compare(after, before)['sample_gap_seconds'])
        before, after = snapshot(), snapshot(AFTER)
        before['collection_started_at'] = AFTER
        self.assertIsNone(leases.compare(after, before)['sample_gap_seconds'])
        before, after = snapshot(), snapshot(AFTER)
        after['collection_finished_at'] = BEFORE
        self.assertIsNone(leases.compare(after, before)['sample_gap_seconds'])

    def test_missing_holder_or_future_renewal_does_not_invent_valid_change(self):
        before, after = snapshot(), snapshot(AFTER)
        after['leases'][0]['holder_identity'] = None
        after['leases'][0]['timestamp_evidence'] = 'future-timestamp'
        after['leases'][0]['renew_time'] = '2026-10-15T12:00:00Z'
        result = leases.compare(after, before)['leases'][0]
        self.assertIsNone(result['holder_changed'])
        self.assertIsNone(result['renew_time_advanced'])

    def test_malformed_previous_or_current_holders_cannot_establish_change(self):
        for target in ('previous', 'current'):
            for invalid in (None, '', ' \t\n', {}, {'invalid': 'object'}, [], 0, 42, True):
                with self.subTest(target=target, holder=invalid):
                    before, after = snapshot(), snapshot(AFTER)
                    (before if target == 'previous' else after)['leases'][0]['holder_identity'] = invalid
                    result = leases.compare(after, before)['leases'][0]
                    self.assertIsNone(result['holder_changed'])
                    # Independent valid counter evidence remains usable.
                    self.assertEqual(result['transition_delta'], 0)

    def test_same_and_changed_nonempty_string_holders_compare_exactly(self):
        for holder, changed in [('operator-new-uid', False), ('new-holder', True), (' operator-new-uid ', True)]:
            with self.subTest(holder=holder):
                before, after = snapshot(), snapshot(AFTER)
                after['leases'][0]['holder_identity'] = holder
                self.assertIs(leases.compare(after, before)['leases'][0]['holder_changed'], changed)

    def test_other_cluster_schema_or_invalid_previous_fails_closed(self):
        for previous in [[], {}, {'schema_version': 2}, snapshot() | {'schema_version': True},
                         snapshot() | {'context': 'different-cluster'}]:
            with self.subTest(previous=previous), self.assertRaises(ValueError):
                leases.compare(snapshot(AFTER), previous)

    def test_unusable_optional_counters_and_timestamps_remain_unknown(self):
        before = snapshot()
        before.pop('collection_started_at')
        before['collection_finished_at'] = 'not-a-time'
        before['operators'][0]['pods'][0]['containers'][0].pop('restart_count')
        before['leases'][0].pop('lease_transitions')
        result = leases.compare(snapshot(AFTER), before)
        self.assertIsNone(result['pods'][0]['containers'][0]['restart_delta'])
        self.assertIsNone(result['leases'][0]['transition_delta'])


class CollectionTests(unittest.TestCase):
    def test_only_gets_explicit_context_and_expanded_cnpg_owner_chain(self):
        commands = []
        def value(argv):
            commands.append(argv)
            if 'deployment,replicaset,pod' in argv:
                deployment, rs, obj = workload(), replica(), pod()
                if 'cnpg-system' in argv:
                    for item in [deployment, rs, obj]:
                        item['metadata']['namespace'] = 'cnpg-system'
                    deployment['metadata']['name'] = 'cnpg-controller-manager'
                    rs['metadata']['ownerReferences'][0]['name'] = 'cnpg-controller-manager'
                return {'items': [deployment, rs, obj]}
            if 'leases.coordination.k8s.io' in argv:
                return {'items': [lease()]} if 'cert-manager' in argv else {'items': []}
            return {'items': []}
        result = leases.collect(SimpleNamespace(context='explicit-context'), value)
        self.assertEqual(result['operators'][-2]['active_pods'], 1)
        self.assertEqual(result['leases'][0]['name'], 'cert-manager-controller')
        self.assertLessEqual(result['collection_started_at'], result['collection_finished_at'])
        for argv in commands:
            self.assertEqual(argv[:4], ['kubectl', '--context', 'explicit-context', 'get'])
            self.assertEqual(argv[-1], '--request-timeout=20s')
        self.assertEqual({argv[argv.index('-n')+1] for argv in commands if 'leases.coordination.k8s.io' in argv},
                         {'cert-manager', 'cnpg-system'})

    def test_stale_or_missing_owner_uids_never_establish_runtime_coverage(self):
        for link in ('pod', 'replica'):
            for uid in (None, 'deleted-owner-uid'):
                with self.subTest(link=link, uid=uid):
                    deployment, rs, obj = workload(), replica(), pod()
                    deployment['spec']['replicas'] = 1
                    obj['status']['conditions'] = [{'type': 'Ready', 'status': 'True'}]
                    ref = (obj if link == 'pod' else rs)['metadata']['ownerReferences'][0]
                    if uid is None:
                        ref.pop('uid')
                    else:
                        ref['uid'] = uid
                    def value(argv):
                        if 'deployment,replicaset,pod' in argv and 'cert-manager' in argv:
                            return {'items': [deployment, rs, obj]}
                        if 'leases.coordination.k8s.io' in argv and 'cert-manager' in argv:
                            return {'items': [lease()]}
                        return {'items': []}
                    result = leases.collect(SimpleNamespace(context='explicit-context'), value)
                    operator = result['operators'][0]
                    self.assertEqual(operator['desired_replicas'], 1)
                    self.assertEqual(operator['active_pods'], 0)
                    self.assertEqual(operator['ready_pods'], 0)
                    self.assertEqual(operator['pods'], [])
                    self.assertEqual(operator['sampling_coverage'], 'unknown-missing-runtime-coverage')
                    self.assertEqual(operator['lease_coverage'], 'observed')
                    self.assertTrue(any('No nonterminal admitted Pods for cert-manager/cert-manager;'
                                        in warning for warning in result['warnings']))

    def test_missing_or_invalid_lease_api_does_not_report_zero_failures(self):
        def value(argv):
            if 'leases.coordination.k8s.io' in argv:
                raise RuntimeError('forbidden private details never-print')
            return {'items': []}
        result = leases.collect(SimpleNamespace(context='explicit-context'), value)
        self.assertEqual(result['lease_api_coverage'], {'cert-manager': 'unavailable', 'cnpg-system': 'unavailable'})
        self.assertNotIn('never-print', json.dumps(result))

    def test_previous_is_loaded_and_validated_before_any_network_read(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'previous.json'
            path.write_text(json.dumps(snapshot() | {'context': 'different'}))
            with self.assertRaises(ValueError):
                leases.collect(SimpleNamespace(context='explicit-context', previous_json=str(path)),
                               lambda argv: self.fail('must fail before read'))
        with self.assertRaises(ValueError):
            leases.collect(SimpleNamespace(context=''), lambda argv: self.fail('must fail before read'))

    def test_previous_saved_snapshot_loads_and_compares(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'previous.json'
            path.write_text(json.dumps(snapshot()))
            result = leases.collect(SimpleNamespace(context='explicit-context', previous_json=str(path)),
                                    lambda argv: {'items': []})
            self.assertIsNotNone(result['comparison'])
            self.assertEqual(result['comparison']['pods'], [])
            self.assertEqual(len(result['comparison']['no_longer_observed_pods']), 1)

    def test_malformed_previous_structure_rejected_before_any_network_read(self):
        malformed = [
            (('operators',), None), (('operators',), {}), (('operators',), [None]),
            (('operators', 0, 'namespace'), None), (('operators', 0, 'name'), {}),
            (('operators', 0, 'pods'), None), (('operators', 0, 'pods'), [None]),
            (('operators', 0, 'pods', 0, 'name'), None), (('operators', 0, 'pods', 0, 'uid'), []),
            (('operators', 0, 'pods', 0, 'containers'), None), (('operators', 0, 'pods', 0, 'containers'), [None]),
            (('operators', 0, 'pods', 0, 'containers', 0, 'name'), None),
            (('operators', 0, 'pods', 0, 'containers', 0, 'role'), []),
            (('leases',), None), (('leases',), {}), (('leases',), [None]),
            (('leases', 0, 'namespace'), None), (('leases', 0, 'name'), []),
            (('leases', 0, 'uid'), {}), (('schema_version',), True),
        ]
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'previous.json'
            for fields, value in malformed:
                before = snapshot()
                target = before
                for field in fields[:-1]:
                    target = target[field]
                target[fields[-1]] = value
                path.write_text(json.dumps(before))
                with self.subTest(fields=fields), self.assertRaises(ValueError):
                    leases.collect(SimpleNamespace(context='explicit-context', previous_json=str(path)),
                                   lambda argv: self.fail('malformed snapshot must fail before read'))
            for invalid in (None, [], True):
                path.write_text(json.dumps(invalid))
                with self.subTest(top_level=invalid), self.assertRaises(ValueError):
                    leases.collect(SimpleNamespace(context='explicit-context', previous_json=str(path)),
                                   lambda argv: self.fail('malformed snapshot must fail before read'))

    def test_duplicate_identities_rejected_before_any_network_read(self):
        variants = []
        before = snapshot()
        before['operators'].append(copy.deepcopy(before['operators'][0]))
        variants.append(before)
        before = snapshot()
        before['operators'][0]['pods'].append(copy.deepcopy(before['operators'][0]['pods'][0]))
        variants.append(before)
        before = snapshot()
        duplicate = copy.deepcopy(before['operators'][0]['pods'][0])
        duplicate['name'] = 'different-pod-with-duplicate-uid'
        before['operators'][1]['pods'].append(duplicate)
        variants.append(before)
        before = snapshot()
        before['operators'][0]['pods'][0]['containers'].append(
            copy.deepcopy(before['operators'][0]['pods'][0]['containers'][0]))
        variants.append(before)
        before = snapshot()
        before['leases'].append(copy.deepcopy(before['leases'][0]))
        variants.append(before)
        before = snapshot()
        duplicate = copy.deepcopy(before['leases'][0])
        duplicate['name'] = 'different-lease-with-duplicate-uid'
        before['leases'].append(duplicate)
        variants.append(before)
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'previous.json'
            for index, before in enumerate(variants):
                path.write_text(json.dumps(before))
                with self.subTest(variant=index), self.assertRaises(ValueError):
                    leases.collect(SimpleNamespace(context='explicit-context', previous_json=str(path)),
                                   lambda argv: self.fail('ambiguous snapshot must fail before read'))


if __name__ == '__main__':
    unittest.main()
