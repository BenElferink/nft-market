#!/usr/bin/env python3
"""Render or explicitly install/activate the scoped registry retention worker.

Rendering is offline. Installation always leaves a suspended dry-run CronJob;
activation is a separate operator action after reviewing a successful dry run.
"""
import argparse
import json
import re
import subprocess
import sys

PROJECT = 'ben-gcloud'
REGION = 'us-central1'
REPOSITORY = 'nft-market'
CLUSTER = 'aggro'
CONTEXT = 'gke_ben-gcloud_us-central1_aggro'
NAMESPACE = 'registry-cleanup'
SERVICE_ACCOUNT = 'registry-cleanup'
GSA = 'aggro-registry-cleanup@ben-gcloud.iam.gserviceaccount.com'
ROLE_ID = 'aggroRegistryRetention'
ROLE_NAME = 'projects/' + PROJECT + '/roles/' + ROLE_ID
OWNER = 'aggro-registry-retention'
OWNER_LABEL = 'app.kubernetes.io/managed-by'
DESCRIPTION = 'Managed by aggro-registry-retention; repository-only cleanup worker.'
NAMESPACES = ('public', 'cardano', 'console', 'postgres', NAMESPACE)
PACKAGES = ('admin-console', 'public-api', 'cardano-chain-indexer', 'cardano-market-indexer', 'registry-retention')
PERMISSIONS = (
    'artifactregistry.repositories.get', 'artifactregistry.repositories.update',
    'artifactregistry.repositories.downloadArtifacts',
    'artifactregistry.dockerimages.get', 'artifactregistry.dockerimages.list',
    'artifactregistry.packages.get', 'artifactregistry.packages.list',
    'artifactregistry.versions.get', 'artifactregistry.versions.list', 'artifactregistry.versions.delete',
    'artifactregistry.tags.get', 'artifactregistry.tags.list', 'artifactregistry.tags.delete',
)


def validate(a):
    for key, expected in [('project', PROJECT), ('region', REGION), ('repository', REPOSITORY),
                          ('cluster', CLUSTER), ('context', CONTEXT)]:
        if getattr(a, key) != expected:
            raise ValueError('Registry retention target must be ' + key + '=' + expected)
    prefix = REGION + '-docker.pkg.dev/' + PROJECT + '/' + REPOSITORY + '/registry-retention'
    if not re.fullmatch(re.escape(prefix) + r'@sha256:[a-f0-9]{64}', a.image):
        raise ValueError('Worker image must be an immutable registry-retention digest in the selected repository')


def obj(kind, name, namespace=None, api='v1', **fields):
    metadata = {'name': name, 'labels': {OWNER_LABEL: OWNER}}
    if namespace:
        metadata['namespace'] = namespace
    return {'apiVersion': api, 'kind': kind, 'metadata': metadata, **fields}


def cronjob(a, active=False):
    validate(a)
    args = ['--project', PROJECT, '--region', REGION, '--repository', REPOSITORY,
            '--cluster', CLUSTER, '--namespaces', ','.join(NAMESPACES),
            '--packages', ','.join(PACKAGES), '--keep', '3', '--in-cluster']
    if active:
        args += ['--apply', '--allow-immutability-change']
    pod = {
        'serviceAccountName': SERVICE_ACCOUNT, 'automountServiceAccountToken': True,
        'restartPolicy': 'Never', 'terminationGracePeriodSeconds': 90,
        'securityContext': {'runAsNonRoot': True, 'runAsUser': 65532, 'runAsGroup': 65532,
                            'seccompProfile': {'type': 'RuntimeDefault'}},
        'containers': [{'name': 'registry-retention', 'image': a.image, 'imagePullPolicy': 'IfNotPresent',
                        'args': args,
                        'env': [{'name': 'PYTHONDONTWRITEBYTECODE', 'value': '1'},
                                {'name': 'PYTHONUNBUFFERED', 'value': '1'}],
                        'securityContext': {'allowPrivilegeEscalation': False, 'readOnlyRootFilesystem': True,
                                            'capabilities': {'drop': ['ALL']}},
                        'resources': {'requests': {'cpu': '250m', 'memory': '512Mi', 'ephemeral-storage': '1Gi'},
                                      'limits': {'cpu': '250m', 'memory': '512Mi', 'ephemeral-storage': '1Gi'}}}],
    }
    return obj('CronJob', 'registry-retention', NAMESPACE, api='batch/v1', spec={
        'schedule': '30 4 * * *', 'timeZone': 'Etc/UTC', 'suspend': not active,
        'concurrencyPolicy': 'Forbid', 'startingDeadlineSeconds': 3600,
        'successfulJobsHistoryLimit': 1, 'failedJobsHistoryLimit': 2,
        'jobTemplate': {'metadata': {'labels': {OWNER_LABEL: OWNER}}, 'spec': {
            'backoffLimit': 0, 'activeDeadlineSeconds': 3600, 'ttlSecondsAfterFinished': 86400,
            'template': {'metadata': {'labels': {OWNER_LABEL: OWNER, 'app': 'registry-retention'}}, 'spec': pod}}}})


