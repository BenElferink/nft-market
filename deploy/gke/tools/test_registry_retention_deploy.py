"""Offline retention manifests, IAM scope, ownership and operator serialization."""
import contextlib
import copy
import io
import json
import shlex
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import MagicMock, patch

import registry_retention_deploy as deploy


def arguments(**overrides):
    values = dict(project=deploy.PROJECT, region=deploy.REGION, repository=deploy.REPOSITORY,
                  cluster=deploy.CLUSTER, context=deploy.CONTEXT,
                  image='us-central1-docker.pkg.dev/ben-gcloud/nft-market/registry-retention@sha256:' + 'a' * 64)
    return SimpleNamespace(**(values | overrides))


def result(stdout='', returncode=0, stderr=''):
    return SimpleNamespace(stdout=stdout, returncode=returncode, stderr=stderr)


class ManifestTests(unittest.TestCase):
    def test_default_render_is_offline_suspended_dryrun(self):
        with patch.object(deploy, 'run', side_effect=AssertionError('unexpected cloud request')), contextlib.redirect_stdout(io.StringIO()) as out:
            deploy.main(['--image', arguments().image])
        objects = json.loads(out.getvalue())['items']
        cron = next(item for item in objects if item['kind'] == 'CronJob')
        self.assertTrue(cron['spec']['suspend'])
        self.assertNotIn('--apply', cron['spec']['jobTemplate']['spec']['template']['spec']['containers'][0]['args'])
        self.assertTrue(any(item['kind'] == 'Lease' for item in objects))

    def test_image_and_all_target_identifiers_fail_closed(self):
        for values in [dict(image=arguments().image.replace('@sha256:', ':v1-')), dict(image=arguments().image.replace('/registry-retention@', '/public-api@')),
                       dict(image='other.example/worker@sha256:' + 'a' * 64), dict(project='foreign'), dict(context='wrong'),
                       dict(region='europe-west1'), dict(repository='other'), dict(cluster='other')]:
            with self.subTest(values=values), self.assertRaises(ValueError):
                deploy.resources(arguments(**values))

    def test_workload_hardening_deadlines_resources_and_active_args(self):
        cron = deploy.cronjob(arguments(), active=True)
        spec = cron['spec']
        self.assertFalse(spec['suspend'])
        self.assertEqual((spec['schedule'], spec['timeZone'], spec['concurrencyPolicy']), ('30 4 * * *', 'Etc/UTC', 'Forbid'))
        job = spec['jobTemplate']['spec']
        self.assertEqual((job['activeDeadlineSeconds'], job['backoffLimit'], job['ttlSecondsAfterFinished']), (3600, 0, 86400))
        pod = job['template']['spec']
        self.assertEqual(pod['terminationGracePeriodSeconds'], 90)
        self.assertTrue(pod['automountServiceAccountToken'])
        self.assertEqual(pod['securityContext']['runAsUser'], 65532)
        self.assertEqual(pod['securityContext']['seccompProfile'], {'type': 'RuntimeDefault'})
        worker = pod['containers'][0]
        self.assertEqual(worker['resources']['requests'], worker['resources']['limits'])
        self.assertEqual(worker['resources']['limits']['ephemeral-storage'], '1Gi')
        self.assertTrue(worker['securityContext']['readOnlyRootFilesystem'])
        self.assertFalse(worker['securityContext']['allowPrivilegeEscalation'])
        self.assertEqual(worker['securityContext']['capabilities']['drop'], ['ALL'])
        self.assertEqual(worker['args'][-2:], ['--apply', '--allow-immutability-change'])
        self.assertEqual(worker['args'][worker['args'].index('--keep') + 1], '3')
        self.assertEqual(set(worker['args'][worker['args'].index('--packages') + 1].split(',')), set(deploy.PACKAGES))

    def test_rbac_is_readonly_except_one_precreated_lease(self):
        objects = deploy.resources(arguments())
        roles = [item for item in objects if item['kind'] == 'Role']
        readers = [item for item in roles if item['metadata']['name'] == 'registry-retention-reader']
        self.assertEqual({item['metadata']['namespace'] for item in readers}, set(deploy.NAMESPACES))
        for role in readers:
            for rule in role['rules']:
                self.assertEqual(set(rule['verbs']), {'get', 'list'})
                self.assertFalse({'secrets', 'pods/log', 'pods/exec', '*'} & set(rule['resources']))
        lease = next(item for item in roles if item['metadata']['name'] == 'registry-retention-lock')
        self.assertEqual(lease['rules'], [{'apiGroups': ['coordination.k8s.io'], 'resources': ['leases'],
                                        'resourceNames': ['registry-retention'], 'verbs': ['get', 'update', 'patch']}])
        for binding in [item for item in objects if item['kind'] == 'RoleBinding']:
            self.assertEqual(binding['subjects'], [{'kind': 'ServiceAccount', 'name': deploy.SERVICE_ACCOUNT, 'namespace': deploy.NAMESPACE}])
        self.assertFalse(any(item['kind'] in {'Secret', 'ClusterRole', 'ClusterRoleBinding'} for item in objects))
        namespace = next(item for item in objects if item['kind'] == 'Namespace')
        self.assertEqual(namespace['metadata']['labels']['pod-security.kubernetes.io/enforce'], 'restricted')

    def test_network_policy_allows_private_api_https_and_metadata_but_no_ingress(self):
        policy = next(item for item in deploy.resources(arguments()) if item['kind'] == 'NetworkPolicy')['spec']
        self.assertEqual(policy['ingress'], [])
        self.assertIn({'ports': [{'protocol': 'TCP', 'port': 443}]}, policy['egress'])
        ports = {p['port'] for entry in policy['egress'] for p in entry['ports']}
        self.assertEqual(ports, {443, 53, 80, 988})

    def test_runtime_has_only_pinned_base_and_stdlib_worker(self):
        source = (Path(__file__).resolve().parents[1] / 'registry-retention.Dockerfile').read_text()
        self.assertIn('FROM python:3.13-slim@sha256:57b29a7c050c4e679e4bea572e14b3965cf4b5839de2da49d55e49ffc4024f39', source)
        self.assertNotIn('RUN ', source)
        self.assertIn('USER 65532:65532', source)
        self.assertIn('COPY --chown=65532:65532 deploy/gke/tools/registry_retention.py', source)

    def test_iam_covers_manifest_transport_without_upload_or_unrelated_access(self):
        # Core reads the OCI distribution manifests endpoint to prove index
        # descendants. Metadata list/get alone cannot authorize that transport.
        self.assertIn('artifactregistry.repositories.downloadArtifacts', deploy.PERMISSIONS)
        self.assertEqual(set(deploy.PERMISSIONS), {
            'artifactregistry.repositories.get', 'artifactregistry.repositories.update',
            'artifactregistry.repositories.downloadArtifacts',
            'artifactregistry.dockerimages.get', 'artifactregistry.dockerimages.list',
            'artifactregistry.packages.get', 'artifactregistry.packages.list',
            'artifactregistry.versions.get', 'artifactregistry.versions.list', 'artifactregistry.versions.delete',
            'artifactregistry.tags.get', 'artifactregistry.tags.list', 'artifactregistry.tags.delete',
        })


