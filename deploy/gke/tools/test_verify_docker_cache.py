"""Local verifier safety checks; these tests do not require Docker."""

import tempfile
import unittest
from pathlib import Path

from verify_docker_cache import compile_count, safe_snapshot, step_times


class DockerCacheVerifierTests(unittest.TestCase):
    def test_snapshot_excludes_private_files_and_copies_dockerignore(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory) / "repo"
            backend = root / "backend"
            backend.mkdir(parents=True)
            (backend / "Dockerfile").write_text("FROM scratch\n")
            for name in (".env.local", "server.pem", "service.key"):
                (backend / name).write_text("private")
            (backend / "node_modules").mkdir()
            (backend / "node_modules" / "junk").write_text("private")
            (root / ".dockerignore").write_text("**/.env*\n")
            target = Path(directory) / "context"
            safe_snapshot(root, target)
            self.assertEqual((target / "backend/Dockerfile").read_text(), "FROM scratch\n")
            self.assertEqual((target / ".dockerignore").read_text(), "**/.env*\n")
            self.assertEqual(sorted(path.name for path in (target / "backend").iterdir()), ["Dockerfile"])

    def test_snapshot_rejects_symlink_before_copy(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory) / "repo"
            backend = root / "backend"
            backend.mkdir(parents=True)
            secret = Path(directory) / "outside-secret"
            secret.write_text("private")
            (backend / "linked-secret").symlink_to(secret)
            target = Path(directory) / "context"
            with self.assertRaisesRegex(RuntimeError, "symlinks"):
                safe_snapshot(root, target)
            self.assertFalse(target.exists())

    def test_phase_timing_and_compile_count(self):
        with tempfile.TemporaryDirectory() as directory:
            log = Path(directory) / "build.log"
            log.write_text("#7 [build 3/5] RUN go mod download\n#7 DONE 2.1s\n"
                           "#9 [build 5/5] RUN go build\n"
                           "#9 1.0 /usr/local/go/pkg/tool/linux_amd64/compile -o x\n"
                           "#9 DONE 4.2s\n#10 exporting to oci image format\n#10 DONE 1.0s\n")
            self.assertEqual(step_times(log), {"download": 2.1, "compile": 4.2, "export": 1.0})
            self.assertEqual(compile_count(log), 1)


if __name__ == "__main__":
    unittest.main()
