#!/usr/bin/env python3
"""GET-only operator Lease and restart observations; never an API latency probe.

Snapshots are non-atomic observations. Missing evidence and incomparable counters
remain unknown; Lease timestamp age cannot establish request latency or a cause.
"""
from datetime import datetime, timezone
import json
from pathlib import Path

import operator_report

SCHEMA_VERSION = 1
TARGETS = {**operator_report.TARGETS,
           'cnpg-system': ('cnpg-controller-manager', 'barman-cloud')}
EXPECTED_LEASES = {
    ('cert-manager', 'cert-manager'): 'cert-manager-controller',
    ('cert-manager', 'cert-manager-cainjector'): 'cert-manager-cainjector-leader-election',
    ('cnpg-system', 'cnpg-controller-manager'): 'db9c8771.cnpg.io',
    ('cnpg-system', 'barman-cloud'): '822e3f5c.cnpg.io',
}


def timestamp(value):
    if not isinstance(value, str):
        return None
    try:
        parsed = datetime.fromisoformat(value.replace('Z', '+00:00'))
        return parsed.astimezone(timezone.utc) if parsed.tzinfo else None
    except (ValueError, OverflowError):
        return None


def counter(value):
    return value if isinstance(value, int) and not isinstance(value, bool) and value >= 0 else None


def identity(value):
    """Keep exact nonempty string identities; unusable evidence remains unknown."""
    return value if isinstance(value, str) and value.strip() else None


def lease_view(obj, observed_at):
    meta, spec = obj.get('metadata', {}), obj.get('spec', {})
    renew = timestamp(spec.get('renewTime'))
    observed = timestamp(observed_at)
    age = (observed-renew).total_seconds() if renew and observed else None
    state = 'observed' if age is not None and age >= 0 else 'future-timestamp' if age is not None else 'missing-or-invalid-timestamp'
    return {'namespace': meta.get('namespace', 'default'), 'name': meta.get('name'), 'uid': meta.get('uid'),
            'holder_identity': identity(spec.get('holderIdentity')), 'acquire_time': spec.get('acquireTime'),
            'renew_time': spec.get('renewTime'), 'lease_duration_seconds': counter(spec.get('leaseDurationSeconds')),
            'lease_transitions': counter(spec.get('leaseTransitions')),
            'renew_age_seconds': age if state == 'observed' else None,
            'timestamp_evidence': state}


def container_view(row):
    status = row.get('status') or {}
    return {field: row.get(field) for field in ('name', 'role', 'requests', 'limits', 'usage_sample')} | {
        'ready': status.get('ready'), 'restart_count': counter(status.get('restart_count')),
        'state': status.get('state'), 'last_state': status.get('last_state')}


def validate_previous(previous, context):
    """Reject malformed or ambiguous saved identities before querying Kubernetes.

    Optional timestamps, counters and holder identities may be absent or unusable:
    comparison leaves their evidence unknown. Required shapes and object identities must be
    valid so a duplicate cannot silently overwrite a different observation.
    """
    def fail():
        raise ValueError('Previous snapshot has an invalid or ambiguous operator Lease report structure')

    def object_list(value):
        if not isinstance(value, list) or any(not isinstance(row, dict) for row in value):
            fail()
        return value

    def unique(value, seen):
        if value in seen:
            fail()
        seen.add(value)

    if (not isinstance(previous, dict) or type(previous.get('schema_version')) is not int
            or previous['schema_version'] != SCHEMA_VERSION):
        raise ValueError('Previous snapshot must be an operator Lease report with the same schema version')
    if not identity(context) or previous.get('context') != context:
        raise ValueError('Previous snapshot context differs from the explicitly selected cluster')
    operators = object_list(previous.get('operators'))
    lease_rows = object_list(previous.get('leases'))
    operator_keys, pod_keys, pod_uids, lease_keys, lease_uids = set(), set(), set(), set(), set()
    for operator in operators:
        if not identity(operator.get('namespace')) or not identity(operator.get('name')):
            fail()
        unique((operator['namespace'], operator['name']), operator_keys)
        for pod in object_list(operator.get('pods')):
            if not identity(pod.get('name')) or pod.get('uid') is not None and not identity(pod['uid']):
                fail()
            unique((operator['namespace'], pod['name']), pod_keys)
            if pod.get('uid') is not None:
                unique(pod['uid'], pod_uids)
            container_names = set()
            for container in object_list(pod.get('containers')):
                if not identity(container.get('name')) or not identity(container.get('role')):
                    fail()
                unique(container['name'], container_names)
    for row in lease_rows:
        if (not identity(row.get('namespace')) or not identity(row.get('name'))
                or row.get('uid') is not None and not identity(row['uid'])):
            fail()
        unique((row['namespace'], row['name']), lease_keys)
        if row.get('uid') is not None:
            unique(row['uid'], lease_uids)


