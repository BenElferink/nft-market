#!/usr/bin/env python3
"""Qualify the fresh Render baseline against a disposable local PostgreSQL18.

Uses supplied, already verified binaries. No download, production connection,
cloud resource or paid service is used. The output receipt records cleanup.
"""
import argparse
import secrets
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import tempfile
import time


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--runtime-bin', required=True, type=Path, help='PG18 initdb, postgres and pg_ctl directory')
    parser.add_argument('--client-bin', required=True, type=Path, help='PG18 psql directory')
    parser.add_argument('--go', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path, help='New receipt directory; must not exist')
    args = parser.parse_args()
    repo = Path(__file__).resolve().parents[1]
    output = args.output.resolve()
    output.mkdir(mode=0o700, parents=True, exist_ok=False)
    temp = Path(tempfile.mkdtemp(prefix='aggro-render-pg18-'))
    data = temp / 'data'
    runtime = args.runtime_bin.resolve()
    psql = args.client_bin.resolve() / 'psql'
    go = args.go.resolve()
    env = {k: v for k, v in os.environ.items() if not k.startswith('PG')}
    env.update(PGCONNECT_TIMEOUT='3', GOROOT=str(go.parent.parent), GOTOOLCHAIN='local', GOWORK='off', GOFLAGS='')
    receipt = {'scope': 'local-fresh-schema-and-permissions', 'targetReady': False,
               'dataPath': str(data), 'cleanupVerified': False, 'checksPassed': False}
    initialized = False
    started = False
    log = (output / 'checks.log').open('w', encoding='utf-8')

    def run(command, timeout=60, check=True):
        result = subprocess.run([str(x) for x in command], cwd=repo / 'backend', env=env,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=timeout)
        log.write(result.stdout.decode('utf-8', errors='replace'))
        log.flush()
        if check and result.returncode:
            raise RuntimeError(f'{Path(command[0]).name} failed with exit {result.returncode}; see checks.log')
        return result

    try:
        version = run([runtime / 'postgres', '--version']).stdout.decode().strip()
        client = run([psql, '--version']).stdout.decode().strip()
        if not re.fullmatch(r'postgres \(PostgreSQL\) 18\.\d+(?:\s.*)?', version):
            raise RuntimeError('runtime must be PostgreSQL18')
        if not re.fullmatch(r'psql \(PostgreSQL\) 18\.\d+(?:\s.*)?', client):
            raise RuntimeError('client must be PostgreSQL18')
        go_version = run([go, 'version']).stdout.decode().strip()
        if not re.fullmatch(r'go version go1\.27\.3 [^ ]+', go_version):
            raise RuntimeError('Go toolchain must be 1.27.3')
        receipt.update(postgresVersion=version, clientVersion=client, goVersion=go_version)
        with socket.socket() as reservation:
            reservation.bind(('127.0.0.1', 0))
            port = reservation.getsockname()[1]
        receipt['port'] = port
        password = secrets.token_urlsafe(36)
        password_file = temp / 'bootstrap-password'
        password_file.write_text(password + '\n')
        password_file.chmod(0o600)
        env['PGPASSWORD'] = password
        run([runtime / 'initdb', '-D', data, '-U', 'aggro_baseline_admin', '--encoding=UTF8',
             '--locale=C', '--auth-local=trust', '--auth-host=scram-sha-256', '--pwfile', password_file])
        password_file.unlink()
        initialized = True
        run([runtime / 'pg_ctl', '-D', data, '-l', output / 'postgres.log', '-o',
             f'-h 127.0.0.1 -p {port} -k {temp} -c max_connections=40 -c shared_buffers=32MB', '-w', 'start'])
        started = True
        base = f'postgresql://aggro_baseline_admin@127.0.0.1:{port}/'
        deadline = time.monotonic() + 30
        while True:
            result = run([psql, base + 'postgres', '-X', '-At', '-v', 'ON_ERROR_STOP=1', '-c',
                          "SELECT current_setting('server_version_num')::integer"], timeout=5, check=False)
            if result.returncode == 0:
                actual = int(result.stdout.strip())
                if not 180000 <= actual < 190000:
                    raise RuntimeError('TCP server is not PostgreSQL18')
                receipt['tcpServerVersionNumber'] = actual
                break
            if time.monotonic() >= deadline:
                raise RuntimeError('PostgreSQL18 TCP readiness deadline exceeded')
            time.sleep(0.25)
        run([psql, base + 'postgres', '-X', '-v', 'ON_ERROR_STOP=1', '-c', 'CREATE DATABASE aggro_baseline_ci'])
        env['BASELINE_TEST_DATABASE_URL'] = f'postgresql://aggro_baseline_admin:{password}@127.0.0.1:{port}/aggro_baseline_ci'
        run([go, 'test', '-race', '-count=1', '-v', './baseline'], timeout=600)
        run([go, 'vet', './baseline'], timeout=180)
        run([psql, base + 'postgres', '-X', '-v', 'ON_ERROR_STOP=1', '-c', 'CREATE DATABASE aggro_backup_ci'])
        env['BACKUP_TEST_DATABASE_URL'] = f'postgresql://aggro_baseline_admin:{password}@127.0.0.1:{port}/aggro_backup_ci'
        env['BACKUP_TEST_CLIENT_BIN'] = str(args.client_bin.resolve())
        run([go, 'test', '-race', '-count=1', '-v', './internal/backup', './cmd/dbbackup'], timeout=600)
        run([go, 'vet', './internal/backup', './cmd/dbbackup'], timeout=180)
        receipt['checksPassed'] = True
    except Exception as exc:
        receipt['error'] = str(exc)
    finally:
        try:
            if initialized:
                status = run([runtime / 'pg_ctl', '-D', data, 'status'], check=False)
                if started or status.returncode == 0:
                    run([runtime / 'pg_ctl', '-D', data, '-m', 'immediate', '-w', 'stop'], check=False)
                status = run([runtime / 'pg_ctl', '-D', data, 'status'], check=False)
                if status.returncode == 3:
                    shutil.rmtree(temp)
                    receipt['cleanupVerified'] = not temp.exists()
                else:
                    receipt['cleanupError'] = 'server termination not verified; temporary data preserved'
            else:
                shutil.rmtree(temp)
                receipt['cleanupVerified'] = not temp.exists()
        except Exception:
            receipt['cleanupError'] = 'cleanup did not complete; inspect owned temporary cluster'
        log.close()
        (output / 'receipt.json').write_text(json.dumps(receipt, indent=2) + '\n')
        print(json.dumps(receipt, indent=2))
    return 0 if receipt['checksPassed'] and receipt['cleanupVerified'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
