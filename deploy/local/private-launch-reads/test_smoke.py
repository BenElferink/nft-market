"""Local protocol/source fixtures only. No daemon, registry, credential or cloud access."""
import contextlib
from copy import deepcopy
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, unquote


def load(name):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(name + '.py'))
    module = importlib.util.module_from_spec(spec); spec.loader.exec_module(module)
    return module


smoke, capabilities = load('smoke'), load('capabilities')
IMAGE = 'sha256:' + 'a' * 64
CID = 'b' * 64


class FakeDocker:
    def __init__(self, mode=None, on_build=None):
        self.mode = mode; self.on_build = on_build; self.calls = []; self.body = None
        self.labels = None; self.name = None; self.deleted = False

    def request(self, method, path, body=None, timeout=10, raw=False):
        self.calls.append((method, path, timeout))
        if path == '/version':
            return 200, {'ApiVersion': '1.56', 'MinAPIVersion': '1.45' if self.mode == 'unsupported-api' else '1.40',
                         'Os': 'linux', 'Arch': 'arm64'}
        if path.startswith('/v1.44/images/'):
            reference = unquote(path.removeprefix('/v1.44/images/').removesuffix('/json'))
            if reference == smoke.CACHE_REFERENCE:
                if self.mode == 'missing-base': return 404, {'message': 'fixture cache miss'}
                return 200, {'Id': 'sha256:' + 'c' * 64, 'Os': 'linux', 'Architecture': 'arm64',
                             'RepoDigests': ['python@' + smoke.BASE.split('@')[1]]}
            return 200, {'Id': IMAGE, 'Os': 'linux', 'Architecture': 'arm64',
                         'Config': {'Labels': self.labels, 'User': '65532:65532', 'Entrypoint': smoke.ENTRYPOINT, 'Cmd': ['--help']}}
        if path.startswith('/v1.44/build?'):
            query = parse_qs(path.split('?', 1)[1]); self.labels = json.loads(query['labels'][0])
            assert query['version'] == ['1'] and query['pull'] == ['0'] and query['networkmode'] == ['none']
            with tarfile.open(fileobj=io.BytesIO(body)) as archive:
                assert set(archive.getnames()) == {'Dockerfile', 'run-private-launch-reads.py', 'capabilities.py'}
                assert b'FROM sha256:' + b'c' * 64 in archive.extractfile('Dockerfile').read()
            if self.on_build: self.on_build()
            if self.mode == 'build-error': return 200, b'{"error":"fixture unsupported builder"}\n'
            if self.mode == 'uncertain-build': raise TimeoutError('fixture build may still finish')
            return 200, b'{"stream":"fixture built"}\n'
        if path.startswith('/v1.44/containers/create?'):
            self.name = path.split('name=', 1)[1]; self.body = body
            if self.mode == 'uncertain-create': raise TimeoutError('fixture only')
            return 201, {'Id': CID}
        if path.endswith('/json'):
            if self.deleted: return 404, {'message': 'fixture absent'}
            labels = {**self.labels, 'unrelated': 'fixture'} if self.mode == 'wrong-owner' else self.labels
            return 200, {'Id': CID, 'Name': '/' + self.name, 'Image': IMAGE,
                         'Config': {**self.body, 'Labels': labels}, 'HostConfig': deepcopy(smoke.RESOURCES)}
        if path.endswith('/start'): return 204, b''
        if '/wait?' in path:
            if self.mode == 'interrupted': raise KeyboardInterrupt()
            return 200, {'StatusCode': 0}
        if '/logs?' in path:
            raw = json.dumps({'passed': True, 'driverSha256': smoke.DRIVER_SHA256, 'qualificationPassed': False}).encode()
            return 200, b'\1\0\0\0' + len(raw).to_bytes(4, 'big') + raw
        if method == 'DELETE':
            assert path == '/v1.44/containers/' + CID + '?force=1&v=0'
            self.deleted = True; return 204, b''
        raise AssertionError('Unexpected fixture Docker operation')


