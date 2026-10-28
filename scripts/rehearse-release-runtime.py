#!/usr/bin/env python3
"""Exercise cached release images in one disposable, egress-free loopback namespace.

No cloud/registry client, image build/pull, host port, production configuration,
or external SQL/provider target is accepted. See docs/local-release-runtime.md.
"""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import signal
import stat
import subprocess
import time
from urllib.parse import urlsplit
import uuid

ROOT = Path(__file__).resolve().parents[1]
ISSUE = 'NFT-321'
KIND = 'aggro.pro/local-rehearsal'
RUN = 'aggro.pro/rehearsal-run'
ROLE = 'aggro.pro/rehearsal-role'
TTL = 600
CLEANUP_TTL = 90
OUTPUT_LIMIT = 1024 * 1024
CID = r'[0-9a-f]{64}'
IMAGE = r'sha256:' + CID
SERVICES = {'public-api': 'api', 'continuous-worker': 'worker', 'admin-console': 'admin'}
ARTIFACT_PROVENANCE = {
    'NFT314FinalLocalReleaseArtifacts': 'org.aggro.nft314.',
    'NFT338FinalLocalReleaseArtifacts': 'org.aggro.nft338.',
}


class Refused(RuntimeError):
    """Only fixed, non-sensitive messages may enter persisted diagnostics."""


def require(ok, message):
    if not ok:
        raise Refused(message)


def pairs(rows):
    value = {}
    for key, item in rows:
        require(key not in value, 'duplicate JSON field')
        value[key] = item
    return value


def parse(raw):
    return json.loads(raw, object_pairs_hook=pairs,
                      parse_constant=lambda _: (_ for _ in ()).throw(Refused('nonfinite JSON')))


def private_json(path):
    before = path.lstat()
    require(stat.S_ISREG(before.st_mode) and not before.st_mode & 0o077
            and 0 < before.st_size <= OUTPUT_LIMIT, 'private bounded regular input required')
    descriptor = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    with os.fdopen(descriptor, 'rb') as stream:
        opened = os.fstat(stream.fileno())
        require((before.st_dev, before.st_ino) == (opened.st_dev, opened.st_ino), 'input replaced')
        data = stream.read(OUTPUT_LIMIT + 1)
        after = os.fstat(stream.fileno())
    require(len(data) == before.st_size and (opened.st_size, opened.st_mtime_ns, opened.st_ctime_ns)
            == (after.st_size, after.st_mtime_ns, after.st_ctime_ns), 'input changed')
    return parse(data), {'path': str(path), 'bytes': len(data), 'sha256': hashlib.sha256(data).hexdigest()}


def write(path, value):
    data = (json.dumps(value, indent=2, sort_keys=True, allow_nan=False) + '\n').encode()
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, 'wb') as stream:
        stream.write(data)
        stream.flush()
        os.fsync(stream.fileno())
    fd = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
    return {'path': str(path), 'bytes': len(data), 'sha256': hashlib.sha256(data).hexdigest()}


def base_env():
    return {key: os.environ[key] for key in ('PATH', 'HOME', 'TMPDIR') if key in os.environ}


def artifact_label_prefix(kind):
    require(isinstance(kind, str) and kind in ARTIFACT_PROVENANCE,
            'unsupported release artifact provenance')
    return ARTIFACT_PROVENANCE[kind]


def validate_artifacts(value):
    require(isinstance(value, dict), 'release artifact scope differs')
    artifact_label_prefix(value.get('kind'))
    require(re.fullmatch(r'[0-9a-f]{40}', value.get('sourceRevision', ''))
            and set(value.get('images', {})) == set(SERVICES), 'release artifact scope differs')
    for name, command in SERVICES.items():
        item = value['images'][name]
        require(re.fullmatch(IMAGE, item.get('localImageId', ''))
                and re.fullmatch(IMAGE, item.get('localConfigDigest', ''))
                and item.get('platform') == 'linux/amd64'
                and item.get('entrypoint') == ['/backend'] and item.get('cmd') == [command]
                and item.get('user') == '65532:65532'
                and item.get('publishedManifest') is None,
                'release artifact is not a verified local runtime image')