def resources(a):
    """All identities and RBAC, with one precreated Lease and dry-run schedule."""
    validate(a)
    namespace = obj('Namespace', NAMESPACE)
    namespace['metadata']['labels'].update({'pod-security.kubernetes.io/enforce': 'restricted',
                                            'pod-security.kubernetes.io/audit': 'restricted',
                                            'pod-security.kubernetes.io/warn': 'restricted'})
    ksa = obj('ServiceAccount', SERVICE_ACCOUNT, NAMESPACE)
    ksa['metadata']['annotations'] = {'iam.gke.io/gcp-service-account': GSA}
    result = [namespace, ksa]
    subject = {'kind': 'ServiceAccount', 'name': SERVICE_ACCOUNT, 'namespace': NAMESPACE}
    for namespace_name in NAMESPACES:
        result += [obj('Role', 'registry-retention-reader', namespace_name, api='rbac.authorization.k8s.io/v1', rules=[
            {'apiGroups': [''], 'resources': ['pods', 'replicationcontrollers'], 'verbs': ['get', 'list']},
            {'apiGroups': ['apps'], 'resources': ['deployments', 'replicasets', 'statefulsets', 'daemonsets'], 'verbs': ['get', 'list']},
            {'apiGroups': ['batch'], 'resources': ['jobs', 'cronjobs'], 'verbs': ['get', 'list']},
        ]), obj('RoleBinding', 'registry-retention-reader', namespace_name, api='rbac.authorization.k8s.io/v1',
                roleRef={'apiGroup': 'rbac.authorization.k8s.io', 'kind': 'Role', 'name': 'registry-retention-reader'},
                subjects=[subject])]
    result += [obj('Lease', 'registry-retention', NAMESPACE, api='coordination.k8s.io/v1', spec={}),
               obj('Role', 'registry-retention-lock', NAMESPACE, api='rbac.authorization.k8s.io/v1', rules=[
                   {'apiGroups': ['coordination.k8s.io'], 'resources': ['leases'],
                    'resourceNames': ['registry-retention'], 'verbs': ['get', 'update', 'patch']}]),
               obj('RoleBinding', 'registry-retention-lock', NAMESPACE, api='rbac.authorization.k8s.io/v1',
                   roleRef={'apiGroup': 'rbac.authorization.k8s.io', 'kind': 'Role', 'name': 'registry-retention-lock'},
                   subjects=[subject]),
               obj('NetworkPolicy', 'registry-retention', NAMESPACE, api='networking.k8s.io/v1', spec={
                   'podSelector': {'matchLabels': {'app': 'registry-retention'}}, 'policyTypes': ['Ingress', 'Egress'],
                   'ingress': [], 'egress': [
                       # The Kubernetes API can use a private endpoint. HTTPS egress
                       # deliberately permits that route as well as Google APIs.
                       {'ports': [{'protocol': 'TCP', 'port': 443}]},
                       {'to': [{'namespaceSelector': {'matchLabels': {'kubernetes.io/metadata.name': 'kube-system'}}},
                               {'ipBlock': {'cidr': '169.254.20.10/32'}},
                               {'ipBlock': {'cidr': '169.254.169.254/32'}}],
                        'ports': [{'protocol': 'UDP', 'port': 53}, {'protocol': 'TCP', 'port': 53}]},
                       {'to': [{'ipBlock': {'cidr': '169.254.169.254/32'}}], 'ports': [{'protocol': 'TCP', 'port': 80}]},
                       {'to': [{'ipBlock': {'cidr': '169.254.169.252/32'}}], 'ports': [{'protocol': 'TCP', 'port': 988}]},
                   ]}), cronjob(a)]
    return result