class InstallTests(unittest.TestCase):
    def setUp(self):
        self.a = arguments()
        self.run_patch = patch.object(deploy, 'run', side_effect=AssertionError('unexpected subprocess'))
        self.run_patch.start()
        self.addCleanup(self.run_patch.stop)

    def cloud(self, argv, optional=False):
        if 'service-accounts' in argv:
            return {'email': deploy.GSA, 'description': deploy.DESCRIPTION}
        return {'name': deploy.ROLE_NAME, 'description': deploy.DESCRIPTION,
                'includedPermissions': list(deploy.PERMISSIONS), 'stage': 'GA'}

    def existing(self, item):
        return copy.deepcopy(item)

    def install(self, existing=None, cloud=None):
        with patch.object(deploy, 'verify_target'), patch.object(deploy, 'existing_object', side_effect=existing or self.existing), \
                patch.object(deploy, 'read', side_effect=cloud or self.cloud), patch.object(deploy, 'run', return_value=result()) as execute, \
                patch.object(deploy, 'apply') as apply, contextlib.redirect_stdout(io.StringIO()):
            deploy.install(self.a)
        return execute, apply

    def test_idempotent_reinstall_preserves_existing_lease_and_reconciles_scoped_bindings(self):
        execute, apply = self.install()
        commands = [call.args[0] for call in execute.call_args_list]
        self.assertFalse(any('create' in command or 'update' in command for command in commands))
        self.assertEqual(len(commands), 2)
        ar = next(command for command in commands if 'artifacts' in command)
        self.assertIn('--role=' + deploy.ROLE_NAME, ar)
        self.assertIn(deploy.REPOSITORY, ar)
        self.assertIn('repositories', ar)
        self.assertFalse(any('add-iam-policy-binding' in command and 'projects' in command for command in commands))
        applied = [item for call in apply.call_args_list for item in call.args[0]]
        self.assertFalse(any(item['kind'] == 'Lease' for item in applied))
        self.assertTrue(next(item for item in applied if item['kind'] == 'CronJob')['spec']['suspend'])

    def test_first_install_creates_exact_owned_role_gsa_and_lease(self):
        execute, apply = self.install(existing=lambda item: None, cloud=lambda argv, optional=False: None)
        commands = [call.args[0] for call in execute.call_args_list]
        role = next(command for command in commands if 'roles' in command and 'create' in command)
        permissions = next(arg.removeprefix('--permissions=') for arg in role if arg.startswith('--permissions='))
        self.assertEqual(set(permissions.split(',')), set(deploy.PERMISSIONS))
        self.assertTrue(all(permission.startswith('artifactregistry.') for permission in permissions.split(',')))
        self.assertFalse(any('upload' in permission for permission in permissions.split(',')))
        creates = [call for call in execute.call_args_list if call.args[0][0] == 'kubectl' and 'create' in call.args[0]]
        self.assertEqual(len(creates), 1)
        self.assertEqual(json.loads(creates[0].kwargs['data'])['kind'], 'Lease')
        self.assertEqual(apply.call_args_list[0].args[0][0]['kind'], 'Namespace')

    def test_foreign_kubernetes_or_cloud_name_aborts_before_any_mutation(self):
        for kind in ['Namespace', 'ServiceAccount', 'Role', 'Lease', 'CronJob']:
            def foreign(item):
                previous = copy.deepcopy(item)
                if item['kind'] == kind:
                    previous['metadata']['labels'] = {}
                return previous
            with self.subTest(kind=kind), patch.object(deploy, 'verify_target'), patch.object(deploy, 'existing_object', side_effect=foreign), \
                    patch.object(deploy, 'run') as execute, self.assertRaises(ValueError):
                deploy.install(self.a)
            execute.assert_not_called()
        for kind in ['service-accounts', 'roles']:
            def foreign_cloud(argv, optional=False):
                value = self.cloud(argv, optional)
                if kind in argv:
                    value['description'] = 'foreign owner'
                return value
            with self.subTest(kind=kind), patch.object(deploy, 'verify_target'), patch.object(deploy, 'existing_object', side_effect=self.existing), \
                    patch.object(deploy, 'read', side_effect=foreign_cloud), patch.object(deploy, 'run') as execute, self.assertRaises(ValueError):
                deploy.install(self.a)
            execute.assert_not_called()

    def test_optional_cloud_reads_accept_only_clear_not_found(self):
        for error, missing in [('NOT_FOUND: missing identity', True), ('ERROR: (gcloud.iam.roles.describe) NOT_FOUND: missing identity', True),
                               ('PERMISSION_DENIED: no access', False), ('NOT_FOUND: x\nPERMISSION_DENIED: y', False), ('timed out', False)]:
            with self.subTest(error=error), patch.object(deploy, 'run', return_value=result(returncode=1, stderr=error)):
                if missing:
                    self.assertIsNone(deploy.read(['gcloud', 'iam', 'roles'], optional=True))
                else:
                    with self.assertRaises(RuntimeError):
                        deploy.read(['gcloud', 'iam', 'roles'], optional=True)

    def test_target_checks_endpoint_ca_autopilot_workload_pool_and_immutable_repo(self):
        cluster = {'name': deploy.CLUSTER, 'autopilot': {'enabled': True}, 'endpoint': '203.0.113.1',
                   'masterAuth': {'clusterCaCertificate': 'trusted-ca'},
                   'workloadIdentityConfig': {'workloadPool': deploy.PROJECT + '.svc.id.goog'}}
        config = {'clusters': [{'cluster': {'server': 'https://203.0.113.1', 'certificate-authority-data': 'trusted-ca'}}]}
        repo = {'name': 'projects/ben-gcloud/locations/us-central1/repositories/nft-market',
                'format': 'DOCKER', 'dockerConfig': {'immutableTags': True}}
        for bad in [None, 'endpoint', 'ca', 'autopilot', 'workload-pool', 'repository', 'mutable']:
            values = copy.deepcopy([cluster, config, repo])
            if bad == 'endpoint':
                values[1]['clusters'][0]['cluster']['server'] = 'https://foreign.example'
            elif bad == 'ca':
                values[1]['clusters'][0]['cluster']['certificate-authority-data'] = 'foreign-ca'
            elif bad == 'autopilot':
                values[0]['autopilot']['enabled'] = False
            elif bad == 'workload-pool':
                values[0]['workloadIdentityConfig']['workloadPool'] = 'foreign.svc.id.goog'
            elif bad == 'repository':
                values[2]['name'] = 'projects/foreign/locations/us-central1/repositories/nft-market'
            elif bad == 'mutable':
                values[2]['dockerConfig']['immutableTags'] = False
            with self.subTest(bad=bad), patch.object(deploy, 'run', return_value=result(deploy.CONTEXT)), patch.object(deploy, 'read', side_effect=values):
                if bad:
                    with self.assertRaises(ValueError):
                        deploy.verify_target(self.a)
                else:
                    deploy.verify_target(self.a)

    def test_wrong_current_context_aborts_before_cloud_reads(self):
        with patch.object(deploy, 'run', return_value=result('foreign-context')), patch.object(deploy, 'read') as read, self.assertRaises(ValueError):
            deploy.verify_target(self.a)
        read.assert_not_called()

    def test_activation_is_separate_locked_and_cannot_swap_worker_digest(self):
        import registry_retention
        with patch.object(deploy, 'verify_target'), patch.object(deploy, 'existing_object', side_effect=self.existing), \
                patch.object(registry_retention, 'registry_lock') as lock, patch.object(deploy, 'apply') as apply, contextlib.redirect_stdout(io.StringIO()):
            deploy.set_schedule(self.a, True)
        lock.assert_called_once_with(deploy.CONTEXT)
        self.assertEqual(lock.return_value.__enter__.return_value.check.call_count, 2)
        self.assertFalse(apply.call_args.args[0][0]['spec']['suspend'])
        bad = deploy.cronjob(arguments(image=self.a.image.replace('a' * 64, 'b' * 64)))
        with patch.object(deploy, 'verify_target'), patch.object(deploy, 'existing_object', return_value=bad), patch.object(deploy, 'apply') as apply, self.assertRaises(ValueError):
            deploy.set_schedule(self.a, True)
        apply.assert_not_called()

    def test_suspend_only_patches_schedule(self):
        with patch.object(deploy, 'verify_target') as verify, patch.object(deploy, 'existing_object', side_effect=self.existing) as existing, patch.object(deploy, 'run', return_value=result()) as execute, contextlib.redirect_stdout(io.StringIO()):
            deploy.set_schedule(self.a, False)
        verify.assert_called_once_with(self.a, require_immutable=False)
        self.assertEqual(existing.call_count, 1)  # No Lease dependency during recovery.
        argv = execute.call_args.args[0]
        self.assertEqual(json.loads(argv[-1]), {'spec': {'suspend': True}})


