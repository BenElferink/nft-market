"""Admission accounting tests; saved fixtures only, all subprocess access mocked."""
import copy
import contextlib
import io
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import operator_report as report


def container(name, cpu='100m', memory='128Mi', ephemeral='1Gi', sidecar=False):
    obj = {'name': name, 'resources': {'requests': {'cpu': cpu, 'memory': memory, 'ephemeral-storage': ephemeral},
                                     'limits': {'memory': '256Mi'}}}
    if sidecar:
        obj['restartPolicy'] = 'Always'
    return obj


def pod(name='operator-new', phase='Running'):
    return {'kind': 'Pod', 'metadata': {'name': name, 'namespace': 'cert-manager', 'uid': name+'-uid',
            'ownerReferences': [{'kind': 'ReplicaSet', 'name': 'operator-rs', 'uid': 'operator-rs-uid', 'controller': True}]},
            'spec': {'containers': [container('operator')], 'nodeName': 'worker'},
            'status': {'phase': phase}}


def replica(name='operator-rs', deployment='cert-manager'):
    return {'kind': 'ReplicaSet', 'metadata': {'name': name, 'namespace': 'cert-manager', 'uid': name+'-uid',
            'ownerReferences': [{'kind': 'Deployment', 'name': deployment, 'uid': deployment+'-uid', 'controller': True}]}}


def workload():
    return {'kind': 'Deployment', 'metadata': {'name': 'cert-manager', 'namespace': 'cert-manager', 'uid': 'cert-manager-uid'},
            'spec': {'replicas': 2, 'template': {'spec': {'containers': [container('operator', cpu='50m')]}}}}


class QuantityTests(unittest.TestCase):
    def test_cpu_decimal_milli_nano_and_exponent(self):
        for value, expected in [('0.5', 500), ('500m', 500), (2, 2000), ('1250000n', 2), ('1000u', 1), ('1e-3', 1), ('1E-3', 1)]:
            with self.subTest(value=value):
                self.assertEqual(report.quantity(value, 'cpu'), expected)

    def test_memory_and_ephemeral_binary_and_decimal(self):
        for value, expected in [('1Gi', 1073741824), ('2Mi', 2097152), ('2M', 2000000), ('1k', 1000), ('1Ki', 1024), ('1.5G', 1500000000), ('0', 0), ('400m', 1)]:
            for resource in ('memory', 'ephemeral-storage'):
                with self.subTest(value=value, resource=resource):
                    self.assertEqual(report.quantity(value, resource), expected)

    def test_reject_invalid_negative_nonfinite_and_excessive(self):
        for value in ['-1', 'NaN', 'Infinity', '10MB', '1e100000', '1e-100000', '1e31', '100Ei', '1ni', {}, True, None, '']:
            with self.subTest(value=value), self.assertRaises(ValueError):
                report.quantity(value, 'memory')
        with self.assertRaises(ValueError):
            report.vector([])


