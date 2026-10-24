"""Opt-in PG16 role DDL checks in a new private loopback cluster per test.

AGGRO_CLOUDRUN_PG16_BIN must name local initdb/pg_ctl/postgres binaries. This
fixture accepts no existing database URL, downloads nothing, and retains SQL,
server logs and a cleanup receipt after removing its own stopped data directory.
"""
import json
import os
from pathlib import Path
import shutil
import socket
import struct
import subprocess
import tempfile
import unittest

from config import ROLE_WORKLOADS
from test_cloudrun import plan


class TrustFixtureSession:
    """Minimal simple-query client for this fixture's loopback trust listener."""

    def __init__(self, port, user, log):
        self.log = log
        self.user = user
        self.socket = socket.create_connection(('127.0.0.1', port), timeout=5)
        fields = b'user\0' + user.encode() + b'\0database\0postgres\0client_encoding\0UTF8\0\0'
        self.socket.sendall(struct.pack('!II', len(fields) + 8, 196608) + fields)
        result = self.receive()
        if result['errors']:
            self.socket.close()
            raise AssertionError(result)

    def read(self, count):
        data = b''
        while len(data) < count:
            chunk = self.socket.recv(count - len(data))
            if not chunk:
                raise AssertionError('unexpected fixture EOF')
            data += chunk
        return data

    def receive(self):
        rows, errors = [], []
        while True:
            kind = self.read(1)
            length = struct.unpack('!I', self.read(4))[0]
            if not 4 <= length <= 1_048_576:
                raise AssertionError('invalid fixture response length')
            payload = self.read(length - 4)
            if kind == b'R' and payload != b'\0\0\0\0':
                raise AssertionError('fixture requires trust authentication')
            if kind == b'D':
                count = struct.unpack('!H', payload[:2])[0]
                offset, row = 2, []
                for _ in range(count):
                    size = struct.unpack('!i', payload[offset:offset + 4])[0]
                    offset += 4
                    row.append(None if size == -1 else payload[offset:offset + size].decode())
                    offset += max(0, size)
                rows.append(row)
            if kind == b'E':
                errors.append({part[:1].decode(): part[1:].decode()
                               for part in payload.rstrip(b'\0').split(b'\0')})
            if kind == b'Z':
                return {'rows': rows, 'errors': errors, 'transaction': payload.decode()}

    def sql(self, source):
        payload = source.encode() + b'\0'
        self.socket.sendall(b'Q' + struct.pack('!I', len(payload) + 4) + payload)
        result = self.receive()
        with self.log.open('a') as log:
            log.write(json.dumps({'user': self.user, 'sql': source, **result}) + '\n')
        return result

    def close(self):
        self.socket.sendall(b'X\0\0\0\4')
        self.socket.close()