class OperationLockTests(unittest.TestCase):
    def test_mutating_commands_lock_once_and_read_only_commands_do_not_lock(self):
        import operations
        commands = operations.REGISTRY_MUTATIONS | {'image-build', 'console-image-build', 'render', 'status', 'replay-status', 'infra-bootstrap'}
        for command in sorted(commands):
            with self.subTest(command=command), patch.object(operations.sys, 'argv', ['operations.py', command]), \
                    patch.object(operations, 'execute') as execute, patch.object(operations, 'registry_lock') as lock:
                operations.main()
            execute.assert_called_once()
            if command in operations.REGISTRY_MUTATIONS:
                lock.assert_called_once()
                self.assertTrue(lock.call_args.kwargs['allow_missing'])
                self.assertEqual(lock.return_value.__enter__.return_value.check.call_count, 2)
            else:
                lock.assert_not_called()

    def test_lock_failure_prevents_operator_mutation(self):
        import operations
        with patch.object(operations.sys, 'argv', ['operations.py', 'deploy-api']), patch.object(operations, 'execute') as execute, patch.object(operations, 'registry_lock') as lock:
            lock.return_value.__enter__.side_effect = RuntimeError('Lease is held')
            with self.assertRaises(RuntimeError):
                operations.main()
        execute.assert_not_called()

    def test_lease_runner_withholds_plugin_stderr_and_retains_bounded_timeout(self):
        import operations
        with patch.object(operations.sys, 'argv', ['operations.py', 'deploy-api']), patch.object(operations, 'execute'), patch.object(operations, 'registry_lock') as lock:
            operations.main()
        runner = lock.call_args.kwargs['command_runner']
        with patch.object(operations, 'run', return_value=result()) as execute:
            runner(['kubectl', 'get', 'lease'], data='lease-json')
        execute.assert_called_once_with(['kubectl', 'get', 'lease'], data='lease-json', private=True, timeout=30)

    def test_lease_health_failure_blocks_each_command_before_subprocess(self):
        import operations
        lock = MagicMock()
        lock.check_health.side_effect = RuntimeError('Lease renewal failed')
        with patch.object(operations._REGISTRY_LOCK_STATE, 'active', lock, create=True), patch.object(operations.subprocess, 'run') as execute:
            with self.assertRaises(RuntimeError):
                operations.run(['kubectl', 'apply', '-f', '-'])
        execute.assert_not_called()

    def test_lease_health_failure_during_push_terminates_inflight_process(self):
        import operations
        lock = MagicMock()
        lock.check_health.side_effect = [None, None, RuntimeError('Lease renewal failed')]
        process = SimpleNamespace(wait=MagicMock(side_effect=subprocess.TimeoutExpired(['docker'], 1)))
        with tempfile.TemporaryDirectory() as temporary, patch.object(operations._REGISTRY_LOCK_STATE, 'active', lock, create=True), \
                patch.object(operations.subprocess, 'Popen', return_value=process), patch.object(operations, 'stop_process_group') as stop, contextlib.redirect_stdout(io.StringIO()):
            with self.assertRaisesRegex(RuntimeError, 'Lease renewal failed'):
                operations.run_image_build(['docker', 'buildx', 'build', '--push'], 'public-api', Path(temporary) / 'build.log', 300, pushed=True)
        stop.assert_called_once_with(process)
        process.wait.assert_called_once()
        self.assertLessEqual(process.wait.call_args.kwargs['timeout'], 1)

    def test_other_registry_keeps_existing_operator_portability(self):
        import operations
        with patch.object(operations.sys, 'argv', ['operations.py', 'image-push', '--registry', 'us-central1-docker.pkg.dev/other/project']), \
                patch.object(operations, 'execute') as execute, patch.object(operations, 'registry_lock') as lock:
            operations.main()
        execute.assert_called_once()
        lock.assert_not_called()

    def test_execution_failure_clears_health_gate_before_lease_release(self):
        import operations
        with patch.object(operations.sys, 'argv', ['operations.py', 'deploy-api']), patch.object(operations, 'execute', side_effect=RuntimeError('apply failed')), patch.object(operations, 'registry_lock') as lock:
            with self.assertRaises(RuntimeError):
                operations.main()
        self.assertIsNone(getattr(operations._REGISTRY_LOCK_STATE, 'active', None))
        self.assertEqual(lock.return_value.__exit__.call_count, 1)


@unittest.skipUnless(shutil.which('make'), 'make is unavailable')
class MakeTests(unittest.TestCase):
    def test_dedicated_targets_forward_image_and_target_as_literal_argv(self):
        root = Path(__file__).resolve().parents[3]
        value = "registry image'; printf injected; #"
        for action in ['render', 'install', 'activate', 'suspend']:
            with self.subTest(action=action):
                response = subprocess.run(['make', '--no-print-directory', '--dry-run', 'registry-cleanup-' + action,
                                           'REGISTRY_CLEANUP_IMAGE=' + value], cwd=root, capture_output=True, text=True, check=True)
                argv = shlex.split(response.stdout)
                self.assertEqual(argv[:3], ['python3', 'deploy/gke/tools/registry_retention_deploy.py', action])
                self.assertEqual(argv[argv.index('--image') + 1], value)
                self.assertEqual(argv[argv.index('--context') + 1], deploy.CONTEXT)


if __name__ == '__main__':
    unittest.main()
