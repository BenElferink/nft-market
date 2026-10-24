"""Opt-in PostgreSQL 16 behavior checks using a cached, network-isolated container."""
import json
import os
import subprocess
import time
import unittest
import uuid

from config import ROLE_WORKLOADS
from test_cloudrun import plan


@unittest.skipUnless(os.getenv('AGGRO_CLOUDRUN_LOCAL_SQL_QA') == '1', 'explicit local Docker SQL QA not requested')
class SqlProvisioningTests(unittest.TestCase):
    def test_restricted_roles_idempotence_and_atomic_membership_refusal(self):
        name = 'nft191-sql-qa-' + uuid.uuid4().hex[:12]

        def command(args, data=None, timeout=20):
            return subprocess.run(args, input=data, text=True, capture_output=True, timeout=timeout)

        def sql(source):
            return command(['docker', 'exec', '-i', name, 'psql', '-X', '-v', 'ON_ERROR_STOP=1',
                            '-U', 'postgres', '-d', 'postgres', '-At'], source)

        created = False
        try:
            result = command(['docker', 'run', '--detach', '--rm', '--pull', 'never', '--name', name,
                              '--network', 'none', '--memory', '512m', '--cpus', '1',
                              '--tmpfs', '/var/lib/postgresql/data:rw',
                              '--env', 'POSTGRES_HOST_AUTH_METHOD=trust', 'postgres:16.13'])
            self.assertEqual(result.returncode, 0, result.stderr)
            created = True
            # The entrypoint's temporary initialization server accepts Unix
            # sockets before restarting. Wait for the final TCP listener.
            deadline = time.monotonic() + 35
            while True:
                ready = command(['docker', 'exec', name, 'pg_isready', '-h', '127.0.0.1', '-U', 'postgres'], timeout=5)
                if ready.returncode == 0:
                    break
                self.assertLess(time.monotonic(), deadline, 'disposable PostgreSQL startup deadline')
                time.sleep(0.5)
            seeded = sql('CREATE ROLE cloudsqlsuperuser NOLOGIN CREATEROLE CREATEDB;\n'
                         'CREATE ROLE aggro_api LOGIN CREATEROLE CREATEDB;\n'
                         'GRANT cloudsqlsuperuser TO aggro_api;\n')
            self.assertEqual(seeded.returncode, 0, seeded.stderr)
            provisioning = plan()['sqlRoleProvisioning']['sql']
            for _ in range(2):
                result = sql(provisioning)
                self.assertEqual(result.returncode, 0, result.stderr)
            result = sql("SELECT json_agg(json_build_object('role',rolname,'login',rolcanlogin,'superuser',rolsuper,"
                         "'createRole',rolcreaterole,'createDb',rolcreatedb,'replication',rolreplication,"
                         "'bypassRls',rolbypassrls,'inherit',rolinherit,'cap',rolconnlimit,"
                         "'cloudsqlMember',pg_has_role(oid,'cloudsqlsuperuser','MEMBER'))) "
                         "FROM pg_roles WHERE rolname LIKE 'aggro_%';")
            self.assertEqual(result.returncode, 0, result.stderr)
            rows = json.loads(result.stdout)
            self.assertEqual({r['role'] for r in rows}, set(ROLE_WORKLOADS))
            for row in rows:
                self.assertIs(row['login'], True)
                for flag in ('superuser', 'createRole', 'createDb', 'replication', 'bypassRls', 'inherit', 'cloudsqlMember'):
                    self.assertIs(row[flag], False, (row['role'], flag))
                self.assertEqual(row['cap'], ROLE_WORKLOADS[row['role']][1])
            result = sql('CREATE ROLE qa_privileged NOLOGIN CREATEROLE;\n'
                         'CREATE ROLE qa_nested NOLOGIN;\n'
                         'GRANT qa_privileged TO qa_nested;\n'
                         'GRANT qa_nested TO aggro_api;\n'
                         'ALTER ROLE aggro_api CONNECTION LIMIT 33;\n')
            self.assertEqual(result.returncode, 0, result.stderr)
            rejected = sql(provisioning)
            self.assertNotEqual(rejected.returncode, 0)
            self.assertIn('Unreviewed workload role membership', rejected.stderr)
            result = sql("SELECT rolconnlimit,pg_has_role('aggro_api','qa_privileged','MEMBER') FROM pg_roles WHERE rolname='aggro_api';")
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.strip(), '33|t', 'refusal must roll back partial role changes')
        finally:
            if created:
                removed = command(['docker', 'rm', '--force', name])
                self.assertEqual(removed.returncode, 0, 'disposable PostgreSQL container cleanup failed')
