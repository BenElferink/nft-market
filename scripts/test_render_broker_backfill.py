"""Host checks plus cached Docker Linux sh fixtures; no backend/native calls."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT/'scripts/render-broker-backfill-remote.sh'
IMAGE = 'postgres:18.4-bookworm'


class BackfillLaunch(unittest.TestCase):
    def test_installed_plain_path_is_read_only_and_old_qualification_is_distinct(self):
        dockerfile = (ROOT/'backend/Dockerfile').read_text()
        self.assertIn('COPY --chmod=0555 scripts/render-broker-backfill-remote.sh /app/backfill-broker', dockerfile)
        self.assertIn('COPY --chmod=0555 scripts/render-broker-qualification-remote.sh /app/qualify-broker', dockerfile)
        self.assertNotIn('/app/qualify-broker', SCRIPT.read_text())
        subprocess.run(['/bin/sh','-n',str(SCRIPT)],check=True,capture_output=True,timeout=5)

    def fixture(self, overrides=None, arguments=(), child_exit=0):
        if not shutil.which('docker'):
            self.skipTest('Docker unavailable; Linux shell fixture unrun')
        probe = subprocess.run(['docker','image','inspect',IMAGE],capture_output=True,timeout=10)
        if probe.returncode:
            self.skipTest('cached PostgreSQL Linux image or Docker unavailable; no image downloaded')
        with tempfile.TemporaryDirectory(prefix='aggro-backfill-shell-') as raw:
            folder = Path(raw);folder.chmod(0o755)
            # Replace only executable paths with harmless fixtures, retaining
            # the production guards, timeout arguments, env assignments and exec.
            shell = SCRIPT.read_text().replace('/usr/bin/date','/fixture/date').replace('/usr/bin/timeout','/fixture/timeout').replace('/app/entrypoint','/fixture/entrypoint')
            files = {
                'backfill': shell,
                'date': '#!/bin/sh\ntest "$#:$1" = 1:+%s\nprintf "%s\\n" "$TEST_NOW"\n',
                'timeout': r'''#!/bin/sh
set -eu
case "$*" in
 --signal=TERM\ --kill-after=5s\ 1850s\ *)
  test "${OUTER_SEEN:-}" = ''; export OUTER_SEEN=yes; shift 3 ;;
 --preserve-status\ --signal=TERM\ --kill-after=45s\ 1800s\ *)
  test "$OUTER_SEEN" = yes; export INNER_SEEN=yes; shift 4 ;;
 *) exit 90 ;;
esac
exec "$@"
''',
                'entrypoint': '''#!/bin/sh
set -eu
test "$#:$1" = 1:broker
test "$OUTER_SEEN:$INNER_SEEN" = yes:yes
test "$MARKET_IS_LIVE:$BROKER_MODE" = false:active
test "$UTXORPC_ORIGINAL_CBOR_VERIFIED:$UTXORPC_METERING_VERIFIED" = true:true
test "$AGGRO_BACKFILL_OPERATION" = nft353-readonly-backfill-20261107-30m-v1
printf 'private-output-must-be-suppressed\\n'
printf 'private-error-must-be-suppressed\\n' >&2
exit "$TEST_CHILD_EXIT"
''',
            }
            for name,content in files.items():
                p = folder/name;p.write_text(content);p.chmod(0o555)
            env = {'TEST_NOW':'1794086585','TEST_CHILD_EXIT':str(child_exit),
                'RENDER_SERVICE_ID':'srv-dbj2g18473hc73b07vr0','RUNTIME_PLATFORM':'render','DATABASE_CONNECTION_MODE':'render-private-tls',
                'MARKET_IS_LIVE':'false','BROKER_MODE':'standby','UTXORPC_ORIGINAL_CBOR_VERIFIED':'false',
                'UTXORPC_METERING_VERIFIED':'false','HISTORY_SOURCE':'adder','NETWORK':'mainnet',
                'DATABASE_SSL_SERVERNAME':'dpg-dbiv2bcs728c738d67f0-a',
                'EVIDENCE_ARCHIVE_ENABLED':'true','EVIDENCE_ARCHIVE_EVICTION_ENABLED':'false',
                'UTXORPC_API_KEY':'offline','OGMIOS_API_KEY':'offline','KUPO_API_KEY':'offline'}
            env.update(overrides or {})
            command = ['docker','run','--rm','--pull=never','--network=none','--user','65532:1000',
                '--mount','type=bind,src='+str(folder)+',dst=/fixture,readonly']
            for key,value in env.items():command += ['-e',key+'='+value]
            command += [IMAGE,'/bin/sh','/fixture/backfill',*arguments]
            result = subprocess.run(command,capture_output=True,timeout=20)
            self.assertEqual(result.stdout,b'')
            self.assertEqual(result.stderr,b'')
            return result.returncode

    def test_linux_success_checks_child_flags_both_timeout_layers_and_suppression(self):
        self.assertEqual(self.fixture(),0)

    def test_linux_argument_refuses_before_child(self):
        self.assertEqual(self.fixture(arguments=('bounded',)),2)

    def test_linux_late_start_refuses_before_child(self):
        self.assertNotEqual(self.fixture({'TEST_NOW':'1794086586'}),0)

    def test_linux_child_error_is_not_made_success(self):
        self.assertEqual(self.fixture(child_exit=7),7)

    def test_linux_unsafe_flags_or_release_refuse_before_child(self):
        for key,value in [('MARKET_IS_LIVE','true'),('BROKER_MODE','active'),
            ('UTXORPC_ORIGINAL_CBOR_VERIFIED','true'),('EVIDENCE_ARCHIVE_EVICTION_ENABLED','true'),
            ('CONTRACT_RELEASE_FILE','/fixture/not-a-release')]:
            with self.subTest(key=key):self.assertNotEqual(self.fixture({key:value}),0)


if __name__=='__main__':unittest.main()