class AccountingTests(unittest.TestCase):
    def test_app_sum_ordinary_init_per_resource_max_and_overhead(self):
        spec = {'containers': [container('a', '100m', '256Mi', '1Gi'), container('b', '200m', '256Mi', '1Gi')],
                'initContainers': [container('cpu-init', '2', '64Mi', '1Gi'), container('mem-init', '10m', '1Gi', '3Gi')],
                'overhead': {'cpu': '50m', 'memory': '16Mi', 'ephemeral-storage': '1Mi'}}
        accounting = report.effective_requests(spec)
        self.assertEqual(accounting['effective_requests'], {'cpu_milli': 2050, 'memory_bytes': 1040*1024**2,
                                                          'ephemeral_storage_bytes': 3*1024**3+1024**2})
        self.assertEqual(accounting['steady_requests']['cpu_milli'], 300)

    def test_ordered_restartable_sidecars_accumulate_only_after_they_start(self):
        spec = {'containers': [container('app', '100m', '128Mi')], 'initContainers': [
            container('first-init', '1', '256Mi'),
            container('sidecar-one', '200m', '128Mi', sidecar=True),
            container('overlap-init', '900m', '64Mi'),
            container('sidecar-two', '300m', '128Mi', sidecar=True),
            container('last-init', '400m', '512Mi')]}
        accounting = report.effective_requests(spec)
        self.assertEqual(accounting['effective_requests']['cpu_milli'], 1100)
        self.assertEqual(accounting['effective_requests']['memory_bytes'], 768*1024**2)
        self.assertEqual(accounting['steady_requests']['cpu_milli'], 600)
        self.assertEqual(accounting['restartable_init_requests']['cpu_milli'], 500)

    def test_early_large_init_does_not_overlap_later_sidecar(self):
        spec = {'containers': [container('app')], 'initContainers': [container('init', '2'), container('sidecar', '1', sidecar=True)]}
        self.assertEqual(report.effective_requests(spec)['effective_requests']['cpu_milli'], 2000)

    def test_fractional_quantities_are_summed_before_rounding(self):
        spec = {'containers': [container('a', '100m', '.4', '.2'), container('b', '100m', '.4', '.2')]}
        result = report.effective_requests(spec)['effective_requests']
        self.assertEqual(result['memory_bytes'], 1)
        self.assertEqual(result['ephemeral_storage_bytes'], 1)

    def test_missing_requests_are_zero_and_limits_are_not_invented_as_requests(self):
        spec = {'containers': [{'name': 'a', 'resources': {'limits': {'cpu': '1'}}}]}
        self.assertEqual(report.effective_requests(spec)['effective_requests'], report.vector())

    def test_pod_level_cpu_memory_budget_overrides_before_overhead(self):
        spec = {'containers': [container('app')], 'resources': {'requests': {'cpu': '2', 'memory': '1Gi'}},
                'overhead': {'cpu': '10m'}}
        self.assertEqual(report.effective_requests(spec)['effective_requests'],
                         {'cpu_milli': 2010, 'memory_bytes': 1024**3, 'ephemeral_storage_bytes': 1024**3})

    def test_report_keeps_old_rollout_terminating_and_terminal_rows(self):
        pods = [pod(), pod('operator-old'), pod('completed', 'Succeeded'), pod('failed', 'Failed')]
        pods[1]['metadata']['deletionTimestamp'] = '2026-10-15T12:00:00Z'
        result = report.build_report({'kind': 'PodList', 'items': pods}, workloads=[workload()], replicasets=[replica()])
        self.assertEqual(result['pod_count'], 4)
        self.assertEqual(result['nonterminal_pod_count'], 2)
        self.assertEqual(result['nonterminal_effective_requests_total']['cpu_milli'], 200)
        self.assertTrue(next(row for row in result['pods'] if row['name'] == 'operator-old')['terminating'])
        self.assertEqual({row['deployment'] for row in result['pods']}, {'cert-manager'})
        self.assertEqual(result['workloads'][0]['template_accounting']['effective_requests']['cpu_milli'], 50)
        self.assertEqual(result['workloads'][0]['desired_replicas'], 2)

    def test_visible_health_usage_limits_and_node_without_credentials(self):
        obj = pod()
        obj['spec']['containers'][0]['env'] = [{'name': 'SECRET', 'value': 'never-print'}]
        obj['metadata']['annotations'] = {'secret': 'never-print', 'autopilot.gke.io/resource-adjustment': '{"input":{}}'}
        obj['status']['containerStatuses'] = [{'name': 'operator', 'ready': True, 'restartCount': 2,
            'lastState': {'terminated': {'reason': 'OOMKilled', 'exitCode': 137, 'message': 'never-print'}},
            'state': {'running': {'startedAt': '2026-10-15T00:00:00Z'}}}]
        metrics = {'metadata': {'name': 'operator-new', 'namespace': 'cert-manager'}, 'timestamp': 'sample-time',
                   'window': '30s', 'containers': [{'name': 'operator', 'usage': {'cpu': '1234n', 'memory': '27Mi'}}]}
        nodes = [{'metadata': {'name': 'worker', 'labels': {'kubernetes.io/arch': 'arm64', 'unrelated': 'never-print'}},
                  'status': {'nodeInfo': {'kubeletVersion': 'v1.35.2'}}}]
        result = report.build_report([obj], metrics=metrics, nodes=nodes)
        row = result['pods'][0]
        self.assertEqual(row['containers'][0]['status']['restart_count'], 2)
        self.assertEqual(row['containers'][0]['status']['last_state']['terminated']['reason'], 'OOMKilled')
        self.assertEqual(row['containers'][0]['usage_sample']['memory'], '27Mi')
        self.assertEqual(row['containers'][0]['limits']['memory'], '256Mi')
        self.assertEqual(row['node_evidence']['labels'], {'kubernetes.io/arch': 'arm64'})
        self.assertEqual(row['metrics_window'], '30s')
        self.assertNotIn('never-print', json.dumps(result))

    def test_missing_metrics_unknown_and_input_not_modified(self):
        obj = pod()
        original = copy.deepcopy(obj)
        result = report.build_report(obj)
        self.assertIsNone(result['pods'][0]['containers'][0]['usage_sample'])
        self.assertEqual(obj, original)
        self.assertTrue(any('never zero' in warning for warning in result['warnings']))

    def test_restartable_role_does_not_bleed_into_following_regular_init(self):
        spec = {'initContainers': [container('sidecar', sidecar=True), container('regular')]}
        self.assertEqual([row['role'] for row in report.resource_view(spec)], ['restartable-init', 'init'])

    def test_resize_status_visible_with_accounting_warning(self):
        obj = pod()
        obj['status']['containerStatuses'] = [{'name': 'operator', 'allocatedResources': {'cpu': '500m'}}]
        result = report.build_report(obj)
        self.assertTrue(any('in-place resize' in warning for warning in result['warnings']))
        self.assertEqual(result['pods'][0]['containers'][0]['status']['allocated_resources']['cpu'], '500m')

    def test_invalid_saved_document_rejected(self):
        for value in ['junk', {'items': {}}, {'items': ['junk']}]:
            with self.subTest(value=value), self.assertRaises(ValueError):
                report.build_report(value)

    def test_current_deployment_requires_both_controller_uids(self):
        for link, field, value in [
                ('pod', 'uid', None), ('pod', 'uid', ''), ('pod', 'uid', 'deleted-rs-uid'),
                ('pod', 'controller', None), ('pod', 'controller', False), ('pod', 'controller', 'true'),
                ('replica', 'uid', None), ('replica', 'uid', ''), ('replica', 'uid', 'deleted-deployment-uid'),
                ('replica', 'controller', None), ('replica', 'controller', False), ('replica', 'controller', 1),
                ('replica_object', 'uid', None), ('replica_object', 'uid', 'recreated-rs-uid'),
                ('deployment_object', 'uid', None), ('deployment_object', 'uid', 'recreated-deployment-uid')]:
            with self.subTest(link=link, field=field, value=value):
                obj, rs, deployment = pod(), replica(), workload()
                target = (obj['metadata']['ownerReferences'][0] if link == 'pod'
                          else rs['metadata']['ownerReferences'][0] if link == 'replica'
                          else rs['metadata'] if link == 'replica_object' else deployment['metadata'])
                if value is None:
                    target.pop(field)
                else:
                    target[field] = value
                result = report.build_report([obj], workloads=[deployment], replicasets=[rs])
                row = result['pods'][0]
                self.assertIsNone(row['deployment'])
                self.assertIsNone(row['deployment_uid'])
                self.assertNotEqual(row['ownership_evidence'], 'verified-current-deployment')
                # The observed Pod still consumes resources even when ownership
                # cannot establish current workload availability.
                self.assertEqual(result['nonterminal_effective_requests_total']['cpu_milli'], 100)

    def test_verified_uid_chain_records_current_deployment_identity(self):
        result = report.build_report([pod()], workloads=[workload()], replicasets=[replica()])
        self.assertEqual(result['pods'][0]['ownership_evidence'], 'verified-current-deployment')
        self.assertEqual(result['pods'][0]['deployment_uid'], 'cert-manager-uid')
        self.assertEqual(result['workloads'][0]['uid'], 'cert-manager-uid')