def image_identity(obj, expected, target, revision, artifact_kind):
    prefix = artifact_label_prefix(artifact_kind)
    config = obj.get('Config') or {}
    labels = config.get('Labels') or {}
    descriptor = obj.get('Descriptor') or {}
    require(obj.get('Id') == expected['localImageId'] and obj.get('Os') == 'linux'
            and obj.get('Architecture') == 'amd64'
            and config.get('User') == '65532:65532' and config.get('Entrypoint') == ['/backend']
            and config.get('Cmd') == [SERVICES[target]]
            and labels.get(prefix + 'source-revision') == revision
            and labels.get(prefix + 'target') == target
            and not any(key.startswith(other) for other in ARTIFACT_PROVENANCE.values()
                        if other != prefix for key in labels)
            and descriptor.get('annotations', {}).get('config.digest') == expected['localConfigDigest'],
            'actual local image differs from frozen release identity')
    require(not config.get('Volumes') and not config.get('OnBuild'), 'runtime image contains unexpected volume or build trigger')


def validate_check(value, phase):
    require(isinstance(value, dict) and type(value.get('schemaVersion')) is int and value['schemaVersion'] == 1
            and value.get('kind') == 'LocalActualImageRuntimeCheck' and value.get('phase') == phase
            and type(value.get('passed')) is bool and value.get('localOnly') is True
            and value.get('runtimeMode') == 'legacy-loopback'
            and all(value.get(key) is False for key in ('nativeQualified', 'physicalClosureQualified', 'billingKnown', 'cutoverAuthorized')),
            'fixture phase or local qualification boundaries differ')
    checks = value.get('checks')
    require(isinstance(checks, list) and len(checks) <= 32
            and all(isinstance(item, dict) and isinstance(item.get('name'), str)
                    and len(item['name']) <= 100 and type(item.get('passed')) is bool for item in checks),
            'fixture assertion structure differs')
    code = value.get('code')
    require(isinstance(code, str) and re.fullmatch(r'[a-z-]{1,80}', code), 'fixture result code is invalid')
    require(not value['passed'] or (checks and code == 'none' and all(item['passed'] for item in checks)),
            'fixture success contradicts its assertions')


def owned(obj, intent, run_id):
    labels = (obj.get('Config') or {}).get('Labels') or {}
    cid = obj.get('Id', '')
    require(re.fullmatch(CID, cid) and obj.get('Name') == '/' + intent['name']
            and obj.get('Image') == intent['image']
            and labels.get(KIND) == ISSUE and labels.get(RUN) == run_id
            and labels.get(ROLE) == intent['role']
            and (intent.get('id') is None or cid == intent['id']),
            'owned container identity differs; refusing mutation')
    return cid


def isolation(obj, network, readonly, *, fixture_path=None, postgres=False):
    host = obj.get('HostConfig') or {}
    require(host.get('NetworkMode') == network and host.get('Privileged') is False
            and host.get('ReadonlyRootfs') is readonly and not host.get('PortBindings')
            and not host.get('PublishAllPorts') and not host.get('Links')
            and not host.get('Devices') and not host.get('VolumesFrom')
            and not host.get('DeviceRequests') and not host.get('PidMode')
            and host.get('IpcMode') in ('', None, 'private')
            and host.get('RestartPolicy', {}).get('Name') == 'no',
            'container network or host isolation differs')
    ports = (obj.get('NetworkSettings') or {}).get('Ports') or {}
    require(isinstance(ports, dict) and all(not bindings for bindings in ports.values()), 'host ports are forbidden')
    require(host.get('Memory') == 512 * 1024 * 1024 and host.get('MemorySwap') == 512 * 1024 * 1024
            and host.get('NanoCpus') == 1000000000 and host.get('PidsLimit') == 128,
            'actual container resource bounds differ')
    require(host.get('LogConfig') == {'Type': 'local', 'Config': {
        'max-size': '1m', 'max-file': '1', 'compress': 'false'}}, 'actual bounded local log policy differs')
    require(not host.get('Binds') and not host.get('CapAdd'), 'unexpected host bind or added capability')
    require((host.get('CapDrop') or []) == (['ALL'] if readonly else [])
            and (host.get('SecurityOpt') or []) == (['no-new-privileges:true'] if readonly else []),
            'actual container capability/security policy differs')
    require(not readonly or obj.get('Config', {}).get('User') == '65532:65532', 'actual runtime user differs')
    tmpfs = ({'/var/lib/postgresql/data': 'rw,size=384m', '/var/run/postgresql': 'rw,size=8m'} if postgres else
             {'/var/lib/postgresql/data': 'rw,size=1m'} if fixture_path is not None else {})
    require((host.get('Tmpfs') or {}) == tmpfs, 'actual tmpfs bounds or destinations differ')
    declared = host.get('Mounts') or []
    if fixture_path is None:
        require(not declared, 'unexpected declared mount')
    else:
        require(len(declared) == 1 and declared[0].get('Type') == 'bind'
                and declared[0].get('Source') == str(fixture_path)
                and declared[0].get('Target') == '/fixture' and declared[0].get('ReadOnly') is True,
                'declared fixture mount differs')
    bind_seen = False
    for mount in obj.get('Mounts') or []:
        if mount.get('Type') == 'tmpfs':
            require(mount.get('Destination') in tmpfs, 'unexpected runtime tmpfs mount')
        elif mount.get('Type') == 'bind':
            require(fixture_path is not None and not bind_seen
                    and mount.get('Source') == str(fixture_path) and mount.get('Destination') == '/fixture'
                    and mount.get('RW') is False and mount.get('Propagation') in ('', None, 'rprivate'),
                    'actual fixture bind mount differs')
            bind_seen = True
        else:
            raise Refused('unexpected volume or runtime mount')
    require(bind_seen == (fixture_path is not None), 'fixture bind mount is missing')


