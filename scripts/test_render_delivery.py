"""Offline qualification: no Render, registry, GitHub or application requests."""
import copy
import datetime as dt
import importlib.util
import json
import os
from pathlib import Path
import re
import tempfile
import unittest
from unittest.mock import patch

SPEC = importlib.util.spec_from_file_location('delivery', Path(__file__).with_name('render-delivery.py'))
d = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(d)
SOURCE = 'a' * 40
OLD = d.IMAGE + '@sha256:' + '1' * 64
NEW_DIGEST = 'sha256:' + '2' * 64
NEW = d.IMAGE + '@' + NEW_DIGEST
PLATFORM = 'sha256:' + '3' * 64
CANARY = 'DO_NOT_PRINT_SECRET_CANARY'


class Clock:
    def __init__(self, hour=10, minute=0):
        self.value = dt.datetime(2026, 11, 7, hour, minute, tzinfo=dt.timezone.utc)
    def __call__(self):
        return self.value
    def sleep(self, seconds):
        self.value += dt.timedelta(seconds=seconds)


class FakeRender:
    def __init__(self, clock):
        self.clock = clock
        self.calls = []
        self.services = {}
        self.env = {}
        self.deploys = {}
        self.jobs = []
        self.events = []
        self.groups = []
        self.on_post = None
        for index, (role, (sid, kind, plan, command)) in enumerate(d.ROLES.items()):
            details = {'runtime': 'image', 'region': 'ohio', 'plan': plan,
                       'envSpecificDetails': {'dockerCommand': '/app/entrypoint ' + command, 'preDeployCommand': ''},
                       'schedule': '0 3 * * *', 'numInstances': 1}
            if role in ('api', 'broker'):
                details['envSpecificDetails']['preDeployCommand'] = '/app/runtimecheck --mode identity --account 374315430813 --role-arn arn:aws:iam::374315430813:role/aggro-render-' + role + ' --service-id ' + sid + ' --workspace-id ' + d.WORKSPACE + ' --environment-id ' + d.ENVIRONMENT
            self.services[role] = {'id': sid, 'type': kind, 'name': 'aggro-render-' + role,
                                   'ownerId': d.WORKSPACE, 'environmentId': d.ENVIRONMENT,
                                   'registryCredential': {'id': d.REGISTRY}, 'autoDeployTrigger': 'off',
                                   'imagePath': OLD, 'serviceDetails': details, 'createdAt': '2026-10-31T00:00:00Z'}
            self.env[role] = {'MARKET_IS_LIVE': 'false', 'RUNTIME_PLATFORM': 'render', 'DATABASE_URL': CANARY}
            if role == 'broker':
                self.env[role].update(BROKER_MODE='standby', UTXORPC_ORIGINAL_CBOR_VERIFIED='false', UTXORPC_METERING_VERIFIED='false')
            self.deploys[role] = {'id': 'dep-' + str(index) * 20, 'status': 'live',
                                  'image': {'ref': OLD, 'sha': 'sha256:' + '4' * 64},
                                  'createdAt': '2026-11-07T00:00:00Z'}

    def __call__(self, method, path, body=None):
        self.calls.append((method, path, copy.deepcopy(body)))
        if path.startswith('/env-groups?'):
            return copy.deepcopy(self.groups)
        role = next(r for r in d.ROLES if path.startswith('/services/' + d.ROLES[r][0]))
        suffix = path[len('/services/' + d.ROLES[role][0]):]
        if method == 'PATCH':
            assert set(body) == {'image'}
            self.services[role]['imagePath'] = body['image']['imagePath']
            return copy.deepcopy(self.services[role])
        if method == 'POST':
            assert suffix == '/deploys' and body == {}
            self.deploys[role] = {'id': 'dep-' + str(len(self.calls)).zfill(20), 'status': 'live',
                                   'image': {'ref': NEW, 'sha': PLATFORM}, 'createdAt': self.clock().isoformat()}
            if self.on_post:
                self.on_post(role)
            return copy.deepcopy(self.deploys[role])
        if suffix.startswith('/env-vars'):
            return [{'envVar': {'key': k, 'value': v}} for k, v in self.env[role].items()]
        if suffix.startswith('/secret-files'):
            return [{'secretFile': {'name': 'service.key', 'content': CANARY}}]
        if suffix.startswith('/jobs'):
            return copy.deepcopy(self.jobs)
        if suffix.startswith('/events'):
            return copy.deepcopy(self.events)
        if suffix.startswith('/deploys?'):
            return [{'deploy': copy.deepcopy(self.deploys[role])}]
        if suffix.startswith('/deploys/'):
            return copy.deepcopy(self.deploys[role])
        assert not suffix
        return copy.deepcopy(self.services[role])


class DeliveryTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.clock = Clock()
        self.fake = FakeRender(self.clock)
        self.runner = d.Delivery(SOURCE, NEW_DIGEST, PLATFORM, Path(self.tmp.name) / 'receipts', self.fake, self.clock.sleep, self.clock)
        self.health = patch.object(d, 'public_health')
        self.health_mock = self.health.start()
        self.addCleanup(self.health.stop)

    def test_success_has_only_exact_image_mutations_in_order_and_no_activation_claim(self):
        self.runner.run(lambda: None)
        mutations = [(m, p, b) for m, p, b in self.fake.calls if m != 'GET']
        self.assertEqual([m for m, _, _ in mutations], ['PATCH', 'POST'] * 5)
        self.assertEqual([p for m, p, b in mutations if m == 'PATCH'], [self.runner.path(r) for r in d.ROLES])
        for method, _, body in mutations:
            self.assertEqual(body, {'image': {'imagePath': NEW, 'ownerId': d.WORKSPACE, 'registryCredentialId': d.REGISTRY}} if method == 'PATCH' else {})
        complete = json.loads((self.runner.root / 'complete.json').read_text())
        self.assertFalse(complete['privateAuthenticatedReadinessVerified'])
        self.assertFalse(complete['backupRunTriggered'])
        self.assertFalse(complete['activationVerified'])
        for file in self.runner.root.iterdir():
            self.assertNotIn(CANARY, file.read_text())
            self.assertEqual(file.stat().st_mode & 0o777, 0o600)
        self.health_mock.assert_called_once()

    def test_preflight_rejects_drift_without_mutation(self):
        changes = [
            lambda: self.fake.env['api'].update(MARKET_IS_LIVE='true'),
            lambda: self.fake.env['broker'].update(BROKER_MODE='active'),
            lambda: self.fake.env['authorizer'].update(AWS_KMS_KEY_ARN=CANARY),
            lambda: self.fake.env['authorizer'].update(CONTRACT_RELEASE_FILE='/etc/secrets/release.json'),
            lambda: self.fake.env['api'].update(AWS_SECRET_ACCESS_KEY=CANARY),
            lambda: self.fake.services['api'].update(ownerId='foreign'),
            lambda: self.fake.services['backup']['serviceDetails'].update(schedule='* * * * *'),
            lambda: self.fake.services['api']['serviceDetails']['envSpecificDetails'].update(preDeployCommand='/app/backend operator other'),
            lambda: self.fake.services['authorizer']['serviceDetails'].update(preDeployCommand='/app/runtimecheck --mode kms-synthetic'),
            lambda: self.fake.services['api']['serviceDetails'].update(numInstances=2),
            lambda: self.fake.services['api'].update(registryCredential={'id': 'foreign'}),
            lambda: self.fake.services['authorizer']['serviceDetails']['envSpecificDetails'].update(dockerCommand='other'),
            lambda: self.fake.groups.append({'serviceLinks': [{'id': d.ROLES['api'][0]}]}),
            lambda: self.fake.jobs.append({'serviceId': d.ROLES['broker'][0], 'status': 'running'}),
        ]
        for change in changes:
            with self.subTest(change=change):
                self.fake = FakeRender(self.clock)
                self.runner.api = self.fake
                change()
                with self.assertRaises(d.Refused):
                    self.runner.run(lambda: None)
                self.assertFalse(any(m != 'GET' for m, _, _ in self.fake.calls))

    def test_secret_configuration_drift_after_patch_stops_before_deploy(self):
        real = self.fake
        def changed(method, path, body=None):
            result = real(method, path, body)
            if method == 'PATCH':
                real.env['broker']['DATABASE_URL'] = 'changed-secret'
            return result
        self.runner.api = changed
        with self.assertRaisesRegex(d.Refused, 'configuration_drift'):
            self.runner.run(lambda: None)
        self.assertEqual([m for m, _, _ in real.calls if m != 'GET'], ['PATCH'])

    def test_uncertain_post_is_not_retried_and_intent_survives(self):
        def lose_response(role):
            raise d.Refused('http_request_failed')
        self.fake.on_post = lose_response
        with self.assertRaises(d.Refused):
            self.runner.run(lambda: None)
        self.assertEqual(sum(m == 'POST' for m, _, _ in self.fake.calls), 1)
        self.assertTrue((self.runner.root / 'broker-deploy-intent.json').exists())
        self.assertFalse((self.runner.root / 'complete.json').exists())

    def test_terminal_failure_wrong_platform_stale_deploy_and_later_drift(self):
        for field in ('failed', 'platform', 'stale', 'later'):
            with self.subTest(field=field), tempfile.TemporaryDirectory() as tmp:
                clock = Clock()
                fake = FakeRender(clock)
                runner = d.Delivery(SOURCE, NEW_DIGEST, PLATFORM, Path(tmp) / 'r', fake, clock.sleep, clock)
                def corrupt(role):
                    if field == 'failed': fake.deploys[role]['status'] = 'update_failed'
                    if field == 'platform': fake.deploys[role]['image']['sha'] = 'sha256:' + '9' * 64
                    if field == 'stale': fake.deploys[role]['createdAt'] = '2026-10-31T00:00:00Z'
                    if field == 'later' and role == 'backup': fake.env['broker']['DATABASE_URL'] = 'drift'
                fake.on_post = corrupt
                with self.assertRaises(d.Refused): runner.run(lambda: None)
                self.assertFalse((runner.root / 'complete.json').exists())

    def test_pending_unresolved_image_progresses_to_exact_live_digest(self):
        stages = ['created', 'build_in_progress', 'pre_deploy_in_progress', 'update_in_progress', 'live']
        def pending(role):
            self.fake.deploys[role]['status'] = 'created'
            self.fake.deploys[role]['image'].pop('sha')
        self.fake.on_post = pending
        observed = []
        def advance(seconds):
            self.clock.sleep(seconds)
            for role in d.ROLES:
                deploy = self.fake.deploys[role]
                if deploy['status'] not in d.ACTIVE_DEPLOYS:
                    continue
                observed.append((role, deploy['status']))
                stage = stages[stages.index(deploy['status']) + 1]
                deploy['status'] = stage
                if stage == 'build_in_progress': deploy['image']['sha'] = None
                elif stage == 'pre_deploy_in_progress': deploy['image']['sha'] = ''
                elif stage == 'update_in_progress': deploy['image'].pop('sha')
                else: deploy['image']['sha'] = PLATFORM
        self.runner.sleep = advance
        self.runner.run(lambda: None)
        self.assertEqual(observed, [(role, stage) for role in d.ROLES for stage in stages[:-1]])
        self.assertTrue((self.runner.root / 'complete.json').exists())

    def test_missing_digest_only_allowed_pending_and_present_digest_must_match(self):
        deploy = self.fake.deploys['broker']
        deploy['image']['ref'] = NEW
        for status in sorted(d.ACTIVE_DEPLOYS | {'live', 'build_failed', 'unknown'}):
            for sha in ('absent', None, '', 'sha256:' + '9' * 64, 'malformed', 123):
                with self.subTest(status=status, sha=sha):
                    deploy['status'] = status
                    if sha == 'absent': deploy['image'].pop('sha', None)
                    else: deploy['image']['sha'] = sha
                    if status in d.ACTIVE_DEPLOYS and sha in ('absent', None, ''):
                        self.runner.latest('broker', NEW, deploy['id'], PLATFORM)
                    else:
                        with self.assertRaises(d.Refused):
                            self.runner.latest('broker', NEW, deploy['id'], PLATFORM)
        deploy['status'] = 'created'
        deploy['image'] = {'ref': OLD}
        with self.assertRaisesRegex(d.Refused, 'deploy_identity'):
            self.runner.latest('broker', NEW, deploy['id'], PLATFORM)
        deploy['image']['ref'] = NEW
        with self.assertRaisesRegex(d.Refused, 'newer_deploy'):
            self.runner.latest('broker', NEW, 'dep-' + 'z' * 20, PLATFORM)

    def test_cron_empty_reference_uses_service_digest_and_exact_platform(self):
        self.fake.deploys['backup']['image']['ref'] = ''
        def omit_cron_ref(role):
            if role == 'backup': self.fake.deploys[role]['image']['ref'] = ''
        self.fake.on_post = omit_cron_ref
        self.runner.run(lambda: None)
        self.assertTrue((self.runner.root / 'complete.json').exists())
        self.assertEqual(list(self.runner.completed), list(d.ROLES))

    def test_cron_reference_fallback_rejects_drift_missing_digest_and_wrong_platform(self):
        deploy = self.fake.deploys['backup']
        deploy['image'] = {'ref': '', 'sha': PLATFORM}
        self.fake.services['backup']['imagePath'] = NEW
        self.runner.latest('backup', NEW, deploy['id'], PLATFORM)
        for field, value in [('imagePath', OLD), ('id', 'wrong-service')]:
            with self.subTest(field=field):
                previous = self.fake.services['backup'][field]
                self.fake.services['backup'][field] = value
                with self.assertRaisesRegex(d.Refused, 'deploy_identity'):
                    self.runner.latest('backup', NEW, deploy['id'], PLATFORM)
                self.fake.services['backup'][field] = previous
        for sha in ('', None, 'sha256:' + '9' * 64):
            deploy['image']['sha'] = sha
            with self.assertRaises(d.Refused): self.runner.latest('backup', NEW, deploy['id'], PLATFORM)
        deploy['image'] = {'ref': OLD, 'sha': PLATFORM}
        with self.assertRaisesRegex(d.Refused, 'deploy_identity'):
            self.runner.latest('backup', NEW, deploy['id'], PLATFORM)
        for role in ('api', 'broker', 'console', 'authorizer'):
            self.fake.deploys[role]['image']['ref'] = ''
            with self.assertRaisesRegex(d.Refused, 'deploy_identity'):
                self.runner.latest(role, OLD)

    def test_already_live_digest_is_read_only_and_partial_rollout_refused(self):
        for role in d.ROLES:
            self.fake.services[role]['imagePath'] = NEW
            self.fake.deploys[role]['image'] = {'ref': NEW, 'sha': PLATFORM}
        self.runner.run(lambda: None)
        self.assertTrue((self.runner.root / 'already-live.json').exists())
        self.assertFalse(any(m != 'GET' for m, _, _ in self.fake.calls))

    def test_partial_previous_digest_is_not_retried(self):
        self.fake.services['broker']['imagePath'] = NEW
        self.fake.deploys['broker']['image'] = {'ref': NEW, 'sha': PLATFORM}
        with self.assertRaisesRegex(d.Refused, 'partial_previous_rollout'):
            self.runner.run(lambda: None)
        self.assertFalse(any(m != 'GET' for m, _, _ in self.fake.calls))

    def test_superseded_revision_before_mutation(self):
        def stale(): raise d.Refused('superseded_revision')
        with self.assertRaises(d.Refused): self.runner.run(stale)
        self.assertFalse(any(m != 'GET' for m, _, _ in self.fake.calls))

    def test_backup_window_and_active_backup_refuse(self):
        self.clock.value = self.clock.value.replace(hour=1, minute=30)
        with self.assertRaisesRegex(d.Refused, 'backup_window'): self.runner.run(lambda: None)
        self.clock.value = self.clock.value.replace(hour=10)
        sid = d.ROLES['backup'][0]
        self.fake.events = [{'event': {'serviceId': sid, 'type': 'cron_job_run_started', 'details': {'cronJobRunId': sid + '-123'}}}]
        with self.assertRaisesRegex(d.Refused, 'cron_running'): self.runner.run(lambda: None)
        self.assertFalse(any(m != 'GET' for m, _, _ in self.fake.calls))

    def test_wrong_detail_id_is_refused(self):
        real = self.fake
        def wrong(method, path, body=None):
            result = real(method, path, body)
            if '/deploys/dep-' in path: result['id'] = 'dep-' + 'z' * 20
            return result
        self.runner.api = wrong
        with self.assertRaisesRegex(d.Refused, 'deploy_identity'): self.runner.run(lambda: None)

    def test_running_deploy_is_bounded(self):
        self.fake.on_post = lambda role: self.fake.deploys[role].update(status='update_in_progress')
        with self.assertRaisesRegex(d.Refused, 'deploy_timeout'): self.runner.run(lambda: None)
        self.assertEqual(sum(m == 'POST' for m, _, _ in self.fake.calls), 1)