@unittest.skipUnless(os.getenv('AGGRO_CLOUDRUN_PG16_BIN'), 'explicit disposable native PG16 QA not requested')
class ScopedRoleProvisioningTests(unittest.TestCase):
    def setUp(self):
        self.bin = Path(os.environ['AGGRO_CLOUDRUN_PG16_BIN']).resolve()
        version = subprocess.run([str(self.bin / 'postgres'), '--version'], text=True,
                                 capture_output=True, check=True, timeout=5).stdout.strip()
        self.assertTrue(version.startswith('postgres (PostgreSQL) 16.'), version)
        self.base = Path(tempfile.mkdtemp(prefix='nft246-pg16-', dir='/private/tmp'))
        self.base.chmod(0o700)
        self.data = self.base / 'data'
        self.sessions = []
        self.receipt = {'version': version, 'fixture': str(self.base), 'commands': []}
        self.addCleanup(self.cleanup)
        with socket.socket() as listener:
            listener.bind(('127.0.0.1', 0))
            self.port = listener.getsockname()[1]
        self.receipt['port'] = self.port
        sockdir = self.base / 'socket'
        sockdir.mkdir(mode=0o700)
        self.command([str(self.bin / 'initdb'), '-D', str(self.data), '-A', 'trust',
                      '--no-locale', '-E', 'UTF8', '-U', 'fixture_bootstrap'], 'initdb.log')
        self.command([str(self.bin / 'pg_ctl'), '-D', str(self.data), '-l', str(self.base / 'postgres.log'),
                      '-o', f'-h 127.0.0.1 -p {self.port} -k {sockdir} -c max_connections=12 -c log_error_verbosity=verbose',
                      '-w', '-t', '15', 'start'], 'start.log')
        self.receipt['pid'] = int((self.data / 'postmaster.pid').read_text().splitlines()[0])
        self.bootstrap = self.session('fixture_bootstrap')
        self.ok(self.bootstrap, 'CREATE ROLE fixture_admin LOGIN NOSUPERUSER CREATEDB CREATEROLE; '
                               'CREATE ROLE cloudsqlsuperuser NOLOGIN CREATEDB CREATEROLE;')
        self.admin = self.session('fixture_admin')
        self.assertEqual(self.ok(self.admin, 'SELECT rolsuper, rolcreatedb, rolcreaterole FROM pg_roles '
                                            "WHERE rolname=current_user;")['rows'], [['f', 't', 't']])
        self.provisioning = plan()['sqlRoleProvisioning']['sql']
        (self.base / 'provisioning.sql').write_text(self.provisioning + '\n')

    def command(self, args, log):
        self.receipt['commands'].append(args)
        with (self.base / log).open('w') as output:
            result = subprocess.run(args, stdout=output, stderr=subprocess.STDOUT, timeout=30)
        self.assertEqual(result.returncode, 0, (self.base / log).read_text())

    def session(self, user):
        session = TrustFixtureSession(self.port, user, self.base / 'sql.jsonl')
        self.sessions.append(session)
        return session

    def cleanup(self):
        # A failed query/client close must not skip stopping our own postmaster.
        close_errors = []
        for session in self.sessions:
            try:
                session.close()
            except OSError as error:
                close_errors.append(type(error).__name__)
        self.receipt['clientCloseErrors'] = close_errors
        pidfile = self.data / 'postmaster.pid'
        if pidfile.exists():
            args = [str(self.bin / 'pg_ctl'), '-D', str(self.data), '-m', 'fast', '-w', '-t', '15', 'stop']
            self.receipt['commands'].append(args)
            try:
                with (self.base / 'stop.log').open('w') as output:
                    self.receipt['stopExit'] = subprocess.run(args, stdout=output, stderr=subprocess.STDOUT,
                                                              timeout=20).returncode
            except subprocess.TimeoutExpired:
                self.receipt['stopTimeout'] = True
        self.receipt['postmasterPidRemoved'] = not pidfile.exists()
        if 'port' in self.receipt:
            with socket.socket() as listener:
                self.receipt['ownPortClosed'] = listener.connect_ex(('127.0.0.1', self.port)) != 0
        if not pidfile.exists() and self.data.exists():
            shutil.rmtree(self.data)
        self.receipt['ownDataRemoved'] = not self.data.exists()
        (self.base / 'cleanup-receipt.json').write_text(json.dumps(self.receipt, indent=2) + '\n')
        print('PG16 fixture receipt: ' + str(self.base / 'cleanup-receipt.json'), flush=True)
        self.assertTrue(self.receipt['postmasterPidRemoved'])
        self.assertTrue(self.receipt['ownDataRemoved'])
        self.assertTrue(self.receipt.get('ownPortClosed', True))

    def ok(self, session, sql):
        result = session.sql(sql)
        self.assertFalse(result['errors'], result)
        return result

    def reject(self, code, message):
        result = self.admin.sql(self.provisioning)
        self.assertEqual([e['C'] for e in result['errors']], [code], result)
        self.assertIn(message, result['errors'][0]['M'] + ' ' + result['errors'][0].get('D', ''))
        self.assertEqual(result['transaction'], 'E', 'refusal must abort the transaction')
        self.ok(self.admin, 'ROLLBACK;')

    def assert_roles(self):
        result = self.ok(self.bootstrap, "SELECT json_agg(json_build_object('role',rolname,'login',rolcanlogin,"
                         "'superuser',rolsuper,'createDb',rolcreatedb,'createRole',rolcreaterole,"
                         "'replication',rolreplication,'bypassRls',rolbypassrls,'inherit',rolinherit,'cap',rolconnlimit)) "
                         "FROM pg_roles WHERE rolname LIKE 'aggro_%';")
        rows = json.loads(result['rows'][0][0])
        self.assertEqual({r['role'] for r in rows}, set(ROLE_WORKLOADS))
        for row in rows:
            self.assertIs(row['login'], True)
            for flag in ('superuser', 'createDb', 'createRole', 'replication', 'bypassRls', 'inherit'):
                self.assertIs(row[flag], False, (row['role'], flag))
            self.assertEqual(row['cap'], ROLE_WORKLOADS[row['role']][1])
        self.assertEqual(self.ok(self.bootstrap, "SELECT count(*) FROM pg_auth_members m JOIN pg_roles r "
                                                "ON r.oid=m.member WHERE r.rolname LIKE 'aggro_%';")['rows'], [['0']])

    def assert_rollback(self, expected='aggro_operator', cap=99):
        rows = self.ok(self.bootstrap, "SELECT rolname,rolconnlimit FROM pg_roles WHERE rolname LIKE 'aggro_%' ORDER BY rolname;")['rows']
        self.assertEqual(rows, [[expected, str(cap)]])

    def test_fresh_and_replay_keep_all_caps_flags_and_creator_admin_without_set(self):
        for _ in range(2):
            self.ok(self.admin, self.provisioning)
            self.assert_roles()
        self.assertEqual(self.ok(self.admin, "SELECT m.admin_option,m.inherit_option,m.set_option FROM pg_auth_members m "
                                             "JOIN pg_roles r ON r.oid=m.roleid JOIN pg_roles u ON u.oid=m.member "
                                             "WHERE r.rolname LIKE 'aggro_%' AND u.rolname=current_user;")['rows'],
                         [['t', 'f', 'f']] * 8)
        denied = self.admin.sql('SET ROLE aggro_api;')
        self.assertEqual([e['C'] for e in denied['errors']], ['42501'])

    def test_existing_ordinary_role_requires_its_existing_admin_option(self):
        self.ok(self.bootstrap, 'CREATE ROLE aggro_operator LOGIN CONNECTION LIMIT 99;')
        self.reject('42501', 'ADMIN option')
        self.assert_rollback()
        self.ok(self.bootstrap, 'GRANT aggro_operator TO fixture_admin WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;')
        self.ok(self.admin, self.provisioning)
        self.assert_roles()

    def test_direct_elevated_flags_are_refused_and_every_prior_role_change_rolls_back(self):
        for flag, column in [('SUPERUSER', 'rolsuper'), ('CREATEDB', 'rolcreatedb'), ('CREATEROLE', 'rolcreaterole'),
                             ('REPLICATION', 'rolreplication'), ('BYPASSRLS', 'rolbypassrls')]:
            with self.subTest(flag=flag):
                self.ok(self.bootstrap, 'CREATE ROLE aggro_operator LOGIN ' + flag + ' CONNECTION LIMIT 99; '
                                       'GRANT aggro_operator TO fixture_admin WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;')
                try:
                    self.reject('P0001', 'Elevated workload role attributes')
                    self.assert_rollback()
                    self.assertEqual(self.ok(self.bootstrap, 'SELECT ' + column + " FROM pg_roles WHERE rolname='aggro_operator';")['rows'], [['t']])
                finally:
                    self.ok(self.admin, 'ROLLBACK;')
                    self.ok(self.bootstrap, 'DROP ROLE aggro_operator;')

    def test_unknown_nested_membership_aborts_instead_of_removing_it(self):
        self.ok(self.bootstrap, 'CREATE ROLE aggro_operator LOGIN CONNECTION LIMIT 99; '
                               'GRANT aggro_operator TO fixture_admin WITH ADMIN TRUE, INHERIT FALSE, SET FALSE; '
                               'CREATE ROLE fixture_privileged NOLOGIN CREATEROLE; CREATE ROLE fixture_nested NOLOGIN; '
                               'GRANT fixture_privileged TO fixture_nested; GRANT fixture_nested TO aggro_operator;')
        self.reject('P0001', 'Unreviewed workload role membership')
        self.assert_rollback()
        self.assertEqual(self.ok(self.bootstrap, "SELECT pg_has_role('aggro_operator','fixture_privileged','MEMBER');")['rows'], [['t']])

    def test_known_membership_without_existing_admin_authority_is_refused_atomically(self):
        self.ok(self.admin, 'CREATE ROLE aggro_operator LOGIN CONNECTION LIMIT 99;')
        self.ok(self.bootstrap, 'GRANT cloudsqlsuperuser TO aggro_operator;')
        self.reject('P0001', 'cloudsqlsuperuser removal requires existing ADMIN authority')
        self.assert_rollback()
        self.assertEqual(self.ok(self.bootstrap, "SELECT pg_has_role('aggro_operator','cloudsqlsuperuser','MEMBER');")['rows'], [['t']])

    def test_known_membership_with_existing_admin_authority_is_removed_and_replays(self):
        self.ok(self.bootstrap, 'GRANT cloudsqlsuperuser TO fixture_admin WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;')
        self.ok(self.admin, 'CREATE ROLE aggro_api LOGIN CONNECTION LIMIT 99; GRANT cloudsqlsuperuser TO aggro_api;')
        for _ in range(2):
            self.ok(self.admin, self.provisioning)
            self.assert_roles()

    def test_late_unknown_membership_rolls_back_prior_known_membership_removal(self):
        self.ok(self.bootstrap, 'GRANT cloudsqlsuperuser TO fixture_admin WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;')
        self.ok(self.admin, 'CREATE ROLE aggro_api LOGIN CONNECTION LIMIT 99; GRANT cloudsqlsuperuser TO aggro_api; '
                           'CREATE ROLE aggro_operator LOGIN CONNECTION LIMIT 99;')
        self.ok(self.bootstrap, 'CREATE ROLE fixture_unknown NOLOGIN; GRANT fixture_unknown TO aggro_operator;')
        self.reject('P0001', 'Unreviewed workload role membership')
        self.assertEqual(self.ok(self.bootstrap, "SELECT rolname,rolconnlimit FROM pg_roles WHERE rolname LIKE 'aggro_%' ORDER BY rolname;")['rows'],
                         [['aggro_api', '99'], ['aggro_operator', '99']])
        self.assertEqual(self.ok(self.bootstrap, "SELECT pg_has_role('aggro_api','cloudsqlsuperuser','MEMBER'),"
                                                "pg_has_role('aggro_operator','fixture_unknown','MEMBER');")['rows'], [['t', 't']])
