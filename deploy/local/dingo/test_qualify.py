"""Safety regressions for local process cleanup; these are NOT Dingo parity tests."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest

import qualify


@unittest.skipUnless(os.name == "posix", "qualification process control is Unix-only")
class ProcessCleanupTests(unittest.TestCase):
    def exercise_separate_child_group(self, exited_wrapper):
        with tempfile.TemporaryDirectory(prefix="dingo-cleanup-test-") as tmp:
            root = Path(tmp)
            child_script = root / "child.py"
            ready = root / "ready"
            child_script.write_text(
                "import os,signal,time,pathlib\n"
                "signal.signal(signal.SIGTERM,signal.SIG_IGN)\n"
                f"pathlib.Path({str(ready)!r}).write_text(str(os.getpid()))\n"
                "time.sleep(30)\n")
            wrapper_code = (
                "import subprocess,sys,time\n"
                f"subprocess.Popen([sys.executable,{str(child_script)!r}],start_new_session=True)\n"
                + ("time.sleep(0.2)\n" if exited_wrapper else "time.sleep(30)\n"))
            wrapper = subprocess.Popen([sys.executable, "-c", wrapper_code], start_new_session=True)
            wrapper.dingo_child_command = " ".join([sys.executable, str(child_script)])
            child_pid = None
            try:
                end = time.monotonic() + 5
                while not ready.exists():
                    if time.monotonic() >= end:
                        self.fail("test child did not start")
                    time.sleep(0.02)
                child_pid = int(ready.read_text())
                # macOS may canonicalize Python argv[0] for nested interpreters.
                # Match the exact known child command observed for this PID.
                wrapper.dingo_child_command = next(command for pid, _, command in qualify.process_snapshot() if pid == child_pid)
                if exited_wrapper:
                    wrapper.wait(timeout=5)
                with self.assertRaisesRegex(TimeoutError, "owned groups killed"):
                    qualify.stop(wrapper, timeout=0.3)
                live = {pid for pid, _, _ in qualify.process_snapshot()}
                self.assertNotIn(child_pid, live, "TERM-resistant child survived wrapper cleanup")
                self.assertIsNotNone(wrapper.poll())
            finally:
                if child_pid is not None:
                    qualify.signal_group(child_pid, qualify.signal.SIGKILL)
                qualify.signal_group(wrapper.pid, qualify.signal.SIGKILL)
                wrapper.wait(timeout=5)

    def test_hung_child_group_is_cleaned_before_state_removal(self):
        self.exercise_separate_child_group(exited_wrapper=False)

    def test_child_is_cleaned_after_wrapper_already_exited(self):
        self.exercise_separate_child_group(exited_wrapper=True)


if __name__ == "__main__":
    unittest.main()
