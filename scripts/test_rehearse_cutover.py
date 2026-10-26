"""NFT294 failure and cleanup boundaries. All subprocess/daemon calls are mocked."""
import importlib.util
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('cutover_launcher', Path(__file__).with_name('rehearse-cutover.py'))
launcher = importlib.util.module_from_spec(spec)
spec.loader.exec_module(launcher)


class CutoverLauncherTests(unittest.TestCase):
    def run_case(self, failure=None, overrides=None):
        temp = tempfile.TemporaryDirectory(); self.addCleanup(temp.cleanup)
        base = Path(temp.name); out = base / 'evidence'
        sock = socket.socket(socket.AF_UNIX); sock.bind(str(base / 'docker.sock')); self.addCleanup(sock.close)
        native = {}; calls = []; removed = []; restores = 0
        def cp(args, code=0, body=b'', error=b''):
            return subprocess.CompletedProcess(args, code, body, error)
        def fake(args, **kw):
            nonlocal restores
            calls.append(args)
            if args[0] != 'docker':
                if '-mode' in args:
                    mode = args[args.index('-mode') + 1]
                    if mode == 'prepare':
                        launcher.write_json(out / 'cutover-checkpoint.json', {
                            'source': {'systemId': '1', 'databaseOid': 16384},
                            'target': {'systemId': '2', 'databaseOid': 16384}})
                    elif mode == 'guard-transfer':
                        if failure == 'identity-before-restore':
                            return cp(args,1,error=b'identity differs')
                        return cp(args,body=json.dumps({'checkpointSha256':args[args.index('-checkpoint-sha256')+1],
                                   'sourceRestartAllowed':False}).encode())
                    elif mode == 'verified-transfer':
                        launcher.write_json(out / 'verified-transfer.json', {
                            'sourceRestartAllowed': False, 'targetWriteState': 'writes-since-handoff',
                            'rollbackDisposition': 'preserve-both-and-reconcile',
                            'commitAcknowledged': False, 'productionCutoverQualified': False, 'verifiedArchiveRecords':4})
                    elif mode == 'interrupted-transfer' and failure == 'nonempty-target':
                        return cp(args, 1, error=b'not empty')
                    else:
                        launcher.write_json(out / (mode + '.json'), {'scenario': mode})
                return cp(args)
            self.assertEqual(args[1:3], ['--config', str(out / 'docker-config')])
            self.assertEqual(args[3:5], ['--host', 'unix://' + str(base / 'docker.sock')])
            self.assertEqual(kw['env']['PGPASSFILE'], '/dev/null')
            self.assertNotIn('GOOGLE_APPLICATION_CREDENTIALS', kw['env'])
            a = args[5:]
            if a[:2] == ['image', 'inspect']:
                return cp(args, body=('sha256:' + 'a' * 64).encode())
            if a[0] == 'run':
                cid = ('b' if not native else 'c') * 64
                name = a[a.index('--name') + 1]
                labels = dict(a[i+1].split('=', 1) for i, v in enumerate(a) if v == '--label')
                native[cid] = {'Id': cid, 'Name': '/' + name, 'Image': 'sha256:' + 'a' * 64,
                               'Config': {'Labels': labels}}
                if failure == 'deferred-create':
                    native.clear()
                    raise subprocess.TimeoutExpired(args, 1)
                Path(a[a.index('--cidfile') + 1]).write_text(cid)
                if failure == 'create-timeout':
                    raise subprocess.TimeoutExpired(args, 1)
                if failure == 'signal':
                    signal.raise_signal(signal.SIGTERM)
                return cp(args, body=cid.encode())
            if a[0] == 'inspect':
                obj = native.get(a[-1]) or next((v for v in native.values() if v['Name'] == '/' + a[-1]), None)
                if obj is None:
                    return cp(args, 1, error=b'Error: No such object: exact')
                if failure == 'identity':
                    obj = {**obj, 'Name': '/unrelated'}
                return cp(args, body=json.dumps(obj).encode())
            if a[0] == 'port':
                return cp(args, body=('127.0.0.1:' + ('55690' if failure == 'reserved-port' else '58941')).encode())
            if a[0] == 'exec':
                if 'pg_isready' in a:
                    self.assertEqual(a[a.index('pg_isready') + 1:], ['-h', '127.0.0.1', '-U', launcher.ADMIN, '-d', 'postgres'])
                if '--version' in a:
                    return cp(args, body=b'postgres (PostgreSQL) 16.13 (Debian 16.13-1.pgdg13+1)')
                if 'pg_dump' in a:
                    kw['stdout'].write(b'PGDMP' + b'x' * 4096)
                if 'pg_restore' in a:
                    if '--list' in a:
                        return cp(args, body=b'TABLE DATA public fixture' if failure != 'bad-toc' else b'')
                    restores += 1
                    if restores == 1:
                        if failure == 'early-header-reject':
                            return cp(args, 1, error=b'bad header')
                        return cp(args, 1, error=b'pg_restore: creating TABLE fixture\npg_restore: processing data for table fixture\npg_restore: unexpected end of file')
                    if failure == 'full-restore':
                        return cp(args, 1, error=b'failed full restore')
                return cp(args)
            if a[0] == 'rm':
                removed.append(a[-1]); native.pop(a[-1], None)
                return cp(args)
            raise AssertionError(args)
        values = {'PATH': os.environ.get('PATH', ''), **(overrides or {})}
        with patch.dict(os.environ, values, clear=True), patch.object(subprocess, 'run', side_effect=fake), \
             patch('sys.argv', ['rehearse-cutover', '--run', '--out', str(out), '--docker-socket', str(base / 'docker.sock')]):
            code = launcher.main()
        return code, json.loads((out / 'run.json').read_text()), calls, removed, out

    def test_complete_two_scenarios_exact_cleanup(self):
        code, report, calls, removed, out = self.run_case()
        self.assertEqual(code, 0); self.assertTrue(report['passed'])
        self.assertEqual(removed, ['c'*64, 'b'*64])
        self.assertTrue(report['statesPreservedThroughRollbackRefusal'])
        self.assertFalse(report['productionCutoverQualified'])
        a = json.loads((out/'interrupted-transfer-intent.json').read_text())
        b = json.loads((out/'planned-full-transfer-intent.json').read_text())
        self.assertEqual(a['scenario'], 'interrupted-transfer'); self.assertEqual(b['scenario'], 'planned-full-transfer')
        self.assertFalse(a['sourceRestartAllowed']); self.assertEqual(a['targetWriteState'], 'unknown')
        self.assertEqual(sum('pg_restore' in c and '--single-transaction' in c for c in calls), 2)
        for c in calls:
            if 'run' in c and c[0]=='docker':
                self.assertIn('--pull=never', c); self.assertNotIn('--volume', c)

    def test_nonempty_target_never_reaches_full_transfer(self):
        code, r, calls, removed, out = self.run_case('nonempty-target')
        self.assertEqual(code, 1); self.assertFalse((out/'planned-full-transfer-intent.json').exists())
        self.assertEqual(sum('pg_restore' in c and '--single-transaction' in c for c in calls), 1)
        self.assertEqual(len(removed), 2)

    def test_only_header_failure_is_not_transfer_evidence(self):
        code, r, _, _, out = self.run_case('early-header-reject')
        self.assertEqual(code, 1); self.assertFalse((out/'planned-full-transfer-intent.json').exists())

    def test_toc_failure_never_dispatches_target_restore(self):
        code, r, calls, _, _ = self.run_case('bad-toc')
        self.assertEqual(code, 1)
        self.assertFalse(any('--single-transaction' in c for c in calls))

    def test_fresh_identity_guard_prevents_restore_dispatch(self):
        code, r, calls, _, out = self.run_case('identity-before-restore')
        self.assertEqual(code, 1)
        self.assertFalse(any('--single-transaction' in c for c in calls))
        self.assertFalse((out/'planned-full-transfer-intent.json').exists())

    def test_full_transfer_failure_preserves_failure_receipt_and_cleans(self):
        code, r, _, removed, _ = self.run_case('full-restore')
        self.assertEqual(code, 1); self.assertEqual(r['failurePhase'], 'planned-full-transfer')
        self.assertEqual(len(removed), 2)

    def test_unknown_create_name404_remains_unknown(self):
        code, r, _, removed, _ = self.run_case('deferred-create')
        self.assertEqual(code, 1); self.assertEqual(removed, [])
        self.assertFalse(r['cleanup'][0]['removed']); self.assertTrue(r['cleanup'][0]['reconciliationRequired'])
        self.assertTrue(r['cleanup'][0]['pointInTimeAbsent'])

    def test_lost_ack_is_reconciled_only_by_exact_owned_identity(self):
        code, r, _, removed, _ = self.run_case('create-timeout')
        self.assertEqual(code, 1); self.assertEqual(removed, ['b'*64]); self.assertTrue(r['cleanup'][0]['removed'])

    def test_identity_mismatch_is_never_deleted(self):
        code, r, _, removed, _ = self.run_case('identity')
        self.assertEqual(code, 1); self.assertEqual(removed, [])

    def test_signal_enters_exact_cleanup(self):
        code, r, _, removed, _ = self.run_case('signal')
        self.assertEqual(code, 1); self.assertIn('signal', r['error']); self.assertEqual(removed, ['b'*64])

    def test_reserved_port_is_refused(self):
        code, r, _, removed, _ = self.run_case('reserved-port')
        self.assertEqual(code, 1); self.assertEqual(removed, ['b'*64])

    def test_routing_override_refused_before_docker(self):
        code, r, calls, _, _ = self.run_case(overrides={'DOCKER_HOST': 'tcp://remote:2376'})
        self.assertEqual(code, 1); self.assertEqual(calls, [])

    def test_default_help_has_no_docker_action(self):
        with patch('sys.argv', ['rehearse-cutover']), patch.object(subprocess, 'run') as p:
            self.assertEqual(launcher.main(), 0); p.assert_not_called()

    def test_intent_refuses_same_native_system(self):
        with self.assertRaises(RuntimeError):
            launcher.target_write_intent('a'*64, 'interrupted-transfer', {'systemId': '1'}, {'systemId': '1'})

if __name__ == '__main__':
    unittest.main()