class CollectionTests(unittest.TestCase):
    def test_collect_only_gets_explicit_context_and_uses_exact_owner_chain(self):
        commands = []
        original = pod()
        unrelated = pod('unrelated')
        unrelated['metadata']['ownerReferences'][0]['name'] = 'unrelated-rs'
        stale = pod('old-rollout')
        stale['metadata']['ownerReferences'][0]['name'] = 'old-rs'
        stale['metadata']['ownerReferences'][0]['uid'] = 'old-rs-uid'
        def value(argv):
            commands.append(argv)
            if 'deployment,replicaset,pod' in argv:
                return {'items': [workload(), replica(), replica('old-rs'), original, stale, unrelated]} if 'cert-manager' in argv else {'items': []}
            if '--raw' in argv:
                raise RuntimeError('metrics unavailable')
            if 'nodes' in argv:
                raise RuntimeError('nodes forbidden')
            if 'daemonset' in argv:
                return {'items': [{'metadata': {'name': 'efficiency-daemon'}, 'status': {'desiredNumberScheduled': 2, 'numberReady': 2}}]}
            raise AssertionError(argv)
        result = report.collect(SimpleNamespace(context='explicit-cluster'), value)
        self.assertEqual({row['name'] for row in result['pods']}, {'operator-new', 'old-rollout'})
        self.assertTrue(result['bursting_evidence']['efficiency_daemon_present'])
        self.assertEqual(result['nonterminal_effective_requests_total']['cpu_milli'], 200)
        for argv in commands:
            self.assertEqual(argv[:4], ['kubectl', '--context', 'explicit-cluster', 'get'])
        self.assertTrue(any('missing' in warning for warning in result['warnings']))
        self.assertTrue(any('Metrics unavailable' in warning for warning in result['warnings']))

    def test_orphaned_rollout_pods_remain_counted_when_deployment_is_absent(self):
        def value(argv):
            if 'deployment,replicaset,pod' in argv and 'cert-manager' in argv:
                return {'items': [replica(), pod()]}
            return {'items': []}
        result = report.collect(SimpleNamespace(context='x'), value)
        self.assertEqual(result['pod_count'], 1)
        self.assertEqual(result['nonterminal_effective_requests_total']['cpu_milli'], 100)
        self.assertIsNone(result['pods'][0]['deployment'])
        self.assertEqual(result['pods'][0]['ownership_evidence'], 'unknown-deployment-identity')
        self.assertTrue(any('Target Deployments missing' in warning for warning in result['warnings']))

    def test_recreated_names_retain_resource_evidence_without_runtime_coverage(self):
        for link in ('pod', 'replica'):
            with self.subTest(link=link):
                obj, rs, deployment = pod(), replica(), workload()
                deployment['spec']['replicas'] = 1
                target = obj if link == 'pod' else rs
                target['metadata']['ownerReferences'][0]['uid'] = 'deleted-owner-uid'
                def value(argv):
                    return {'items': [deployment, rs, obj]} if ('deployment,replicaset,pod' in argv
                            and 'cert-manager' in argv) else {'items': []}
                result = report.collect(SimpleNamespace(context='x'), value)
                self.assertEqual(result['pod_count'], 1)
                self.assertEqual(result['nonterminal_effective_requests_total']['cpu_milli'], 100)
                self.assertIsNone(result['pods'][0]['deployment'])
                self.assertTrue(any('No nonterminal admitted Pods for cert-manager/cert-manager;'
                                    in warning for warning in result['warnings']))

    def test_noncontroller_references_cannot_select_operator_pods(self):
        for link in ('pod', 'replica'):
            for controller in (None, False, 'true', 1):
                with self.subTest(link=link, controller=controller):
                    obj, rs = pod(), replica()
                    target = obj if link == 'pod' else rs
                    ref = target['metadata']['ownerReferences'][0]
                    if controller is None:
                        ref.pop('controller')
                    else:
                        ref['controller'] = controller
                    def value(argv):
                        return {'items': [workload(), rs, obj]} if ('deployment,replicaset,pod' in argv
                                and 'cert-manager' in argv) else {'items': []}
                    result = report.collect(SimpleNamespace(context='x'), value)
                    self.assertEqual(result['pod_count'], 0)
                    self.assertTrue(any('No nonterminal admitted Pods for cert-manager/cert-manager;'
                                        in warning for warning in result['warnings']))

    def test_empty_context_fails_before_read(self):
        with self.assertRaises(ValueError):
            report.collect(SimpleNamespace(context=''), lambda args: self.fail('must not query active default context'))

    def test_absent_burst_daemon_not_confused_with_unavailable(self):
        def value(argv):
            return {'items': []}
        self.assertFalse(report.collect(SimpleNamespace(context='x'), value)['bursting_evidence']['efficiency_daemon_present'])
        def fail(argv):
            if 'daemonset' in argv:
                raise RuntimeError('forbidden')
            return value(argv)
        self.assertIsNone(report.collect(SimpleNamespace(context='x'), fail)['bursting_evidence']['efficiency_daemon_present'])

    def test_zero_pods_or_replica_shortfall_is_reported_as_missing_coverage(self):
        for desired, admitted in [(0, 0), (2, 0), (2, 1)]:
            with self.subTest(desired=desired, admitted=admitted):
                deployment = workload()
                deployment['spec']['replicas'] = desired
                def value(argv):
                    if 'deployment,replicaset,pod' in argv and 'cert-manager' in argv:
                        return {'items': [deployment, replica()]+([pod()] if admitted else [])}
                    return {'items': []}
                result = report.collect(SimpleNamespace(context='x'), value)
                if admitted == 0:
                    self.assertTrue(any('No nonterminal admitted Pods' in warning for warning in result['warnings']))
                else:
                    self.assertTrue(any('below desired replicas' in warning for warning in result['warnings']))

    def test_offline_cli_has_no_network_dependency(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory)/'pods.json'
            path.write_text(json.dumps({'items': [pod()]}))
            output = io.StringIO()
            with patch('sys.argv', ['operator_report.py', '--pods-json', str(path)]), contextlib.redirect_stdout(output):
                report.main()
            self.assertEqual(json.loads(output.getvalue())['pod_count'], 1)


if __name__ == '__main__':
    unittest.main()
