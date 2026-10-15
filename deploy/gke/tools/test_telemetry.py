"""Offline telemetry proposal regressions; no credentials or live cluster."""
import copy
import json
import unittest

import telemetry


PROJECT = 'example-project'
REGION = 'europe-west4'
CLUSTER = 'market'


def snapshot():
    return {'name': CLUSTER, 'location': REGION,
            'selfLink': f'https://container.googleapis.com/v1/projects/{PROJECT}/locations/{REGION}/clusters/{CLUSTER}',
            'monitoringConfig': {'componentConfig': {'enableComponents': ['SYSTEM_COMPONENTS', 'POD', 'KUBELET']},
                                 'managedPrometheusConfig': {'enabled': True}},
            'loggingConfig': {'componentConfig': {'enableComponents': ['SYSTEM_COMPONENTS', 'WORKLOADS', 'KCP_HPA']}}}


def plan(obj=None, **kwargs):
    return telemetry.build_plan(snapshot() if obj is None else obj, project=PROJECT,
                                region=REGION, cluster_name=CLUSTER, **kwargs)


class TelemetryPlanTests(unittest.TestCase):
    def test_preserves_existing_packages_and_literal_enable_and_rollback_argv(self):
        result = plan()
        self.assertEqual(result['additions']['monitoring'], ['APISERVER', 'CONTROLLER_MANAGER', 'SCHEDULER'])
        self.assertEqual(result['additions']['logging'], ['APISERVER', 'CONTROLLER_MANAGER', 'SCHEDULER'])
        self.assertIn('--monitoring=API_SERVER,CONTROLLER_MANAGER,KUBELET,POD,SCHEDULER,SYSTEM', result['enable_argv'])
        self.assertIn('--logging=API_SERVER,CONTROLLER_MANAGER,KCP_HPA,SCHEDULER,SYSTEM,WORKLOAD', result['enable_argv'])
        self.assertIn('--monitoring=KUBELET,POD,SYSTEM', result['rollback_argv'])
        self.assertIn('--logging=KCP_HPA,SYSTEM,WORKLOAD', result['rollback_argv'])
        self.assertEqual(result['enable_argv'][:9], ['gcloud', 'container', 'clusters', 'update', CLUSTER,
                                                    '--project', PROJECT, '--region', REGION])
        self.assertTrue(any('subsequent changes' in item for item in result['execution_prerequisites']))

    def test_idempotent_sorted_union_and_no_mutation_of_input(self):
        obj = snapshot()
        original = copy.deepcopy(obj)
        first = plan(obj)
        self.assertEqual(obj, original)
        for field, kind in [('monitoringConfig', 'monitoring'), ('loggingConfig', 'logging')]:
            obj[field]['componentConfig']['enableComponents'] = first['after'][kind + '_api_components'] * 2
        second = plan(obj)
        self.assertFalse(second['change_required'])
        self.assertEqual(second['additions'], {'monitoring': [], 'logging': []})
        self.assertEqual(second['before'], first['after'])
        self.assertEqual(second['enable_argv'], second['rollback_argv'])

    def test_all_reviewed_api_values_preserved_with_mapping(self):
        obj = snapshot()
        obj['monitoringConfig']['componentConfig']['enableComponents'] = list(telemetry.MONITORING_COMPONENTS)
        obj['loggingConfig']['componentConfig']['enableComponents'] = list(telemetry.LOGGING_COMPONENTS)
        result = plan(obj)
        self.assertFalse(result['change_required'])
        self.assertIn('WORKLOAD', result['before']['monitoring_cli_components'])
        self.assertIn('KCP_CONNECTION', result['before']['logging_cli_components'])
        self.assertNotIn('APISERVER', result['before']['logging_cli_components'])

    def test_unknown_and_malformed_components_fail_closed_without_echo(self):
        for field in ('monitoringConfig', 'loggingConfig'):
            for components in [None, {}, 'SYSTEM_COMPONENTS', [None], [{}], ['COMPONENT_UNSPECIFIED'],
                               ['API_SERVER'], ['never-print-secret-future-enum']]:
                with self.subTest(field=field, components=components):
                    obj = snapshot()
                    obj[field]['componentConfig']['enableComponents'] = components
                    with self.assertRaises(ValueError) as caught:
                        plan(obj)
                    self.assertNotIn('never-print', str(caught.exception))
            for value in [None, {}, {'componentConfig': None}, {'componentConfig': {}}]:
                obj = snapshot()
                obj[field] = value
                with self.assertRaises(ValueError):
                    plan(obj)

    def test_missing_system_metrics_prerequisite_is_not_silently_enabled(self):
        obj = snapshot()
        obj['monitoringConfig']['componentConfig']['enableComponents'] = []
        with self.assertRaisesRegex(ValueError, 'SYSTEM_COMPONENTS'):
            plan(obj)

    def test_missing_system_logging_prerequisite_does_not_emit_invalid_update(self):
        for components in ([], ['WORKLOADS'], ['APISERVER', 'SCHEDULER', 'CONTROLLER_MANAGER']):
            with self.subTest(components=components):
                obj = snapshot()
                obj['loggingConfig']['componentConfig']['enableComponents'] = components
                with self.assertRaisesRegex(ValueError, 'existing SYSTEM_COMPONENTS logging'):
                    plan(obj)

    def test_identity_required_and_foreign_snapshot_rejected(self):
        for field in ('name', 'location', 'selfLink'):
            obj = snapshot()
            obj[field] = 'foreign'
            with self.subTest(field=field), self.assertRaises(ValueError):
                plan(obj)
        obj = snapshot()
        obj['selfLink'] = obj['selfLink'].replace(PROJECT, 'other-project')
        with self.assertRaises(ValueError):
            plan(obj)
        for invalid in (None, [], 'never-print', {}, {'name': CLUSTER, 'location': REGION}):
            with self.assertRaises(ValueError):
                telemetry.build_plan(invalid, project=PROJECT, region=REGION, cluster_name=CLUSTER)
        for project, region, cluster in [('bad;arg', REGION, CLUSTER), ('123456789', REGION, CLUSTER), (PROJECT, '--zone', CLUSTER),
                                         (PROJECT, REGION, 'market;echo')]:
            with self.assertRaises(ValueError):
                telemetry.build_plan(snapshot(), project=project, region=region, cluster_name=cluster)

    def test_only_whitelisted_evidence_never_raw_config_secrets_filters_or_writers(self):
        obj = snapshot()
        obj['masterAuth'] = {'clientCertificate': 'never-print', 'clusterCaCertificate': 'never-print'}
        obj['monitoringConfig']['managedPrometheusConfig']['credentials'] = 'never-print'
        bucket = {'name': f'projects/{PROJECT}/locations/global/buckets/_Default', 'retentionDays': 30,
                  'locked': False, 'lifecycleState': 'ACTIVE', 'description': 'never-print',
                  'cmekSettings': {'kmsKeyName': 'never-print'}}
        sink = {'name': '_Default', 'destination': f'logging.googleapis.com/projects/{PROJECT}/locations/global/buckets/_Default',
                'filter': 'never-print', 'writerIdentity': 'never-print', 'disabled': False,
                'exclusions': [{'filter': 'never-print', 'disabled': True}, {'filter': 'never-print'}]}
        result = plan(obj, logging_buckets=[bucket], logging_sinks=[sink])
        self.assertNotIn('never-print', json.dumps(result))
        self.assertEqual(result['logging_retention']['buckets'][0]['retention_days'], 30)
        self.assertTrue(result['logging_retention']['buckets'][0]['customer_managed_encryption_configured'])
        route = result['logging_routing']['sinks'][0]
        self.assertTrue(route['filter_present'])
        self.assertEqual(route['enabled_exclusion_count'], 1)
        self.assertEqual(route['destination']['type'], 'logging-bucket')

    def test_unavailable_or_redacted_evidence_is_not_inferred_healthy(self):
        result = plan(logging_buckets=[{}, None], logging_sinks=[{'name': '_Default', 'destination': 'https://secret@never-print'}])
        self.assertEqual(result['logging_retention']['coverage'], 'observed-with-omissions')
        self.assertEqual(result['logging_retention']['omitted_rows'], 2)
        self.assertEqual(result['logging_routing']['sinks'][0]['destination']['type'], 'unknown-or-redacted')
        self.assertNotIn('never-print', json.dumps(result))
        self.assertEqual(plan()['logging_retention']['coverage'], 'unavailable')
        self.assertEqual(plan()['logging_routing']['coverage'], 'unavailable')
        for args in [{'logging_buckets': {}}, {'logging_sinks': 'never-print'}]:
            with self.assertRaises(ValueError):
                plan(**args)

    def test_destination_validation_matches_only_literal_provider_resources(self):
        destinations = {
            'storage.googleapis.com/market-logs': 'cloud-storage',
            f'bigquery.googleapis.com/projects/{PROJECT}/datasets/market_logs': 'bigquery',
            f'pubsub.googleapis.com/projects/{PROJECT}/topics/market-logs': 'pubsub',
            'storageXgoogleapisXcom/market-logs': 'unknown-or-redacted',
            'storage.googleapis.com/market-logs?credential=never-print': 'unknown-or-redacted',
        }
        for destination, expected in destinations.items():
            with self.subTest(destination=destination):
                result = plan(logging_sinks=[{'name': 'route', 'destination': destination}])
                self.assertEqual(result['logging_routing']['sinks'][0]['destination']['type'], expected)
                self.assertNotIn('never-print', json.dumps(result))

    def test_managed_prometheus_state_is_reported_without_changing_it(self):
        for enabled in (True, False, None, 'never-print'):
            obj = snapshot()
            obj['monitoringConfig']['managedPrometheusConfig']['enabled'] = enabled
            result = plan(obj)
            self.assertIs(result['managed_prometheus_enabled'], enabled if type(enabled) is bool else None)
            self.assertFalse(any('managed-prometheus' in arg for arg in result['enable_argv']))


if __name__ == '__main__':
    unittest.main()