def run_bounded(argv, env, timeout):
    """Kill/reap the whole CLI process group on clock or output overflow."""
    require(timeout > 0, 'bounded operation deadline expired')
    process = None
    selector = None
    output = [bytearray(), bytearray()]
    deadline = time.monotonic() + timeout
    completed = False
    try:
        process = subprocess.Popen(argv, cwd=ROOT, env=env, stdin=subprocess.DEVNULL,
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True)
        selector = selectors.DefaultSelector()
        for index, pipe in enumerate((process.stdout, process.stderr)):
            selector.register(pipe, selectors.EVENT_READ, index)
        while selector.get_map():
            remaining = deadline - time.monotonic()
            require(remaining > 0, 'bounded subprocess deadline exceeded')
            for key, _ in selector.select(min(remaining, 0.25)):
                chunk = os.read(key.fd, 65536)
                if not chunk:
                    selector.unregister(key.fileobj)
                    key.fileobj.close()
                    continue
                output[key.data].extend(chunk)
                require(len(output[key.data]) <= OUTPUT_LIMIT, 'bounded subprocess output exceeded')
        remaining = deadline - time.monotonic()
        require(remaining > 0, 'bounded subprocess deadline exceeded')
        code = process.wait(timeout=remaining)
        completed = True
        return subprocess.CompletedProcess(argv, code, bytes(output[0]), bytes(output[1]))
    finally:
        if selector is not None:
            selector.close()
        if process is not None and (not completed or process.poll() is None):
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            if process.poll() is None:
                process.wait(timeout=3)
        for pipe in (() if process is None else (process.stdout, process.stderr)):
            if pipe and not pipe.closed:
                pipe.close()