def compare(current, previous):
    """Deltas require same cluster context, positive sample interval and same UID."""
    validate_previous(previous, current.get('context'))
    previous_start, start = timestamp(previous.get('collection_started_at')), timestamp(previous.get('collection_finished_at'))
    end, current_end = timestamp(current.get('collection_started_at')), timestamp(current.get('collection_finished_at'))
    interval = (end-start).total_seconds() if start and end else None
    ordered = bool(interval is not None and interval > 0 and previous_start and current_end
                   and previous_start <= start and end <= current_end)
    before_pods = {(op['namespace'], op['name'], pod['name']): pod
                   for op in previous.get('operators', []) for pod in op.get('pods', [])}
    before_uids = {(op['namespace'], op['name'], pod.get('uid')): pod
                   for op in previous.get('operators', []) for pod in op.get('pods', []) if pod.get('uid')}
    pod_deltas = []
    current_ids = set()
    for op in current['operators']:
        for pod in op['pods']:
            pod_key = (op['namespace'], op['name'], pod['name'])
            uid_key = (op['namespace'], op['name'], pod.get('uid'))
            current_ids.add(uid_key)
            old = before_uids.get(uid_key) if pod.get('uid') else None
            status = ('compared' if old else 'pod-replaced' if pod_key in before_pods else 'new-or-unobserved-pod') if ordered else 'invalid-observation-interval'
            previous_containers = {(row.get('role'), row.get('name')): row for row in old.get('containers', [])} if old else {}
            containers = []
            for row in pod['containers']:
                before = previous_containers.get((row.get('role'), row.get('name')))
                first, last = counter(before.get('restart_count')) if before else None, counter(row.get('restart_count'))
                comparable = ordered and old is not None and first is not None and last is not None and last >= first
                reason = ('compared' if comparable else 'counter-reset' if ordered and old and first is not None and last is not None and last < first
                          else 'missing-counter' if ordered and old else status)
                containers.append({'name': row['name'], 'role': row['role'], 'restart_delta': last-first if comparable else None,
                                   'comparison': reason})
            pod_deltas.append({'namespace': op['namespace'], 'operator': op['name'], 'name': pod['name'],
                               'uid': pod.get('uid'), 'comparison': status, 'containers': containers})
    previous_leases = {(row['namespace'], row['name']): row for row in previous.get('leases', [])}
    lease_deltas = []
    for row in current['leases']:
        old = previous_leases.get((row['namespace'], row['name']))
        same = old is not None and bool(row.get('uid')) and old.get('uid') == row['uid']
        first, last = counter(old.get('lease_transitions')) if old else None, counter(row.get('lease_transitions'))
        comparable = ordered and same and first is not None and last is not None and last >= first
        old_renew, new_renew = timestamp(old.get('renew_time')) if old else None, timestamp(row.get('renew_time'))
        old_holder, new_holder = identity(old.get('holder_identity')) if old else None, identity(row.get('holder_identity'))
        lease_deltas.append({'namespace': row['namespace'], 'name': row['name'],
                             'comparison': 'compared' if comparable else 'invalid-observation-interval' if not ordered
                             else 'new-or-replaced-lease' if not same else 'counter-reset-or-missing',
                             'transition_delta': last-first if comparable else None,
                             'holder_changed': old_holder != new_holder
                             if ordered and same and old_holder is not None and new_holder is not None else None,
                             'renew_time_advanced': new_renew > old_renew if ordered and same and old_renew and new_renew
                             and old.get('timestamp_evidence') == 'observed' and row.get('timestamp_evidence') == 'observed' else None})
    return {'previous_collection_finished_at': previous.get('collection_finished_at'),
            'sample_gap_seconds': interval if ordered else None,
            'coverage': 'ordered-nonoverlapping-samples' if ordered else 'unknown-invalid-or-overlapping-interval',
            'pods': pod_deltas, 'leases': lease_deltas,
            'no_longer_observed_pods': [{'namespace': ns, 'operator': op, 'name': pod['name'], 'uid': uid}
                                       for (ns, op, uid), pod in sorted(before_uids.items()) if (ns, op, uid) not in current_ids],
            'no_longer_observed_leases': [{'namespace': ns, 'name': name} for ns, name in sorted(previous_leases)
                                        if not any(row['namespace'] == ns and row['name'] == name for row in current['leases'])]}


