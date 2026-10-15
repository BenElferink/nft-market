"""Pure, secret-safe GKE telemetry proposals; never executes an update.

Both gcloud component flags replace the entire selected package list. Unknown
API enums therefore block a proposal instead of risking a destructive omission.
"""
import hashlib
import json
import re


SCHEMA_VERSION = 1
CLI_REFERENCE = 'https://docs.cloud.google.com/sdk/gcloud/reference/container/clusters/update'
API_REFERENCE = 'https://docs.cloud.google.com/kubernetes-engine/docs/reference/rest/v1/projects.locations.clusters'
CONTROL_PLANE_REFERENCE = 'https://docs.cloud.google.com/kubernetes-engine/docs/how-to/control-plane-metrics'
ACCESS_LOG_REFERENCE = 'https://docs.cloud.google.com/kubernetes-engine/docs/how-to/verify-google-connections-control-plane'

# API and gcloud spell these differently. Keep explicit mappings, including the
# deprecated WORKLOADS metric enum; never guess a future API value's CLI spelling.
MONITORING_COMPONENTS = {
    'SYSTEM_COMPONENTS': 'SYSTEM', 'WORKLOADS': 'WORKLOAD', 'APISERVER': 'API_SERVER',
    **{name: name for name in ('SCHEDULER', 'CONTROLLER_MANAGER', 'STORAGE', 'HPA', 'POD',
                              'DAEMONSET', 'DEPLOYMENT', 'STATEFULSET', 'CADVISOR',
                              'KUBELET', 'DCGM', 'JOBSET')},
}
LOGGING_COMPONENTS = {
    'SYSTEM_COMPONENTS': 'SYSTEM', 'WORKLOADS': 'WORKLOAD', 'APISERVER': 'API_SERVER',
    **{name: name for name in ('SCHEDULER', 'CONTROLLER_MANAGER', 'KCP_SSHD',
                              'KCP_CONNECTION', 'KCP_HPA', 'KCP_VPA')},
}
CONTROL_PLANE = ('APISERVER', 'SCHEDULER', 'CONTROLLER_MANAGER')


def _matches(value, pattern):
    return isinstance(value, str) and re.fullmatch(pattern, value) is not None


def _identity(cluster, project, region, cluster_name):
    if (not _matches(project, r'[a-z][a-z0-9-]{4,28}[a-z0-9]')
            or not _matches(region, r'[a-z]+-[a-z0-9]+[0-9]')
            or not _matches(cluster_name, r'[a-z](?:[a-z0-9-]{0,38}[a-z0-9])?')):
        raise ValueError('Telemetry plan requires an explicit project ID (not project number), region and cluster identifiers')
    suffix = f'projects/{project}/locations/{region}/clusters/{cluster_name}'
    if (not isinstance(cluster, dict) or cluster.get('name') != cluster_name
            or cluster.get('location') != region
            or cluster.get('selfLink') not in (
                f'https://container.googleapis.com/v1/{suffix}',
                f'https://container.googleapis.com/v1beta1/{suffix}')):
        raise ValueError('Telemetry snapshot identity differs from the explicitly verified cluster')


def _components(cluster, field, mapping):
    config = cluster.get(field)
    component = config.get('componentConfig') if isinstance(config, dict) else None
    values = component.get('enableComponents') if isinstance(component, dict) else None
    if not isinstance(values, list):
        raise ValueError(f'Telemetry snapshot lacks an explicit {field} component array')
    if any(not isinstance(value, str) or value not in mapping for value in values):
        raise ValueError(f'Telemetry snapshot contains an unsupported {field} component; refresh the reviewed mapping')
    return sorted(set(values))


def _view(monitoring, logging):
    return {'monitoring_api_components': monitoring, 'logging_api_components': logging,
            'monitoring_cli_components': sorted(MONITORING_COMPONENTS[value] for value in monitoring),
            'logging_cli_components': sorted(LOGGING_COMPONENTS[value] for value in logging)}


def _argv(project, region, cluster_name, state):
    return ['gcloud', 'container', 'clusters', 'update', cluster_name,
            '--project', project, '--region', region,
            '--monitoring=' + ','.join(state['monitoring_cli_components'] or ['NONE']),
            '--logging=' + ','.join(state['logging_cli_components'] or ['NONE'])]


def _bool(value):
    return value if type(value) is bool else None


def _retention_evidence(rows):
    if rows is None:
        return {'coverage': 'unavailable', 'buckets': []}
    if not isinstance(rows, list):
        raise ValueError('Logging bucket evidence must be a list or unavailable')
    buckets, omitted = [], 0
    for row in rows:
        if not isinstance(row, dict) or not _matches(row.get('name'), r'projects/[a-z0-9-]+/locations/[a-z0-9-]+/buckets/[A-Za-z0-9_.-]+'):
            omitted += 1
            continue
        days = row.get('retentionDays')
        buckets.append({'name': row['name'],
                        'retention_days': days if type(days) is int and days > 0 else None,
                        'locked': _bool(row.get('locked')),
                        'lifecycle_state': row.get('lifecycleState') if row.get('lifecycleState') in
                        ('ACTIVE', 'DELETE_REQUESTED', 'CREATING', 'UPDATING', 'FAILED') else None,
                        'customer_managed_encryption_configured': isinstance(row.get('cmekSettings'), dict)
                        and bool(row['cmekSettings'].get('kmsKeyName'))})
    return {'coverage': 'observed-with-omissions' if omitted else 'observed',
            'omitted_rows': omitted, 'buckets': buckets}