class Rehearsal:
    def __init__(self, out, artifacts):
        self.out, self.artifacts = out, artifacts
        self.run_id = uuid.uuid4().hex
        self.deadline = time.monotonic() + TTL
        self.endpoint = None
        self.env = base_env()
        self.intents = []
        self.phase = 'preflight'
        self.events = (out / 'commands.jsonl').open('x', encoding='utf-8')
        os.chmod(out / 'commands.jsonl', 0o600)
        self.report = {'kind': 'LocalReleaseRuntimeRehearsal', 'schemaVersion': 1,
                       'issue': ISSUE, 'runId': self.run_id,
                       'startedAt': datetime.now(timezone.utc).isoformat(),
                       'ttlSeconds': TTL, 'cleanupTtlSeconds': CLEANUP_TTL,
                       'localOnly': True, 'passed': False, 'cloudResourcesCreated': 0,
                       'nativeCloudSqlOrCloudRunQualified': False, 'providerQualified': False,
                       'targetProfilesQualified': False, 'fundingApproved': False,
                       'imagePublicationPerformed': False, 'cutoverAuthorized': False,
                       'retirementAuthorized': False, 'sharedCachesPruned': False,
                       'preparedImagesRetained': True, 'checks': {}, 'containers': [], 'cleanup': []}

    def invoke(self, argv, operation, timeout=15, check=True, env=None, until=None):
        bound = min(timeout, (self.deadline if until is None else until) - time.monotonic())
        require(bound > 0, 'rehearsal operation lifetime exceeded')
        self.events.write(json.dumps({'operation': operation, 'phase': self.phase, 'timeoutSeconds': round(bound, 3)}) + '\n')
        self.events.flush()
        result = run_bounded(argv, self.env if env is None else env, bound)
        self.events.write(json.dumps({'operation': operation, 'exitCode': result.returncode}) + '\n')
        self.events.flush()
        require(not check or result.returncode == 0, 'bounded local operation failed')
        return result

    def docker(self, args, operation, **kwargs):
        require(self.endpoint is not None, 'local Docker endpoint is not verified')
        return self.invoke(['docker', '--host', self.endpoint, *args], operation, **kwargs)

    def inspect(self, reference, operation='container-readback', **kwargs):
        result = self.docker(['inspect', '--format', '{{json .}}', reference], operation, **kwargs)
        return parse(result.stdout) if result.returncode == 0 else None

    def create(self, role, image, network, *, command=None, environment=None, readonly=True, fixture=False):
        name = 'aggro-nft321-' + self.run_id[:12] + '-' + role
        intent = {'name': name, 'role': role, 'image': image, 'networkMode': network,
                  'id': None, 'readonlyRootfs': readonly, 'fixture': fixture}
        # No environment, password/hash, cookie, SQL URL or raw argv in journals.
        write(self.out / ('create-' + role + '.json'), dict(intent, runId=self.run_id, kindLabel=ISSUE))
        self.intents.append(intent)
        args = ['create', '--pull=never', '--name', name, '--network', network, '--restart=no',
                '--label', KIND + '=' + ISSUE, '--label', RUN + '=' + self.run_id,
                '--label', ROLE + '=' + role, '--cpus', '1', '--memory', '512m',
                '--memory-swap', '512m', '--pids-limit', '128',
                '--log-driver', 'local', '--log-opt', 'max-size=1m', '--log-opt', 'max-file=1',
                '--log-opt', 'compress=false']
        if readonly:
            args += ['--read-only', '--cap-drop=ALL', '--security-opt', 'no-new-privileges:true', '--user', '65532:65532']
        if role == 'postgres':
            args += ['--tmpfs', '/var/lib/postgresql/data:rw,size=384m', '--tmpfs', '/var/run/postgresql:rw,size=8m']
        elif fixture:
            args += ['--mount', 'type=bind,source=' + str(self.out / 'release-rehearsal') + ',target=/fixture,readonly',
                     '--tmpfs', '/var/lib/postgresql/data:rw,size=1m', '--entrypoint', '/fixture']
        else:
            args += ['--platform', 'linux/amd64']
        for key, value in sorted((environment or {}).items()):
            args += ['--env', key + '=' + value]
        args += [image, *(command or [])]
        result = self.docker(args, 'create-' + role, timeout=30)
        cid = result.stdout.decode('ascii').strip()
        require(re.fullmatch(CID, cid), 'created container ID is malformed')
        intent['id'] = cid
        obj = self.inspect(cid)
        owned(obj, intent, self.run_id)
        isolation(obj, network, readonly, fixture_path=(self.out / 'release-rehearsal') if fixture else None,
                  postgres=role == 'postgres')
        require(obj.get('State', {}).get('Status') == 'created', 'container unexpectedly started before journal')
        snapshot = {key: obj.get(key) for key in ('Id', 'Name', 'Image', 'Created', 'State')}
        snapshot['labels'] = obj['Config']['Labels']
        snapshot['hostConfig'] = {key: obj['HostConfig'].get(key) for key in (
            'NetworkMode', 'ReadonlyRootfs', 'Privileged', 'Memory', 'MemorySwap', 'NanoCpus',
            'PidsLimit', 'PortBindings', 'RestartPolicy', 'CapDrop', 'SecurityOpt', 'Binds', 'Mounts', 'Tmpfs', 'LogConfig')}
        write(self.out / ('identity-' + role + '.json'), snapshot)
        self.report['containers'].append(dict(intent))
        return intent

    def start(self, intent):
        obj = self.inspect(intent['id'])
        owned(obj, intent, self.run_id)
        isolation(obj, intent['networkMode'], intent['readonlyRootfs'],
                  fixture_path=(self.out / 'release-rehearsal') if intent['fixture'] else None,
                  postgres=intent['role'] == 'postgres')
        write(self.out / ('start-' + intent['role'] + '.json'), {'id': intent['id'], 'runId': self.run_id})
        result = self.docker(['start', intent['id']], 'start-' + intent['role'], check=False)
        if result.returncode:
            # This fixed Docker control call receives only our owned ID. Never
            # capture general argv/env, docker logs, or application output here.
            diagnostic = {'id': intent['id'], 'runId': self.run_id, 'exitCode': result.returncode,
                          'stderrUtf8': result.stderr[:8192].decode('utf-8', errors='replace'),
                          'stderrTruncated': len(result.stderr) > 8192, 'stateKnown': False}
            try:
                failed = self.inspect(intent['id'], check=False)
                if failed is not None:
                    owned(failed, intent, self.run_id)
                    state = failed.get('State') or {}
                    diagnostic['state'] = {key: state.get(key) for key in (
                        'Status', 'Running', 'ExitCode', 'OOMKilled', 'StartedAt', 'FinishedAt')}
                    diagnostic['state']['Error'] = str(state.get('Error', ''))[:8192]
                    diagnostic['stateKnown'] = True
            except (Refused, OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError):
                pass
            write(self.out / ('start-failure-' + intent['role'] + '.json'), diagnostic)
            raise Refused('owned local container start failed; inspect its private start diagnostic')

    def wait_exit(self, intent, timeout=60, expected=0):
        result = self.docker(['wait', intent['id']], 'wait-' + intent['role'], timeout=timeout)
        code = int(result.stdout.strip())
        require(code == expected, 'fixture or migration exit differs from expectation')
        write(self.out / ('exit-' + intent['role'] + '.json'), {'id': intent['id'], 'actualExit': code, 'expectedExit': expected})

    def helper(self, args, timeout=20, check=True):
        return self.docker(['exec', self.fixture['id'], '/fixture', *args],
                           'helper-' + '-'.join(args), timeout=timeout, check=check)

    def check(self, phase, timeout=100):
        self.phase = phase
        result = self.helper(['check', phase], timeout=timeout, check=False)
        value = parse(result.stdout)
        validate_check(value, phase)
        self.report['checks'][phase] = write(self.out / ('check-' + phase + '.json'), value)
        require(result.returncode == 0 and value['passed'], 'local runtime phase did not pass')
        return value

    def fault(self, worker, reason):
        owned(self.inspect(worker['id']), worker, self.run_id)
        write(self.out / ('fault-' + reason + '.json'), {'id': worker['id'], 'signal': 'SIGKILL', 'runId': self.run_id})
        self.docker(['kill', '--signal', 'KILL', worker['id']], 'kill-' + reason)
        obj = self.inspect(worker['id'])
        owned(obj, worker, self.run_id)
        require(obj.get('State', {}).get('Running') is False, 'worker has not stopped after fault')

    def cleanup(self):
        self.phase = 'cleanup'
        until = time.monotonic() + CLEANUP_TTL
        for intent in reversed(self.intents):
            result = {'role': intent['role'], 'name': intent['name'], 'removed': False}
            try:
                # Reconcile the exact pre-journaled name even when create timed out.
                probe = self.docker(['inspect', '--format', '{{json .}}', intent['name']],
                                    'cleanup-identity', check=False, until=until)
                if probe.returncode:
                    require(b'no such object' in probe.stderr.lower(), 'owned container lookup is unknown')
                    if intent['id'] is None:
                        result['creationOutcomeUnknown'] = True
                        raise Refused('uncertain creation needs exact reconciliation')
                    absent = self.docker(['inspect', intent['id']], 'cleanup-absence', check=False, until=until)
                    require(absent.returncode and b'no such object' in absent.stderr.lower(), 'exact container absence is unknown')
                else:
                    obj = parse(probe.stdout)
                    cid = owned(obj, intent, self.run_id)
                    intent['id'] = cid
                    self.docker(['rm', '--force', cid], 'remove-exact-owned', timeout=20, until=until)
                    absent = self.docker(['inspect', cid], 'cleanup-absence', check=False, until=until)
                    require(absent.returncode and b'no such object' in absent.stderr.lower(), 'exact container absence is unknown')
                result.update(id=intent['id'], removed=True, absenceVerified=True)
            except (Refused, OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError):
                result['reconciliationRequired'] = True
                self.report['passed'] = False
            self.report['cleanup'].append(result)

    def execute(self):
        try:
            require('DOCKER_HOST' not in os.environ and 'DOCKER_CONTEXT' not in os.environ
                    and 'DOCKER_CONFIG' not in os.environ, 'ambient Docker routing/config overrides are forbidden')
            context = self.invoke(['docker', 'context', 'show'], 'docker-context').stdout.decode().strip()
            require(re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,127}', context), 'invalid Docker context')
            endpoint = parse(self.invoke(['docker', 'context', 'inspect', '--format', '{{json .Endpoints.docker.Host}}', context], 'docker-endpoint').stdout)
            address = urlsplit(endpoint)
            require(address.scheme == 'unix' and not address.netloc and not address.query and not address.fragment
                    and endpoint == 'unix://' + address.path and Path(address.path).is_absolute()
                    and stat.S_ISSOCK(Path(address.path).stat().st_mode), 'only a verified local Unix Docker socket is allowed')
            self.endpoint = endpoint
            docker_config = self.out / 'docker-config'
            docker_config.mkdir(mode=0o700)
            (docker_config / 'config.json').write_text('{}\n')
            os.chmod(docker_config / 'config.json', 0o600)
            self.env['DOCKER_CONFIG'] = str(docker_config)
            artifacts, binding = private_json(self.artifacts)
            validate_artifacts(artifacts)
            self.report.update(artifacts=binding, applicationSourceRevision=artifacts['sourceRevision'],
                               applicationArtifactKind=artifacts['kind'],
                               applicationProvenanceLabelPrefix=artifact_label_prefix(artifacts['kind']),
                               dockerEndpoint=endpoint)
            for name, item in artifacts['images'].items():
                obj = parse(self.docker(['image', 'inspect', '--platform', 'linux/amd64', '--format', '{{json .}}', item['localImageId']], 'release-image-' + name).stdout)
                image_identity(obj, item, name, artifacts['sourceRevision'], artifacts['kind'])
            pg = parse(self.docker(['image', 'inspect', '--format', '{{json .}}', 'postgres:16.13'], 'cached-postgres').stdout)
            pg_image = pg.get('Id', '')
            require(re.fullmatch(IMAGE, pg_image) and pg.get('Os') == 'linux' and pg.get('Architecture') in ('arm64', 'amd64'), 'cached PostgreSQL platform differs')
            require(set((pg.get('Config') or {}).get('Volumes') or {}) == {'/var/lib/postgresql/data'},
                    'cached PostgreSQL image declares an unexpected persistent mount')
            self.report.update(postgresImageId=pg_image, fixtureArchitecture=pg['Architecture'])
            go = os.environ.get('REHEARSAL_GO') or shutil.which('go')
            require(go, 'offline Go toolchain is required')
            build_env = base_env()
            for key in ('GOCACHE', 'GOMODCACHE', 'GOPATH', 'GOROOT'):
                if key in os.environ:
                    build_env[key] = os.environ[key]
            build_env.update(GOENV='off', GOPROXY='off', GOSUMDB='off', GOVCS='*:off',
                             GOTOOLCHAIN='local', GOWORK='off', GOFLAGS='', CGO_ENABLED='0', GOOS='linux', GOARCH=pg['Architecture'])
            self.phase = 'build-helper'
            self.report['goVersion'] = self.invoke([go, 'version'], 'go-version', env=build_env).stdout.decode().strip()
            revision = self.invoke(['git', 'rev-parse', 'HEAD'], 'harness-revision').stdout.decode().strip()
            require(re.fullmatch(r'[0-9a-f]{40}', revision), 'harness source revision is malformed')
            self.report['harnessSourceRevision'] = revision
            self.report['harnessSourceDirty'] = bool(self.invoke(['git', 'status', '--porcelain'], 'harness-source-status').stdout)
            source_files = [Path(__file__), Path(__file__).with_name('test_rehearse_release_runtime.py'), ROOT / 'backend/go.mod', ROOT / 'backend/go.sum']
            for relative in ('backend/internal/releaserehearsal', 'backend/cmd/release-rehearsal'):
                source_files += sorted((ROOT / relative).glob('*.go'))
            self.report['helperAndHarnessSourceHashes'] = {str(path.relative_to(ROOT)): hashlib.sha256(path.read_bytes()).hexdigest() for path in source_files}
            self.invoke([go, '-C', 'backend', 'build', '-mod=readonly', '-trimpath', '-o', str(self.out / 'release-rehearsal'), './cmd/release-rehearsal'],
                        'build-fixed-helper', timeout=180, env=build_env)
            os.chmod(self.out / 'release-rehearsal', 0o555)
            self.report['helperBinarySha256'] = hashlib.sha256((self.out / 'release-rehearsal').read_bytes()).hexdigest()
            self.phase = 'start-postgres'
            pg_intent = self.create('postgres', pg_image, 'none', readonly=False,
                                    environment={'POSTGRES_HOST_AUTH_METHOD': 'trust', 'POSTGRES_USER': 'aggro_rehearsal_admin', 'POSTGRES_DB': 'postgres'},
                                    command=['-c', 'listen_addresses=127.0.0.1', '-c', 'max_connections=150', '-c', 'shared_buffers=64MB'])
            self.start(pg_intent)
            ready_until = min(self.deadline, time.monotonic() + 45)
            while True:
                result = self.docker(['exec', pg_intent['id'], 'pg_isready', '-h', '127.0.0.1', '-U', 'aggro_rehearsal_admin', '-d', 'postgres'], 'pg-tcp-ready', check=False)
                if result.returncode == 0:
                    break
                require(time.monotonic() < ready_until, 'PostgreSQL TCP readiness deadline exceeded')
                time.sleep(0.25)
            version = self.docker(['exec', pg_intent['id'], 'postgres', '--version'], 'pg-version').stdout.decode().strip()
            require(re.fullmatch(r'postgres \(PostgreSQL\) 16\.13(?: \([^\r\n]*\))?', version), 'PostgreSQL16.13 is required')
            network = 'container:' + pg_intent['id']
            bootstrap = self.create('bootstrap', pg_image, network, fixture=True, command=['bootstrap'])
            self.start(bootstrap)
            self.wait_exit(bootstrap, 45)
            def env(role, **extra):
                return {'RUNTIME_PLATFORM': 'legacy', 'DATABASE_URL': 'postgres://' + role + '@127.0.0.1:5432/aggro_rehearsal',
                        'DATABASE_MAX_CONNECTIONS': '2', 'GOMEMLIMIT': '384MiB', 'RUNTIME_STARTUP_TIMEOUT_SECONDS': '15',
                        'HTTP_DRAIN_TIMEOUT_SECONDS': '5', **extra}
            api_image = artifacts['images']['public-api']['localImageId']
            migrate = self.create('migrate', api_image, network, command=['migrate'], environment=env('aggro_migrator', DATABASE_MAX_CONNECTIONS='1'))
            self.start(migrate)
            self.wait_exit(migrate, 60)
            self.fixture = self.create('fixture', pg_image, network, fixture=True, command=['serve'])
            self.start(self.fixture)
            config_until = min(self.deadline, time.monotonic() + 40)
            while True:
                config_result = self.helper(['config'], check=False)
                if config_result.returncode == 0:
                    fixture_config = parse(config_result.stdout)
                    break
                require(time.monotonic() < config_until, 'fixture startup deadline exceeded')
                time.sleep(0.25)
            password_hash = fixture_config.get('consolePasswordHash', '')
            require(isinstance(password_hash, str) and password_hash.startswith('$argon2id$') and len(password_hash) < 512, 'synthetic console hash missing')
            common_provider = {'OGMIOS_URL': 'ws://127.0.0.1:18337', 'KUPO_URL': 'http://127.0.0.1:18337', 'KOIOS_URL': 'http://127.0.0.1:18337', 'NETWORK': 'mainnet', 'HISTORY_SOURCE': 'ogmios', 'MEDIA_BUCKET': ''}
            api = self.create('api', api_image, network, environment=env('aggro_api', LISTEN='127.0.0.1:18080', API_ORIGIN='http://127.0.0.1:18080', STOREFRONT_ORIGIN='http://127.0.0.1:18082', **common_provider))
            console = self.create('console', artifacts['images']['admin-console']['localImageId'], network,
                                  environment=env('aggro_console_web', LISTEN='127.0.0.1:18081', CONSOLE_DEV_LOOPBACK='true', CONSOLE_ORIGIN='http://127.0.0.1:18081', CONSOLE_PASSWORD_HASH=password_hash))
            collector = self.create('collector', artifacts['images']['admin-console']['localImageId'], network, command=['admin-collector'],
                                    environment=env('aggro_console_collector', DATABASE_MAX_CONNECTIONS='1'))
            worker_env = env('aggro_indexer', DATABASE_MAX_CONNECTIONS='4', **common_provider)
            def worker(role):
                value = self.create(role, artifacts['images']['continuous-worker']['localImageId'], network, environment=worker_env)
                self.start(value)
                return value
            self.start(api)
            self.start(console)
            self.start(collector)
            first = worker('worker-1')
            self.check('ready', 45)
            self.check('initial', 90)
            self.fault(first, 'worker-crash')
            self.check('crashed', 20)
            second = worker('worker-2')
            self.check('failed', 150)
            self.wait_exit(second, 30, expected=1)
            recovered = worker('worker-3')
            self.check('restarted', 220)
            self.phase = 'sql-disconnect'
            write(self.out / 'fault-sql-disconnect.json', {'runId': self.run_id, 'scope': 'only exact fixture application-role sessions; not server crash recovery'})
            disconnect_result = self.helper(['disconnect-sql'], check=False)
            disconnect = parse(disconnect_result.stdout)
            validate_check(disconnect, 'disconnect-sql')
            self.report['checks']['sqlDisconnect'] = write(self.out / 'sql-disconnect.json', disconnect)
            require(disconnect_result.returncode == 0 and disconnect['passed'], 'owned SQL connection-loss operation failed')
            # A supervisor may fail closed on lost SQL. One replacement models
            # the platform restart; surviving the fault is not a requirement.
            sql_until = min(self.deadline, time.monotonic() + 150)
            replaced = False
            while True:
                state = self.inspect(recovered['id'])
                owned(state, recovered, self.run_id)
                if not state.get('State', {}).get('Running'):
                    require(not replaced, 'bounded SQL worker replacement exhausted')
                    write(self.out / 'sql-worker-replacement.json', {'priorId': recovered['id'], 'boundedReplacement': 1})
                    recovered = worker('worker-4')
                    replaced = True
                result = self.helper(['check', 'sql-disconnected'], timeout=8, check=False)
                if result.returncode == 0:
                    value = parse(result.stdout)
                    validate_check(value, 'sql-disconnected')
                    require(value['passed'], 'SQL recovery receipt differs')
                    self.report['checks']['sql-disconnected'] = write(self.out / 'check-sql-disconnected.json', value)
                    break
                require(result.returncode == 2 and time.monotonic() < sql_until, 'SQL disconnect recovery failed or timed out')
                time.sleep(min(0.5, max(0, sql_until - time.monotonic())))
            self.check('final', 45)
            self.report['passed'] = True
        except Refused as error:
            self.report.update(failurePhase=self.phase, error=str(error))
        except (OSError, ValueError, TypeError, KeyError, AttributeError, subprocess.SubprocessError):
            self.report.update(failurePhase=self.phase, error='bounded local metadata, fixture or process operation failed')
        finally:
            for sig in (signal.SIGINT, signal.SIGTERM):
                signal.signal(sig, signal.SIG_IGN)
            if self.endpoint is not None:
                self.cleanup()
            self.report['completedAt'] = datetime.now(timezone.utc).isoformat()
            self.events.close()
            receipt = write(self.out / 'run.json', self.report)
        return receipt, self.report['passed']


def main():
    class SafeParser(argparse.ArgumentParser):
        def error(self, _message):
            self.exit(2, 'Invalid local release rehearsal arguments.\n')
    parser = SafeParser(description=__doc__)
    parser.add_argument('--artifacts', required=True, type=Path)
    parser.add_argument('--out', required=True, type=Path)
    args = parser.parse_args()
    try:
        require(args.out.is_absolute() and not args.out.exists() and not args.out.is_symlink()
                and not any(char in str(args.out) for char in ',:\r\n\x00'), 'new safe absolute private output directory is required')
        args.out.mkdir(mode=0o700)
        previous = {}
        def interrupted(_signal, _frame):
            raise Refused('local release rehearsal interrupted')
        for sig in (signal.SIGINT, signal.SIGTERM):
            previous[sig] = signal.signal(sig, interrupted)
        try:
            receipt, passed = Rehearsal(args.out, args.artifacts).execute()
        finally:
            for sig, handler in previous.items():
                signal.signal(sig, handler)
        print(json.dumps({'receipt': receipt, 'passed': passed}, sort_keys=True))
        return 0 if passed else 1
    except (Refused, OSError, ValueError, TypeError):
        print('Local release rehearsal refused; inspect only its exact private receipts.')
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
