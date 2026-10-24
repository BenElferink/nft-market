"""Audit receipt safety regressions; no Dingo, cloud or vulnerability DB calls."""
import contextlib
import io
import json
import os
from pathlib import Path
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import audit


def sample():
    build = {'GoVersion': 'go1.26.10', 'Settings': [
        {'Key': k, 'Value': v} for k, v in (
            ('GOOS', 'darwin'), ('GOARCH', 'arm64'), ('CGO_ENABLED', '0'),
            ('-tags', 'dingo_extra_plugins'))]}
    extracted = [{'name': 'govulncheck-extract', 'version': '0.1.0'}, {
        'goVersion': 'go1.26.10', 'goos': 'darwin', 'goarch': 'arm64',
        'path': audit.MODULE + '/cmd/dingo',
        'modules': [{'Path': 'golang.org/x/crypto', 'Version': 'v0.58.0'}]}]
    tagged = {audit.MODULE + '/cmd/dingo': [], 'github.com/getsops/sops/v3': [],
              'github.com/ProtonMail/go-crypto/openpgp': []}
    core = {audit.MODULE + '/cmd/dingo': []}
    scan = [{'config': {'scan_mode': 'binary'}}, {'finding': {'osv': 'GO-2026-5932'}}]
    return build, extracted, tagged, core, scan, 0, 3


class EvidenceTests(unittest.TestCase):
    def test_json_exit_zero_keeps_warning_and_unknown_binary_reachability(self):
        result = audit.summarize(*sample())
        self.assertFalse(result['binaryAuditClean'])
        self.assertFalse(result['productionReady'])
        self.assertFalse(result['advisorySuppressed'])
        self.assertIsNone(result['binaryAffectedPackagePresence'])
        self.assertIsNone(result['binaryCallReachability'])
        self.assertEqual(result['verdict'], 'needs_review')
        self.assertEqual(result['binaryScan']['jsonExitCode'], 0)
        self.assertEqual(result['binaryScan']['findingIDs'], ['GO-2026-5932'])

    def test_offline_inventory_is_explicitly_unscanned(self):
        result = audit.summarize(*sample()[:4])
        self.assertFalse(result['binaryScan']['performed'])
        self.assertIsNone(result['binaryScan']['jsonExitCode'])
        self.assertFalse(result['binaryAuditClean'])

    def test_new_symbol_inventory_requires_new_review(self):
        values = list(sample())
        values[1][1]['pkgSymbols'] = [{'Pkg': audit.DEPRECATED, 'Name': 'ReadMessage'}]
        with self.assertRaisesRegex(ValueError, 'repeat reachability triage'):
            audit.summarize(*values)

    def test_deprecated_source_imports_require_review(self):
        for index, name in ((2, audit.DEPRECATED), (3, audit.DEPRECATED + '/armor')):
            values = list(sample())
            values[index][name] = []
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, 'source import needs review'):
                audit.summarize(*values)

    def test_changed_release_or_extraction_is_rejected(self):
        for changed in ('go', 'target', 'protocol', 'extract-go', 'source-tags'):
            values = list(sample())
            if changed == 'go':
                values[0]['GoVersion'] = 'go1.27.3'
            elif changed == 'target':
                values[0]['Settings'][0]['Value'] = 'linux'
            elif changed == 'protocol':
                values[1][0]['version'] = 'future'
            elif changed == 'extract-go':
                values[1][1]['goVersion'] = 'go1.27.3'
            else:
                values[3]['github.com/getsops/sops/v3'] = []
            with self.subTest(changed=changed), self.assertRaises(ValueError):
                audit.summarize(*values)

    def test_changed_scan_advisories_or_exit_status_require_review(self):
        for changed in ('json-failed', 'text-clean', 'new-advisory', 'missing-advisory', 'wrong-mode'):
            values = list(sample())
            if changed == 'json-failed':
                values[5] = 1
            elif changed == 'text-clean':
                values[6] = 0
            elif changed == 'new-advisory':
                values[4].append({'finding': {'osv': 'GO-UNREVIEWED'}})
            elif changed == 'missing-advisory':
                values[4] = values[4][:1]
            else:
                values[4][0]['config']['scan_mode'] = 'source'
            with self.subTest(changed=changed), self.assertRaises(ValueError):
                audit.summarize(*values)

    def test_concatenated_json_rejects_ambiguous_or_nonfinite_values(self):
        self.assertEqual(audit.json_values('{"a":1}\n{"b":2}'), [{'a': 1}, {'b': 2}])
        for raw in ('{"a":1,"a":2}', '{"a":NaN}', '{"a":Infinity}', '{} garbage'):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                audit.json_values(raw)

    def test_import_inventory_requires_entrypoint_and_unique_packages(self):
        root = audit.MODULE + '/cmd/dingo'
        self.assertEqual(audit.imports(root + '\ta b\n'), {root: ['a', 'b']})
        for raw in ('x\ta\n', root + '\t\n' + root + '\t\n', root):
            with self.subTest(raw=raw), self.assertRaises(ValueError):
                audit.imports(raw)

    def test_environment_omits_ambient_flags_and_credentials(self):
        with patch.dict(os.environ, {'DINGO_AWS_KMS_KEY_ARNS': 'test-only',
                                     'AWS_SECRET_ACCESS_KEY': 'test-only', 'GOFLAGS': '-tags=other'}):
            env = audit.isolated_env(Path('/tmp/private'), Path('/tmp/modules'), Path('/tmp/cache'))
        self.assertFalse(any(key in env for key in ('DINGO_AWS_KMS_KEY_ARNS', 'AWS_SECRET_ACCESS_KEY', 'GOFLAGS')))
        self.assertEqual(env['GOPROXY'], 'off')
        self.assertEqual(env['GOTOOLCHAIN'], 'local')
        self.assertEqual(env['GOVULNDB'], 'https://vuln.go.dev')

    def test_recorded_disposition_cli_exits_three_and_never_overwrites_receipt(self):
        result = audit.summarize(*sample())
        with tempfile.TemporaryDirectory() as tmp:
            receipt = Path(tmp) / 'receipt.json'
            argv = [arg for key in ('binary', 'archive', 'source', 'source-archive', 'go',
                                   'govulncheck', 'modules', 'cache') for arg in ('--' + key, tmp)]
            argv += ['--receipt', str(receipt)]
            with patch.object(audit, 'collect', return_value=result), contextlib.redirect_stdout(io.StringIO()):
                self.assertEqual(audit.main(argv), 3)
                before = receipt.read_bytes()
                with self.assertRaisesRegex(ValueError, 'must be new'):
                    audit.main(argv)
                self.assertEqual(receipt.read_bytes(), before)
            stored = json.loads(before)
            self.assertIsNone(stored['binaryCallReachability'])
            self.assertFalse(stored['binaryAuditClean'])