def build_report(resources, leases_by_namespace, *, started_at=None, finished_at=None, previous=None):
    """Build a sanitized observation from shared admission accounting and Leases.

    A namespace value of None means its Lease API read was unavailable; [] means
    the GET succeeded but returned no Leases. Both are explicit coverage gaps.
    """
    finished_at = finished_at or datetime.now(timezone.utc).isoformat()
    started_at = started_at or finished_at
    expected_keys = {(namespace, name) for (namespace, _), name in EXPECTED_LEASES.items()}
    leases = [lease_view(obj, finished_at) for namespace in sorted(leases_by_namespace)
              for obj in operator_report.items(leases_by_namespace[namespace])
              if operator_report.key(obj) in expected_keys and operator_report.key(obj)[0] == namespace]
    lease_index = {(row['namespace'], row['name']): row for row in leases}
    operators = []
    workloads = {(row['namespace'], row['name']): row for row in resources.get('workloads', [])}
    for namespace, names in TARGETS.items():
        for name in names:
            workload = workloads.get((namespace, name))
            pods = [{'name': row['name'], 'uid': row['uid'], 'node': row.get('node'), 'phase': row['phase'], 'ready': row.get('ready'),
                     'terminating': row['terminating'], 'active': row['included_in_nonterminal_total'],
                     'effective_requests': row['accounting']['effective_requests'],
                     'metrics_timestamp': row['metrics_timestamp'], 'metrics_window': row['metrics_window'],
                     'containers': [container_view(container) for container in row['containers']]}
                    for row in resources.get('pods', []) if row['namespace'] == namespace and row['deployment'] == name]
            active = [pod for pod in pods if pod['active']]
            desired = workload.get('desired_replicas') if workload else None
            sufficient = desired is not None and desired > 0 and len(active) >= desired
            expected_lease = EXPECTED_LEASES.get((namespace, name))
            lease_row = lease_index.get((namespace, expected_lease))
            lease_coverage = ('not-applicable-no-leader-election' if expected_lease is None
                              else 'unknown-lease-api-unavailable' if leases_by_namespace.get(namespace) is None
                              else 'unknown-expected-lease-missing' if lease_row is None
                              else 'unknown-incomplete-lease' if lease_row['timestamp_evidence'] != 'observed'
                              or identity(lease_row['holder_identity']) is None or lease_row['lease_duration_seconds'] is None
                              else 'observed')
            operators.append({'namespace': namespace, 'name': name, 'desired_replicas': desired,
                              'active_pods': len(active), 'ready_pods': sum(pod['ready'] is True for pod in active),
                              'readiness_unknown_pods': sum(pod['ready'] is None for pod in active),
                              'sampling_coverage': 'observed' if sufficient else 'unknown-missing-runtime-coverage',
                              'expected_lease': expected_lease, 'lease_coverage': lease_coverage, 'pods': pods})
    result = {'schema_version': SCHEMA_VERSION, 'context': resources.get('context'),
              'generated_at': finished_at, 'collection_started_at': started_at, 'collection_finished_at': finished_at,
              'operators': operators, 'leases': sorted(leases, key=lambda row: (row['namespace'], row['name'] or '')),
              'lease_api_coverage': {namespace: 'unavailable' if document is None else 'observed' if operator_report.items(document)
                                     else 'empty-no-lease-evidence' for namespace, document in leases_by_namespace.items()},
              'comparison': None,
              'warnings': list(resources.get('warnings', []))+[
                  'GET reads are separate and non-atomic; collection timestamps bound the observation, not per-request latency.',
                  'Lease renew age is client-clock timestamp age, not API latency, proof of an expired leader, or root cause.',
                  'Restart counters belong to Pod UID and container; replacement, reset, missing status and missing coverage remain unknown.',
                  'Two endpoint snapshots cannot rule out transient restarts, handoffs or API failures between observations.',
              ]}
    if previous is not None:
        result['comparison'] = compare(result, previous)
    return result


def collect(a, value_fn):
    # Load and validate identity before any network reads; no subprocess shell or
    # cluster mutation is used by this module.
    previous_path = getattr(a, 'previous_json', '')
    previous = json.loads(Path(previous_path).read_text()) if previous_path else None
    if not isinstance(a.context, str) or not a.context.strip():
        raise ValueError('An explicit Kubernetes context is required')
    if previous_path:
        validate_previous(previous, a.context)
    started = datetime.now(timezone.utc).isoformat()
    def read(argv):
        return value_fn(argv+['--request-timeout=20s'])
    resources = operator_report.collect(a, read, targets=TARGETS)
    leases = {}
    for namespace in TARGETS:
        try:
            document = read(['kubectl', '--context', a.context, 'get', 'leases.coordination.k8s.io', '-n', namespace, '-o', 'json'])
            operator_report.items(document)
            leases[namespace] = document
        except (RuntimeError, ValueError, KeyError):
            leases[namespace] = None
    return build_report(resources, leases, started_at=started,
                        finished_at=datetime.now(timezone.utc).isoformat(), previous=previous)