def _destination(value):
    patterns = {
        'logging-bucket': r'logging\.googleapis\.com/projects/[a-z0-9-]+/locations/[a-z0-9-]+/buckets/[A-Za-z0-9_.-]+',
        'cloud-storage': r'storage\.googleapis\.com/[a-z0-9_.-]+',
        'bigquery': r'bigquery\.googleapis\.com/projects/[a-z0-9-]+/datasets/[A-Za-z0-9_]+',
        'pubsub': r'pubsub\.googleapis\.com/projects/[a-z0-9-]+/topics/[A-Za-z0-9_.~+%-]+',
    }
    for kind, pattern in patterns.items():
        if _matches(value, pattern):
            return {'type': kind, 'resource': value}
    return {'type': 'unknown-or-redacted', 'resource': None}


def _routing_evidence(rows):
    if rows is None:
        return {'coverage': 'unavailable', 'sinks': []}
    if not isinstance(rows, list):
        raise ValueError('Logging sink evidence must be a list or unavailable')
    sinks, omitted = [], 0
    for row in rows:
        if not isinstance(row, dict) or not _matches(row.get('name'), r'[A-Za-z0-9_.-]+'):
            omitted += 1
            continue
        exclusions = row.get('exclusions')
        sinks.append({'name': row['name'], 'disabled': _bool(row.get('disabled')),
                      'destination': _destination(row.get('destination')),
                      'filter_present': bool(row.get('filter')),
                      'include_children': _bool(row.get('includeChildren')),
                      'intercept_children': _bool(row.get('interceptChildren')),
                      'exclusion_count': len(exclusions) if isinstance(exclusions, list) else None,
                      'enabled_exclusion_count': sum(isinstance(item, dict) and item.get('disabled') is not True
                                                     for item in exclusions) if isinstance(exclusions, list) else None})
    return {'coverage': 'observed-with-omissions' if omitted else 'observed',
            'omitted_rows': omitted, 'sinks': sinks,
            'limitation': 'Filters, exclusions, writer identities and credentials are withheld; presence does not establish routing coverage.'}


def build_plan(cluster_snapshot, *, project, region, cluster_name,
               logging_buckets=None, logging_sinks=None):
    """Build data for review after the caller verifies the Kubernetes context.

    Only the two component lists are proposed. Managed Prometheus, routing,
    retention and credentials are never changed or copied from raw config.
    """
    _identity(cluster_snapshot, project, region, cluster_name)
    monitoring = _components(cluster_snapshot, 'monitoringConfig', MONITORING_COMPONENTS)
    logging = _components(cluster_snapshot, 'loggingConfig', LOGGING_COMPONENTS)
    if 'SYSTEM_COMPONENTS' not in monitoring:
        raise ValueError('Control plane metrics require existing SYSTEM_COMPONENTS monitoring; authorize that prerequisite separately')
    if 'SYSTEM_COMPONENTS' not in logging:
        raise ValueError('Control plane logs require existing SYSTEM_COMPONENTS logging; authorize that prerequisite separately')
    before = _view(monitoring, logging)
    after = _view(sorted(set(monitoring) | set(CONTROL_PLANE)), sorted(set(logging) | set(CONTROL_PLANE)))
    managed = cluster_snapshot.get('monitoringConfig', {}).get('managedPrometheusConfig')
    managed_enabled = _bool(managed.get('enabled')) if isinstance(managed, dict) else None
    fingerprint = hashlib.sha256(json.dumps(before, sort_keys=True).encode()).hexdigest()
    return {'schema_version': SCHEMA_VERSION, 'mode': 'proposal-only-no-mutation',
            'identity': {'project': project, 'region': region, 'cluster': cluster_name},
            'before': before, 'after': after, 'before_components_sha256': fingerprint,
            'managed_prometheus_enabled': managed_enabled,
            'additions': {kind: sorted(set(after[f'{kind}_api_components']) - set(before[f'{kind}_api_components']))
                          for kind in ('monitoring', 'logging')},
            'change_required': before != after,
            'enable_argv': _argv(project, region, cluster_name, after),
            'rollback_argv': _argv(project, region, cluster_name, before),
            'logging_retention': _retention_evidence(logging_buckets),
            'logging_routing': _routing_evidence(logging_sinks),
            'execution_prerequisites': [
                'Obtain explicit rollout authorization and coordinate with the scheduled watch before any update.',
                'Immediately re-read cluster identity and component lists; enable requires they still equal before.',
                'Rollback requires fresh lists still equal after; otherwise regenerate a reviewed rollback preserving subsequent changes.',
                'Both component flags replace complete lists. Commands are proposals, not an automatic execution path.',
                'Review ingestion quota, cost, routing and retention before enabling telemetry.',
            ],
            'references': [CLI_REFERENCE, API_REFERENCE, CONTROL_PLANE_REFERENCE, ACCESS_LOG_REFERENCE]}
