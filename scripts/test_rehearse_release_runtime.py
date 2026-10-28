"""Boundary regressions; these tests never invoke Docker or open a SQL/provider socket."""
import copy
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest
import signal
from unittest.mock import patch

SCRIPT = Path(__file__).with_name('rehearse-release-runtime.py')
spec = importlib.util.spec_from_file_location('release_runtime', SCRIPT)
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class RuntimeBoundaries(unittest.TestCase):
    def artifact(self, kind='NFT314FinalLocalReleaseArtifacts'):
        return {'kind': kind, 'sourceRevision': 'a' * 40,
                'images': {name: {'localImageId': 'sha256:' + 'b' * 64,
                                  'localConfigDigest': 'sha256:' + 'c' * 64,
                                  'platform': 'linux/amd64', 'entrypoint': ['/backend'],
                                  'cmd': [command], 'user': '65532:65532',
                                  'publishedManifest': None} for name, command in m.SERVICES.items()}}

    def test_frozen_local_scope_rejects_wrong_payload_and_remote_publication(self):
        value = self.artifact()
        m.validate_artifacts(value)
        for key, replacement in [('localImageId', 'tag:latest'), ('localConfigDigest', 'sha256:x'),
                                 ('platform', 'linux/arm64'), ('entrypoint', ['/bin/sh']),
                                 ('cmd', ['worker']), ('user', '0'), ('publishedManifest', 'registry/image@sha256:x')]:
            wrong = copy.deepcopy(value)
            wrong['images']['public-api'][key] = replacement
            with self.subTest(key=key), self.assertRaises(m.Refused):
                m.validate_artifacts(wrong)
        del value['images']['continuous-worker']
        with self.assertRaises(m.Refused):
            m.validate_artifacts(value)

    def image(self, kind='NFT314FinalLocalReleaseArtifacts'):
        prefix = m.ARTIFACT_PROVENANCE[kind]
        return {'Id': 'sha256:' + 'b' * 64, 'Os': 'linux', 'Architecture': 'amd64',
                'Descriptor': {'annotations': {'config.digest': 'sha256:' + 'c' * 64}},
                'Config': {'User': '65532:65532', 'Entrypoint': ['/backend'], 'Cmd': ['api'],
                           'Labels': {prefix + 'source-revision': 'a' * 40,
                                      prefix + 'target': 'public-api'}}}

    def test_actual_engine_config_source_and_entrypoint_are_separate_identities(self):
        expected = self.artifact()['images']['public-api']
        m.image_identity(self.image(), expected, 'public-api', 'a' * 40, self.artifact()['kind'])
        for change in ['engine', 'config', 'revision', 'entrypoint', 'volume']:
            wrong = self.image()
            if change == 'engine':
                wrong['Id'] = expected['localConfigDigest']
            elif change == 'config':
                wrong['Descriptor']['annotations']['config.digest'] = expected['localImageId']
            elif change == 'revision':
                wrong['Config']['Labels']['org.aggro.nft314.source-revision'] = 'd' * 40
            elif change == 'entrypoint':
                wrong['Config']['Entrypoint'] = ['sh']
            else:
                wrong['Config']['Volumes'] = {'/unexpected': {}}
            with self.subTest(change=change), self.assertRaises(m.Refused):
                m.image_identity(wrong, expected, 'public-api', 'a' * 40, self.artifact()['kind'])

    def test_supported_artifact_kinds_require_their_exact_engine_provenance(self):
        for kind, prefix in m.ARTIFACT_PROVENANCE.items():
            value = self.artifact(kind)
            expected = value['images']['public-api']
            m.validate_artifacts(value)
            m.image_identity(self.image(kind), expected, 'public-api', 'a' * 40, kind)
            for other in m.ARTIFACT_PROVENANCE:
                if other == kind:
                    continue
                with self.subTest(kind=kind, wrongLabels=other), self.assertRaises(m.Refused):
                    m.image_identity(self.image(other), expected, 'public-api', 'a' * 40, kind)
                mixed = self.image(kind)
                mixed['Config']['Labels'].update(self.image(other)['Config']['Labels'])
                with self.subTest(kind=kind, mixed=True), self.assertRaises(m.Refused):
                    m.image_identity(mixed, expected, 'public-api', 'a' * 40, kind)
            for change in ('engine', 'config', 'revision', 'target', 'entrypoint'):
                wrong = self.image(kind)
                if change == 'engine':
                    wrong['Id'] = 'sha256:' + 'd' * 64
                elif change == 'config':
                    wrong['Descriptor']['annotations']['config.digest'] = 'sha256:' + 'd' * 64
                elif change in ('revision', 'target'):
                    wrong['Config']['Labels'][prefix + ('source-revision' if change == 'revision' else 'target')] = 'wrong'
                else:
                    wrong['Config']['Entrypoint'] = ['sh']
                with self.subTest(kind=kind, change=change), self.assertRaises(m.Refused):
                    m.image_identity(wrong, expected, 'public-api', 'a' * 40, kind)

    def test_unknown_or_malformed_artifact_kinds_have_no_label_fallback(self):
        for kind in (None, '', 'NFT999FinalLocalReleaseArtifacts', 'org.aggro.nft338.', [], {}):
            with self.subTest(kind=kind), self.assertRaises(m.Refused):
                m.validate_artifacts(self.artifact(kind))
            with self.subTest(kind=kind, image=True), self.assertRaises(m.Refused):
                m.image_identity(self.image(), self.artifact()['images']['public-api'], 'public-api', 'a' * 40, kind)

    def container(self):
        return {'Id': 'b' * 64, 'Name': '/owned', 'Image': 'sha256:' + 'c' * 64,
                'Config': {'User': '65532:65532', 'Labels': {m.KIND: m.ISSUE, m.RUN: 'run', m.ROLE: 'api'}},
                'HostConfig': {'NetworkMode': 'container:' + 'd' * 64, 'Privileged': False,
                               'ReadonlyRootfs': True, 'RestartPolicy': {'Name': 'no'},
                               'Memory': 512 * 1024 * 1024, 'MemorySwap': 512 * 1024 * 1024,
                               'NanoCpus': 1000000000, 'PidsLimit': 128,
                               'LogConfig': {'Type': 'local', 'Config': {'max-size': '1m', 'max-file': '1', 'compress': 'false'}},
                               'CapDrop': ['ALL'], 'SecurityOpt': ['no-new-privileges:true']},
                'NetworkSettings': {'Ports': {'8080/tcp': None}}}

    def test_every_mutation_requires_exact_journaled_id_image_name_and_labels(self):
        intent = {'id': 'b' * 64, 'name': 'owned', 'image': 'sha256:' + 'c' * 64, 'role': 'api'}
        self.assertEqual(m.owned(self.container(), intent, 'run'), 'b' * 64)
        for key in ['Id', 'Name', 'Image', 'label']:
            wrong = self.container()
            if key == 'label':
                wrong['Config']['Labels'][m.RUN] = 'other'
            else:
                wrong[key] = 'other'
            with self.subTest(key=key), self.assertRaises(m.Refused):
                m.owned(wrong, intent, 'run')

    def test_exposed_port_metadata_is_not_a_published_port(self):
        obj = self.container()
        m.isolation(obj, 'container:' + 'd' * 64, True)
        obj['NetworkSettings']['Ports']['8080/tcp'] = [{'HostIp': '127.0.0.1', 'HostPort': '12345'}]
        with self.assertRaises(m.Refused):
            m.isolation(obj, 'container:' + 'd' * 64, True)

    def test_failed_owned_start_preserves_bounded_control_diagnostics_without_app_output(self):
        intent = {'id': 'b' * 64, 'name': 'owned', 'image': 'sha256:' + 'c' * 64, 'role': 'api',
                  'networkMode': 'container:' + 'd' * 64, 'readonlyRootfs': True, 'fixture': False}
        for available in [True, False]:
            with self.subTest(stateAvailable=available), tempfile.TemporaryDirectory() as directory:
                runner = m.Rehearsal.__new__(m.Rehearsal)
                runner.out = Path(directory);runner.run_id = 'run'
                before = self.container();after = copy.deepcopy(before)
                after['Config']['Env'] = ['CONSOLE_PASSWORD_HASH=private-synthetic-hash']
                after['State'] = {'Status': 'created', 'Running': False, 'ExitCode': 128,
                                  'Error': 'fixed daemon start error', 'Health': {'Log': ['private-app-output']}}
                result = subprocess.CompletedProcess([], 1, b'private-app-output', b'fixed daemon error\n' + b'x' * 9000)
                with patch.object(runner, 'inspect', side_effect=[before, after if available else None]), \
                        patch.object(runner, 'docker', return_value=result) as docker:
                    with self.assertRaisesRegex(m.Refused, 'container start failed'):
                        runner.start(intent)
                docker.assert_called_once_with(['start', 'b' * 64], 'start-api', check=False)
                diagnostic = json.loads((runner.out / 'start-failure-api.json').read_text())
                self.assertEqual(diagnostic['stateKnown'], available)
                self.assertTrue(diagnostic['stderrTruncated'])
                self.assertEqual(len(diagnostic['stderrUtf8']), 8192)
                self.assertNotIn('private-', json.dumps(diagnostic))
                if available:
                    self.assertEqual(diagnostic['state']['Error'], 'fixed daemon start error')

    def test_host_network_ports_privileges_and_restart_policy_are_refused(self):
        for key, value in [('NetworkMode', 'host'), ('Privileged', True), ('ReadonlyRootfs', False),
                           ('PortBindings', {'80/tcp': [{'HostIp': '0.0.0.0'}]}), ('PublishAllPorts', True),
                           ('Devices', [{'PathOnHost': '/dev/x'}]), ('VolumesFrom', ['foreign']),
                           ('PidMode', 'host'), ('IpcMode', 'host'), ('RestartPolicy', {'Name': 'always'})]:
            obj = self.container()
            obj['HostConfig'][key] = value
            with self.subTest(key=key), self.assertRaises(m.Refused):
                m.isolation(obj, 'container:' + 'd' * 64, True)

    def test_actual_single_file_log_bound_requires_explicit_disabled_compression(self):
        for wrong in [{}, {'Type': 'json-file', 'Config': {}},
                      {'Type': 'local', 'Config': {'max-size': '1m', 'max-file': '1'}},
                      {'Type': 'local', 'Config': {'max-size': '1m', 'max-file': '1', 'compress': 'true'}},
                      {'Type': 'local', 'Config': {'max-size': '10m', 'max-file': '1', 'compress': 'false'}}]:
            obj = self.container();obj['HostConfig']['LogConfig'] = wrong
            with self.subTest(log=wrong), self.assertRaises(m.Refused):
                m.isolation(obj, 'container:' + 'd' * 64, True)

    def test_actual_mount_capability_and_budget_drift_is_refused(self):
        for key, value in [('Binds', ['/:/host:rw']), ('CapAdd', ['SYS_ADMIN']),
                           ('SecurityOpt', ['seccomp=unconfined']), ('CapDrop', []),
                           ('Memory', 0), ('MemorySwap', -1), ('NanoCpus', 0), ('PidsLimit', 0),
                           ('Mounts', [{'Type': 'bind', 'Source': '/', 'Target': '/host'}])]:
            obj = self.container();obj['HostConfig'][key] = value
            with self.subTest(key=key), self.assertRaises(m.Refused):
                m.isolation(obj, 'container:' + 'd' * 64, True)
        obj = self.container();obj['Mounts'] = [{'Type': 'volume', 'Destination': '/var/lib/postgresql/data'}]
        with self.assertRaises(m.Refused):
            m.isolation(obj, 'container:' + 'd' * 64, True)

    def test_pg_tmpfs_and_exact_readonly_helper_mount_are_allowed(self):
        obj = self.container();host = obj['HostConfig']
        host.update(NetworkMode='none', ReadonlyRootfs=False, CapDrop=[], SecurityOpt=[],
                    Tmpfs={'/var/lib/postgresql/data': 'rw,size=384m', '/var/run/postgresql': 'rw,size=8m'})
        obj['Mounts'] = [{'Type': 'tmpfs', 'Destination': '/var/lib/postgresql/data'}]
        m.isolation(obj, 'none', False, postgres=True)
        obj = self.container();host = obj['HostConfig'];path = Path('/private/tmp/owned/release-rehearsal')
        host['Tmpfs'] = {'/var/lib/postgresql/data': 'rw,size=1m'}
        host['Mounts'] = [{'Type': 'bind', 'Source': str(path), 'Target': '/fixture', 'ReadOnly': True}]
        obj['Mounts'] = [{'Type': 'bind', 'Source': str(path), 'Destination': '/fixture', 'RW': False, 'Propagation': 'rprivate'}]
        m.isolation(obj, 'container:' + 'd' * 64, True, fixture_path=path)
        for change in ['wrong-source', 'writable', 'missing', 'anonymous-volume']:
            wrong = copy.deepcopy(obj)
            if change == 'wrong-source':wrong['Mounts'][0]['Source'] = '/foreign'
            elif change == 'writable':wrong['Mounts'][0]['RW'] = True
            elif change == 'missing':wrong['Mounts'] = []
            else:wrong['Mounts'].append({'Type': 'volume', 'Destination': '/var/lib/postgresql/data'})
            with self.subTest(change=change), self.assertRaises(m.Refused):
                m.isolation(wrong, 'container:' + 'd' * 64, True, fixture_path=path)

    def test_json_requires_private_regular_exact_bounded_input(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'input.json'
            path.write_text('{"x":1}')
            path.chmod(0o600)
            self.assertEqual(m.private_json(path)[0], {'x': 1})
            path.chmod(0o644)
            with self.assertRaises(m.Refused):
                m.private_json(path)
            link = Path(directory) / 'link.json'
            link.symlink_to(path)
            with self.assertRaises(m.Refused):
                m.private_json(link)

    def test_duplicate_and_nonfinite_json_never_reaches_evidence(self):
        for raw in ['{"x":1,"x":2}', '{"x":NaN}', '{"x":Infinity}']:
            with self.subTest(raw=raw), self.assertRaises(m.Refused):
                m.parse(raw)

    def test_fixture_success_must_bind_phase_assertions_and_unqualified_local_scope(self):
        receipt = {'schemaVersion': 1, 'kind': 'LocalActualImageRuntimeCheck', 'phase': 'initial',
                   'passed': True, 'localOnly': True, 'runtimeMode': 'legacy-loopback',
                   'nativeQualified': False, 'physicalClosureQualified': False, 'billingKnown': False,
                   'cutoverAuthorized': False, 'checks': [{'name': 'exact-state', 'passed': True}], 'code': 'none'}
        m.validate_check(receipt, 'initial')
        for key, value in [('schemaVersion', True), ('kind', 'other'), ('phase', 'final'), ('localOnly', False),
                           ('nativeQualified', True), ('billingKnown', None), ('cutoverAuthorized', True),
                           ('checks', []), ('checks', [{'name': 'exact-state', 'passed': False}]), ('code', 'not-ready')]:
            wrong = copy.deepcopy(receipt);wrong[key] = value
            with self.subTest(key=key, value=value), self.assertRaises(m.Refused):
                m.validate_check(wrong, 'initial')
        receipt['passed'] = False;receipt['code'] = 'not-ready';receipt['checks'][0]['passed'] = False
        m.validate_check(receipt, 'initial')

    def test_environment_does_not_inherit_credentials_proxies_or_app_routing(self):
        with patch.dict(os.environ, {'HOME': '/local', 'PATH': '/bin', 'DATABASE_URL': 'private',
                                    'GOOGLE_APPLICATION_CREDENTIALS': '/private', 'HTTPS_PROXY': 'private',
                                    'PGSERVICE': 'private', 'OGMIOS_API_KEY': 'private'}, clear=True):
            self.assertEqual(m.base_env(), {'HOME': '/local', 'PATH': '/bin'})

    def test_bounded_process_success_and_stderr_are_collected(self):
        r = m.run_bounded([sys.executable, '-c', 'import sys;print("ok");print("err",file=sys.stderr)'], m.base_env(), 3)
        self.assertEqual((r.returncode, r.stdout, r.stderr), (0, b'ok\n', b'err\n'))

    def test_wall_clock_bounds_a_dripping_process(self):
        before = time.monotonic()
        with self.assertRaisesRegex(m.Refused, 'deadline'):
            m.run_bounded([sys.executable, '-u', '-c', 'import time\nwhile True: print("x");time.sleep(.02)'], m.base_env(), .15)
        self.assertLess(time.monotonic() - before, 3)

    def test_output_overflow_kills_the_owned_process(self):
        with self.assertRaisesRegex(m.Refused, 'output exceeded'):
            m.run_bounded([sys.executable, '-c', 'print("x"*2000000)'], m.base_env(), 3)

    def test_selector_constructor_and_registration_failures_reap_the_child(self):
        original_popen = subprocess.Popen
        for failure in ['constructor', 'register']:
            children = []
            def capture(*args, **kwargs):
                child = original_popen(*args, **kwargs);children.append(child);return child
            class BrokenSelector:
                def register(self, *_args):
                    raise m.Refused('capture setup interrupted')
                def close(self):
                    pass
            selector = (lambda: (_ for _ in ()).throw(m.Refused('capture setup interrupted'))) if failure == 'constructor' else BrokenSelector
            try:
                with patch.object(m.subprocess, 'Popen', side_effect=capture), patch.object(m.selectors, 'DefaultSelector', side_effect=selector):
                    with self.assertRaises(m.Refused):
                        m.run_bounded([sys.executable, '-c', 'import time;time.sleep(30)'], m.base_env(), 2)
                self.assertEqual(len(children), 1)
                with self.subTest(failure=failure):
                    self.assertIsNotNone(children[0].poll(), 'owned child survived capture setup failure')
            finally:
                for child in children:
                    if child.poll() is None:
                        os.killpg(child.pid, signal.SIGKILL);child.wait(timeout=3)
                    for pipe in (child.stdout, child.stderr):
                        if pipe and not pipe.closed:pipe.close()

    def test_cli_parse_errors_do_not_echo_private_arguments(self):
        r = subprocess.run([sys.executable, str(SCRIPT), '--private-secret=never-print-this'],
                           capture_output=True, timeout=3, check=False)
        self.assertEqual(r.returncode, 2)
        self.assertNotIn(b'never-print-this', r.stderr + r.stdout)
        self.assertEqual(r.stderr, b'Invalid local release rehearsal arguments.\n')

    def test_exclusive_receipts_refuse_overwrite_and_are_private(self):
        with tempfile.TemporaryDirectory() as directory:
            p = Path(directory) / 'receipt.json'
            ref = m.write(p, {'phase': 'prepared'})
            self.assertEqual(p.stat().st_mode & 0o777, 0o600)
            self.assertEqual(json.loads(p.read_text()), {'phase': 'prepared'})
            self.assertEqual(ref['bytes'], len(p.read_bytes()))
            with self.assertRaises(FileExistsError):
                m.write(p, {'phase': 'changed'})


if __name__ == '__main__':
    unittest.main()
