"""No Docker/provider access: exercise the finite runner's admission and evidence gates."""
import argparse
import datetime
import hashlib
import importlib.util
import json
import os
import pathlib
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location('finite', pathlib.Path(__file__).with_name('qualify-finite-replay.py'))
finite = importlib.util.module_from_spec(spec)
spec.loader.exec_module(finite)


class Admission(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        self.artifact = self.root / 'artifact'
        self.artifact.mkdir()
        self.repo = self.root / 'repo'
        (self.repo / 'backend').mkdir(parents=True)
        (self.repo / 'backend/source.go').write_text('source')
        self.freeze = {'sourceRevision': 'test', 'images': finite.IMAGES, 'files': {}, 'sourceFiles': {'backend/source.go': hashlib.sha256(b'source').hexdigest()}}
        for name in ('aggro-adder', 'fixture-peer', 'finite-replay.test'):
            (self.artifact / name).write_bytes(name.encode())
            self.freeze['files'][name] = hashlib.sha256(name.encode()).hexdigest()
        self.write_freeze()
        self.args = argparse.Namespace(native=False, permit=None, permit_sha256=None, artifacts=str(self.artifact), output=str(self.root / 'output'))
        p = mock.patch.object(finite, 'REPO', self.repo)
        p.start()
        self.addCleanup(p.stop)

    def write_freeze(self):
        (self.artifact / 'freeze.json').write_text(json.dumps(self.freeze))

    def native(self):
        self.args.native = True
        self.permit = {'scope': finite.SCOPE, 'native': True, 'expiresAt': (datetime.datetime.now(datetime.timezone.utc) + datetime.timedelta(minutes=5)).isoformat(), 'utxoResource': finite.UTXO, 'ogmiosResource': finite.OGMIOS, 'artifactManifestSHA256': hashlib.sha256((self.artifact / 'freeze.json').read_bytes()).hexdigest(), 'tariffAdmission': 'observed-free-expected-zero', 'qualificationFlagsRemainFalse': True}
        self.permit.update(finite.METERING_BASIS)
        self.args.permit = str(self.root / 'permit.json')
        self.write_permit()

    def write_permit(self):
        raw = json.dumps(self.permit).encode()
        pathlib.Path(self.args.permit).write_bytes(raw)
        self.args.permit_sha256 = hashlib.sha256(raw).hexdigest()

    def test_local_never_reads_credentials(self):
        with mock.patch.object(finite, 'credential', side_effect=AssertionError('credential access')):
            _, payload = finite.admission(self.args, self.artifact)
        self.assertEqual(payload, b'')

    def test_binary_and_source_drift(self):
        for path in (self.artifact / 'aggro-adder', self.repo / 'backend/source.go'):
            original = path.read_bytes()
            path.write_bytes(b'changed')
            with self.assertRaises(ValueError):
                finite.admission(self.args, self.artifact)
            path.write_bytes(original)

    def test_path_escape_refused(self):
        self.freeze['sourceFiles'] = {'backend/../../escape': '0' * 64}
        self.write_freeze()
        with self.assertRaises(ValueError):
            finite.admission(self.args, self.artifact)

    def test_fifo_and_symlink_refused_without_blocking(self):
        fifo = self.root / 'fifo'
        os.mkfifo(fifo)
        with self.assertRaises(ValueError):
            finite.read(fifo, 100)
        link = self.root / 'link'
        link.symlink_to(self.artifact / 'freeze.json')
        with self.assertRaises(OSError):
            finite.read(link, 100)

    def test_native_permit_required_before_credential_or_docker(self):
        self.args.native = True
        with mock.patch.object(finite, 'credential', side_effect=AssertionError('credential access')), mock.patch.object(finite.subprocess, 'run', side_effect=AssertionError('Docker access')):
            with self.assertRaises(ValueError):
                finite.run(self.args)

    def test_native_permit_exact_binding_expiry_and_admission(self):
        self.native()
        changes = {'scope': 'other', 'native': False, 'utxoResource': 'other', 'ogmiosResource': 'other', 'artifactManifestSHA256': '0' * 64, 'tariffAdmission': 'unknown', 'qualificationFlagsRemainFalse': False, 'expiresAt': '2000-01-01T00:00:00Z', 'publicSourceCommit': '0' * 40, 'deployedVersionVerified': True, 'accountBillingVerified': True, 'meteringBasis': 'unreviewed'}
        for key, bad in changes.items():
            with self.subTest(key=key):
                original = self.permit[key]
                self.permit[key] = bad
                self.write_permit()
                with mock.patch.object(finite, 'credential', side_effect=AssertionError('credential access')):
                    with self.assertRaises(ValueError):
                        finite.admission(self.args, self.artifact)
                self.assertFalse((self.artifact / 'native-permit-used.json').exists())
                self.permit[key] = original

    def test_reviewed_native_permit_projects_only_memory_payload_once(self):
        self.native()
        with mock.patch.object(finite, 'credential', return_value='synthetic-private-canary') as keys:
            _, payload = finite.admission(self.args, self.artifact)
        item = json.loads(payload)
        self.assertEqual(set(item), {'permit', 'utxoKey', 'ogmiosKey'})
        self.assertEqual(set(item['permit']), {'scope', 'native', 'expiresAt', 'utxoResource', 'ogmiosResource'})
        self.assertEqual(keys.call_count, 2)
        marker = (self.artifact / 'native-permit-used.json').read_text()
        self.assertNotIn('synthetic-private-canary', marker)
        with mock.patch.object(finite, 'credential', side_effect=AssertionError('replayed key read')):
            with self.assertRaises(FileExistsError):
                finite.admission(self.args, self.artifact)

    def test_one_use_even_when_credential_read_fails(self):
        self.native()
        with mock.patch.object(finite, 'credential', side_effect=ValueError('missing')):
            with self.assertRaises(ValueError):
                finite.admission(self.args, self.artifact)
        self.assertTrue((self.artifact / 'native-permit-used.json').exists())
        with mock.patch.object(finite, 'credential', side_effect=AssertionError('replayed credentials')):
            with self.assertRaises(FileExistsError):
                finite.admission(self.args, self.artifact)

    def test_private_credential_shape_and_endpoint(self):
        d = self.root / '.config/aggro/providers'
        d.mkdir(parents=True)
        path = d / 'key.json'
        item = {'url': 'https://approved.example', 'keyHeader': 'dmtr-api-key', 'key': 'synthetic-test-value'}
        path.write_text(json.dumps(item))
        path.chmod(0o600)
        with mock.patch.object(finite.pathlib.Path, 'home', return_value=self.root):
            self.assertEqual(finite.credential('key.json', item['url']), item['key'])
            with self.assertRaises(ValueError):
                finite.credential('key.json', 'https://foreign.example')
            path.chmod(0o644)
            with self.assertRaises(ValueError):
                finite.credential('key.json', item['url'])

    def test_cleanup_runs_after_failed_worker_and_refuses_unknown_absence(self):
        calls = []
        def cli(argv, **kwargs):
            calls.append(argv)
            if argv[1:3] == ['image', 'inspect']:
                return mock.Mock(returncode=0, stdout=(finite.IMAGES[argv[3]] + '\n').encode())
            if argv[1] == 'ps':
                return mock.Mock(returncode=1, stdout=b'')
            return mock.Mock(returncode=0, stdout=b'')
        with mock.patch.object(finite.subprocess, 'run', side_effect=cli), mock.patch.object(finite.subprocess, 'Popen', side_effect=OSError('synthetic worker failure')):
            self.assertEqual(finite.run(self.args), 1)
        pg_run = next(c for c in calls if c[1:3] == ['run', '-d'])
        self.assertEqual(pg_run[-3:], ['postgres', '-c', 'listen_addresses=127.0.0.1'])
        self.assertEqual(sum(c[1:3] == ['rm', '-f'] for c in calls), 2)
        self.assertEqual(sum(c[1] == 'ps' for c in calls), 2)
        receipt = json.loads((self.root / 'output/receipt.json').read_text())
        self.assertFalse(receipt['cleanupComplete'])
        self.assertFalse(receipt['accepted'])
        self.assertNotIn('synthetic worker failure', json.dumps(receipt))

    def test_worker_result_survives_later_rejection_without_native_output(self):
        self.args.native = True
        def cli(argv, **kwargs):
            if argv[1:3] == ['image', 'inspect']:
                return mock.Mock(returncode=0, stdout=(finite.IMAGES[argv[3]] + '\n').encode())
            return mock.Mock(returncode=0, stdout=b'')
        worker = mock.Mock(pid=123456, returncode=0)
        worker.communicate.return_value = (b'FINITE_REPLAY_OK\nprivate-canary-never-retain\n', None)
        with mock.patch.object(finite, 'admission', return_value=(self.freeze, b'synthetic-input')), mock.patch.object(finite.subprocess, 'run', side_effect=cli), mock.patch.object(finite.subprocess, 'Popen', return_value=worker), mock.patch.object(finite.os, 'killpg'), mock.patch.object(finite, 'verify_observation', side_effect=ValueError('private-canary-never-retain')):
            self.assertEqual(finite.run(self.args), 1)
        output = self.root / 'output'
        receipt = json.loads((output / 'receipt.json').read_text())
        self.assertEqual(receipt['workerExitCode'], 0)
        self.assertEqual(receipt['successMarkerCount'], 1)
        self.assertEqual(receipt['failureStage'], 'observation_verify')
        self.assertTrue(receipt['cleanupComplete'])
        self.assertFalse((output / 'fixture.log').exists())
        self.assertNotIn('private-canary', json.dumps(receipt))


class Observation(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        self.raw = b'synthetic-cbor'
        (self.root / 'original-00000.cbor').write_bytes(self.raw)
        cp = [{'slot_no': 23068800, 'header_hash': 'a' * 64}, {'slot_no': 23068801, 'header_hash': 'b' * 64}]
        self.value = {k: True for k in ('accepted', 'qualificationFlagsFalse', 'sqlBeforeAck', 'priorOriginalRecordsUnchanged')}
        self.value.update({k: False for k in ('nativeProvider', 'fullHistoryVerified', 'meteringVerified', 'populatedNativeRESTVerified', 'rpoRtoVerified', 'productionNaturalYieldVerified')})
        self.value.update(retainedOriginalRecords=0, stopCriterion='test-only-two-originals-per-turn', checkpoints=cp, stats={'turns': 2, 'utxoCalls': 4, 'ogmiosCalls': 8, 'upgrades': 4, 'blocks': 4, 'originalBytes': 4 * len(self.raw), 'acknowledged': cp, 'opens': [{'slot_no': 23068793, 'header_hash': '69c44ac1dda2ec74646e4223bc804d9126f719b1c245dadc2ad65e8de1b276d7'}, cp[0]]}, originals=[{'file': f'original-{i:05d}.cbor', 'bytes': len(self.raw), 'sha256': hashlib.sha256(self.raw).hexdigest(), 'height': 5406747 + i // 2, 'point': cp[i // 2]} for i in range(4)])
        for i in range(4): (self.root / f'original-{i:05d}.cbor').write_bytes(self.raw)

    def check(self):
        (self.root / 'observation.json').write_text(json.dumps(self.value))
        finite.verify_observation(self.root, False)

    def test_valid_shape(self):
        self.check()

    def resize_originals(self, count):
        self.value['originals'] = self.value['originals'][:count]
        self.value['stats']['blocks'] = count
        self.value['stats']['originalBytes'] = count * len(self.raw)

    def test_three_originals_support_two_progressing_turns(self):
        self.resize_originals(3)
        originals = self.value['originals']
        originals[0]['point'] = {'slot_no': 23068799, 'header_hash': 'c' * 64}
        originals[0]['height'] = 5406747
        originals[1]['point'] = self.value['checkpoints'][0]
        originals[1]['height'] = 5406748
        originals[2]['point'] = self.value['checkpoints'][1]
        originals[2]['height'] = 5406749
        self.check()

    def test_two_originals_support_two_progressing_turns(self):
        self.resize_originals(2)
        self.value['originals'][1]['point'] = self.value['checkpoints'][1]
        self.value['originals'][1]['height'] = 5406748
        self.check()

    def test_out_of_order_or_prior_turn_only_checkpoint_is_rejected(self):
        self.value['originals'][0]['point'] = self.value['checkpoints'][1]
        self.value['originals'][0]['height'] = 5406748
        for item in self.value['originals'][1:]:
            item['point'] = self.value['checkpoints'][0]
            item['height'] = 5406747
        with self.assertRaises(ValueError):
            self.check()

    def test_missing_false_or_overclaim_cannot_pass(self):
        for key in ('accepted', 'qualificationFlagsFalse', 'sqlBeforeAck', 'priorOriginalRecordsUnchanged', 'meteringVerified', 'fullHistoryVerified'):
            old = self.value[key]
            self.value[key] = not old
            with self.assertRaises(ValueError):
                self.check()
            self.value[key] = old

    def test_one_original_or_missing_checkpoint_original_cannot_pass(self):
        self.value['stats']['blocks'] = 1
        self.value['originals'] = self.value['originals'][:1]
        with self.assertRaises(ValueError):
            self.check()
        self.value['stats']['blocks'] = 4
        self.value['originals'] *= 4
        with self.assertRaises(ValueError):
            self.check()

    def test_duplicate_checkpoint_cannot_pass(self):
        self.value['checkpoints'][1] = self.value['checkpoints'][0]
        with self.assertRaises(ValueError):
            self.check()

    def test_changed_original_or_escape_cannot_pass(self):
        (self.root / 'original-00000.cbor').write_bytes(b'changed')
        with self.assertRaises(ValueError):
            self.check()
        self.value['originals'][0]['file'] = '../escape'
        with self.assertRaises(ValueError):
            self.check()


if __name__ == '__main__':
    unittest.main()
