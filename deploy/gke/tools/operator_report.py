#!/usr/bin/env python3
"""Read-only operator admission report; also accepts saved Kubernetes JSON offline.

Accounting follows Kubernetes PodRequests: app sum plus restartable init sidecars,
maximum ordered init stage, Pod-level request override, then Pod overhead. These
are declared requests, not CPU peaks, provider admission predictions or billing.
https://kubernetes.io/docs/concepts/workloads/pods/sidecar-containers/
https://github.com/kubernetes/kubernetes/blob/v1.35.0/staging/src/k8s.io/component-helpers/resource/helpers.go
"""
import argparse
from datetime import datetime, timezone
from decimal import Decimal, InvalidOperation, ROUND_CEILING
import json
import re
from pathlib import Path

RESOURCES = {'cpu': 'cpu_milli', 'memory': 'memory_bytes', 'ephemeral-storage': 'ephemeral_storage_bytes'}
TARGETS = {'cert-manager': ('cert-manager', 'cert-manager-cainjector', 'cert-manager-webhook'),
           'cnpg-system': ('barman-cloud',)}
DECIMAL_SUFFIX = {'n': Decimal('1e-9'), 'u': Decimal('1e-6'), 'm': Decimal('.001'), '': Decimal(1),
                  'k': Decimal(1000), 'K': Decimal(1000), 'M': Decimal(10)**6, 'G': Decimal(10)**9,
                  'T': Decimal(10)**12, 'P': Decimal(10)**15, 'E': Decimal(10)**18}
BINARY_SUFFIX = {suffix+'i': Decimal(1024)**power for power, suffix in enumerate('KMGTPE', 1)}
NODE_LABELS = ('kubernetes.io/arch', 'node.kubernetes.io/instance-type', 'cloud.google.com/gke-nodepool',
               'cloud.google.com/machine-family', 'cloud.google.com/compute-class', 'cloud.google.com/gke-compute-class')


def quantity(value, resource, *, round_up=True):
    """Normalize nonnegative K8s quantities, rounding up to milliCPU / bytes."""
    if resource not in RESOURCES or isinstance(value, bool) or not isinstance(value, (str, int, float)):
        raise ValueError('Invalid resource quantity')
    match = re.fullmatch(r'([+]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+))([eE][+-]?[0-9]+|[numkKMGTPE]i?|)', str(value))
    if not match:
        raise ValueError('Invalid '+resource+' quantity: '+str(value))
    number, suffix = match.groups()
    try:
        multiplier = BINARY_SUFFIX.get(suffix, DECIMAL_SUFFIX.get(suffix))
        if multiplier is None and re.fullmatch(r'[eE][+-]?[0-9]+', suffix):
            # Kubernetes quantities are bounded; also prevent hostile saved JSON
            # from requesting enormous Decimal exponent calculations.
            exponent = int(suffix[1:])
            if abs(exponent) > 30:
                raise ValueError('Resource exponent outside supported range')
            multiplier = Decimal(10)**exponent
        if multiplier is None:
            raise ValueError('Invalid resource suffix')
        parsed = Decimal(number)*multiplier*(1000 if resource == 'cpu' else 1)
        if parsed > Decimal(2)**63-1:
            raise ValueError('Resource quantity exceeds supported range')
        return int(parsed.to_integral_value(rounding=ROUND_CEILING)) if round_up else parsed
    except InvalidOperation:
        raise ValueError('Invalid resource quantity') from None


def vector(values=None, *, round_up=True):
    if values is None:
        values = {}
    if not isinstance(values, dict):
        raise ValueError('Resource requests/limits must be an object')
    return {unit: quantity(values[resource], resource, round_up=round_up) if resource in values else 0
            for resource, unit in RESOURCES.items()}


def add(left, right):
    return {key: left[key]+right[key] for key in left}


def maximum(left, right):
    return {key: max(left[key], right[key]) for key in left}


