"""Local verifier safety checks; these tests do not require Docker."""

import tempfile
import unittest
from pathlib import Path

from verify_docker_cache import build_command, compile_count, safe_snapshot, step_times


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
            log.write_text("#7 [build 3/5] RUN go mod download\n#7 CACHED\n"
                           "#9 [build 5/5] RUN go build\n#9 DONE 3.0s\n"
                           "#10 exporting to oci image format\n#10 DONE 1.0s\n")
            self.assertEqual(step_times(log), {"download": 0.0, "compile": 3.0, "export": 1.0})

    def test_build_arg_invalidates_layers_without_eviction(self):
        argv_cold = build_command("builder", "linux/amd64", Path("Dockerfile"), Path("cold.oci"), Path("context"), "amd64-cold")
        argv_warm = build_command("builder", "linux/amd64", Path("Dockerfile"), Path("warm.oci"), Path("context"), "amd64-warm")
        self.assertNotIn("--no-cache", argv_cold)
        self.assertNotIn("--no-cache", argv_warm)
        self.assertEqual(argv_cold[argv_cold.index("--build-arg") + 1], "CACHE_VERIFY_RUN=amd64-cold")
        self.assertEqual(argv_warm[argv_warm.index("--build-arg") + 1], "CACHE_VERIFY_RUN=amd64-warm")


if __name__ == "__main__":
    unittest.main()
