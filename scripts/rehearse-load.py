#!/usr/bin/env python3
"""Run one bounded local HTTP/SQL smoke against a fresh disposable PG16.13.

Requires an already cached postgres:16.13 image. No image is pulled, Docker
volume or cloud resource is created, and no existing database is accepted.
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import signal
import stat
import subprocess
import tempfile
import time
from urllib.parse import urlsplit
import uuid

ROOT = Path(__file__).resolve().parents[1]
IMAGE = 'postgres:16.13'
TTL_SECONDS = 300
SMOKE_SECONDS = 90
CLEANUP_SECONDS = 55
KIND_LABEL = 'aggro.pro/local-rehearsal'
RUN_LABEL = 'aggro.pro/rehearsal-run'
ISSUE = 'NFT-197'
ID_PATTERN = r'[0-9a-f]{64}'


class RehearsalFailure(RuntimeError):
    """Only fixed, configuration-free messages may reach a receipt or stdout."""


def write_json(path: Path, value: dict) -> None:
    with path.open('x', encoding='utf-8') as handle:
        os.chmod(path, 0o600)
        json.dump(value, handle, indent=2)
        handle.write('\n')
        handle.flush()
        os.fsync(handle.fileno())
    # Persist the journal's directory entry before allowing container creation.
    descriptor = os.open(path.parent, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def file_sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open('rb') as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b''):
            digest.update(chunk)
    return digest.hexdigest()


def local_environment() -> dict[str, str]:
    # Do not pass provider credentials, proxy URLs, application configuration or
    # ambient libpq routing into the workload (or Docker subprocesses).
    return {key: os.environ[key] for key in ('PATH', 'HOME', 'TMPDIR') if key in os.environ}



def validate_receipts(smoke: dict, evidence: dict, smoke_sha256: str) -> None:
    failure = 'local smoke receipts do not preserve execution and qualification boundaries'
    if (type(smoke.get('schemaVersion')) is not int or smoke.get('schemaVersion') != 1
            or smoke.get('kind') != 'local-sql-api-load-smoke'
            or smoke.get('localExecutionPassed') is not True
            or smoke.get('targetProfilesQualified') is not False
            or type(evidence.get('schemaVersion')) is not int or evidence.get('schemaVersion') != 1
            or evidence.get('kind') != 'local-profile-evidence-map'
            or evidence.get('localSmokeExecuted') is not True
            or evidence.get('localSmokeReceiptSha256') != smoke_sha256
            or re.fullmatch(ID_PATTERN, smoke_sha256) is None
            or evidence.get('controllerPublication', False) is not None):
        raise RehearsalFailure(failure)
    profiles = evidence.get('profiles')
    if not isinstance(profiles, list) or len(profiles) != 6:
        raise RehearsalFailure(failure)
    expected = {(workers, tier) for workers in (1, 2)
                for tier in ('db-custom-1-3840', 'db-custom-2-8192', 'db-custom-4-16384')}
    observed = set()
    for item in profiles:
        if (not isinstance(item, dict) or item.get('automaticSelectionAllowed') is not False
                or item.get('status') != 'unqualified'
                or item.get('qualifiedAt', False) is not None
                or item.get('targetFingerprint', False) is not None
                or not isinstance(item.get('profile'), dict)):
            raise RehearsalFailure(failure)
        profile = item['profile']
        if type(profile.get('workers')) is not int or not isinstance(profile.get('tier'), str):
            raise RehearsalFailure(failure)
        observed.add((profile['workers'], profile['tier']))
    if observed != expected:
        raise RehearsalFailure(failure)
    plan = evidence.get('plan')
    workloads = plan.get('futureWorkloads') if isinstance(plan, dict) else None
    if (not isinstance(workloads, list) or not workloads
            or any(not isinstance(item, dict) or item.get('executed') is not False for item in workloads)):
        raise RehearsalFailure(failure)


def execute(out: Path) -> int:
    started = time.monotonic()
    deadline = started + TTL_SECONDS
    run_id = uuid.uuid4().hex
    endpoint = None
    attempt = None
    phase = 'preflight'
    docker_env = local_environment()
    if 'DOCKER_CONFIG' in os.environ:
        docker_env['DOCKER_CONFIG'] = os.environ['DOCKER_CONFIG']
    report = {
        'schemaVersion': 1, 'kind': 'local-load-smoke',
        'startedAt': datetime.now(timezone.utc).isoformat(),
        'ttlSeconds': TTL_SECONDS, 'executionLimitSeconds': SMOKE_SECONDS,
        'cleanupLimitSeconds': CLEANUP_SECONDS, 'localOnly': True,
        'cloudResourcesCreated': 0, 'targetPITRQualified': False,
        'profilesQualified': False, 'output': str(out), 'imageRef': IMAGE,
        'pythonVersion': platform.python_version(),
        'containerLimits': {'cpus': 1, 'memoryBytes': 512 * 1024 * 1024,
                            'tmpfsBytes': 384 * 1024 * 1024, 'pids': 128},
        'containers': [], 'cleanup': [], 'passed': False,
    }
    log = (out / 'commands.log').open('x', encoding='utf-8')
    os.chmod(out / 'commands.log', 0o600)
    prior_handlers = {}

    def event(value: dict) -> None:
        # Intentionally omit argv, environment, stdout and stderr: even a
        # subprocess error can include a SQL URL or ambient configuration.
        log.write(json.dumps({'phase': phase, **value}) + '\n')
        log.flush()

    def terminated(signum, _frame):
        raise RehearsalFailure(f'local smoke interrupted by signal {signum}')

    def invoke(argv, operation, *, timeout=15, env=None, check=True, quiet=False,
               cleanup_deadline=None):
        limit = cleanup_deadline if cleanup_deadline is not None else deadline
        remaining = limit - time.monotonic()
        if remaining <= 0:
            raise RehearsalFailure('bounded cleanup deadline exceeded' if cleanup_deadline is not None
                                   else 'local smoke lifetime exceeded')
        bound = min(timeout, remaining)
        event({'operation': operation, 'timeoutSeconds': round(bound, 3)})
        try:
            result = subprocess.run(argv, cwd=ROOT, env=env,
                                    stdout=subprocess.DEVNULL if quiet else subprocess.PIPE,
                                    stderr=subprocess.PIPE, timeout=bound, check=False)
        except subprocess.TimeoutExpired:
            event({'operation': operation, 'timedOut': True})
            raise RehearsalFailure('bounded subprocess timed out') from None
        event({'operation': operation, 'exitCode': result.returncode})
        if check and result.returncode:
            raise RehearsalFailure('bounded subprocess failed')
        return result

    def docker(argv, operation, **kwargs):
        if endpoint is None:
            raise RehearsalFailure('local Docker endpoint has not been verified')
        return invoke(['docker', '--host', endpoint, *argv], operation, env=docker_env, **kwargs)

    def container_identity(obj, candidate=None):
        cid = obj.get('Id', '')
        labels = obj.get('Config', {}).get('Labels') or {}
        if (not isinstance(cid, str) or re.fullmatch(ID_PATTERN, cid) is None
                or obj.get('Name') != '/' + attempt['name']
                or labels.get(KIND_LABEL) != ISSUE
                or labels.get(RUN_LABEL) != attempt['runLabel']
                or (candidate is not None and cid != candidate)):
            raise RehearsalFailure('container identity or run labels differ; refusing deletion')
        return cid

    def no_such_object(result):
        return result.returncode != 0 and b'no such object' in (result.stderr or b'').lower()

    try:
        for sig in (signal.SIGTERM, signal.SIGINT):
            prior_handlers[sig] = signal.signal(sig, terminated)
        if 'DOCKER_HOST' in os.environ or 'DOCKER_CONTEXT' in os.environ:
            raise RehearsalFailure('Docker host/context environment overrides are not allowed')
        context = invoke(['docker', 'context', 'show'], 'docker-context', env=docker_env).stdout.decode().strip()
        if re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,127}', context) is None:
            raise RehearsalFailure('invalid local Docker context')
        raw = invoke(['docker', 'context', 'inspect', '--format', '{{json .Endpoints.docker.Host}}', context],
                     'docker-context-endpoint', env=docker_env).stdout
        endpoint = json.loads(raw)
        if not isinstance(endpoint, str):
            raise RehearsalFailure('only a local Unix Docker daemon endpoint is allowed')
        address = urlsplit(endpoint)
        if (address.scheme != 'unix' or address.netloc or address.query or address.fragment
                or endpoint != 'unix://' + address.path or not Path(address.path).is_absolute()
                or not stat.S_ISSOCK(Path(address.path).stat().st_mode)):
            endpoint = None
            raise RehearsalFailure('only a local Unix Docker daemon endpoint is allowed')
        report['dockerEndpoint'] = endpoint
        image = docker(['image', 'inspect', '--format', '{{.Id}}', IMAGE], 'local-image').stdout.decode().strip()
        if re.fullmatch('sha256:' + ID_PATTERN, image) is None:
            raise RehearsalFailure('expected immutable cached PostgreSQL image ID')
        report['imageID'] = image
        go = os.environ.get('REHEARSAL_GO') or shutil.which('go')
        if not go:
            raise RehearsalFailure('Go executable required on PATH or via REHEARSAL_GO')
        build_env = local_environment()
        for key in ('GOCACHE', 'GOMODCACHE', 'GOPATH', 'GOROOT'):
            if key in os.environ:
                build_env[key] = os.environ[key]
        build_env.update(GOENV='off', GOPROXY='off', GOSUMDB='off', GOVCS='*:off',
                         GOTOOLCHAIN='local', GOWORK='off', GOFLAGS='')
        phase = 'build'
        version = invoke([go, 'version'], 'go-version', env=build_env).stdout.decode().strip()
        if re.fullmatch(r'go version go[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[a-z]+[0-9]+)? [a-z0-9_]+/[a-z0-9_]+', version) is None:
            raise RehearsalFailure('unexpected Go runtime version metadata')
        report['goVersion'] = version
        binary = out / 'load-smoke'
        build_started = time.monotonic()
        invoke([go, '-C', 'backend', 'build', '-mod=readonly', '-o', str(binary), './cmd/load-smoke'],
               'build-load-smoke', timeout=180, env=build_env, quiet=True)
        if not stat.S_ISREG(binary.lstat().st_mode):
            raise RehearsalFailure('local smoke binary was not created')
        os.chmod(binary, 0o700)
        report['buildSeconds'] = round(time.monotonic() - build_started, 6)
        report['buildSha256'] = file_sha256(binary)

        phase = 'start'
        pending = {'name': 'aggro-nft197-' + run_id[:12], 'runLabel': run_id,
                   'kindLabel': ISSUE, 'cidfile': str(out / 'smoke.cid'), 'confirmedID': None}
        write_json(out / 'create-smoke.json', {'dockerEndpoint': endpoint, 'imageID': image, **pending})
        attempt = pending
        cid = docker(['run', '--pull=never', '--detach', '--rm', '--name', attempt['name'],
                      '--cidfile', attempt['cidfile'], '--label', KIND_LABEL + '=' + ISSUE,
                      '--label', RUN_LABEL + '=' + run_id, '--cpus', '1', '--memory', '512m',
                      '--memory-swap', '512m', '--pids-limit', '128',
                      '--tmpfs', '/var/lib/postgresql/data:rw,size=384m',
                      '-p', '127.0.0.1::5432', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
                      '-e', 'POSTGRES_USER=aggro_rehearsal_admin', image,
                      '-c', 'max_connections=200', '-c', 'shared_buffers=64MB'],
                     'create-disposable-postgres', timeout=60).stdout.decode().strip()
        if re.fullmatch(ID_PATTERN, cid) is None:
            raise RehearsalFailure('expected exact created container ID')
        attempt['confirmedID'] = cid
        obj = json.loads(docker(['inspect', '--format', '{{json .}}', cid], 'verify-created-container').stdout)
        container_identity(obj, cid)
        report['containers'].append({'id': cid, 'name': attempt['name'], 'role': 'smoke'})
        port = docker(['port', cid, '5432/tcp'], 'local-port').stdout.decode().strip()
        match = re.fullmatch(r'127\.0\.0\.1:([0-9]+)', port)
        if not match or not 1024 <= int(match[1]) <= 65535 or int(match[1]) == 55690:
            raise RehearsalFailure('unexpected or reserved local port binding')
        report['containers'][0]['port'] = int(match[1])
        ready_deadline = min(deadline, time.monotonic() + 60)
        phase = 'readiness'
        while True:
            remaining = ready_deadline - time.monotonic()
            if remaining <= 0:
                raise RehearsalFailure('disposable PostgreSQL readiness timed out')
            # The image's temporary initialization server accepts only Unix
            # sockets. Bootstrap needs the final published TCP listener.
            ready = docker(['exec', cid, 'pg_isready', '-h', '127.0.0.1',
                            '-U', 'aggro_rehearsal_admin', '-d', 'postgres'],
                           'postgres-readiness', timeout=min(10, remaining), check=False, quiet=True)
            if ready.returncode == 0:
                break
            time.sleep(min(0.25, max(0, ready_deadline - time.monotonic())))
        version = docker(['exec', cid, 'postgres', '--version'], 'postgres-version').stdout.decode().strip()
        if re.fullmatch(r'postgres \(PostgreSQL\) 16\.13(?: \([^\r\n]*\))?', version) is None:
            raise RehearsalFailure('cached image must run PostgreSQL 16.13')
        report['postgresVersion'] = '16.13'
        phase = 'smoke'
        smoke_env = local_environment()
        smoke_env['LOAD_SMOKE_DATABASE_URL'] = (
            f'postgresql://aggro_rehearsal_admin@127.0.0.1:{match[1]}/postgres?sslmode=disable')
        invoke([str(binary), '-mode', 'smoke', '-out', str(out)], 'fixed-local-smoke',
               timeout=SMOKE_SECONDS, env=smoke_env, quiet=True)
        report['artifacts'] = {}
        receipts = {}
        for name in ('smoke.json', 'profile-evidence.json'):
            artifact = out / name
            info = artifact.lstat()
            if (not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077
                    or info.st_size <= 0 or info.st_size > 4 * 1024 * 1024):
                raise RehearsalFailure('bounded private smoke artifacts are required')
            with artifact.open('rb') as handle:
                raw = handle.read(4 * 1024 * 1024 + 1)
            if len(raw) != info.st_size:
                raise RehearsalFailure('bounded private smoke artifacts are required')
            receipt = json.loads(raw)
            if not isinstance(receipt, dict):
                raise RehearsalFailure('smoke artifact must contain a JSON object')
            receipts[name] = receipt
            report['artifacts'][name] = {'bytes': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}
        validate_receipts(receipts['smoke.json'], receipts['profile-evidence.json'],
                          report['artifacts']['smoke.json']['sha256'])
        if time.monotonic() >= deadline:
            raise RehearsalFailure('local smoke lifetime exceeded')
        report['passed'] = True
    except RehearsalFailure as exc:
        report.update(failurePhase=phase, error=str(exc))
    except (OSError, ValueError, TypeError, AttributeError, subprocess.SubprocessError):
        # Never serialize raw subprocess/file/JSON errors: their messages can
        # contain environment values, malformed response bodies or SQL URLs.
        report.update(failurePhase=phase, error='local subprocess, metadata or artifact operation failed')
    finally:
        for sig in prior_handlers:
            signal.signal(sig, signal.SIG_IGN)
        phase = 'cleanup'
        if attempt is not None:
            receipt = {'name': attempt['name'], 'removed': False}
            cleanup_deadline = time.monotonic() + CLEANUP_SECONDS
            try:
                candidate = attempt['confirmedID']
                cidfile = Path(attempt['cidfile'])
                if cidfile.exists():
                    info = cidfile.lstat()
                    if not stat.S_ISREG(info.st_mode) or info.st_size > 65:
                        raise RehearsalFailure('invalid container ID receipt; refusing deletion')
                    value = cidfile.read_text(encoding='ascii').strip()
                    if re.fullmatch(ID_PATTERN, value) is None or (candidate and candidate != value):
                        raise RehearsalFailure('container ID receipts differ; refusing deletion')
                    candidate = value
                # Always reconcile by the pre-recorded name. A malformed/lost
                # response must not make a different or renamed object removable.
                probe = docker(['inspect', '--format', '{{json .}}', attempt['name']],
                               'reconcile-container', timeout=15, check=False,
                               cleanup_deadline=cleanup_deadline)
                if no_such_object(probe):
                    if candidate is None:
                        receipt['creationOutcomeUnknown'] = True
                    else:
                        absent = docker(['inspect', '--format', '{{.Id}}', candidate],
                                        'verify-container-absence', timeout=10, check=False,
                                        cleanup_deadline=cleanup_deadline)
                        receipt.update(id=candidate, removed=no_such_object(absent))
                elif probe.returncode:
                    raise RehearsalFailure('container reconciliation failed')
                else:
                    cid = container_identity(json.loads(probe.stdout), candidate)
                    removed = docker(['rm', '--force', cid], 'remove-owned-container', timeout=30,
                                     check=False, cleanup_deadline=cleanup_deadline)
                    absent = docker(['inspect', '--format', '{{.Id}}', cid],
                                    'verify-container-absence', timeout=10, check=False,
                                    cleanup_deadline=cleanup_deadline)
                    receipt.update(id=cid, removeExit=removed.returncode, removed=no_such_object(absent))
                    if removed.returncode:
                        receipt['error'] = 'container removal command failed'
            except RehearsalFailure as exc:
                receipt['error'] = str(exc)
            except (OSError, ValueError, TypeError, AttributeError, subprocess.SubprocessError):
                receipt['error'] = 'container cleanup metadata or subprocess operation failed'
            report['cleanup'].append(receipt)
            if not receipt['removed'] or 'error' in receipt:
                report['passed'] = False
        report['completedAt'] = datetime.now(timezone.utc).isoformat()
        report['elapsedSeconds'] = round(time.monotonic() - started, 6)
        try:
            log.close()
            write_json(out / 'run.json', report)
        finally:
            for sig, handler in prior_handlers.items():
                signal.signal(sig, handler)
    print(json.dumps({'passed': report['passed'], 'evidence': str(out / 'run.json'),
                      'localOnly': True, 'targetPITRQualified': False, 'profilesQualified': False}))
    return 0 if report['passed'] else 1


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--out', type=Path, help='new private evidence directory; defaults under OS temporary directory')
    args = parser.parse_args()
    prior_umask = os.umask(0o077)
    try:
        try:
            out = (args.out if args.out else Path(tempfile.gettempdir()) / ('aggro-nft197-' + uuid.uuid4().hex)).resolve()
            out.mkdir(mode=0o700, parents=False, exist_ok=False)
            os.chmod(out, 0o700)
        except OSError:
            print(json.dumps({'passed': False, 'error': 'new private output directory required'}))
            return 1
        try:
            return execute(out)
        except OSError:
            print(json.dumps({'passed': False, 'error': 'private local evidence receipt could not be written'}))
            return 1
    finally:
        os.umask(prior_umask)


if __name__ == '__main__':
    raise SystemExit(main())