def effective_requests(spec):
    """Calculate per-resource maxima across actual ordered init execution stages."""
    app, sidecars, init_peak = vector(), vector(), vector()
    for container in spec.get('containers', []):
        app = add(app, vector(container.get('resources', {}).get('requests'), round_up=False))
    for container in spec.get('initContainers', []):
        request = vector(container.get('resources', {}).get('requests'), round_up=False)
        if container.get('restartPolicy') == 'Always':
            sidecars = add(sidecars, request)
            stage = sidecars
        else:
            stage = add(sidecars, request)
        init_peak = maximum(init_peak, stage)
    steady = add(app, sidecars)
    effective = maximum(steady, init_peak)
    pod_requests = spec.get('resources', {}).get('requests', {})
    if not isinstance(pod_requests, dict):
        raise ValueError('Pod resource requests must be an object')
    for resource in ('cpu', 'memory'):
        if resource in pod_requests:
            effective[RESOURCES[resource]] = quantity(pod_requests[resource], resource, round_up=False)
    overhead = vector(spec.get('overhead'), round_up=False)
    breakdown = {'app_requests': app, 'restartable_init_requests': sidecars,
            'init_stage_peak_requests': init_peak, 'steady_requests': steady,
            'overhead': overhead, 'effective_requests': add(effective, overhead)}

    return {name: {unit: int(Decimal(value).to_integral_value(rounding=ROUND_CEILING))
                    for unit, value in values.items()} for name, values in breakdown.items()}


def items(document):
    if document is None:
        return []
    if isinstance(document, list):
        result = document
    elif isinstance(document, dict):
        result = document.get('items', [document])
    else:
        raise ValueError('Expected Kubernetes object or object list')
    if not isinstance(result, list) or any(not isinstance(obj, dict) for obj in result):
        raise ValueError('Expected Kubernetes object list')
    return result


def key(obj):
    return (obj.get('metadata', {}).get('namespace', 'default'), obj.get('metadata', {}).get('name'))


def owner(obj, kind):
    return next((ref for ref in obj.get('metadata', {}).get('ownerReferences', [])
                 if ref.get('kind') == kind and ref.get('controller') is True), None)


def owned_object(obj, kind, index):
    """Resolve an observed controller reference only against its exact UID."""
    ref = owner(obj, kind)
    candidate = index.get((key(obj)[0], ref.get('name'))) if ref else None
    uid = ref.get('uid') if ref else None
    return candidate if (isinstance(uid, str) and uid and candidate is not None
                         and candidate.get('metadata', {}).get('uid') == uid) else None


def resource_view(spec):
    # Never emit complete Pod/container specs: env, args or annotations can
    # contain credentials. Expose only accounting and the required health data.
    result = []
    for field, role in [('containers', 'app'), ('initContainers', 'init')]:
        for container in spec.get(field, []):
            result.append({'name': container.get('name'),
                           'role': 'restartable-init' if container.get('restartPolicy') == 'Always' else role,
                           'requests': container.get('resources', {}).get('requests', {}),
                           'limits': container.get('resources', {}).get('limits', {})})
    return result


def container_health(status):
    def state_view(state):
        return {kind: {field: details[field] for field in ('reason', 'exitCode', 'startedAt', 'finishedAt') if field in details}
                for kind, details in state.items() if kind in ('waiting', 'running', 'terminated')}
    return {'name': status.get('name'), 'ready': status.get('ready'), 'restart_count': status.get('restartCount'),
            'state': state_view(status.get('state', {})), 'last_state': state_view(status.get('lastState', {})),
            'allocated_resources': status.get('allocatedResources'), 'resources': status.get('resources')}


