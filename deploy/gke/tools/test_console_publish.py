"""Console image snapshot regressions; Docker and registry calls are mocked."""
import contextlib
import hashlib
import io
import json
import shutil
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import operations
from test_resources import arguments


PATCH_NAME = 'evolution-fixture.patch'
PATCH_A = b'--- a/source.ts\n+++ b/source.ts\n@@ -1 +1 @@\n-old\n+reviewed\n'
PATCH_B = PATCH_A.replace(b'+reviewed', b'+changed')


class ConsolePublishTests(unittest.TestCase):
    def setUp(self):
        for name in ['run', 'Popen']:
            guard = patch.object(operations.subprocess, name,
                                 side_effect=AssertionError('unexpected real subprocess'))
            guard.start()
            self.addCleanup(guard.stop)
        self.a = arguments(
            console_host='console.aggro.pro',
            console_namespaces=operations.resources.CONSOLE_DEFAULT_NAMESPACES,
            console_ogmios_cidrs='8.8.8.8/32', build_timeout_seconds=1800,
        )
        preflight = patch.object(operations, 'run_docker_preflight_command')
        self.preflight = preflight.start()
        self.addCleanup(preflight.stop)
        self.temporary = tempfile.TemporaryDirectory(prefix='nft245-console-fixture-')
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name) / 'source'
        inputs = {
            'backend/Dockerfile': b'FROM scratch\nCOPY patches/ patches/\n',
            'backend/main.go': b'package main\n',
            'backend/migrations/001_init.sql': b'SELECT 1;\n',
            'apps/console/package.json': b'{"name":"@aggro/console"}\n',
            'apps/console/src/main.ts': b'export const consoleVersion = 1;\n',
            'package.json': b'{"private":true}\n',
            'pnpm-lock.yaml': b'lockfileVersion: 9.0\n',
            'pnpm-workspace.yaml': b'packages: ["apps/*"]\n',
            'tsconfig.base.json': b'{}\n',
            '.dockerignore': b'.git\n**/node_modules\n**/.env*\n**/*.pem\n**/*.key\n',
            'patches/' + PATCH_NAME: PATCH_A,
        }
        for name, content in inputs.items():
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(content)
        root = patch.object(operations, 'ROOT', self.root)
        root.start()
        self.addCleanup(root.stop)

    @property
    def source_patch(self):
        return self.root / 'patches' / PATCH_NAME

    @property
    def record_path(self):
        return self.root / 'deploy/releases/console-v0.1.0.json'

    def publish(self, build, push=True):
        def execute(argv, **kwargs):
            if 'describe' in argv:
                return SimpleNamespace(returncode=1, stdout='', stderr='NOT_FOUND: image')
            return SimpleNamespace(returncode=0, stdout='', stderr='')

        with patch.object(operations, 'run', side_effect=execute) as commands, \
                patch.object(operations, 'run_image_build', side_effect=build) as builds, \
                patch.object(operations, 'value', return_value={
                    'image_summary': {'digest': 'sha256:' + 'b' * 64},
                }) as readback, contextlib.redirect_stdout(io.StringIO()):
            self.commands, self.builds, self.readback = commands, builds, readback
            operations.console_publish(self.a, push)
        return commands, builds, readback

    def test_patch_bytes_are_part_of_console_source_identity(self):
        before = operations.console_source_checksums()
        name = 'patches/' + PATCH_NAME
        self.assertEqual(before.get(name), hashlib.sha256(PATCH_A).hexdigest())
        self.source_patch.write_bytes(PATCH_B)
        after = operations.console_source_checksums()
        self.assertEqual(after.get(name), hashlib.sha256(PATCH_B).hexdigest())
        self.assertNotEqual(before, after)

    def test_console_publisher_uses_private_patch_snapshot_and_records_its_identity(self):
        # Existing exclusion rules must also apply inside the newly copied tree.
        for relative in ['.env.private', 'node_modules/unused.js', 'dist/output.js', '.git/config']:
            path = self.root / 'patches' / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text('excluded fixture content')
        before = operations.console_source_checksums()
        contexts = []

        def build(argv, service, log, timeout, **kwargs):
            context = Path(argv[-1])
            contexts.append(context)
            self.assertNotEqual(context, self.root)
            self.assertEqual(context.stat().st_mode & 0o777, 0o700)
            self.assertEqual((context / 'patches' / PATCH_NAME).read_bytes(), PATCH_A)
            for relative in ['.env.private', 'node_modules', 'dist', '.git']:
                self.assertFalse((context / 'patches' / relative).exists())
            self.assertEqual(operations.console_source_checksums(context), before)
            self.assertEqual(argv[argv.index('--target') + 1], 'admin-console')
            self.assertEqual(argv[argv.index('--file') + 1], str(context / 'backend/Dockerfile'))
            self.assertEqual(argv[argv.index('--platform') + 1], 'linux/amd64,linux/arm64')
            self.assertIn('--push', argv)
            self.assertTrue(kwargs['pushed'])
            self.assertEqual(service, 'admin-console')
            self.assertEqual(timeout, 1800)
            log.write_text('mock build completed\n')

        commands, builds, readback = self.publish(build)
        builds.assert_called_once()
        readback.assert_called_once()
        self.assertEqual([call.args[0][:2] for call in self.preflight.call_args_list],
                         [['docker', 'info'], ['docker', 'buildx']])
        self.assertEqual(len(commands.call_args_list), 2)
        self.assertFalse(contexts[0].exists())
        record = json.loads(self.record_path.read_text())
        self.assertEqual(record['sourceSHA256'], operations.digest(json.dumps(before, sort_keys=True)))
        self.assertEqual(record['images'], {
            'admin-console': self.a.registry + '/admin-console@sha256:' + 'b' * 64,
        })
        self.assertEqual(record['migrations'], {'001_init.sql': before['backend/migrations/001_init.sql']})

    def test_patch_mutation_during_build_keeps_snapshot_and_blocks_release_record(self):
        captured = []

        def build(argv, service, log, timeout, **kwargs):
            context_patch = Path(argv[-1]) / 'patches' / PATCH_NAME
            self.source_patch.write_bytes(PATCH_B)
            captured.append(context_patch.read_bytes() if context_patch.exists() else None)
            log.write_text('mock build completed before source mutation check\n')

        with self.assertRaisesRegex(ValueError, 'Console sources changed during build'):
            self.publish(build)
        self.readback.assert_not_called()
        self.builds.assert_called_once()
        self.assertEqual(captured, [PATCH_A])
        self.assertFalse(self.record_path.exists())

    def test_patch_mutation_preparing_snapshot_blocks_build_and_record(self):
        original_copytree = shutil.copytree

        def changing_copytree(source, destination, *args, **kwargs):
            if Path(source) == self.root / 'patches':
                self.source_patch.write_bytes(PATCH_B)
            return original_copytree(source, destination, *args, **kwargs)

        with patch.object(operations.shutil, 'copytree', side_effect=changing_copytree), \
                self.assertRaisesRegex(ValueError, 'Console sources changed preparing image context'):
            self.publish(lambda *args, **kwargs: None)
        self.builds.assert_not_called()
        self.readback.assert_not_called()
        self.assertFalse(self.record_path.exists())

    def test_patch_symlinks_are_rejected_before_build(self):
        outside = Path(self.temporary.name) / 'outside.patch'
        outside.write_bytes(b'not a build input')
        for kind in ['file', 'directory']:
            with self.subTest(kind=kind):
                if kind == 'file':
                    self.source_patch.unlink()
                    self.source_patch.symlink_to(outside)
                else:
                    shutil.rmtree(self.root / 'patches')
                    (self.root / 'patches').symlink_to(outside.parent, target_is_directory=True)
                with self.assertRaisesRegex(ValueError, 'Console build input cannot.*symlink'):
                    self.publish(lambda *args, **kwargs: None, push=False)
                self.builds.assert_not_called()
                self.assertFalse(self.record_path.exists())

    def test_missing_mandatory_patch_tree_fails_before_build(self):
        shutil.rmtree(self.root / 'patches')
        with self.assertRaisesRegex(ValueError, 'Console build input missing: patches'):
            self.publish(lambda *args, **kwargs: None, push=False)
        self.builds.assert_not_called()
        self.assertFalse(self.record_path.exists())


if __name__ == '__main__':
    unittest.main()
