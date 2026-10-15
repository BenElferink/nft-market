#!/usr/bin/env python3
"""Render disabled, scoped Cloud Monitoring alerts and investigation queries.

Pure offline generation: this module never queries or updates a cloud resource.
API-server metrics describe all Lease requests in the cluster; they cannot
attribute requests to an operator, namespace, Lease name, or network path.
"""
import argparse
import json
import re

SCHEMA_VERSION = 1
SOURCES = {
    'control_plane_metrics': 'https://docs.cloud.google.com/kubernetes-engine/docs/how-to/control-plane-metrics',
    'system_metrics': 'https://docs.cloud.google.com/monitoring/api/metrics_kubernetes',
    'resource_labels': 'https://docs.cloud.google.com/monitoring/api/resources',
    'alert_policy_schema': 'https://docs.cloud.google.com/monitoring/api/ref_v3/rest/v3/projects.alertPolicies#PrometheusQueryLanguageCondition',
}
OPERATORS = (
    ('cert-manager', 'cert-manager'),
    ('cert-manager', 'cert-manager-cainjector'),
    ('cert-manager', 'cert-manager-webhook'),
    ('cnpg-system', 'cnpg-controller-manager'),
    ('cnpg-system', 'barman-cloud'),
)
WARNINGS = [
    'Offline proposal only: no policy, dashboard, channel, telemetry package, or workload has been created or changed.',
    'Every policy is disabled and has no notification channels; operational alert delivery is unverified.',
    'Thresholds and 5m/15m windows are provisional; calibrate against measured baseline and ingestion delay before activation.',
    'Lease-error and APF-rejection policies require a positive 5m rate for a further 5m; isolated errors may not fire these sustained-error alerts.',
    'API_SERVER and SYSTEM metric collection, metric descriptors, labels, and recent samples must be verified before use.',
    'Lease latency/error metrics cover all matching cluster requests; operator identity, Lease namespace/name, client timeout and network cause are unavailable.',
    'Absent series are unknown, never zero or proof of health. Absence signals are coverage gaps, not proof of a platform fault.',
    'Low-volume histograms may produce NaN or unstable p99 values; inspect sample counts. No latency result can establish absence of client-side timeout.',
    'Restart queries use Deployment-shaped Pod names; confirm ownership with operator-leases snapshots. Replacement Pods and restarts before sampling can be missed.',
    'APF rejection series can be absent until a rejection occurs; its absence alone cannot establish either zero rejection or failed collection.',
]


def validate_scope(project, location, cluster):
    """Accept literal Google Cloud identifiers, rejecting query/regex injection."""
    patterns = {
        'project': r'[a-z][a-z0-9-]{4,28}[a-z0-9]',
        'location': r'[a-z]+(?:-[a-z]+)+[0-9](?:-[a-z])?',
        'cluster': r'[a-z](?:[a-z0-9-]{0,38}[a-z0-9])?',
    }
    scope = {'project': project, 'location': location, 'cluster': cluster}
    for key, value in scope.items():
        if not isinstance(value, str) or not re.fullmatch(patterns[key], value, flags=re.ASCII):
            raise ValueError('Invalid literal '+key+' identifier')
    return scope


def _selector(metric, labels, extra=''):
    matchers = ','.join(key+'='+json.dumps(value) for key, value in labels.items())
    return metric+'{'+matchers+(','+extra if extra else '')+'}'


def _policy(key, title, query, duration='300s'):
    return {
        'displayName': 'NFT Market: '+title+' (disabled proposal)',
        'enabled': False,
        'combiner': 'OR',
        'notificationChannels': [],
        'documentation': {
            'mimeType': 'text/markdown',
            'content': ('Provisional threshold; calibrate before activation. No channels are configured. '
                        'Compare this signal with operator-leases snapshots, operator logs, '
                        'API metric coverage and Pod/Lease UIDs. Missing data is unknown. '
                        'See docs/gke.md#operator-lease-failures-and-recovery-evidence and '
                        'docs/gke.md#scoped-control-plane-telemetry-plan.'),
        },
        'userLabels': {'service': 'nft-market', 'lifecycle': 'proposal'},
        'conditions': [{
            'displayName': title,
            'conditionPrometheusQueryLanguage': {
                'query': query, 'duration': duration, 'evaluationInterval': '60s',
                'ruleGroup': 'nft_market_platform', 'alertRule': key,
                'disableMetricValidation': False,
            },
        }],
    }