def build_report(pods, metrics=None, workloads=None, replicasets=None, nodes=None):
    """Report supplied Pods individually; do not collapse replicas or old rollouts."""
    metrics_index = {key(obj): obj for obj in items(metrics)}
    replica_index = {key(obj): obj for obj in items(replicasets)}
    workload_index = {key(obj): obj for obj in items(workloads)}
    node_index = {obj.get('metadata', {}).get('name'): obj for obj in items(nodes)}
    total = vector()
    rows = []
    for pod in sorted(items(pods), key=lambda obj: str(key(obj))):
        meta, spec, status = pod.get('metadata', {}), pod.get('spec', {}), pod.get('status', {})
        accounting = effective_requests(spec)
        active = status.get('phase') not in ('Succeeded', 'Failed')
        if active:
            total = add(total, accounting['effective_requests'])
        replica_ref = owner(pod, 'ReplicaSet')
        replica = owned_object(pod, 'ReplicaSet', replica_index)
        deployment = owned_object(replica, 'Deployment', workload_index) if replica else None
        ownership = ('verified-current-deployment' if deployment is not None
                     else 'unknown-deployment-identity' if replica is not None
                     else 'unknown-replicaset-identity')
        metric = metrics_index.get(key(pod))
        node = node_index.get(spec.get('nodeName'))
        containers = resource_view(spec)
        health = {entry['name']: container_health(entry) for field in ('containerStatuses', 'initContainerStatuses')
                  for entry in status.get(field, [])}
        usage = {entry['name']: entry.get('usage', {}) for entry in metric.get('containers', [])} if metric else {}
        for container in containers:
            container['status'] = health.get(container['name'])
            container['usage_sample'] = usage.get(container['name'])
        rows.append({'namespace': key(pod)[0], 'name': meta.get('name'), 'uid': meta.get('uid'),
                     'phase': status.get('phase'), 'terminating': bool(meta.get('deletionTimestamp')),
                     'ready': next((condition.get('status') == 'True' if condition.get('status') in ('True', 'False') else None
                                    for condition in status.get('conditions', []) if condition.get('type') == 'Ready'), None),
                     'included_in_nonterminal_total': active,
                     'replicaset': replica_ref.get('name') if replica_ref else None,
                     'deployment': key(deployment)[1] if deployment is not None else None,
                     'deployment_uid': deployment['metadata']['uid'] if deployment is not None else None,
                     'ownership_evidence': ownership,
                     'node': spec.get('nodeName'), 'qos_class': status.get('qosClass'),
                     'pod_status_resources': status.get('resources'), 'pod_allocated_resources': status.get('allocatedResources'),
                     'resize_status': status.get('resize'),
                     'resize_conditions': [{field: condition[field] for field in ('type', 'status', 'reason') if field in condition}
                                           for condition in status.get('conditions', [])
                                           if condition.get('type') in ('PodResizePending', 'PodResizeInProgress')],
                     'autopilot_resource_adjustment': meta.get('annotations', {}).get('autopilot.gke.io/resource-adjustment'),
                     'accounting': accounting, 'pod_resources': spec.get('resources', {}), 'containers': containers,
                     'metrics_timestamp': metric.get('timestamp') if metric else None,
                     'metrics_window': metric.get('window') if metric else None,
                     'node_evidence': {'labels': {label: node.get('metadata', {}).get('labels', {})[label]
                                       for label in NODE_LABELS if label in node.get('metadata', {}).get('labels', {})},
                                       'kubelet_version': node.get('status', {}).get('nodeInfo', {}).get('kubeletVersion')} if node else None})
    desired = []
    for workload in sorted(items(workloads), key=lambda obj: str(key(obj))):
        spec = workload.get('spec', {})
        template = spec.get('template', {}).get('spec', {})
        desired.append({'namespace': key(workload)[0], 'name': key(workload)[1], 'uid': workload.get('metadata', {}).get('uid'), 'kind': workload.get('kind'),
                        'desired_replicas': spec.get('replicas', 1),
                        'template_accounting': effective_requests(template), 'containers': resource_view(template)})
    warnings = [
        'Metrics are a current sample only; missing samples are unknown, never zero. Measure workload peaks separately.',
        'Nonterminal request totals include terminating and old-rollout Pods; terminal Pods remain visible but are excluded.',
        'Requests are declared admitted Pod spec values, not delayed billed usage or a savings estimate.',
        'Live controller templates can already be admission-mutated; compare original release configuration separately.',
        'Node labels and limits alone do not prove bursting support or applicable admission minimums.',
        'Collection uses separate API reads, not an atomic snapshot; repeat during rollout transitions.',
        'Historical or unverified owner references remain in resource totals but cannot establish current Deployment coverage; both controller links require matching UIDs.',
    ]
    if any(row.get('pod_status_resources') or row.get('pod_allocated_resources') or row.get('resize_status')
           or row.get('resize_conditions') or any((container.get('status') or {}).get('allocated_resources')
           or (container.get('status') or {}).get('resources') for container in row['containers']) for row in rows):
        warnings.append('Container allocated/status resources are present: an in-place resize may differ from declared spec accounting; inspect resize status before capacity conclusions.')
    return {'generated_at': datetime.now(timezone.utc).isoformat(), 'pod_count': len(rows),
            'nonterminal_pod_count': sum(row['included_in_nonterminal_total'] for row in rows),
            'nonterminal_effective_requests_total': total, 'workloads': desired, 'pods': rows, 'warnings': warnings}


