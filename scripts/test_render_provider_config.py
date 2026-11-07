"""Offline fake Render contract checks; no credentials or account access."""
import copy
import datetime as dt
import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout
from unittest.mock import patch


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


p = load('provider_config', 'render-provider-config.py')
f = load('delivery_fixtures', 'test_render_delivery.py')
KEY = 'SYNTHETIC_PROVIDER_CREDENTIAL_DO_NOT_PRINT'
CONFIG = {name: {'url': url, 'key': KEY + name, 'keyHeader': 'dmtr-api-key'} for name, url in p.ENDPOINTS.items()}
DESIRED = p.credentials(json.dumps(CONFIG))
CONTEXT = {'GITHUB_ACTIONS': 'true',
           'GITHUB_WORKFLOW_REF': 'BenElferink/nft-market/.github/workflows/render-provider-config.yml@refs/heads/main',
           'GITHUB_REPOSITORY': p.d.REPOSITORY, 'GITHUB_EVENT_NAME': 'workflow_dispatch',
           'GITHUB_REF': 'refs/heads/main', 'GITHUB_RUN_ATTEMPT': '1',
           'GITHUB_SHA': f.SOURCE, 'GITHUB_RUN_ID': '12345'}


class FakeRender(f.FakeRender):
    def __init__(self, clock):
        super().__init__(clock)
        self.env['broker']['HISTORY_SOURCE'] = 'adder'
        self.on_put = None
        self.puts = []

    def __call__(self, method, path, body=None):
        if method != 'PUT':
            return super().__call__(method, path, body)
        if path not in {p.BASE + '/env-vars/' + k for k in p.KEYS} or set(body) != {'value'}:
            raise AssertionError('unexpected mutation')
        key = path.rsplit('/', 1)[1]
        self.puts.append(key)
        self.env['broker'][key] = body['value']
        self.services['broker']['updatedAt'] = self.clock().isoformat()
        response = {'key': key, 'value': body['value']}
        if self.on_put:
            self.on_put(key, response)
        return response


class ProviderConfigTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.clock = f.Clock()
        self.fake = FakeRender(self.clock)
        self.approved = {'schemaVersion': 1, 'executionApproved': True, 'serviceId': p.SID,
            'workspaceId': p.d.WORKSPACE, 'environmentId': p.d.ENVIRONMENT,
            'image': f.OLD, 'platform': 'sha256:' + '4' * 64, 'deployId': 'dep-' + '0' * 20,
            'expiresAt': (self.clock() + dt.timedelta(hours=1)).isoformat()}
        self.root = Path(self.tmp.name) / 'receipts'
        self.runner = p.Configure(self.approved, DESIRED.copy(), self.root, f.SOURCE,
                                  self.fake, self.clock, lambda: 0)

    def receipt(self, name):
        return json.loads((self.root / (name + '.json')).read_text())

    def test_exact_nine_writes_preserve_other_roles_fields_and_deploys(self):
        before = copy.deepcopy((self.fake.services, self.fake.env, self.fake.deploys))
        guard = []
        self.runner.run(lambda: guard.append(True))
        self.assertEqual(guard, [True])
        self.assertEqual(self.fake.puts, list(p.KEYS))
        self.assertEqual(self.fake.env['broker'], {**before[1]['broker'], **DESIRED})
        for role in p.d.ROLES:
            self.assertEqual(self.fake.deploys[role], before[2][role])
            if role != 'broker':
                self.assertEqual(self.fake.env[role], before[1][role])
        self.assertEqual({m for m, _, _ in self.fake.calls}, {'GET'})
        complete = self.receipt('complete')
        self.assertTrue(complete['noDeployRequestIssued'])
        self.assertFalse(complete['apiSaveOnlySemanticsProven'])
        self.assertFalse(complete['runtimeConfigurationActiveVerified'])
        self.assertFalse(complete['tradingEnabled'])
        for file in self.root.iterdir():
            self.assertNotIn(KEY, file.read_text())
            self.assertNotIn(f.CANARY, file.read_text())
            self.assertEqual(file.stat().st_mode & 0o777, 0o600)
        self.assertEqual(self.root.stat().st_mode & 0o777, 0o700)

    def test_saved_provider_credentials_only_need_missing_archive_flags(self):
        self.fake.env['broker'].update({k: v for k, v in DESIRED.items() if k not in p.ARCHIVE_SETTINGS})
        self.runner.run(lambda: None)
        self.assertEqual(self.fake.puts, list(p.ARCHIVE_SETTINGS))
        self.assertEqual(self.fake.env['broker']['EVIDENCE_ARCHIVE_ENABLED'], 'true')
        self.assertEqual(self.fake.env['broker']['EVIDENCE_ARCHIVE_EVICTION_ENABLED'], 'false')
        self.assertEqual(self.fake.env['broker']['BROKER_MODE'], 'standby')
        self.assertEqual(self.fake.env['broker']['MARKET_IS_LIVE'], 'false')

    def test_archive_capture_and_no_eviction_are_fixed_before_any_request(self):
        for key, bad in [('EVIDENCE_ARCHIVE_ENABLED', 'false'), ('EVIDENCE_ARCHIVE_EVICTION_ENABLED', 'true')]:
            with self.subTest(key=key), tempfile.TemporaryDirectory() as root:
                fake = FakeRender(self.clock)
                runner = p.Configure(self.approved, {**DESIRED, key: bad}, Path(root) / 'r', f.SOURCE, fake, self.clock)
                with self.assertRaises(p.d.Refused):
                    runner.run(lambda: None)
                self.assertEqual(fake.calls, [])
                self.assertEqual(fake.puts, [])

    def test_already_equal_fields_need_no_write(self):
        self.fake.env['broker'].update(DESIRED)
        self.runner.run(lambda: None)
        self.assertEqual(self.fake.puts, [])
        self.assertEqual(self.receipt('complete')['completedFields'], [])

    def test_any_nonempty_conflicting_field_refuses_before_first_write(self):
        for key in p.KEYS:
            with self.subTest(key=key):
                self.fake.env['broker'][key] = 'different'
                # Fresh journal per independently rejected attempt.
                with tempfile.TemporaryDirectory() as root:
                    runner = p.Configure(self.approved, DESIRED, Path(root) / 'r', f.SOURCE, self.fake, self.clock)
                    with self.assertRaises(p.d.Refused):
                        runner.run(lambda: None)
                self.fake.env['broker'].pop(key)
        self.assertEqual(self.fake.puts, [])

    def test_provider_keys_are_not_passed_to_aggregate_digest(self):
        self.fake.env['broker'].update(DESIRED)
        original = p.d.digest
        def digest(value):
            self.assertNotIn(KEY, json.dumps(value))
            return original(value)
        with patch.object(p.d, 'digest', side_effect=digest):
            self.runner.run(lambda: None)

    def test_exact_identity_and_inactive_flags_required(self):
        mutations = [lambda: self.fake.services['broker'].update(ownerId='other'),
            lambda: self.fake.services['broker'].update(environmentId='other'),
            lambda: self.fake.services['broker'].update(id='other'),
            lambda: self.fake.services['broker'].update(name='other'),
            lambda: self.fake.services['broker'].update(imagePath=f.NEW),
            lambda: self.fake.env['broker'].update(BROKER_MODE='active'),
            lambda: self.fake.env['broker'].update(MARKET_IS_LIVE='true'),
            lambda: self.fake.env['broker'].update(UTXORPC_ORIGINAL_CBOR_VERIFIED='true'),
            lambda: self.fake.env['broker'].update(UTXORPC_METERING_VERIFIED='true')]
        for index, mutate in enumerate(mutations):
            with self.subTest(index=index), tempfile.TemporaryDirectory() as tmp:
                self.fake = FakeRender(self.clock)
                mutate()
                runner = p.Configure(self.approved, DESIRED, Path(tmp) / 'r', f.SOURCE, self.fake, self.clock)
                with self.assertRaises(p.d.Refused):
                    runner.run(lambda: None)
                self.assertEqual(self.fake.puts, [])

    def test_pending_or_wrong_deploy_rejected_before_write(self):
        for field, value in [('status', 'update_in_progress'), ('id', 'dep-' + '9' * 20)]:
            with self.subTest(field=field), tempfile.TemporaryDirectory() as tmp:
                fake = FakeRender(self.clock)
                fake.deploys['broker'][field] = value
                runner = p.Configure(self.approved, DESIRED, Path(tmp) / 'r', f.SOURCE, fake, self.clock)
                with self.assertRaises(p.d.Refused):
                    runner.run(lambda: None)
                self.assertEqual(fake.puts, [])

    def test_groups_active_jobs_and_event_identity_refuse(self):
        for kind in ('group', 'job', 'event'):
            with self.subTest(kind=kind), tempfile.TemporaryDirectory() as tmp:
                fake = FakeRender(self.clock)
                if kind == 'group':
                    fake.groups = [{'envGroup': {'serviceLinks': [{'id': p.SID}]}}]
                if kind == 'job':
                    fake.jobs = [{'job': {'serviceId': p.SID, 'status': 'running'}}]
                if kind == 'event':
                    fake.events = [{'event': {'id': 'evt-1', 'serviceId': 'other'}}]
                runner = p.Configure(self.approved, DESIRED, Path(tmp) / 'r', f.SOURCE, fake, self.clock)
                with self.assertRaises(p.d.Refused):
                    runner.run(lambda: None)
                self.assertEqual(fake.puts, [])

    def test_lost_write_response_retains_intent_without_retry_or_rollback(self):
        def lost(key, response):
            raise TimeoutError(KEY)
        self.fake.on_put = lost
        with self.assertRaisesRegex(p.d.Refused, '^provider_configuration_refused$'):
            self.runner.run(lambda: None)
        self.assertEqual(self.fake.puts, [p.KEYS[0]])
        self.assertTrue(self.receipt('failure')['mayHaveApplied'])
        self.assertEqual(self.receipt('failure')['uncertainField'], p.KEYS[0])
        self.assertFalse((self.root / 'complete.json').exists())

    def test_partial_success_retained_on_later_failure(self):
        def fail(key, response):
            if key == p.KEYS[2]:
                raise TimeoutError(KEY)
        self.fake.on_put = fail
        with self.assertRaises(p.d.Refused):
            self.runner.run(lambda: None)
        self.assertEqual(self.fake.puts, list(p.KEYS[:3]))
        self.assertEqual(self.receipt('failure')['completedFields'], list(p.KEYS[:2]))
        self.assertEqual(self.receipt('failure')['uncertainField'], p.KEYS[2])

    def test_post_write_unrelated_config_deploy_or_event_stops_immediately(self):
        for kind in ('env', 'service', 'deploy', 'event', 'wrong_response', 'wrong_readback'):
            with self.subTest(kind=kind), tempfile.TemporaryDirectory() as tmp:
                fake = FakeRender(self.clock)
                def drift(key, response):
                    if kind == 'env': fake.env['broker']['OTHER'] = 'changed'
                    if kind == 'service': fake.services['broker']['serviceDetails']['plan'] = 'pro'
                    if kind == 'deploy': fake.deploys['broker']['status'] = 'update_in_progress'
                    if kind == 'event': fake.events = [{'event': {'id': 'evt-new', 'serviceId': p.SID}}]
                    if kind == 'wrong_response': response['value'] = 'wrong'
                    if kind == 'wrong_readback': fake.env['broker'][key] = 'wrong'
                fake.on_put = drift
                runner = p.Configure(self.approved, DESIRED, Path(tmp) / 'r', f.SOURCE, fake, self.clock)
                with self.assertRaises(p.d.Refused):
                    runner.run(lambda: None)
                self.assertEqual(fake.puts, [p.KEYS[0]])
                self.assertFalse((runner.root / 'complete.json').exists())

    def test_prewrite_drift_and_main_change_refuse(self):
        def changed_main():
            raise p.d.Refused('main_changed')
        with self.assertRaises(p.d.Refused):
            self.runner.run(changed_main)
        self.assertEqual(self.fake.puts, [])

    def test_config_drift_between_initial_snapshot_and_first_write_refuses(self):
        def concurrent_change():
            self.fake.env['broker']['OTHER'] = 'changed'
        with self.assertRaises(p.d.Refused):
            self.runner.run(concurrent_change)
        self.assertEqual(self.fake.puts, [])
        self.assertEqual(self.receipt('failure')['phase'], 'pre_write')

    def test_cli_transport_sends_only_exact_render_paths_and_never_logs_values(self):
        approved = {**self.approved, 'expiresAt': (p.d.utcnow() + dt.timedelta(hours=1)).isoformat()}
        path = Path(self.tmp.name) / 'admission.json'
        path.write_text(json.dumps(approved))
        calls = []
        def request(method, url, token, body, exact_status):
            self.assertEqual(token, 'SYNTHETIC_RENDER_TOKEN')
            self.assertTrue(exact_status)
            self.assertTrue(url.startswith('https://api.render.com/v1/'))
            calls.append((method, url))
            return self.fake(method, url.removeprefix('https://api.render.com/v1'), body)
        output = io.StringIO()
        env = {**CONTEXT, 'DEMETER_BROKER_PROVIDER_CONFIG': json.dumps(CONFIG),
               'RENDER_API_KEY': 'SYNTHETIC_RENDER_TOKEN'}
        with patch.dict(os.environ, env, clear=True), patch.object(p, 'ADMISSION', path), \
             patch.object(p.d, 'current_main') as main, patch.object(p.d, 'request', side_effect=request), \
             patch.object(p.sys, 'argv', ['provider-config', '--receipts', str(Path(self.tmp.name) / 'cli')]), \
             redirect_stdout(output), redirect_stderr(output):
            self.assertEqual(p.main(), 0)
            self.assertNotIn('DEMETER_BROKER_PROVIDER_CONFIG', os.environ)
            self.assertNotIn('RENDER_API_KEY', os.environ)
        self.assertEqual(main.call_count, 2)
        self.assertNotIn(KEY, output.getvalue())
        self.assertNotIn('SYNTHETIC_RENDER_TOKEN', output.getvalue())
        self.assertEqual([url for method, url in calls if method != 'GET'],
                         ['https://api.render.com/v1' + p.BASE + '/env-vars/' + key for key in p.KEYS])

    def test_deadline_refuses_before_network(self):
        self.runner.monotonic = lambda: 481
        with self.assertRaises(p.d.Refused):
            self.runner.run(lambda: None)
        self.assertEqual(self.fake.calls, [])
        self.assertEqual(self.fake.puts, [])

    def test_journal_is_exclusive(self):
        with self.assertRaises(FileExistsError):
            p.Configure(self.approved, DESIRED, self.root, f.SOURCE, self.fake)

    def test_strict_credentials_wrong_types_unknown_fields_duplicates_and_urls(self):
        bad = ['{}', '[]', '{"utxorpc":{},"utxorpc":{}}']
        for change in ('extra', 'missing', 'endpoint', 'header', 'blank', 'newline', 'unicode', 'number'):
            value = copy.deepcopy(CONFIG)
            item = value['utxorpc']
            if change == 'extra': item['other'] = True
            if change == 'missing': item.pop('key')
            if change == 'endpoint': item['url'] += '/unexpected'
            if change == 'header': item['keyHeader'] = 'authorization'
            if change == 'blank': item['key'] = ''
            if change == 'newline': item['key'] = KEY + '\n'
            if change == 'unicode': item['key'] = 'é'
            if change == 'number': item['key'] = 1
            bad.append(json.dumps(value))
        for raw in bad:
            with self.subTest(raw=raw), self.assertRaises((p.d.Refused, ValueError)):
                p.credentials(raw)
        self.assertEqual(set(p.credentials(json.dumps(CONFIG))), set(p.KEYS))

    def test_dormant_admission_and_context_before_secret_read(self):
        checked = json.loads(p.ADMISSION.read_text())
        self.assertIs(checked['executionApproved'], False)
        with patch.dict(os.environ, CONTEXT, clear=True), patch.object(p.d, 'current_main') as main, patch.object(p, 'credentials') as parse, patch.object(p.sys, 'argv', ['render-provider-config.py']), redirect_stderr(io.StringIO()):
            self.assertEqual(p.main(), 1)
        main.assert_not_called()
        parse.assert_not_called()
        for field, value in [('GITHUB_REPOSITORY', 'other/repo'), ('GITHUB_REF', 'refs/heads/feature'),
            ('GITHUB_EVENT_NAME', 'pull_request'), ('GITHUB_RUN_ATTEMPT', '2'), ('GITHUB_SHA', 'bad')]:
            with self.subTest(field=field), self.assertRaises(p.d.Refused):
                p.trusted_dispatch({**CONTEXT, field: value})

    def test_exact_actions_workflow_identity_required(self):
        self.assertEqual(p.trusted_dispatch(CONTEXT), f.SOURCE)
        bad = [('GITHUB_ACTIONS', None), ('GITHUB_ACTIONS', 'false'),
               ('GITHUB_ACTIONS', 'True'), ('GITHUB_WORKFLOW_REF', None),
               ('GITHUB_WORKFLOW_REF', 'BenElferink/nft-market/.github/workflows/render-provider-config.yml@refs/heads/feature'),
               ('GITHUB_WORKFLOW_REF', 'BenElferink/nft-market/.github/workflows/other.yml@refs/heads/main'),
               ('GITHUB_WORKFLOW_REF', 'other/nft-market/.github/workflows/render-provider-config.yml@refs/heads/main')]
        for field, value in bad:
            with self.subTest(field=field, value=value), self.assertRaises(p.d.Refused):
                p.trusted_dispatch({**CONTEXT, field: value})

    def test_admission_strict_expiry_and_identity(self):
        for field, value in [('schemaVersion', True), ('executionApproved', 1), ('serviceId', 'other'),
            ('image', f.NEW + ':latest'), ('platform', 'bad'), ('deployId', None),
            ('expiresAt', self.clock().isoformat()),
            ('expiresAt', (self.clock() + dt.timedelta(days=2)).isoformat())]:
            with self.subTest(field=field), self.assertRaises(p.d.Refused):
                p.admission({**self.approved, field: value}, self.clock())

    def test_workflow_is_main_only_same_concurrency_and_credential_step_only(self):
        text = (Path(__file__).resolve().parents[1] / '.github/workflows/render-provider-config.yml').read_text()
        self.assertIn('group: render-production-delivery', text)
        self.assertIn("github.ref == 'refs/heads/main'", text)
        self.assertIn('environment: render-production', text)
        self.assertIn('github.run_attempt == 1', text)
        self.assertEqual(text.count('secrets.DEMETER_BROKER_PROVIDER_CONFIG'), 1)
        self.assertIn('persist-credentials: false', text)


if __name__ == '__main__':
    unittest.main()