def render(project, location, cluster):
    """Return a deterministic JSON-serializable bundle; policy values are REST bodies."""
    scope = validate_scope(project, location, cluster)
    prom_labels = {'project_id': project, 'location': location, 'cluster': cluster}
    system_labels = {'monitored_resource': 'k8s_container', 'project_id': project,
                     'location': location, 'cluster_name': cluster}
    lease_filter = 'group="coordination.k8s.io",resource="leases",subresource="",verb=~"GET|UPDATE|PATCH"'
    requests = _selector('apiserver_request_total', prom_labels, lease_filter)
    errors = _selector('apiserver_request_total', prom_labels, lease_filter+',code=~"429|5[0-9][0-9]"')
    buckets = _selector('apiserver_request_duration_seconds_bucket', prom_labels, lease_filter)
    latency_count = _selector('apiserver_request_duration_seconds_count', prom_labels, lease_filter)
    rejects = _selector('apiserver_flowcontrol_rejected_requests_total', prom_labels)
    inflight = _selector('apiserver_current_inflight_requests', prom_labels)
    queued = _selector('apiserver_flowcontrol_current_inqueue_requests', prom_labels)
    wait_buckets = _selector('apiserver_flowcontrol_request_wait_duration_seconds_bucket', prom_labels)
    wait_count = _selector('apiserver_flowcontrol_request_wait_duration_seconds_count', prom_labels)
    restart_selectors = {}
    for namespace, operator in OPERATORS:
        labels = {**system_labels, 'namespace_name': namespace}
        restart_selectors[operator] = _selector('kubernetes_io:container_restart_count', labels,
                                               'pod_name=~"'+operator+'-[a-z0-9]+-[a-z0-9]+"')
    restarts = ' or '.join('increase('+value+'[5m])' for value in restart_selectors.values())
    absence_selectors = {
        'lease_requests': requests,
        'lease_latency': latency_count,
        # A continuously sampled gauge is a stronger coverage signal than the
        # rejection counter, which might not exist until a rejection occurs.
        'api_inflight': inflight,
        **{'restarts_'+operator.replace('-', '_'): value for operator, value in restart_selectors.items()},
    }
    absent_queries = {
        key: 'label_replace(absent_over_time('+value+'[15m]), "signal", "'+key+'", "", "")'
        for key, value in absence_selectors.items()
    }
    queries = {
        'lease_request_rate': 'sum by (verb, code) (rate('+requests+'[5m]))',
        'lease_error_rate': 'sum by (verb, code) (rate('+errors+'[5m]))',
        'lease_p99_seconds': 'histogram_quantile(0.99, sum by (le, verb) (rate('+buckets+'[5m])))',
        'lease_latency_sample_count': 'sum by (verb) (increase('+latency_count+'[5m]))',
        'flow_control_rejection_rate': 'sum by (flow_schema, priority_level, reason) (rate('+rejects+'[5m]))',
        'flow_control_wait_p99_seconds': 'histogram_quantile(0.99, sum by (le, flow_schema, priority_level, execute) (rate('+wait_buckets+'[5m])))',
        'flow_control_wait_sample_count': 'sum by (flow_schema, priority_level, execute) (increase('+wait_count+'[5m]))',
        'flow_control_queued_requests': 'sum by (flow_schema, priority_level) ('+queued+')',
        'api_inflight_requests': 'sum by (request_kind) ('+inflight+')',
        'operator_restart_increase': 'sum by (namespace_name, pod_name, container_name) ('+restarts+')',
        'missing_metric_coverage': ' or '.join(absent_queries.values()),
    }
    policy_specs = (
        ('lease_errors', 'Sustained Lease API 429 or 5xx responses', queries['lease_error_rate']+' > 0', '300s'),
        ('lease_latency', 'Lease API p99 above 1 second', queries['lease_p99_seconds']+' > 1', '300s'),
        ('flow_control_rejections', 'Sustained API flow control rejections', queries['flow_control_rejection_rate']+' > 0', '300s'),
        ('operator_restarts', 'Operator container restart', queries['operator_restart_increase']+' > 0', '0s'),
        ('metric_coverage', 'Required metric coverage absent for 15 minutes', queries['missing_metric_coverage'], '0s'),
    )
    return {
        'schema_version': SCHEMA_VERSION, 'scope': scope, 'sources': dict(SOURCES),
        'queries': queries, 'absence_queries': absent_queries,
        'alert_policies': {key: _policy(key, title, query, duration) for key, title, query, duration in policy_specs},
        'warnings': list(WARNINGS),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--project', required=True)
    parser.add_argument('--location', required=True)
    parser.add_argument('--cluster', required=True)
    args = parser.parse_args()
    try:
        value = render(args.project, args.location, args.cluster)
    except ValueError as error:
        parser.error(str(error))
    print(json.dumps(value, indent=2, sort_keys=True))


if __name__ == '__main__':
    main()
