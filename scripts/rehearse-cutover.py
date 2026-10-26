#!/usr/bin/env python3
"""Opt-in local PG16.13 single-writer cutover rehearsal; no cloud or live cutover.

Uses only an already cached PostgreSQL image and an explicit local Docker socket.
Every target-write attempt is journalled before restore. The interrupted-transfer
negative and the later planned full-transfer scenario have separate identities.
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import stat
import subprocess
import tempfile
import time
import uuid

ROOT = Path(__file__).resolve().parents[1]
TTL_SECONDS = 1200
CLEANUP_SECONDS = 70
IMAGE = 'postgres:16.13'
ADMIN = 'aggro_rehearsal_admin'
DATABASE = 'aggro_rehearsal'
ID = r'[0-9a-f]{64}'
KIND_LABEL = 'aggro.pro/local-rehearsal'
RUN_LABEL = 'aggro.pro/rehearsal-run'


def write_json(path: Path, value: dict) -> None:
    with path.open('x', encoding='utf-8') as out:
        os.chmod(path, 0o600)
        json.dump(value, out, indent=2)
        out.write('\n')
        out.flush()
        os.fsync(out.fileno())
    fd = os.open(path.parent, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open('rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            h.update(chunk)
    return h.hexdigest()


def validate_owned(obj: dict, attempt: dict, image: str) -> str:
    if not isinstance(obj, dict) or not isinstance(obj.get('Config'), dict) or not isinstance(obj['Config'].get('Labels'), dict):
        raise RuntimeError('invalid native container identity')
    cid = obj.get('Id', '')
    if (not isinstance(cid, str) or re.fullmatch(ID, cid) is None
            or obj.get('Name') != '/' + attempt['name']
            or obj.get('Image') != image
            or obj.get('Config', {}).get('Labels', {}).get(KIND_LABEL) != 'NFT-294'
            or obj.get('Config', {}).get('Labels', {}).get(RUN_LABEL) != attempt['runLabel']
            or (attempt['confirmedID'] is not None and attempt['confirmedID'] != cid)):
        raise RuntimeError('owned disposable container identity mismatch; refusing mutation')
    return cid


def validate_socket(path: Path) -> str:
    if not path.is_absolute() or not stat.S_ISSOCK(path.stat().st_mode):
        raise RuntimeError('explicit existing local Unix Docker socket required')
    return 'unix://' + str(path)


def target_write_intent(checkpoint: str, scenario: str, source: dict, target: dict) -> dict:
    if re.fullmatch(ID, checkpoint) is None or scenario not in ('interrupted-transfer', 'planned-full-transfer'):
        raise RuntimeError('exact checkpoint and explicit transfer scenario required')
    if source['systemId'] == target['systemId']:
        raise RuntimeError('distinct native cluster identities required')
    return {'schemaVersion': 1, 'kind': 'local-transfer-intent', 'scenario': scenario,
            'checkpointSha256': checkpoint, 'source': source, 'target': target,
            'recordedBeforeTargetMutation': True, 'targetWriteState': 'unknown',
            'sourceRestartAllowed': False, 'rollbackDisposition': 'preserve-both-and-reconcile',
            'productionCutoverQualified': False}


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--run', action='store_true', help='explicitly opt in to two fresh local fixtures')
    parser.add_argument('--out', type=Path, help='new private evidence directory')
    parser.add_argument('--docker-socket', type=Path, default=Path.home() / '.docker/run/docker.sock')
    args = parser.parse_args()
    if not args.run:
        parser.print_help()
        return 0
    os.umask(0o077)
    out = args.out.absolute() if args.out else Path(tempfile.gettempdir()) / ('nft294-' + uuid.uuid4().hex)
    out.mkdir(mode=0o700, parents=False, exist_ok=False)
    (out / 'objects').mkdir(mode=0o700)
    (out / 'docker-config').mkdir(mode=0o700)
    started = time.monotonic()
    deadline = started + TTL_SECONDS
    attempts: list[dict] = []
    report = {'schemaVersion': 1, 'kind': 'local-single-writer-cutover',
              'startedAt': datetime.now(timezone.utc).isoformat(), 'ttlSeconds': TTL_SECONDS,
              'cloudResourcesCreated': 0, 'productionCutoverQualified': False,
              'sourceRestartAllowed': False, 'targetPITRQualified': False,
              'cleanup': [], 'containers': [], 'passed': False}
    phase = 'preflight'
    endpoint = None
    image = None
    env = {k: os.environ[k] for k in ('PATH', 'HOME', 'TMPDIR') if k in os.environ}
    # libpq/pgx must not discover .pgpass or service configuration. Docker receives
    # a newly created empty config, never the user's registry credentials/context.
    env.update(PGPASSFILE='/dev/null', PGSERVICEFILE='/dev/null',
               PGSYSCONFDIR=str(out / 'docker-config'), GOTOOLCHAIN='local', GOWORK='off', GOPROXY='off',
               DOCKER_CONFIG=str(out / 'docker-config'))
    log = (out / 'commands.log').open('x', encoding='utf-8')
    handlers = {}

    def stop(signum, _frame):
        raise RuntimeError('local rehearsal interrupted by signal ' + str(signum))

    for sig in (signal.SIGTERM, signal.SIGINT):
        handlers[sig] = signal.signal(sig, stop)

    def run(argv, *, timeout=120, stdin=None, stdout=None, check=True):
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise RuntimeError('local rehearsal total deadline exceeded')
        log.write(json.dumps({'phase': phase, 'argv': argv}) + '\n')
        log.flush()
        cp = subprocess.run(argv, cwd=ROOT, env=env, stdin=stdin,
                            stdout=stdout if stdout is not None else subprocess.PIPE,
                            stderr=subprocess.PIPE, timeout=min(timeout, remaining), check=False)
        if cp.stderr:
            log.write(cp.stderr.decode('utf-8', errors='replace'))
            log.flush()
        if check and cp.returncode:
            raise RuntimeError(phase + ' failed; see private commands.log')
        return cp

    def docker(argv, **kwargs):
        if endpoint is None:
            raise RuntimeError('local socket not verified')
        return run(['docker', '--config', str(out / 'docker-config'), '--host', endpoint, *argv], **kwargs)

    def owned(attempt):
        obj = json.loads(docker(['inspect', '--format', '{{json .}}', attempt['confirmedID']]).stdout)
        return validate_owned(obj, attempt, image)

    try:
        if os.environ.get('DOCKER_HOST') or os.environ.get('DOCKER_CONTEXT'):
            raise RuntimeError('Docker routing overrides refused')
        endpoint = validate_socket(args.docker_socket)
        report['dockerEndpoint'] = endpoint
        image = docker(['image', 'inspect', '--format', '{{.Id}}', IMAGE]).stdout.decode().strip()
        if re.fullmatch('sha256:' + ID, image) is None:
            raise RuntimeError('cached immutable PostgreSQL image ID required')
        report['imageID'] = image
        phase = 'build'
        go = '/private/tmp/aggro-go-1.27.3/go/bin/go'
        if not Path(go).is_file():
            raise RuntimeError('reviewed pinned Go runtime is unavailable')
        binary = out / 'cutover-rehearsal'
        run([go, '-C', 'backend', 'build', '-o', str(binary), './cmd/cutover-rehearsal'], timeout=600)
        urls = []
        for family in ('source', 'target'):
            phase = 'start-' + family
            attempt = {'name': 'nft294-' + family + '-' + uuid.uuid4().hex[:12],
                       'runLabel': out.name, 'confirmedID': None,
                       'cidfile': str(out / (family + '.cid'))}
            attempts.append(attempt)
            write_json(out / ('create-' + family + '.json'), attempt)
            cp = docker(['run', '--pull=never', '--detach', '--rm', '--name', attempt['name'],
                         '--cidfile', attempt['cidfile'], '--label', KIND_LABEL + '=NFT-294',
                         '--label', RUN_LABEL + '=' + attempt['runLabel'],
                         '--cpus', '1', '--memory', '512m', '--pids-limit', '128',
                         '--tmpfs', '/var/lib/postgresql/data:rw,size=384m',
                         '-p', '127.0.0.1::5432', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
                         '-e', 'POSTGRES_USER=' + ADMIN, image,
                         '-c', 'max_connections=200', '-c', 'shared_buffers=64MB'])
            cid = cp.stdout.decode().strip()
            if re.fullmatch(ID, cid) is None:
                raise RuntimeError('exact created container ID required')
            attempt['confirmedID'] = cid
            owned(attempt)
            report['containers'].append({'id': cid, 'name': attempt['name'], 'role': family})
            address = docker(['port', cid, '5432/tcp']).stdout.decode().strip()
            match = re.fullmatch(r'127\.0\.0\.1:([0-9]+)', address)
            if not match or not 1024 <= int(match[1]) <= 65535 or int(match[1]) == 55690:
                raise RuntimeError('fresh loopback-only port required')
            urls.append(f'postgresql://{ADMIN}@{address}/postgres?sslmode=disable')
            ready = min(deadline, time.monotonic() + 60)
            while True:
                # TCP readiness is required; socket readiness during initdb is insufficient.
                cp = docker(['exec', cid, 'pg_isready', '-h', '127.0.0.1', '-U', ADMIN, '-d', 'postgres'], check=False, timeout=5)
                if cp.returncode == 0:
                    break
                if time.monotonic() >= ready:
                    raise RuntimeError('local PostgreSQL TCP readiness deadline exceeded')
                time.sleep(0.2)
            version = docker(['exec', cid, 'postgres', '--version']).stdout.decode().strip()
            if re.fullmatch(r'postgres \(PostgreSQL\) 16\.13(?:\s.*)?', version) is None:
                raise RuntimeError('cached PostgreSQL16.13 required')
        env.update(REHEARSAL_SOURCE_URL=urls[0], REHEARSAL_TARGET_URL=urls[1])
        phase = 'prepare-freeze'
        run([str(binary), '-mode', 'prepare', '-out', str(out)], timeout=300)
        checkpoint = json.loads((out / 'cutover-checkpoint.json').read_text())
        checkpoint_hash = sha256(out / 'cutover-checkpoint.json')
        report['checkpointSha256'] = checkpoint_hash
        report['sourceIdentity'] = checkpoint['source']
        report['targetIdentity'] = checkpoint['target']
        def sql_check(mode):
            for attempt in attempts:
                owned(attempt)
            run([str(binary), '-mode', mode, '-out', str(out), '-checkpoint-sha256', checkpoint_hash], timeout=300)
        phase = 'before-transfer'
        sql_check('before-transfer')
        phase = 'final-transfer-dump'
        dump = out / 'final-transfer.dump'
        with dump.open('xb') as f:
            docker(['exec', attempts[0]['confirmedID'], 'pg_dump', '--host', '127.0.0.1', '--username', ADMIN,
                    '--dbname', DATABASE, '--format=custom'], stdout=f)
            f.flush()
            os.fsync(f.fileno())
        if not 1024 < dump.stat().st_size <= 128 * 1024 * 1024:
            raise RuntimeError('bounded nonempty final transfer dump required')
        report['transferDump'] = {'bytes': dump.stat().st_size, 'sha256': sha256(dump), 'kind': 'local-final-transfer-artifact-not-PITR'}
        truncated = out / 'intentionally-truncated.dump'
        with dump.open('rb') as f, truncated.open('xb') as g:
            g.write(f.read(dump.stat().st_size - 64))
            g.flush()
            os.fsync(g.fileno())
        restore = ['exec', '-i', attempts[1]['confirmedID'], 'pg_restore', '--host', '127.0.0.1',
                   '--username', ADMIN, '--role=aggro_migrator', '--dbname', DATABASE,
                   '--single-transaction', '--exit-on-error', '--no-owner', '--verbose']
        phase = 'validate-truncated-archive-toc'
        with truncated.open('rb') as f:
            toc = docker(['exec', '-i', attempts[1]['confirmedID'], 'pg_restore', '--list'], stdin=f).stdout
        if b'TABLE DATA' not in toc:
            raise RuntimeError('complete custom archive TOC with table data required')
        with (out / 'truncated-archive-toc.txt').open('xb') as toc_file:
            toc_file.write(toc)
            toc_file.flush()
            os.fsync(toc_file.fileno())
        def guard_transfer(scenario):
            for attempt in attempts:
                owned(attempt)
            cp = run([str(binary), '-mode', 'guard-transfer', '-out', str(out),
                      '-checkpoint-sha256', checkpoint_hash], timeout=120)
            guard = json.loads(cp.stdout)
            if guard.get('checkpointSha256') != checkpoint_hash or guard.get('sourceRestartAllowed') is not False:
                raise RuntimeError('fresh transfer guard differs from immutable checkpoint')
            write_json(out / (scenario + '-native-guard.json'), guard)
        phase = 'interrupted-transfer-negative'
        for attempt in attempts:
            owned(attempt)
        write_json(out / 'interrupted-transfer-intent.json', target_write_intent(
            checkpoint_hash, 'interrupted-transfer', checkpoint['source'], checkpoint['target']))
        guard_transfer('interrupted-transfer')
        with truncated.open('rb') as f:
            cp = docker(restore, stdin=f, check=False)
        if cp.returncode == 0:
            raise RuntimeError('intentionally truncated transfer unexpectedly succeeded')
        if b'creating TABLE ' not in cp.stderr or b'processing data for table' not in cp.stderr:
            raise RuntimeError('interrupted restore did not prove SQL and table-data work after TOC')
        write_json(out / 'interrupted-transfer-terminal.json', {'scenario': 'interrupted-transfer',
                   'terminalExit': cp.returncode, 'archiveSha256': sha256(truncated),
                   'readableCompleteTOC': True, 'nativeTableCreationAndDataProcessingObserved': True, 'sourceRestartAllowed': False})
        sql_check('interrupted-transfer')
        # This is the second explicitly planned fixture scenario, not an automatic
        # retry. It is reached only after terminal failure plus native empty-target
        # reconciliation. Any unknown/nonempty state aborts before this intent.
        phase = 'planned-full-transfer'
        write_json(out / 'planned-full-transfer-intent.json', target_write_intent(
            checkpoint_hash, 'planned-full-transfer', checkpoint['source'], checkpoint['target']))
        for attempt in attempts:
            owned(attempt)
        guard_transfer('planned-full-transfer')
        with dump.open('rb') as f:
            docker(restore, stdin=f)
        phase = 'verified-transfer-and-target-lineage'
        sql_check('verified-transfer')
        result = json.loads((out / 'verified-transfer.json').read_text())
        if (result.get('sourceRestartAllowed') is not False
                or result.get('rollbackDisposition') != 'preserve-both-and-reconcile'
                or result.get('targetWriteState') != 'writes-since-handoff'
                or result.get('commitAcknowledged') is not False
                or result.get('productionCutoverQualified') is not False):
            raise RuntimeError('final local receipt violates rollback/qualification boundary')
        if result.get('verifiedArchiveRecords') != 4:
            raise RuntimeError('all four restored original archive payloads must be verified')
        report['verifiedTransferSha256'] = sha256(out / 'verified-transfer.json')
        report['statesPreservedThroughRollbackRefusal'] = True
        report['passed'] = True
    except (OSError, ValueError, RuntimeError, subprocess.TimeoutExpired) as exc:
        report['failurePhase'] = phase
        report['error'] = str(exc)
    finally:
        # A new independent bounded cleanup deadline is used after work cancellation.
        # Unknown create acknowledgements never become an absence claim from name404.
        for sig in handlers:
            signal.signal(sig, signal.SIG_IGN)
        cleanup_end = time.monotonic() + CLEANUP_SECONDS
        for attempt in reversed(attempts):
            receipt = {'name': attempt['name'], 'removed': False, 'reconciliationRequired': False}
            try:
                candidate = attempt['confirmedID']
                if candidate is None and Path(attempt['cidfile']).exists():
                    value = Path(attempt['cidfile']).read_text().strip()
                    if re.fullmatch(ID, value):
                        candidate = value
                remaining = cleanup_end - time.monotonic()
                if remaining <= 0:
                    raise RuntimeError('bounded cleanup deadline exceeded')
                prefix = ['docker', '--config', str(out / 'docker-config'), '--host', endpoint]
                lookup = candidate or attempt['name']
                probe = subprocess.run(prefix + ['inspect', '--format', '{{json .}}', lookup],
                                       env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                       timeout=min(10, remaining), check=False)
                if probe.returncode:
                    exact_absent = b'no such object' in probe.stderr.lower()
                    receipt.update(removed=bool(attempt['confirmedID'] and exact_absent),
                                   reconciliationRequired=not bool(attempt['confirmedID'] and exact_absent),
                                   pointInTimeAbsent=exact_absent)
                else:
                    obj = json.loads(probe.stdout)
                    cid = validate_owned(obj, attempt, image)
                    if candidate is not None and cid != candidate:
                        raise RuntimeError('creation CID evidence differs; refusing deletion')
                    remaining = cleanup_end - time.monotonic()
                    if remaining <= 0:
                        raise RuntimeError('bounded cleanup deadline exceeded')
                    cp = subprocess.run(prefix + ['rm', '--force', cid], env=env, stdout=subprocess.PIPE,
                                        stderr=subprocess.PIPE, timeout=min(20, remaining), check=False)
                    remaining = cleanup_end - time.monotonic()
                    if remaining <= 0:
                        raise RuntimeError('bounded cleanup deadline exceeded')
                    check = subprocess.run(prefix + ['inspect', '--format', '{{.Id}}', cid],
                                           env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                           timeout=min(10, remaining), check=False)
                    receipt.update(id=cid, removeExit=cp.returncode,
                                   removed=check.returncode != 0 and b'no such object' in check.stderr.lower())
            except (OSError, ValueError, TypeError, RuntimeError, subprocess.TimeoutExpired) as exc:
                receipt['error'] = str(exc)
                receipt['reconciliationRequired'] = True
            if not receipt['removed']:
                receipt['reconciliationRequired'] = True
                report['passed'] = False
            report['cleanup'].append(receipt)
        report['completedAt'] = datetime.now(timezone.utc).isoformat()
        report['elapsedSeconds'] = time.monotonic() - started
        report['artifacts'] = {str(p.relative_to(out)): {'sha256': sha256(p), 'bytes': p.stat().st_size}
                               for p in out.rglob('*') if p.is_file() and p.name != 'commands.log'}
        log.close()
        write_json(out / 'run.json', report)
        for sig, handler in handlers.items():
            signal.signal(sig, handler)
    print(json.dumps({'passed': report['passed'], 'evidence': str(out / 'run.json'),
                      'productionCutoverQualified': False}))
    return 0 if report['passed'] else 1


if __name__ == '__main__':
    raise SystemExit(main())