def run(argv, data=None, check=True):
    try:
        result = subprocess.run(argv, input=data, text=True, capture_output=True, timeout=45)
    except subprocess.TimeoutExpired:
        raise RuntimeError('Retention deployment command timed out: ' + argv[0]) from None
    if check and result.returncode:
        # Never print kubeconfig, projected credentials, or arbitrary CLI output.
        raise RuntimeError('Retention deployment command failed: ' + ' '.join(argv[:3]))
    return result


def gc(*argv):
    return ['gcloud', *argv, '--project', PROJECT, '--quiet']


def kc(*argv):
    return ['kubectl', '--context', CONTEXT, '--request-timeout=30s', *argv]


def read(argv, optional=False):
    result = run(argv, check=False)
    if result.returncode:
        # Only an unambiguous NOT_FOUND allows creating a cloud identity.
        diagnostic = (result.stderr + '\n' + result.stdout).strip()
        if optional and re.fullmatch(r'(?:ERROR: \([^\r\n]+\) )?NOT_FOUND: [^\r\n]+', diagnostic):
            return None
        raise RuntimeError('Could not verify existing retention resource: ' + ' '.join(argv[:3]))
    return json.loads(result.stdout)


def verify_target(a, require_immutable=True):
    validate(a)
    current = run(['kubectl', 'config', 'current-context']).stdout.strip()
    if current != CONTEXT:
        raise ValueError('Select the explicitly verified retention cluster context first')
    cluster = read(gc('container', 'clusters', 'describe', CLUSTER, '--region', REGION, '--format=json'))
    config = read(kc('config', 'view', '--minify', '--raw', '-o', 'json'))
    selected = config['clusters'][0]['cluster']
    endpoints = {cluster.get('endpoint'), cluster.get('privateClusterConfig', {}).get('privateEndpoint'),
                 cluster.get('privateClusterConfig', {}).get('publicEndpoint')}
    if (cluster.get('name') != CLUSTER or not cluster.get('autopilot', {}).get('enabled') or
            selected.get('server') not in {'https://' + endpoint for endpoint in endpoints if endpoint} or
            selected.get('certificate-authority-data') != cluster['masterAuth']['clusterCaCertificate'] or
            cluster.get('workloadIdentityConfig', {}).get('workloadPool') != PROJECT + '.svc.id.goog'):
        raise ValueError('Retention cluster identity, certificate, Autopilot or Workload Identity does not match')
    repository = read(gc('artifacts', 'repositories', 'describe', REPOSITORY, '--location', REGION, '--format=json'))
    expected = 'projects/' + PROJECT + '/locations/' + REGION + '/repositories/' + REPOSITORY
    if (repository.get('name') != expected or repository.get('format') != 'DOCKER' or
            require_immutable and not repository.get('dockerConfig', {}).get('immutableTags')):
        raise ValueError('Retention requires the expected Docker repository with immutable tags enabled')


def existing_object(item):
    metadata = item['metadata']
    argv = ['get', item['kind'], metadata['name'], '--ignore-not-found', '-o', 'json']
    if metadata.get('namespace'):
        argv += ['-n', metadata['namespace']]
    result = run(kc(*argv))
    return json.loads(result.stdout) if result.stdout.strip() else None


def owned(existing):
    if existing and existing.get('metadata', {}).get('labels', {}).get(OWNER_LABEL) != OWNER:
        raise ValueError('Retention resource name is already owned by another operator')


def apply(items):
    run(kc('apply', '--server-side', '--field-manager=' + OWNER, '-f', '-'),
        data=json.dumps({'apiVersion': 'v1', 'kind': 'List', 'items': items}))


