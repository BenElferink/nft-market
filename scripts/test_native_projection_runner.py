"""Runner lifecycle regressions only; this fake Docker is not integration proof."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


RUNNER = Path(__file__).with_name("test-native-projection.sh")
FAKE_DOCKER = r'''#!/usr/bin/env python3
import json, os, pathlib, sys
args = sys.argv[1:]
root = pathlib.Path(os.environ["FAKE_DOCKER_STATE"])
statefile = root / "state.json"
state = json.loads(statefile.read_text()) if statefile.exists() else {"names": [], "queries": []}
code = 0
if args[0] == "run":
    name = args[args.index("--name") + 1]
    if "-d" in args:
        state["names"].append(name)
    if name.endswith("-test"):
        code = int(os.environ.get("FAKE_TEST_EXIT", "0"))
elif args[0] == "rm":
    name = args[-1]
    if os.environ.get("FAKE_DELETE_FAIL") == "1" and name.endswith("-pg"):
        code = 1
    else:
        state["names"] = [n for n in state["names"] if n != name]
elif args[0] == "ps":
    selector = args[args.index("--filter") + 1]
    assert selector.startswith("name=^/") and selector.endswith("$")
    name = selector[len("name=^/"):-1]
    state["queries"].append(name)
    if os.environ.get("FAKE_INSPECT_FAIL") == "1":
        code = 1
    elif name in state["names"]:
        print(name)
elif args[0] not in ("image", "exec"):
    raise SystemExit("unexpected fake command")
statefile.write_text(json.dumps(state))
raise SystemExit(code)
'''


class NativeProjectionRunner(unittest.TestCase):
    def run_case(self, **settings):
        with tempfile.TemporaryDirectory(prefix="native-runner-unit-") as directory:
            root = Path(directory)
            (root / "docker").write_text(FAKE_DOCKER)
            (root / "docker").chmod(0o700)
            env = {
                "PATH": str(root) + os.pathsep + os.environ["PATH"],
                "TMPDIR": str(root),
                "FAKE_DOCKER_STATE": str(root),
                "NATIVE_TEST_CACHE": str(root / "cache"),
                **settings,
            }
            result = subprocess.run(
                ["sh", str(RUNNER)], env=env, capture_output=True, timeout=15,
            )
            state = json.loads((root / "state.json").read_text())
            self.assertEqual(len(state["queries"]), 3)
            self.assertEqual(len(set(state["queries"])), 3)
            retained = list(root.glob("aggro-native-projection.*"))
            return result, state, bool(retained)

    def test_success_requires_verified_absence(self):
        result, state, retained = self.run_case()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(state["names"], [])
        self.assertFalse(retained)

    def test_failed_delete_cannot_report_success(self):
        result, state, retained = self.run_case(FAKE_DELETE_FAIL="1")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(len(state["names"]), 1)
        self.assertTrue(retained)
        self.assertIn(b"cleanup unresolved", result.stderr)

    def test_unavailable_daemon_is_not_absence(self):
        result, _, retained = self.run_case(FAKE_INSPECT_FAIL="1")
        self.assertEqual(result.returncode, 1)
        self.assertTrue(retained)

    def test_original_failure_preserved_when_cleanup_also_fails(self):
        result, _, retained = self.run_case(FAKE_TEST_EXIT="7", FAKE_DELETE_FAIL="1")
        self.assertEqual(result.returncode, 7)
        self.assertTrue(retained)


if __name__ == "__main__":
    unittest.main()