def collect(a, value_fn, targets=None):
    """Only GET commands, using the caller's explicitly verified Kubernetes context."""
    targets = TARGETS if targets is None else targets
    combined = []
    metrics = []
    unavailable = []
    if not isinstance(a.context, str) or not a.context.strip():
        raise ValueError('An explicit Kubernetes context is required')
    prefix = ['kubectl', '--context', a.context]
    for namespace in targets:
        combined.extend(items(value_fn(prefix+['get', 'deployment,replicaset,pod', '-n', namespace, '-o', 'json'])))
        try:
            metrics.extend(items(value_fn(prefix+['get', '--raw', '/apis/metrics.k8s.io/v1beta1/namespaces/'+namespace+'/pods'])))
        except (RuntimeError, ValueError, KeyError):
            unavailable.append('Metrics unavailable in '+namespace)
    workloads = [obj for obj in combined if obj.get('kind') == 'Deployment' and key(obj)[1] in targets.get(key(obj)[0], ())]
    deployment_keys = {key(obj) for obj in workloads}
    target_keys = {(namespace, name) for namespace, names in targets.items() for name in names}
    replicas = [obj for obj in combined if obj.get('kind') == 'ReplicaSet' and owner(obj, 'Deployment')
                and (key(obj)[0], owner(obj, 'Deployment')['name']) in target_keys]
    replica_keys = {key(obj) for obj in replicas}
    pods = [obj for obj in combined if obj.get('kind') == 'Pod' and owner(obj, 'ReplicaSet')
            and (key(obj)[0], owner(obj, 'ReplicaSet')['name']) in replica_keys]
    try:
        nodes = value_fn(prefix+['get', 'nodes', '-o', 'json'])
    except (RuntimeError, ValueError, KeyError):
        nodes = None
        unavailable.append('Node evidence unavailable')
    try:
        daemonsets = items(value_fn(prefix+['get', 'daemonset', '-n', 'kube-system', '-o', 'json']))
        efficiency = next((obj for obj in daemonsets if obj.get('metadata', {}).get('name') == 'efficiency-daemon'), None)
        bursting = {'efficiency_daemon_present': efficiency is not None,
                    'desired_number_scheduled': efficiency.get('status', {}).get('desiredNumberScheduled') if efficiency else None,
                    'number_ready': efficiency.get('status', {}).get('numberReady') if efficiency else None}
    except (RuntimeError, ValueError, KeyError):
        bursting = {'efficiency_daemon_present': None}
        unavailable.append('Efficiency daemon evidence unavailable')
    report = build_report(pods, metrics, workloads, replicas, nodes)
    report['context'] = a.context
    report['bursting_evidence'] = bursting
    report['warnings'].extend(unavailable)
    missing = sorted(namespace+'/'+name for namespace, names in targets.items() for name in names
                     if (namespace, name) not in deployment_keys)
    if missing:
        report['warnings'].append('Target Deployments missing: '+', '.join(missing))
    for workload in report['workloads']:
        active = sum(row['included_in_nonterminal_total'] for row in report['pods']
                     if row['namespace'] == workload['namespace'] and row['deployment'] == workload['name'])
        if active == 0:
            report['warnings'].append('No nonterminal admitted Pods for '+workload['namespace']+'/'+workload['name']+
                                      '; no runtime sampling coverage (desired replicas: '+str(workload['desired_replicas'])+').')
        elif active < workload['desired_replicas']:
            report['warnings'].append('Admitted nonterminal Pod count below desired replicas for '+
                                      workload['namespace']+'/'+workload['name']+'.')
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--pods-json', required=True, help='Saved kubectl get pods -o json (no network access)')
    for name in ('metrics', 'workloads', 'replicasets', 'nodes'):
        parser.add_argument('--'+name+'-json')
    a = parser.parse_args()
    def read(name):
        path = getattr(a, name+'_json')
        return json.loads(Path(path).read_text()) if path else None
    print(json.dumps(build_report(**{name: read(name) for name in ('pods', 'metrics', 'workloads', 'replicasets', 'nodes')}), indent=2))


if __name__ == '__main__':
    main()
