"""Local process-boundary checks; no Docker or cloud command is run."""
import contextlib
import io
import stat
import sys
import tempfile
import time
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock,patch

import operations


class BuildProcessTests(unittest.TestCase):
    def test_preflight_interrupt_cleans_process_group(self):
        process=SimpleNamespace(communicate=Mock(side_effect=KeyboardInterrupt()))
        with patch.object(operations.subprocess,'Popen',return_value=process),patch.object(operations,'stop_process_group') as stop,self.assertRaises(KeyboardInterrupt):
            operations.run_docker_preflight_command(['docker','info'],timeout=1)
        stop.assert_called_once_with(process,with_pipes=True)

    def test_preflight_timeout_stops_child_holding_inherited_pipes(self):
        with tempfile.TemporaryDirectory() as temp:
            marker=Path(temp)/'child-state'
            child=("import signal,sys,time; from pathlib import Path; p=Path(sys.argv[1]); "
                   "signal.signal(signal.SIGTERM,lambda *_:(p.write_text('terminated'),sys.exit(0))); "
                   "p.write_text('started'); time.sleep(30)")
            parent=("import subprocess,sys,time; from pathlib import Path; p=Path(sys.argv[1]); "
                    "subprocess.Popen([sys.executable,'-c',sys.argv[2],str(p)]); "
                    "deadline=time.monotonic()+3; "
                    "exec('while not p.exists() and time.monotonic()<deadline: time.sleep(0.01)'); "
                    "print('parent exited',flush=True)")
            with self.assertRaisesRegex(RuntimeError,'Docker preflight timed out'):
                operations.run_docker_preflight_command([sys.executable,'-c',parent,str(marker),child],timeout=1)
            self.assertEqual(marker.read_text(),'terminated')

    def test_preflight_timeout_kills_child_ignoring_term_with_closed_pipes(self):
        with tempfile.TemporaryDirectory() as temp:
            marker=Path(temp)/'child-beat'
            pidfile=Path(temp)/'child-pid'
            child="""import os,signal,sys,time
from pathlib import Path
signal.signal(signal.SIGTERM,signal.SIG_IGN)
marker,pidfile=map(Path,sys.argv[1:3])
pidfile.write_text(str(os.getpid()))
counter=0
while True:
    counter+=1
    marker.write_text(str(counter))
    time.sleep(0.05)
"""
            parent="""import subprocess,sys,time
from pathlib import Path
marker,pidfile=map(Path,sys.argv[1:3])
subprocess.Popen([sys.executable,'-c',sys.argv[3],str(marker),str(pidfile)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
while not marker.exists(): time.sleep(0.01)
time.sleep(30)
"""
            with self.assertRaisesRegex(RuntimeError,'Docker preflight timed out'):
                operations.run_docker_preflight_command([sys.executable,'-c',parent,str(marker),str(pidfile),child],timeout=1)
            beat=marker.read_text()
            time.sleep(0.2)
            self.assertEqual(marker.read_text(),beat,'child continued running after group cleanup')
            if sys.platform.startswith('linux'):
                pid=int(pidfile.read_text())
                path=Path('/proc')/str(pid)/'stat'
                if path.exists():
                    self.assertEqual(path.read_text().split(') ')[1][0],'Z','child remains runnable')

    def test_success_streams_to_private_retained_log(self):
        with tempfile.TemporaryDirectory() as temp,contextlib.redirect_stdout(io.StringIO()) as output:
            path=Path(temp)/'public-api.log'
            operations.run_image_build([sys.executable,'-c',"print('built fixture')"],'public-api',path,5)
            self.assertIn('built fixture',path.read_text())
            self.assertIn(str(path),output.getvalue())
            self.assertEqual(stat.S_IMODE(path.stat().st_mode),0o600)

    def test_nonzero_exit_retains_output_and_reports_recovery(self):
        with tempfile.TemporaryDirectory() as temp,contextlib.redirect_stdout(io.StringIO()):
            path=Path(temp)/'public-api.log'
            with self.assertRaisesRegex(RuntimeError,'Check all service tags'):
                operations.run_image_build([sys.executable,'-c',"import sys; print('fixture failure'); sys.exit(7)"],'public-api',path,5,pushed=True)
            self.assertIn('fixture failure',path.read_text())

    def test_deadline_terminates_cli_and_retains_output(self):
        with tempfile.TemporaryDirectory() as temp,contextlib.redirect_stdout(io.StringIO()):
            path=Path(temp)/'public-api.log'
            with self.assertRaisesRegex(RuntimeError,'exceeded 1s'):
                operations.run_image_build([sys.executable,'-c',"import time; print('fixture started',flush=True); time.sleep(30)"],'public-api',path,1,pushed=True)
            self.assertIn('fixture started',path.read_text())


if __name__=='__main__':
    unittest.main()