def install(a):
    verify_target(a)
    manifests = resources(a)
    # Check collisions before the first IAM mutation. The namespace can be absent;
    # skip namespaced GETs only after its successful empty lookup.
    namespace_existing = existing_object(manifests[0])
    owned(namespace_existing)
    existing = {}
    for item in manifests[1:]:
        if item['metadata'].get('namespace') == NAMESPACE and not namespace_existing:
            previous = None
        else:
            previous = existing_object(item)
        owned(previous)
        existing[(item['kind'], item['metadata'].get('namespace'), item['metadata']['name'])] = previous
    account = read(gc('iam', 'service-accounts', 'describe', GSA, '--format=json'), optional=True)
    if account and (account.get('description') != DESCRIPTION or account.get('email') != GSA or account.get('disabled')):
        raise ValueError('Cleanup service account exists without the expected ownership or is disabled')
    role = read(gc('iam', 'roles', 'describe', ROLE_ID, '--format=json'), optional=True)
    if role and (role.get('name') != ROLE_NAME or role.get('description') != DESCRIPTION or role.get('deleted')):
        raise ValueError('Cleanup custom role exists without the expected ownership')
    if not account:
        run(gc('iam', 'service-accounts', 'create', 'aggro-registry-cleanup', '--display-name=Aggro registry retention', '--description=' + DESCRIPTION))
    # Reconcile only the owned role. Binding remains on this repository, never the project.
    if not role or set(role.get('includedPermissions', [])) != set(PERMISSIONS) or role.get('stage') != 'GA':
        run(gc('iam', 'roles', 'update' if role else 'create', ROLE_ID, '--title=Aggro registry retention',
               '--description=' + DESCRIPTION, '--permissions=' + ','.join(PERMISSIONS), '--stage=GA'))
    run(gc('artifacts', 'repositories', 'add-iam-policy-binding', REPOSITORY, '--location', REGION,
           '--member=serviceAccount:' + GSA, '--role=' + ROLE_NAME, '--condition=None'))
    run(gc('iam', 'service-accounts', 'add-iam-policy-binding', GSA,
           '--member=serviceAccount:' + PROJECT + '.svc.id.goog[' + NAMESPACE + '/' + SERVICE_ACCOUNT + ']',
           '--role=roles/iam.workloadIdentityUser', '--condition=None'))
    apply([manifests[0]])
    # Never reapply an empty Lease spec over a live holder. Workers cannot create it.
    lease = next(item for item in manifests if item['kind'] == 'Lease')
    if existing[('Lease', NAMESPACE, 'registry-retention')] is None:
        run(kc('create', '-f', '-'), data=json.dumps(lease))
    apply([item for item in manifests[1:] if item['kind'] != 'Lease'])
    print('Installed scoped registry retention; CronJob is suspended and dry-run. Review a manual dry-run Job before activation.')


def set_schedule(a, active):
    # Suspension remains available during recovery if a hard interruption left
    # the repository mutable. Installation/activation still require immutability.
    verify_target(a, require_immutable=active)
    desired = cronjob(a, active=active)
    current = existing_object(desired)
    owned(current)
    if not current:
        raise ValueError('Install the suspended retention worker first')
    if active:
        actual_image = current['spec']['jobTemplate']['spec']['template']['spec']['containers'][0]['image']
        if actual_image != a.image:
            raise ValueError('Activation image differs from the installed worker; reinstall suspended and verify it first')
        lease = existing_object(obj('Lease', 'registry-retention', NAMESPACE, api='coordination.k8s.io/v1'))
        owned(lease)
        if not lease:
            raise ValueError('Precreated retention Lease is missing')
        from registry_retention import registry_lock
        with registry_lock(CONTEXT) as lock:
            lock.check()
            apply([desired])
            lock.check()
    else:
        run(kc('patch', 'cronjob', 'registry-retention', '-n', NAMESPACE, '--type=merge',
               '-p', json.dumps({'spec': {'suspend': True}})))
    print('Registry retention schedule ' + ('active at 04:30 UTC daily.' if active else 'suspended; running Jobs are unaffected.'))


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', nargs='?', choices=['render', 'install', 'activate', 'suspend'], default='render')
    parser.add_argument('--image', required=True)
    for key, default in [('project', PROJECT), ('region', REGION), ('repository', REPOSITORY), ('cluster', CLUSTER), ('context', CONTEXT)]:
        parser.add_argument('--' + key, default=default)
    a = parser.parse_args(argv)
    validate(a)
    if a.action == 'render':
        print(json.dumps({'apiVersion': 'v1', 'kind': 'List', 'items': resources(a)}, indent=2))
    elif a.action == 'install':
        install(a)
    else:
        set_schedule(a, a.action == 'activate')


if __name__ == '__main__':
    try:
        main()
    except (ValueError, RuntimeError, OSError, KeyError) as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
