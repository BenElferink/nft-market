#!/usr/bin/env python3
"""Bounded local PG16 logical restore. Never connects to a named cloud target.

Only locally installed images are used; every created container is removed by
its exact returned ID, including after a failed phase. No volumes are created.
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import time
import uuid
import stat
import signal
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parents[1]
TTL_SECONDS = 1200


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--image', default='postgres:16.13', help='existing local PG16 image, never pulled')
    parser.add_argument('--out', type=Path, help='new private evidence directory; defaults under the OS temp directory')
    args = parser.parse_args()
    os.umask(0o077)
    out = args.out.resolve() if args.out else Path(tempfile.gettempdir()) / ('aggro-nft192-' + uuid.uuid4().hex)
    out.mkdir(mode=0o700, parents=False, exist_ok=False)
    (out / 'objects').mkdir(mode=0o700)
    deadline = time.monotonic() + TTL_SECONDS
    created: list[str] = []
    attempted: list[dict] = []
    endpoint = None
    docker_env = os.environ.copy()
    phase = 'preflight'
    log = (out / 'commands.log').open('x', encoding='utf-8')
    os.chmod(out / 'commands.log', 0o600)
    report = {'schemaVersion': 1, 'kind': 'local-pg16-logical-rehearsal',
              'startedAt': datetime.now(timezone.utc).isoformat(), 'ttlSeconds': TTL_SECONDS,
              'cloudResourcesCreated': 0, 'targetPITRQualified': False, 'output': str(out),
              'containers': [], 'cleanup': [], 'passed': False}

    def terminated(signum, _frame):
        raise RuntimeError(f'local rehearsal interrupted by signal {signum}')

    prior_handlers = {sig: signal.signal(sig, terminated) for sig in (signal.SIGTERM, signal.SIGINT)}

    def run(argv: list[str], *, timeout: int = 120, stdin=None, stdout=None, env=None) -> subprocess.CompletedProcess:
        remaining = int(deadline - time.monotonic())
        if remaining <= 0:
            raise RuntimeError('local rehearsal lifetime exceeded')
        log.write(json.dumps({'phase': phase, 'argv': argv}) + '\n')
        log.flush()
        cp = subprocess.run(argv, cwd=ROOT, env=env, stdin=stdin,
                            stdout=stdout if stdout is not None else subprocess.PIPE,
                            stderr=subprocess.PIPE, timeout=min(timeout, remaining), check=False)
        if cp.stderr:
            log.write(cp.stderr.decode('utf-8', errors='replace'))
            log.flush()
        if cp.returncode:
            raise RuntimeError(f'{phase} failed with exit {cp.returncode}; see commands.log')
        return cp

    def docker(argv, **kwargs):
        if endpoint is None:
            raise RuntimeError('local Docker endpoint has not been verified')
        return run(['docker', '--host', endpoint, *argv], env=docker_env, **kwargs)

    try:
        if os.environ.get('DOCKER_HOST') or os.environ.get('DOCKER_CONTEXT'):
            raise RuntimeError('Docker host/context environment overrides are not allowed')
        context = run(['docker', 'context', 'show']).stdout.decode().strip()
        endpoint = json.loads(run(['docker', 'context', 'inspect', '--format', '{{json .Endpoints.docker.Host}}', context]).stdout)
        u = urlsplit(endpoint)
        if u.scheme != 'unix' or u.netloc or u.query or u.fragment or not Path(u.path).is_absolute() or not stat.S_ISSOCK(Path(u.path).stat().st_mode):
            raise RuntimeError('only a local unix Docker daemon endpoint is allowed')
        docker_env.pop('DOCKER_HOST', None)
        docker_env.pop('DOCKER_CONTEXT', None)
        report['dockerEndpoint'] = endpoint
        image = docker(['image', 'inspect', '--format', '{{.Id}}', args.image]).stdout.decode().strip()
        if not re.fullmatch(r'sha256:[0-9a-f]{64}', image):
            raise RuntimeError('expected immutable local image ID')
        report['imageID'] = image
        go = os.environ.get('REHEARSAL_GO') or shutil.which('go')
        if not go:
            raise RuntimeError('pinned Go executable required via REHEARSAL_GO')
        phase = 'build'
        binary = out / 'migration-rehearsal'
        run([go, '-C', 'backend', 'build', '-o', str(binary), './cmd/migration-rehearsal'], timeout=600)
        urls = []
        for label in ('source', 'target'):
            phase = 'start-' + label
            name = 'aggro-nft192-' + label + '-' + uuid.uuid4().hex[:12]
            attempt = {'name': name, 'runLabel': out.name, 'cidfile': str(out / (label + '.cid')), 'confirmedID': None}
            attempted.append(attempt)
            with (out / ('create-' + label + '.json')).open('x', encoding='utf-8') as f:
                json.dump({'dockerEndpoint': endpoint, **attempt}, f)
                f.flush()
                os.fsync(f.fileno())
            cid = docker(['run', '--pull=never', '--detach', '--rm', '--name', name, '--cidfile', attempt['cidfile'],
                       '--label', 'aggro.pro/local-rehearsal=NFT-192', '--label', 'aggro.pro/rehearsal-run=' + out.name,
                       '--cpus', '1', '--memory', '512m', '--pids-limit', '128',
                       '--tmpfs', '/var/lib/postgresql/data:rw,size=384m',
                       '-p', '127.0.0.1::5432', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
                       '-e', 'POSTGRES_USER=aggro_rehearsal_admin', image,
                       '-c', 'max_connections=200', '-c', 'shared_buffers=64MB']).stdout.decode().strip()
            if not re.fullmatch(r'[0-9a-f]{64}', cid):
                raise RuntimeError('expected exact created container ID')
            attempt['confirmedID'] = cid
            created.append(cid)
            report['containers'].append({'id': cid, 'name': name, 'role': label})
            address = docker(['port', cid, '5432/tcp']).stdout.decode().strip()
            match = re.fullmatch(r'127\.0\.0\.1:([0-9]+)', address)
            if not match or int(match[1]) == 55690:
                raise RuntimeError('unexpected or reserved local port binding')
            url = f'postgresql://aggro_rehearsal_admin@{address}/postgres?sslmode=disable'
            urls.append(url)
            ready_deadline = time.monotonic() + 60
            while True:
                remaining = int(min(deadline, ready_deadline) - time.monotonic())
                if remaining <= 0:
                    raise RuntimeError('disposable PG16 readiness timeout')
                probe = subprocess.run(['docker', '--host', endpoint, 'exec', cid, 'pg_isready', '-h', '127.0.0.1', '-U', 'aggro_rehearsal_admin', '-d', 'postgres'],
                                       stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=min(10, remaining), env=docker_env)
                if probe.returncode == 0:
                    break
                time.sleep(0.25)
        env = os.environ.copy()
        env['REHEARSAL_SOURCE_URL'], env['REHEARSAL_TARGET_URL'] = urls
        phase = 'client-versions'
        versions = {}
        for command in ('pg_dump', 'pg_restore'):
            version = docker(['exec', created[0], command, '--version']).stdout.decode().strip()
            if re.match(r'^' + command + r' \(PostgreSQL\) 16\.', version) is None:
                raise RuntimeError('PostgreSQL16 dump/restore clients are required')
            versions[command] = version
        report['clientVersions'] = versions
        phase = 'prepare'
        prep = run([str(binary), '-mode', 'prepare', '-out', str(out)], env=env, timeout=600)
        log.write(prep.stdout.decode())
        # First dump supplies a real completed local backup receipt. A second
        # full dump includes that receipt and the demonstrated archive reads.
        for filename in ('baseline.dump', 'source.dump'):
            phase = 'baseline-dump' if filename == 'baseline.dump' else 'dump'
            dump = out / filename
            with dump.open('xb') as f:
                os.chmod(dump, 0o600)
                started = time.monotonic()
                docker(['exec', created[0], 'pg_dump', '-U', 'aggro_migrator', '-d', 'aggro_rehearsal',
                        '--format=custom', '--lock-wait-timeout=10s', '--no-password'], stdout=f, timeout=300)
                f.flush()
                os.fsync(f.fileno())
                seconds = time.monotonic() - started
            if filename == 'baseline.dump':
                report['baselineDumpSeconds'] = seconds
                report['baselineDumpSha256'] = hashlib.sha256(dump.read_bytes()).hexdigest()
                phase = 'record-local-backup'
                receipt = run([str(binary), '-mode', 'record-backup', '-out', str(out)], env=env, timeout=300)
                log.write(receipt.stdout.decode())
            else:
                report['dumpSeconds'] = seconds
                report['dumpSha256'] = hashlib.sha256(dump.read_bytes()).hexdigest()
                report['dumpBytes'] = dump.stat().st_size
        phase = 'restore'
        with dump.open('rb') as f:
            started = time.monotonic()
            docker(['exec', '-i', created[1], 'pg_restore', '-U', 'aggro_migrator', '-d', 'aggro_rehearsal',
                 '--exit-on-error', '--single-transaction', '--no-owner', '--clean', '--if-exists', '--no-password'], stdin=f, timeout=300)
            report['logicalRestoreSeconds'] = time.monotonic() - started
        phase = 'verify'
        verified = run([str(binary), '-mode', 'verify', '-out', str(out)], env=env, timeout=600)
        log.write(verified.stdout.decode())
        report['passed'] = True
    except (OSError, RuntimeError, subprocess.TimeoutExpired) as exc:
        report['failurePhase'] = phase
        report['error'] = str(exc)
    finally:
        # Let ordinary cancellation finish bounded, identity-checked cleanup.
        for sig in prior_handlers:
            signal.signal(sig, signal.SIG_IGN)
        # Reconcile every attempted creation, including a timeout/lost response.
        # An exact ID/name plus both run labels must match before any deletion.
        for attempt in reversed(attempted):
            receipt = {'name': attempt['name'], 'removed': False}
            try:
                cidpath = Path(attempt['cidfile'])
                candidate = attempt['confirmedID']
                if candidate is None and cidpath.is_file():
                    value = cidpath.read_text().strip()
                    if re.fullmatch(r'[0-9a-f]{64}', value):
                        candidate = value
                probe = subprocess.run(['docker', '--host', endpoint, 'inspect', '--format', '{{json .}}', candidate or attempt['name']],
                                       stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=15, env=docker_env)
                if probe.returncode:
                    # A lost creation response plus absence is uncertain: retain
                    # its exact-name receipt for reviewed reconciliation.
                    receipt['removed'] = candidate is not None and b'no such object' in probe.stderr.lower()
                    receipt['creationOutcomeUnknown'] = candidate is None
                else:
                    obj = json.loads(probe.stdout)
                    labels = obj.get('Config', {}).get('Labels', {})
                    cid = obj.get('Id', '')
                    if not re.fullmatch(r'[0-9a-f]{64}', cid) or obj.get('Name') != '/' + attempt['name'] or labels.get('aggro.pro/local-rehearsal') != 'NFT-192' or labels.get('aggro.pro/rehearsal-run') != attempt['runLabel'] or (candidate is not None and cid != candidate):
                        raise RuntimeError('created container identity/labels differ; refusing deletion')
                    cp = subprocess.run(['docker', '--host', endpoint, 'rm', '--force', cid], stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=30, env=docker_env)
                    check = subprocess.run(['docker', '--host', endpoint, 'inspect', '--format', '{{.Id}}', cid], stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=10, env=docker_env)
                    receipt.update(id=cid, removeExit=cp.returncode, removed=check.returncode != 0 and b'no such object' in check.stderr.lower())
            except (OSError, RuntimeError, ValueError, subprocess.TimeoutExpired) as exc:
                receipt['error'] = str(exc)
            report['cleanup'].append(receipt)
            if not receipt['removed']:
                report['passed'] = False
        report['completedAt'] = datetime.now(timezone.utc).isoformat()
        report['elapsedSeconds'] = TTL_SECONDS - max(0, deadline - time.monotonic())
        log.close()
        status = out / 'run.json'
        with status.open('x', encoding='utf-8') as f:
            os.chmod(status, 0o600)
            json.dump(report, f, indent=2)
            f.write('\n')
    for sig, handler in prior_handlers.items():
        signal.signal(sig, handler)
    print(json.dumps({'passed': report['passed'], 'evidence': str(out / 'run.json'), 'targetPITRQualified': False}))
    return 0 if report['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