class SourceIdentityTests(unittest.TestCase):
    def fixture(self, root):
        source = root / 'source'
        source.mkdir()
        archive = root / 'source.tar.gz'
        files = {'main.go': b'package main\n', 'empty.txt': b''}
        with tarfile.open(archive, 'w:gz') as tar:
            for name, value in files.items():
                info = tarfile.TarInfo('pinned-root/' + name)
                info.size = len(value)
                tar.addfile(info, io.BytesIO(value))
                (source / name).write_bytes(value)
        pin = {'sourceArchiveRoot': 'pinned-root', 'sourceArchiveSHA256': audit.digest(archive)}
        return archive, source, pin

    def test_exact_tree_including_empty_files_matches(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertEqual(audit.source_matches(*self.fixture(Path(tmp))), 2)

    def test_pinned_in_tree_symlink_is_allowed_but_escape_is_rejected(self):
        for target, allowed in (('main.go', True), ('../outside', False)):
            with self.subTest(target=target), tempfile.TemporaryDirectory() as tmp:
                archive, source, pin = self.fixture(Path(tmp))
                (Path(tmp) / 'outside').write_bytes(b'not pinned')
                (source / 'testdata').symlink_to(target)
                with tarfile.open(archive, 'w:gz') as tar:
                    for name in ('main.go', 'empty.txt'):
                        tar.add(source / name, arcname='pinned-root/' + name)
                    info = tarfile.TarInfo('pinned-root/testdata')
                    info.type, info.linkname = tarfile.SYMTYPE, target
                    tar.addfile(info)
                pin['sourceArchiveSHA256'] = audit.digest(archive)
                if allowed:
                    self.assertEqual(audit.source_matches(archive, source, pin), 2)
                else:
                    with self.assertRaisesRegex(ValueError, 'symlink escapes'):
                        audit.source_matches(archive, source, pin)

    def test_changed_source_or_extra_build_input_rejected(self):
        for change in ('mutated', 'extra-go', 'symlink'):
            with self.subTest(change=change), tempfile.TemporaryDirectory() as tmp:
                archive, source, pin = self.fixture(Path(tmp))
                if change == 'mutated':
                    (source / 'main.go').write_bytes(b'changed')
                elif change == 'extra-go':
                    (source / 'extra.go').write_bytes(b'package main\n')
                else:
                    (source / 'extra').symlink_to(source / 'main.go')
                with self.assertRaises(ValueError):
                    audit.source_matches(archive, source, pin)

    def test_changed_archive_rejected_before_tree_comparison(self):
        with tempfile.TemporaryDirectory() as tmp:
            archive, source, pin = self.fixture(Path(tmp))
            pin['sourceArchiveSHA256'] = '0' * 64
            with self.assertRaisesRegex(ValueError, 'archive does not match'):
                audit.source_matches(archive, source, pin)


@unittest.skipUnless(os.name == 'posix', 'bounded subprocess groups require Unix')
class ProcessBoundsTests(unittest.TestCase):
    def test_timeout_terminates_owned_static_tool(self):
        with tempfile.TemporaryDirectory() as tmp:
            with self.assertRaisesRegex(TimeoutError, 'timed out'):
                audit.run([sys.executable, '-c', 'import time; time.sleep(30)'], Path(tmp),
                          'timeout', {}, timeout=0.1)

    def test_excess_output_terminates_owned_static_tool(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(audit, 'MAX_OUTPUT', 128):
            with self.assertRaisesRegex(ValueError, 'exceeds bound'):
                audit.run([sys.executable, '-c', 'import os,time; os.write(1,b"x"*4096); time.sleep(30)'],
                          Path(tmp), 'overflow', {}, timeout=1)


if __name__ == '__main__':
    unittest.main()
