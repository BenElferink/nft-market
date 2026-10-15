"""Offline signal generation, exact scoping and fail-closed alert configuration."""
import copy
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
import unittest

import telemetry_alerts as alerts


class RenderTests(unittest.TestCase):
    def render(self):
        return alerts.render('example-project', 'europe-west1', 'aggro-mainnet')

    def test_deterministic_independent_json_bundle(self):
        first = self.render()
        self.assertEqual(json.loads(json.dumps(first)), self.render())
        first['warnings'].clear()
        first['sources'].clear()
        first['alert_policies']['lease_errors']['enabled'] = True
        second = self.render()
        self.assertTrue(second['warnings'])
        self.assertTrue(second['sources'])
        self.assertIs(second['alert_policies']['lease_errors']['enabled'], False)

    def test_literal_scopes_reject_injection_wildcards_and_invalid_shapes(self):
        values = ['other"} or vector(1) #', '.*', '', None, 1, True,
                  'UPPERCASE', 'with space', 'with/slash', 'a\nb', '--flag', 'éurope-west1']
        valid = ['example-project', 'europe-west1', 'aggro-mainnet']
        for field in range(3):
            for invalid in values:
                args = copy.copy(valid)
                args[field] = invalid
                with self.subTest(field=field, invalid=invalid), self.assertRaises(ValueError):
                    alerts.render(*args)
        for project in ['short', 'a'*31, '-wrong', 'wrong-']:
            with self.subTest(project=project), self.assertRaises(ValueError):
                alerts.render(project, valid[1], valid[2])
        self.assertEqual(alerts.render('abcdef', 'us-central1-a', 'a')['scope']['location'], 'us-central1-a')
        self.assertEqual(alerts.render('a'*30, valid[1], 'a'*40)['scope']['cluster'], 'a'*40)

    def test_five_disabled_policies_have_rest_shapes_and_no_delivery(self):
        bundle = self.render()
        self.assertEqual(set(bundle['alert_policies']), {'lease_errors', 'lease_latency',
                         'flow_control_rejections', 'operator_restarts', 'metric_coverage'})
        for key, policy in bundle['alert_policies'].items():
            with self.subTest(policy=key):
                self.assertIs(policy['enabled'], False)
                self.assertEqual(policy['notificationChannels'], [])
                self.assertEqual(policy['combiner'], 'OR')
                self.assertEqual(len(policy['conditions']), 1)
                condition = policy['conditions'][0]['conditionPrometheusQueryLanguage']
                self.assertEqual(set(condition), {'query', 'duration', 'evaluationInterval',
                                                 'ruleGroup', 'alertRule', 'disableMetricValidation'})
                self.assertIs(condition['disableMetricValidation'], False)
                self.assertEqual(condition['evaluationInterval'], '60s')
                self.assertEqual(condition['alertRule'], key)
                self.assertRegex(key, r'^[a-zA-Z_][a-zA-Z0-9_]*$')
                self.assertEqual(policy['documentation']['mimeType'], 'text/markdown')
                self.assertIn('Provisional threshold', policy['documentation']['content'])
                self.assertNotIn('name', policy)
                self.assertIn('docs/gke.md#operator-lease-failures-and-recovery-evidence', policy['documentation']['content'])
                self.assertIn('docs/gke.md#scoped-control-plane-telemetry-plan', policy['documentation']['content'])
                self.assertNotIn('docs/operator-leases.md', policy['documentation']['content'])
                self.assertNotIn('docs/gke-telemetry.md', policy['documentation']['content'])

    def test_api_metrics_have_exact_cluster_scope_and_supported_lease_labels(self):
        bundle = self.render()
        for key in ['lease_request_rate', 'lease_error_rate', 'lease_p99_seconds', 'lease_latency_sample_count']:
            query = bundle['queries'][key]
            self.assertIn('project_id="example-project",location="europe-west1",cluster="aggro-mainnet"', query)
            self.assertIn('group="coordination.k8s.io",resource="leases",subresource="",verb=~"GET|UPDATE|PATCH"', query)
            self.assertNotIn('namespace=', query)
            self.assertNotIn('pod_name', query)
        self.assertIn('code=~"429|5[0-9][0-9]"', bundle['queries']['lease_error_rate'])
        self.assertIn('sum by (le, verb)', bundle['queries']['lease_p99_seconds'])
        self.assertIn('apiserver_request_duration_seconds_count', bundle['queries']['lease_latency_sample_count'])
        self.assertIn('flow_schema, priority_level, reason', bundle['queries']['flow_control_rejection_rate'])
        self.assertIn('le, flow_schema, priority_level, execute', bundle['queries']['flow_control_wait_p99_seconds'])
        self.assertIn('apiserver_flowcontrol_request_wait_duration_seconds_count', bundle['queries']['flow_control_wait_sample_count'])

    def test_restart_query_keeps_namespace_operator_pairs_and_container_identity(self):
        query = self.render()['queries']['operator_restart_increase']
        self.assertIn('sum by (namespace_name, pod_name, container_name)', query)
        self.assertEqual(query.count('monitored_resource="k8s_container"'), 5)
        self.assertEqual(query.count('cluster_name="aggro-mainnet"'), 5)
        for namespace, operator in alerts.OPERATORS:
            selector = 'namespace_name="'+namespace+'",pod_name=~"'+operator+'-[a-z0-9]+-[a-z0-9]+"'
            self.assertIn(selector, query)
            pattern = operator+'-[a-z0-9]+-[a-z0-9]+'
            self.assertTrue(re.fullmatch(pattern, operator+'-6d97687cc9-pkb8p'))
            self.assertFalse(re.fullmatch(pattern, operator+'-unrelated'))
            self.assertFalse(re.fullmatch(pattern, 'other-'+operator+'-6d97687cc9-pkb8p'))
        self.assertNotIn('cluster=', query)

    def test_zero_is_observed_only_and_absent_data_is_separate_signal(self):
        bundle = self.render()
        for query in list(bundle['queries'].values()) + [
                policy['conditions'][0]['conditionPrometheusQueryLanguage']['query']
                for policy in bundle['alert_policies'].values()]:
            self.assertNotIn('vector(0)', query)
            self.assertNotIn('clamp_min', query)
            self.assertNotIn('> bool', query)
        missing = bundle['absence_queries']
        self.assertEqual(len(missing), 8)
        self.assertIn('api_inflight', missing)
        for namespace, operator in alerts.OPERATORS:
            query = missing['restarts_'+operator.replace('-', '_')]
            self.assertIn('namespace_name="'+namespace+'"', query)
            self.assertIn('pod_name=~"'+operator+'-', query)
            self.assertIn('[15m]', query)
        self.assertIn('absent_over_time(apiserver_request_total', missing['lease_requests'])
        self.assertIn('absent_over_time(apiserver_request_duration_seconds_count', missing['lease_latency'])
        self.assertNotIn('rejected_requests', ' '.join(missing.values()))
        self.assertEqual(bundle['queries']['missing_metric_coverage'], ' or '.join(missing.values()))
        self.assertTrue(any('unknown, never zero' in warning for warning in bundle['warnings']))
        self.assertTrue(any('NaN' in warning for warning in bundle['warnings']))
        self.assertTrue(any('no notification channels' in warning for warning in bundle['warnings']))
        self.assertTrue(any('isolated errors may not fire' in warning for warning in bundle['warnings']))

    def test_cli_renders_offline_and_rejects_invalid_inputs(self):
        script = Path(alerts.__file__)
        command = [sys.executable, '-B', str(script), '--project', 'example-project',
                   '--location', 'europe-west1', '--cluster', 'aggro-mainnet']
        result = subprocess.run(command, capture_output=True, text=True, check=True)
        self.assertEqual(json.loads(result.stdout), self.render())
        command[-1] = '.*'
        result = subprocess.run(command, capture_output=True, text=True)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, '')
        self.assertIn('Invalid literal cluster', result.stderr)