class AdmissionTests(unittest.TestCase):
    def test_context_refuses_pr_fork_wrong_sha_and_local_invocation(self):
        event = {'workflow_run': {'head_repository': {'full_name': d.REPOSITORY}, 'head_branch': 'main',
                 'head_sha': SOURCE, 'event': 'push', 'name': 'Docker images',
                 'path': '.github/workflows/docker.yml', 'conclusion': 'success'}}
        with tempfile.TemporaryDirectory() as tmp:
            file = Path(tmp) / 'event.json'
            env = {'GITHUB_ACTIONS': 'true', 'GITHUB_REPOSITORY': d.REPOSITORY,
                   'GITHUB_EVENT_NAME': 'workflow_run', 'GITHUB_EVENT_PATH': str(file)}
            with patch.dict(os.environ, env):
                file.write_text(json.dumps(event)); d.context(SOURCE)
                for key, value in [('event', 'pull_request'), ('head_sha', 'b' * 40),
                                   ('head_branch', 'other'), ('head_repository', {'full_name': 'foreign/repo'}),
                                   ('conclusion', 'failure')]:
                    changed = copy.deepcopy(event); changed['workflow_run'][key] = value
                    file.write_text(json.dumps(changed))
                    with self.subTest(key=key), self.assertRaises(d.Refused): d.context(SOURCE)
                file.write_text(json.dumps(event))
                with patch.dict(os.environ, {'GITHUB_ACTIONS': 'false'}):
                    with self.assertRaisesRegex(d.Refused, 'github_only'): d.context(SOURCE)

    def test_transport_accepts_expected_denial_and_sanitizes_errors(self):
        import io
        import urllib.error
        opener = unittest.mock.Mock()
        denied = urllib.error.HTTPError('https://console.aggro.pro/' + CANARY, 401, CANARY, {}, io.BytesIO(b'{"error":"unauthorized"}'))
        opener.open.side_effect = denied
        with patch.object(d.urllib.request, 'build_opener', return_value=opener):
            self.assertEqual(d.request('GET', 'https://console.aggro.pro/api/v1/overview', expected=401), {'error': 'unauthorized'})
            opener.open.side_effect = urllib.error.URLError(CANARY)
            with self.assertRaises(d.Refused) as error: d.request('GET', 'https://api.render.com/v1/services', token=CANARY)
            self.assertEqual(str(error.exception), 'http_request_failed')
        with self.assertRaisesRegex(d.Refused, '^http_redirect$'):
            d.NoRedirect().redirect_request(None, None, 302, CANARY, {}, 'https://foreign/' + CANARY)

    def test_manifest_digest_platform_and_duplicates(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / 'index.json'
            value = {'manifests': [{'platform': {'os': 'linux', 'architecture': 'amd64'}, 'digest': PLATFORM}]}
            raw = json.dumps(value).encode(); path.write_bytes(raw)
            digest = 'sha256:' + d.hashlib.sha256(raw).hexdigest()
            self.assertEqual(d.manifest(path, digest), PLATFORM)
            with self.assertRaises(d.Refused): d.manifest(path, NEW_DIGEST)
            value['manifests'][0]['platform']['architecture'] = 'arm64'
            raw = json.dumps(value).encode(); path.write_bytes(raw)
            with self.assertRaisesRegex(d.Refused, 'image_platform'): d.manifest(path, 'sha256:' + d.hashlib.sha256(raw).hexdigest())
        with self.assertRaises(d.Refused): d.strict_json('{"ok":true,"ok":false}')

    def test_public_health_refuses_trading_and_console_auth_bypass(self):
        with patch.object(d, 'request', side_effect=[{'ok': True}, {'ok': True}, {'network': 'mainnet', 'tradingAvailable': True}]):
            with self.assertRaisesRegex(d.Refused, 'public_trading_gate'): d.public_health()
        with patch.object(d, 'request', side_effect=[{'ok': True}, {'ok': True}, {'network': 'mainnet', 'tradingAvailable': False}, d.Refused('http_status')]):
            with self.assertRaises(d.Refused): d.public_health()

    def test_ci_requires_exact_success_including_additional_workflows(self):
        clock = Clock()
        rows = [{'name': name, 'path': d.REQUIRED_CI[name], 'workflow_id': i, 'id': i, 'run_number': 1, 'run_attempt': 1,
                 'head_sha': SOURCE, 'head_branch': 'main', 'event': 'push', 'status': 'completed', 'conclusion': 'success'} for i, name in enumerate(sorted(d.REQUIRED_CI))]
        pulls = [{'merged_at': '2026-11-07T00:00:00Z', 'merge_commit_sha': SOURCE, 'base': {'ref': 'main', 'repo': {'full_name': d.REPOSITORY}}}]
        def api(path):
            if '/pulls?' in path: return pulls
            if '/git/ref/' in path: return {'object': {'sha': SOURCE}}
            return {'workflow_runs': rows, 'total_count': len(rows)}
        with patch.object(d, 'context'), patch.object(d, 'github', side_effect=api):
            d.ci_gate(SOURCE, clock.sleep, lambda: clock().timestamp())
            rows.append({**rows[0], 'name': 'Additional CI', 'workflow_id': 99, 'id': 99, 'conclusion': 'failure'})
            with self.assertRaisesRegex(d.Refused, 'ci_failed'): d.ci_gate(SOURCE, clock.sleep, lambda: clock().timestamp())
            rows.pop(); rows[0]['head_sha'] = 'b' * 40
            with self.assertRaisesRegex(d.Refused, 'ci_identity'): d.ci_gate(SOURCE, clock.sleep, lambda: clock().timestamp())

    def test_missing_or_pending_ci_times_out_and_direct_push_rejected(self):
        clock = Clock()
        row = {'name': 'Docker images', 'path': d.REQUIRED_CI['Docker images'], 'workflow_id': 1, 'id': 1, 'run_number': 1, 'run_attempt': 1,
               'head_sha': SOURCE, 'head_branch': 'main', 'event': 'push', 'status': 'completed', 'conclusion': 'success'}
        def api(path):
            if '/pulls?' in path: return [{'merged_at': 'now', 'merge_commit_sha': SOURCE, 'base': {'ref': 'main', 'repo': {'full_name': d.REPOSITORY}}}]
            if '/git/ref/' in path: return {'object': {'sha': SOURCE}}
            return {'workflow_runs': [row], 'total_count': 1}
        with patch.object(d, 'context'), patch.object(d, 'github', side_effect=api):
            with self.assertRaisesRegex(d.Refused, 'ci_timeout'): d.ci_gate(SOURCE, clock.sleep, lambda: clock().timestamp())
        with patch.object(d, 'context'), patch.object(d, 'github', return_value=[]):
            with self.assertRaisesRegex(d.Refused, 'merged_pull_required'): d.ci_gate(SOURCE)

    def test_fixed_workflow_filters_cover_delivery_inputs_without_docs(self):
        root = Path(__file__).resolve().parents[1]
        def paths(name):
            source = (root / '.github/workflows' / (name + '.yml')).read_text()
            block = source.split('  push:\n', 1)[1]
            block = re.split(r'\n  [a-z_]+:', block, maxsplit=1)[0]
            return set(re.findall(r'^      - (.+)$', block, re.M))
        inputs = paths('docker')
        for name in ('backend', 'deploy-tools', 'dependency-audit'):
            self.assertLessEqual(inputs, paths(name))
        self.assertNotIn('docs/**', inputs)
        workflow = (root / '.github/workflows/render-delivery.yml').read_text()
        self.assertIn('cancel-in-progress: false', workflow)
        self.assertIn('environment: render-production', workflow)
        self.assertIn('platforms: linux/amd64\n', workflow)
        self.assertIn('push-by-digest=true', workflow)
        self.assertNotIn('workflow_dispatch:', workflow)
        self.assertNotIn('pull_request_target:', workflow)


if __name__ == '__main__':
    unittest.main()