class PackagingTests(unittest.TestCase):
    def run_fixture(self, temporary, api, root=smoke.ROOT):
        return smoke.smoke(Path(temporary) / 'evidence', Path('/fixture/docker.sock'), root, lambda _: api)

    def test_default_help_does_not_touch_docker_or_output(self):
        with patch.object(smoke, 'Docker', side_effect=AssertionError('daemon forbidden')), contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(smoke.main([]), 0)

    def test_allowlisted_context_pins_exact_driver_and_cached_local_from(self):
        files = smoke.sources()
        self.assertEqual(hashlib.sha256(files['run-private-launch-reads.py']).hexdigest(), smoke.DRIVER_SHA256)
        raw, _ = smoke.context_archive(files, 'sha256:' + 'd' * 64)
        with tarfile.open(fileobj=io.BytesIO(raw)) as archive:
            self.assertEqual(archive.getnames(), ['Dockerfile', 'capabilities.py', 'run-private-launch-reads.py'])
            self.assertNotIn(smoke.BASE.encode(), archive.extractfile('Dockerfile').read())
            self.assertTrue(all(member.mode == 0o444 and member.uid == 0 for member in archive.getmembers()))

    def test_complete_fixture_retains_local_identity_and_cleans_exact_container(self):
        with tempfile.TemporaryDirectory() as temporary:
            api = FakeDocker(); report = self.run_fixture(temporary, api)
            self.assertTrue(report['passed']); self.assertTrue(report['cleanup']['absenceVerified'])
            self.assertEqual(report['localImageId'], IMAGE); self.assertTrue(report['localImageRetained'])
            self.assertFalse(report['qualificationPassed']); self.assertIsNone(report['publishedManifest'])
            self.assertTrue(api.deleted)
            self.assertEqual(os.stat(Path(temporary) / 'evidence/attempt.json').st_mode & 0o777, 0o600)

    def test_cache_miss_or_builder_error_never_falls_back_or_creates_container(self):
        for mode in ('missing-base', 'build-error', 'uncertain-build'):
            with tempfile.TemporaryDirectory() as temporary:
                api = FakeDocker(mode); report = self.run_fixture(temporary, api)
                self.assertFalse(report['passed']); self.assertIsNone(api.body)
                self.assertTrue((Path(temporary) / 'evidence/result.json').is_file())
                self.assertFalse(any('pull' in path and '/build?' not in path for _, path, _ in api.calls))
                self.assertEqual(report['localImageRetained'], False if mode == 'missing-base' else None)

    def test_uncertain_creation_and_interruption_reconcile_instead_of_retrying(self):
        for mode in ('uncertain-create', 'interrupted'):
            with tempfile.TemporaryDirectory() as temporary:
                api = FakeDocker(mode); report = self.run_fixture(temporary, api)
                self.assertFalse(report['passed']); self.assertTrue(api.deleted)
                self.assertTrue(report['cleanup']['absenceVerified'])
                self.assertEqual(sum('/containers/create?' in path for _, path, _ in api.calls), 1)

    def test_changed_identity_is_never_deleted(self):
        with tempfile.TemporaryDirectory() as temporary:
            api = FakeDocker('wrong-owner'); report = self.run_fixture(temporary, api)
            self.assertFalse(report['passed']); self.assertFalse(api.deleted)
            self.assertEqual(report['cleanup']['failureCategory'], 'owned-container-identity-mismatch')

    def test_unsupported_api_stops_before_cache_or_build(self):
        with tempfile.TemporaryDirectory() as temporary:
            api = FakeDocker('unsupported-api'); report = self.run_fixture(temporary, api)
            self.assertFalse(report['passed']); self.assertIsNone(api.body)
            self.assertEqual(report['failureCategory'], 'docker-api-v1.44-unavailable')
            self.assertEqual([(method, path) for method, path, _ in api.calls], [('GET', '/version')])
        for value in ({}, {'MinAPIVersion': '1.4.invalid', 'ApiVersion': '1.56'}, []):
            with self.assertRaises(smoke.Refused): smoke.checked_engine(value)

    def test_existing_output_is_never_reused(self):
        with tempfile.TemporaryDirectory() as temporary:
            out = Path(temporary) / 'evidence'; out.mkdir(); (out / 'keep').write_text('fixture')
            api = FakeDocker()
            with self.assertRaises(smoke.Refused): self.run_fixture(temporary, api)
            self.assertEqual((out / 'keep').read_text(), 'fixture'); self.assertEqual(api.calls, [])

    def test_source_symlink_is_refused_without_reading_target(self):
        with tempfile.TemporaryDirectory() as temporary:
            target = Path(temporary) / 'target'; target.write_text('fixture')
            link = Path(temporary) / 'link'; link.symlink_to(target)
            with self.assertRaises(smoke.Refused): smoke.source_file(link)

    def test_log_frames_and_limits_are_checked(self):
        for raw in (b'bad', b'\1\0\0\0' + (65537).to_bytes(4, 'big'), b'\3\0\0\0\0\0\0\0'):
            with self.assertRaises(smoke.Refused): smoke.decode_logs(raw)

    def test_docker_client_uses_only_unix_socket_no_dns(self):
        connection = smoke.UnixHTTP('/fixture/docker.sock', 1)
        with patch.object(smoke.socket, 'socket') as socket_factory:
            connection.connect()
        socket_factory.assert_called_once_with(smoke.socket.AF_UNIX, smoke.socket.SOCK_STREAM)
        socket_factory.return_value.connect.assert_called_once_with('/fixture/docker.sock')

    def test_response_deadline_is_total_not_reset_by_stream_chunks(self):
        api = object.__new__(smoke.Docker); api.endpoint = '/fixture/docker.sock'
        with patch.object(smoke, 'UnixHTTP') as connection, patch.object(smoke.time, 'monotonic', side_effect=[0, 0, 2]):
            response = connection.return_value.getresponse.return_value
            response.read1.return_value = b'fixture chunk'
            with self.assertRaisesRegex(smoke.Refused, 'docker-response-deadline'):
                api.request('GET', '/fixture', timeout=1, raw=True)
            self.assertEqual(response.read1.call_count, 1)
            connection.return_value.close.assert_called_once()


class CapabilityTests(unittest.TestCase):
    def test_reviewed_driver_is_imported_without_executing_cli(self):
        driver = capabilities.checked_driver(smoke.ROOT / 'scripts/run-private-launch-reads.py')
        self.assertTrue(callable(driver.reject_tls_keylogging))

    def test_keylogging_is_refused_before_tls_factory(self):
        with patch.dict(os.environ, {'SSLKEYLOGFILE': ''}), patch.object(capabilities.ssl, 'create_default_context', side_effect=AssertionError('TLS forbidden')) as factory:
            with self.assertRaises(ValueError): capabilities.inspect_runtime(smoke.ROOT / 'scripts/run-private-launch-reads.py')
        factory.assert_not_called()

    def test_capability_failure_never_prints_raw_exception(self):
        output = io.StringIO()
        with patch.object(capabilities, 'inspect_runtime', side_effect=OSError('SENSITIVE-fixture')), contextlib.redirect_stdout(output):
            self.assertEqual(capabilities.main(), 1)
        self.assertNotIn('SENSITIVE', output.getvalue()); self.assertFalse(json.loads(output.getvalue())['passed'])


if __name__ == '__main__':
    unittest.main()