class PromtoolIntegrationTests(unittest.TestCase):
    def test_generated_queries_against_synthetic_observed_and_missing_metrics(self):
        """Evaluate actual generated expressions with Prometheus, without a cluster."""
        promtool = os.environ.get('PROMTOOL') or shutil.which('promtool')
        if not promtool:
            self.skipTest('Set PROMTOOL to a verified Prometheus promtool binary for synthetic evaluation')
        bundle = alerts.render('example-project', 'europe-west1', 'aggro-mainnet')
        queries = bundle['queries']
        conditions = {key: value['conditions'][0]['conditionPrometheusQueryLanguage']['query']
                      for key, value in bundle['alert_policies'].items()}

        def selector(query, metric=None, **overrides):
            pattern = (re.escape(metric) if metric else r'[a-zA-Z_:][a-zA-Z0-9_:]*')+r'\{([^{}]+)\}'
            match = re.search(pattern, query)
            self.assertIsNotNone(match, query)
            name = match.group(0).split('{', 1)[0]
            labels = {}
            for key, operator, encoded in re.findall(r'([a-zA-Z_][a-zA-Z0-9_]*)(=~|=)("[^"\n]*")', match.group(1)):
                value = json.loads(encoded)
                if operator == '=~':
                    if key == 'verb':
                        value = 'GET'
                    elif key == 'code':
                        value = '429'
                    elif key == 'pod_name':
                        value = value.split('-[a-z0-9]', 1)[0]+'-6d97687cc9-pkb8p'
                    else:
                        self.fail('Unsupported synthetic matcher '+key)
                labels[key] = value
            labels.update(overrides)
            return name+'{'+','.join(key+'='+json.dumps(value) for key, value in labels.items())+'}'

        sources = {key: selector(query) for key, query in bundle['absence_queries'].items()}
        # All eight coverage sources observed, including actual zero counters.
        observed = [{'series': value, 'values': '0+0x20'} for value in sources.values()]
        cases = []

        def expectation(expression, count):
            return {'expr': 'count('+expression+')', 'eval_time': '20m',
                    'exp_samples': [] if count == 0 else [{'labels': '{}', 'value': count}]}

        def case(name, series, assertions):
            cases.append({'name': name, 'interval': '1m', 'input_series': series,
                          'promql_expr_test': [expectation(expression, count) for expression, count in assertions]})

        case('all required sources absent', [], [(conditions['metric_coverage'], 8)]
             + [(expression, 1) for expression in bundle['absence_queries'].values()]
             + [(expression, 0) for key, expression in conditions.items() if key != 'metric_coverage'])
        case('all required sources observed zero', observed,
             [(conditions['metric_coverage'], 0), (conditions['operator_restarts'], 0)]
             + [(expression, 0) for expression in bundle['absence_queries'].values()])
        missing_operator = 'restarts_cert_manager_cainjector'
        case('one operator missing despite sibling coverage',
             [row for row in observed if row['series'] != sources[missing_operator]],
             [(conditions['metric_coverage'], 1), (bundle['absence_queries'][missing_operator], 1),
              (bundle['absence_queries']['restarts_cert_manager'], 0)])
        # Matching cluster identity is essential: another cluster's metrics do
        # not satisfy this cluster's eight independent coverage checks.
        case('wrong cluster samples remain unknown',
             [{'series': row['series'].replace('aggro-mainnet', 'other-cluster'), 'values': row['values']}
              for row in observed], [(conditions['metric_coverage'], 8)])

        error_series = selector(queries['lease_error_rate'])
        case('positive Lease 429 rate', [{'series': error_series, 'values': '0+60x20'}],
             [(conditions['lease_errors'], 1), (queries['lease_error_rate'], 1)])
        case('observed zero Lease 429 rate', [{'series': error_series, 'values': '0+0x20'}],
             [(conditions['lease_errors'], 0), (queries['lease_error_rate'], 1)])
        case('missing Lease error series is not observed zero', [],
             [(conditions['lease_errors'], 0), (queries['lease_error_rate'], 0)])

        def histogram(high):
            # Four cumulative bucket counters model 100 observations/minute.
            # High: all are in (1,2]; low: all are <=0.5 seconds.
            rows = []
            for boundary in ['0.5', '1', '2', '+Inf']:
                increment = 0 if high and boundary in ['0.5', '1'] else 100
                rows.append({'series': selector(queries['lease_p99_seconds'], le=boundary),
                             'values': '0+'+str(increment)+'x20'})
            rows.append({'series': sources['lease_latency'], 'values': '0+100x20'})
            return rows

        case('Lease histogram above provisional latency threshold', histogram(True),
             [(conditions['lease_latency'], 1), (queries['lease_p99_seconds'], 1)])
        case('Lease histogram below provisional latency threshold', histogram(False),
             [(conditions['lease_latency'], 0), (queries['lease_p99_seconds'], 1)])
        case('zero observations produce NaN rather than healthy latency',
             [{'series': row['series'], 'values': '0+0x20'} for row in histogram(False)],
             [(conditions['lease_latency'], 0), (queries['lease_p99_seconds']+' != '+queries['lease_p99_seconds'], 1)])

        rejected = selector(queries['flow_control_rejection_rate'], flow_schema='leader-election',
                            priority_level='leader-election', reason='queue-full')
        case('positive API flow-control rejections', [{'series': rejected, 'values': '0+5x20'}],
             [(conditions['flow_control_rejections'], 1)])
        case('observed zero API flow-control rejections', [{'series': rejected, 'values': '0+0x20'}],
             [(conditions['flow_control_rejections'], 0), (queries['flow_control_rejection_rate'], 1)])
        restart = sources['restarts_cert_manager']
        case('positive operator restart increase', [{'series': restart, 'values': '0+1x20'}],
             [(conditions['operator_restarts'], 1)])
        case('counter reset without a subsequent restart is not a restart increase',
             [{'series': restart, 'values': '5+0x16 0+0x3'}],
             [(conditions['operator_restarts'], 0)])

        # Evaluate the actual rendered rules, including their hold durations.
        # Expression-only checks cannot establish whether a short-lived positive
        # rate remains pending long enough for an alert to fire.
        sustained_keys = ('lease_errors', 'flow_control_rejections')
        expected_labels = {
            'lease_errors': {'verb': 'GET', 'code': '429'},
            'flow_control_rejections': {'flow_schema': 'leader-election',
                                        'priority_level': 'leader-election', 'reason': 'queue-full'},
        }

        def timing_series(values):
            return [{'series': series, 'values': values} for series in (error_series, rejected)]

        cases.append({
            'name': 'isolated errors never complete the sustained-alert hold',
            'interval': '1m', 'input_series': timing_series('0+0x9 1+0x15'),
            'alert_rule_test': [{'eval_time': str(minute)+'m', 'alertname': key, 'exp_alerts': []}
                                for minute in range(9, 21) for key in sustained_keys],
        })
        cases.append({
            'name': 'sustained errors remain pending then fire after the rendered hold',
            'interval': '1m', 'input_series': timing_series('0+0x9 1+1x15'),
            'alert_rule_test': [{'eval_time': str(minute)+'m', 'alertname': key,
                                 'exp_alerts': [] if minute == 14 else
                                 [{'exp_labels': expected_labels[key]}]}
                                for minute in (14, 15) for key in sustained_keys],
        })

        # JSON is a YAML subset, accepted by promtool; no test-only dependency.
        with tempfile.TemporaryDirectory(prefix='nft-market-promql-') as directory:
            rules = []
            for key, policy in bundle['alert_policies'].items():
                condition = policy['conditions'][0]['conditionPrometheusQueryLanguage']
                self.assertEqual(condition['evaluationInterval'], '60s')
                rules.append({'alert': key, 'expr': condition['query'], 'for': condition['duration']})
            rule_path = Path(directory)/'rendered-rules.json'
            rule_path.write_text(json.dumps({'groups': [{'name': 'nft_market_platform',
                                                         'interval': '60s', 'rules': rules}]}))
            path = Path(directory)/'synthetic-tests.json'
            path.write_text(json.dumps({'rule_files': [str(rule_path)], 'evaluation_interval': '1m', 'tests': cases}))
            result = subprocess.run([promtool, 'test', 'rules', str(path)],
                                    capture_output=True, text=True, timeout=30)
            self.assertEqual(result.returncode, 0, result.stdout+'\n'+result.stderr)


if __name__ == '__main__':
    unittest.main()
