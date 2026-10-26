#!/usr/bin/env python3
"""Opt-in cached-image packaging through fixed local Docker Unix API calls."""
import argparse
import hashlib
import http.client
import io
import json
import os
from pathlib import Path
import re
import signal
import socket
import stat
import tarfile
import threading
import time
from urllib.parse import quote, urlencode
import uuid

BASE = 'python:3.13-slim@sha256:57b29a7c050c4e679e4bea572e14b3965cf4b5839de2da49d55e49ffc4024f39'
CACHE_REFERENCE = 'python@' + BASE.split('@')[1]
DRIVER_SHA256 = '31dd09a5612ffdec6d3e8bf47f567fb7e6a84528b228f9a2b3ef8a7dea606440'
ROOT = Path(__file__).resolve().parents[3]
IDENTITY = re.compile(r'(?:sha256:)?[0-9a-f]{64}')
ENTRYPOINT = ['/usr/local/bin/python3', '-I', '-B', '-u', '/app/run-private-launch-reads.py']
RESOURCES = {'NanoCpus': 250000000, 'Memory': 256 * 1024 * 1024, 'PidsLimit': 32,
             'ReadonlyRootfs': True, 'NetworkMode': 'none', 'CapDrop': ['ALL'],
             'SecurityOpt': ['no-new-privileges'], 'RestartPolicy': {'Name': 'no', 'MaximumRetryCount': 0},
             'Tmpfs': {'/tmp': 'rw,noexec,nosuid,size=16m,mode=1777'}}
LABEL = 'org.aggro.nft291.'
MAX_REPLY = 2 * 1024 * 1024


class Refused(ValueError):
    pass


def need(condition, category):
    if not condition:
        raise Refused(category)


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False).encode()


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def save(directory, name, value):
    raw = canonical(value) + b'\n'
    fd = os.open(directory / name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, 'wb') as stream:
        stream.write(raw); stream.flush(); os.fsync(stream.fileno())
    fd = os.open(directory, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try: os.fsync(fd)
    finally: os.close(fd)


def source_file(path):
    before = path.lstat()
    need(stat.S_ISREG(before.st_mode) and 0 < before.st_size <= 131072, 'unsafe-source-file')
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), 'rb') as stream:
        opened = os.fstat(stream.fileno()); raw = stream.read(131073); after = os.fstat(stream.fileno())
    need((before.st_dev, before.st_ino) == (opened.st_dev, opened.st_ino) and len(raw) == opened.st_size <= 131072 and
         (opened.st_size, opened.st_mtime_ns, opened.st_ctime_ns) == (after.st_size, after.st_mtime_ns, after.st_ctime_ns), 'source-changed')
    return raw


def sources(root=ROOT):
    directory = root / 'deploy/local/private-launch-reads'
    result = {'Dockerfile': source_file(directory / 'Dockerfile'),
              'capabilities.py': source_file(directory / 'capabilities.py'),
              'run-private-launch-reads.py': source_file(root / 'scripts/run-private-launch-reads.py')}
    need(sha(result['run-private-launch-reads.py']) == DRIVER_SHA256, 'reviewed-driver-hash-mismatch')
    directives = [line.strip() for line in result['Dockerfile'].decode().splitlines() if line.strip() and not line.lstrip().startswith('#')]
    need(directives == ['FROM ' + BASE, 'WORKDIR /app',
         'COPY run-private-launch-reads.py /app/run-private-launch-reads.py', 'COPY capabilities.py /app/capabilities.py',
         'USER 65532:65532', 'ENTRYPOINT ' + json.dumps(ENTRYPOINT), 'CMD ["--help"]'], 'unsupported-image-recipe')
    return result


def context_archive(files, base_id):
    need(IDENTITY.fullmatch(base_id) is not None and base_id.startswith('sha256:'), 'invalid-cached-image-id')
    resolved = files['Dockerfile'].replace(('FROM ' + BASE).encode(), ('FROM ' + base_id).encode(), 1)
    content = io.BytesIO()
    with tarfile.open(fileobj=content, mode='w') as archive:
        for name, raw in sorted({**files, 'Dockerfile': resolved}.items()):
            info = tarfile.TarInfo(name); info.size = len(raw); info.mode = 0o444
            info.uid = info.gid = info.mtime = 0
            archive.addfile(info, io.BytesIO(raw))
    return content.getvalue(), sha(resolved)


class UnixHTTP(http.client.HTTPConnection):
    def __init__(self, path, timeout):
        super().__init__('localhost', timeout=timeout); self.path = path
        self._transport_lock = threading.Lock()
        self._transport = None; self._expired = False

    def retain_transport(self, channel):
        with self._transport_lock:
            expired = self._expired
            if not expired: self._transport = self.sock = channel
        if expired:
            channel.close(); raise Refused('docker-exchange-deadline')

    def connect(self):
        channel = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.retain_transport(channel)
        channel.settimeout(self.timeout); channel.connect(self.path)

    def expire(self):
        with self._transport_lock:
            self._expired = True; channel = self._transport
        # HTTPConnection may clear .sock for Connection: close while the
        # response still owns a file reference. Shutdown that retained socket
        # to interrupt connect/write/status/header/body I/O, not just the next read.
        if channel is not None:
            try: channel.shutdown(socket.SHUT_RDWR)
            except OSError: pass
            try: channel.close()
            except OSError: pass

    def release_transport(self):
        with self._transport_lock:
            channel = self._transport; self._transport = None
        if channel is not None: channel.close()


class Docker:
    def __init__(self, endpoint):
        endpoint = Path(endpoint)
        need(endpoint.is_absolute() and stat.S_ISSOCK(endpoint.stat().st_mode), 'local-unix-docker-socket-required')
        self.endpoint = str(endpoint)

    def request(self, method, path, body=None, timeout=10, raw=False):
        connection = UnixHTTP(self.endpoint, timeout)
        until = time.monotonic() + timeout
        expired = threading.Event(); response = None

        def expire():
            expired.set(); connection.expire()

        def check_deadline():
            if expired.is_set() or time.monotonic() >= until:
                expire(); raise Refused('docker-exchange-deadline')

        headers = {}
        if body is not None:
            if type(body) is not bytes: body = canonical(body); headers['Content-Type'] = 'application/json'
            else: headers['Content-Type'] = 'application/x-tar'
        watchdog = threading.Timer(max(0, until - time.monotonic()), expire)
        watchdog.daemon = True; watchdog.start()
        try:
            check_deadline()
            connection.request(method, path, body, headers)
            check_deadline()
            channel = connection.sock
            response = connection.getresponse(); content = bytearray()
            check_deadline()
            while True:
                check_deadline()
                channel.settimeout(max(0.001, until - time.monotonic()))
                part = response.read1(min(65536, MAX_REPLY + 1 - len(content)))
                if not part: break
                content.extend(part); need(len(content) <= MAX_REPLY, 'docker-response-over-limit')
            content = bytes(content)
            result = content if raw or not content else json.loads(content)
            check_deadline()
            return response.status, result
        except (OSError, http.client.HTTPException):
            check_deadline()
            raise
        finally:
            watchdog.cancel(); watchdog.join(timeout=1)
            try:
                if response is not None: response.close()
            finally:
                connection.close(); connection.release_transport()
            need(not watchdog.is_alive(), 'docker-watchdog-stop-unverified')


def checked_image(image, labels=None, platform=None):
    need(type(image) is dict and type(image.get('Id')) is str and IDENTITY.fullmatch(image['Id']) and
         image['Id'].startswith('sha256:') and image.get('Os') == 'linux' and image.get('Architecture') in ('amd64', 'arm64'), 'invalid-local-image')
    need(platform is None or image['Os'] + '/' + image['Architecture'] == platform, 'local-image-platform-mismatch')
    if labels is not None:
        need(image['Config'].get('Labels') == labels and image['Config'].get('User') == '65532:65532' and
             image['Config'].get('Entrypoint') == ENTRYPOINT and image['Config'].get('Cmd') == ['--help'], 'built-image-identity-mismatch')
    return image['Id']


def checked_engine(value):
    need(type(value) is dict, 'invalid-docker-version-metadata')
    minimum, maximum = value.get('MinAPIVersion'), value.get('ApiVersion')
    need(all(type(item) is str and re.fullmatch(r'[0-9]{1,2}\.[0-9]{1,2}', item) for item in (minimum, maximum)),
         'invalid-docker-api-range')
    version = lambda item: tuple(map(int, item.split('.')))
    need(version(minimum) <= (1, 44) <= version(maximum), 'docker-api-v1.44-unavailable')
    need(value.get('Os') == 'linux' and value.get('Arch') in ('arm64', 'amd64'), 'unsupported-docker-platform')
    return {'minimumApiVersion': minimum, 'maximumApiVersion': maximum, 'selectedApiVersion': '1.44',
            'os': value['Os'], 'architecture': value['Arch']}


def image_inspect_path(reference, platform=None):
    prefix = '/v1.49' if platform else '/v1.44'
    query = '' if not platform else '?' + urlencode({'platform': json.dumps({'os': 'linux', 'architecture': platform.split('/')[1]})})
    return prefix + '/images/' + quote(reference, safe='') + '/json' + query


def container_identity(value, name, image_id, labels):
    need(type(value) is dict and type(value.get('Id')) is str and re.fullmatch(r'[a-f0-9]{64}', value['Id']) and
         value.get('Name') == '/' + name and value.get('Image') == image_id and
         value.get('Config', {}).get('Labels') == labels, 'owned-container-identity-mismatch')
    return value['Id']


def decode_logs(raw):
    output = bytearray()
    while raw:
        need(len(raw) >= 8 and raw[0] in (1, 2) and raw[1:4] == b'\0\0\0', 'invalid-container-log-frame')
        size = int.from_bytes(raw[4:8], 'big'); need(size <= 65536 and len(raw) >= 8 + size, 'invalid-container-log-size')
        output.extend(raw[8:8 + size]); raw = raw[8 + size:]
        need(len(output) <= 65536, 'container-log-over-limit')
    return bytes(output)


def prepared_identity(image, requested, base, snapshot, platform):
    need(image.get('Id') == requested, 'prepared-image-id-mismatch')
    observed = image.get('Config', {}).get('Labels', {})
    build_run = observed.get(LABEL + 'run') if type(observed) is dict else None
    need(type(build_run) is str and str(uuid.UUID(build_run)) == build_run, 'prepared-image-run-label')
    expected = {LABEL + 'kind': 'private-read-local-runtime', LABEL + 'run': build_run,
                LABEL + 'source': sha(canonical(snapshot))}
    image_id = checked_image(image, expected, platform)
    config = image['Config']; base_config = base.get('Config', {})
    need(config.get('WorkingDir') == '/app' and not config.get('Healthcheck') and not config.get('Volumes') and
         type(base_config.get('Env')) is list and canonical(config.get('Env')) == canonical(base_config['Env']),
         'prepared-image-runtime-config-mismatch')
    layers = base.get('RootFS', {}).get('Layers')
    need(type(layers) is list and layers and image.get('RootFS', {}).get('Type') == 'layers' and
         image['RootFS'].get('Layers', [])[:len(layers)] == layers, 'prepared-image-base-layers-mismatch')
    return image_id


def payload_archive(raw, name, expected):
    with tarfile.open(fileobj=io.BytesIO(raw), mode='r:') as archive:
        members = archive.getmembers()
        need(len(members) == 1 and members[0].name == name and members[0].isfile() and
             members[0].size == len(expected) <= 131072, 'prepared-payload-archive-mismatch')
        need(members[0].uid == members[0].gid == 0 and members[0].mode & 0o004, 'prepared-payload-runtime-readability')
        actual = archive.extractfile(members[0]).read(131073)
    need(actual == expected, 'prepared-payload-bytes-mismatch')
    return {'sha256': sha(actual), 'bytes': len(actual)}


def smoke(out, endpoint, root=ROOT, docker_factory=Docker, platform=None, prepared_image=None):
    need(platform in (None, 'linux/amd64', 'linux/arm64'), 'unsupported-local-platform')
    need(prepared_image is None or type(prepared_image) is str and
         re.fullmatch(r'sha256:[0-9a-f]{64}', prepared_image) and platform is not None, 'exact-prepared-image-and-platform-required')
    need(not out.exists() and not out.is_symlink() and out.parent.is_dir(), 'new-output-directory-required')
    files = sources(root); snapshot = {name: sha(raw) for name, raw in files.items()}
    run_id = str(uuid.uuid4()); name = 'nft291-local-' + run_id
    tag = None if prepared_image else 'aggro-nft291-local:' + run_id
    preparation = 'prepared-local-image' if prepared_image else 'cached-local-build'
    labels = {LABEL + 'kind': 'private-read-local-runtime', LABEL + 'run': run_id, LABEL + 'source': sha(canonical(snapshot))}
    out.mkdir(mode=0o700)
    save(out, 'attempt.json', {'kind': 'NFT291LocalRuntimeAttempt', 'runId': run_id, 'containerName': name,
         'localImageTag': tag, 'imagePreparation': preparation, 'sourceFiles': snapshot, 'sourceSnapshotSha256': labels[LABEL + 'source'],
         'dockerEndpoint': str(endpoint), 'requestedPlatform': platform, 'preparedImageId': prepared_image,
         'nativeOrRegistryExecutionAuthorized': False})
    api = None; image_id = None; create_intent = False; confirmed_cid = None
    cleanup = {'required': False, 'absenceVerified': False, 'createCompletionConfirmed': False, 'reconciliationRequired': False}
    report = {'kind': 'NFT291LocalRuntimeSmoke', 'passed': False, 'runId': run_id,
              'qualificationPassed': False, 'targetAdmissionVerified': False, 'publishedManifest': None,
              'providerOrCloudRequests': False, 'tokensRead': False, 'imagePreparation': preparation,
              'localImageRetained': None if prepared_image else False,
              'localImageDisposition': 'prepared-lookup-unknown' if prepared_image else 'build-not-dispatched'}
    until = time.monotonic() + 75

    def call(method, path, body=None, maximum=10, raw=False):
        remaining = until - time.monotonic(); need(remaining > 0, 'local-smoke-deadline')
        return api.request(method, path, body, timeout=min(maximum, remaining), raw=raw)

    try:
        api = docker_factory(endpoint)
        status, engine = call('GET', '/version'); need(status == 200, 'docker-version-unavailable')
        version = checked_engine(engine)
        if platform:
            need(tuple(map(int, version['minimumApiVersion'].split('.'))) <= (1, 49) <=
                 tuple(map(int, version['maximumApiVersion'].split('.'))), 'docker-platform-inspect-api-unavailable')
            version['platformInspectApiVersion'] = '1.49'
        save(out, 'docker-version.json', version)
        status, base = call('GET', image_inspect_path(CACHE_REFERENCE, platform))
        need(status == 200, 'pinned-base-not-cached-no-pull-permitted')
        base_id = checked_image(base, platform=platform)
        need(CACHE_REFERENCE in base.get('RepoDigests', []), 'cached-base-pin-mismatch')
        if prepared_image:
            status, image = call('GET', image_inspect_path(prepared_image, platform))
            need(status == 200, 'prepared-local-image-unavailable')
            # Existence is observed independently of source/platform eligibility.
            # A refused image remains present; this helper never deletes images.
            report.update(localImageRetained=True, localImageDisposition='prepared-observed-retained')
            image_id = prepared_identity(image, prepared_image, base, snapshot, platform)
            save(out, 'prepared-image-readback.json', {'id': image_id, 'platform': platform,
                 'labels': image['Config']['Labels'], 'baseId': base_id, 'sourceFiles': snapshot,
                 'builderInvoked': False, 'publishedManifest': None})
        else:
            # New image stores may expose a platform child-manifest Id that the
            # legacy builder cannot resolve as a local FROM key. Bind its native
            # history key back to this exact selected image/config/filesystem first.
            history_path = image_inspect_path(CACHE_REFERENCE, platform).replace('/json', '/history', 1)
            status, history = call('GET', history_path)
            need(status == 200 and type(history) is list and history and type(history[0]) is dict,
                 'cached-base-history-unavailable')
            legacy_id = history[0].get('Id')
            need(type(legacy_id) is str and legacy_id.startswith('sha256:') and IDENTITY.fullmatch(legacy_id),
                 'invalid-legacy-cache-resolver-id')
            save(out, 'cache-history-head.json', {'legacyCacheResolverId': legacy_id, 'selectedBaseId': base_id})
            status, resolved = call('GET', image_inspect_path(legacy_id, platform))
            need(status == 200, 'legacy-cache-resolver-unavailable')
            checked_image(resolved, platform=platform)
            need(type(base.get('Config')) is dict and type(base.get('RootFS')) is dict and
                 base['RootFS'].get('Type') == 'layers' and type(base['RootFS'].get('Layers')) is list and base['RootFS']['Layers'] and
                 all(type(layer) is str and re.fullmatch(r'sha256:[0-9a-f]{64}', layer) for layer in base['RootFS']['Layers']),
                 'cached-base-config-or-filesystem-unavailable')
            need(all(canonical(resolved.get(key)) == canonical(base.get(key))
                     for key in ('Id', 'Os', 'Architecture', 'Config', 'RootFS')) and
                 CACHE_REFERENCE in resolved.get('RepoDigests', []), 'legacy-cache-resolver-binding-mismatch')
            if platform:
                # Platform-aware inspect can select a child that the legacy FROM
                # resolver would not use. Its unplatformed native lookup must also
                # resolve the same platform/config/filesystem before any dispatch.
                status, native = call('GET', image_inspect_path(legacy_id))
                need(status == 200, 'legacy-native-cache-resolver-unavailable')
                save(out, 'legacy-native-readback.json', {'id': native.get('Id'), 'os': native.get('Os'),
                     'architecture': native.get('Architecture'), 'legacyCacheResolverId': legacy_id,
                     'decodedConfigSha256': sha(canonical(native.get('Config'))),
                     'rootFilesystemSha256': sha(canonical(native.get('RootFS')))})
                checked_image(native, platform=platform)
                need(all(canonical(native.get(key)) == canonical(base.get(key))
                         for key in ('Os', 'Architecture', 'Config', 'RootFS')) and
                     CACHE_REFERENCE in native.get('RepoDigests', []), 'legacy-native-cache-binding-mismatch')
            save(out, 'cached-base.json', {'reviewedReference': BASE, 'cacheReference': CACHE_REFERENCE,
                 'id': base_id, 'legacyCacheResolverId': legacy_id, 'os': base['Os'], 'architecture': base['Architecture'],
                 'decodedConfigSha256': sha(canonical(base['Config'])), 'rootFilesystemSha256': sha(canonical(base['RootFS']))})
            archive, resolved_sha = context_archive(files, legacy_id)
            # Only the legacy local builder is requested. Its FROM is an already
            # inspected local image ID, with no RUN/ADD or registry reference.
            build_options = {'dockerfile': 'Dockerfile', 't': tag, 'version': '1', 'pull': '0',
                             'rm': '1', 'forcerm': '1', 'networkmode': 'none', 'labels': json.dumps(labels)}
            if platform: build_options['platform'] = platform
            query = urlencode(build_options)
            save(out, 'build-intent.json', {'baseId': legacy_id, 'selectedBaseId': base_id, 'resolvedDockerfileSha256': resolved_sha,
                 'archiveSha256': sha(archive), 'pull': False, 'network': 'none', 'builder': 'legacy-local-only', 'platform': platform})
            # A timed-out build may still complete in the daemon. Preserve the exact
            # tag/intent and an unknown image disposition rather than claiming absence.
            report['localImageRetained'] = None
            report['localImageDisposition'] = 'build-dispatched-unknown'
            status, log = call('POST', '/v1.44/build?' + query, archive, maximum=45, raw=True)
            save(out, 'build-log.json', {'httpStatus': status, 'logUtf8': log.decode('utf-8', errors='replace')})
            need(status == 200, 'local-build-unavailable')
            for line in log.splitlines():
                entry = json.loads(line); need('error' not in entry and 'errorDetail' not in entry, 'local-build-failed-no-fallback')
            status, image = call('GET', image_inspect_path(tag, platform))
            need(status == 200, 'local-build-image-unknown')
            image_id = checked_image(image, labels, platform)
            report['localImageDisposition'] = 'built-observed-retained'
        report.update(localImageId=image_id, localImageRetained=True, platform='linux/' + image['Architecture'])
        save(out, 'local-image.json', {'id': image_id, 'tag': tag, 'platform': report['platform'], 'labels': image['Config']['Labels'],
             'imagePreparation': preparation, 'localImageDisposition': report['localImageDisposition'],
             'entrypoint': image['Config']['Entrypoint'], 'cmd': image['Config']['Cmd'], 'user': image['Config']['User'],
             'publishedManifest': None, 'sourceFiles': snapshot})
        body = {'Image': image_id, 'User': '65532:65532', 'WorkingDir': '/app', 'Labels': labels,
                'Entrypoint': ['/usr/local/bin/python3', '-I', '-B', '-u', '/app/capabilities.py'], 'Cmd': [],
                'NetworkDisabled': True, 'HostConfig': RESOURCES, 'Tty': False, 'OpenStdin': False}
        save(out, 'container-create-intent.json', {'name': name, 'imageId': image_id, 'labels': labels, 'resources': RESOURCES})
        create_intent = True
        cleanup.update(required=True, reconciliationRequired=True, intentFile='container-create-intent.json')
        create_query = urlencode({'name': name, **({'platform': platform} if platform else {})})
        status, created = call('POST', '/v1.44/containers/create?' + create_query, body)
        need(status == 201 and type(created.get('Id')) is str and re.fullmatch(r'[a-f0-9]{64}', created['Id']), 'local-container-create-uncertain')
        cid = confirmed_cid = created['Id']; report['containerId'] = cid
        cleanup.update(createCompletionConfirmed=True, containerId=cid)
        status, observed = call('GET', '/v1.44/containers/' + cid + '/json')
        need(status == 200, 'local-container-inspection-failed'); container_identity(observed, name, image_id, labels)
        need(all(observed['HostConfig'].get(key) == value for key, value in RESOURCES.items()) and
             observed['Config'].get('User') == '65532:65532' and observed['Config'].get('NetworkDisabled') is True,
             'local-resource-readback-mismatch')
        save(out, 'container-readback.json', {'id': cid, 'imageId': observed['Image'], 'name': observed['Name'],
             'labels': labels, 'resources': {key: observed['HostConfig'].get(key) for key in RESOURCES},
             'networkDisabled': True, 'user': observed['Config']['User']})
        if prepared_image:
            need(observed.get('State', {}).get('Status') == 'created' and observed['State'].get('Running') is False and
                 observed['State'].get('StartedAt', '').startswith('0001-'), 'prepared-container-already-started')
            payloads = {}
            for filename in ('run-private-launch-reads.py', 'capabilities.py'):
                status, raw = call('GET', '/v1.44/containers/' + cid + '/archive?' + urlencode({'path': '/app/' + filename}), raw=True)
                need(status == 200, 'prepared-payload-readback-unavailable')
                payloads[filename] = payload_archive(raw, filename, files[filename])
            save(out, 'prestart-payload-readback.json', {'imageId': image_id, 'containerId': cid, 'files': payloads, 'beforeStart': True})
        status, _ = call('POST', '/v1.44/containers/' + cid + '/start'); need(status == 204, 'local-container-start-failed')
        status, waited = call('POST', '/v1.44/containers/' + cid + '/wait?condition=not-running', maximum=15)
        need(status == 200, 'local-container-wait-unknown')
        status, raw = call('GET', '/v1.44/containers/' + cid + '/logs?stdout=1&stderr=1', raw=True)
        need(status == 200, 'local-container-log-unknown')
        log = decode_logs(raw); save(out, 'capability-output.json', {'outputUtf8': log.decode('utf-8', errors='replace')})
        capabilities = json.loads(log)
        need(waited.get('StatusCode') == 0 and capabilities.get('passed') is True and
             capabilities.get('driverSha256') == DRIVER_SHA256 and capabilities.get('qualificationPassed') is False,
             'local-capability-smoke-failed')
        report['capabilities'] = capabilities; report['passed'] = True
        need(sources(root) == files, 'source-changed-during-local-smoke')
    except BaseException as error:
        report['passed'] = False; report['failureCategory'] = str(error) if isinstance(error, Refused) else type(error).__name__
    finally:
        if api is not None and create_intent:
            cleanup_until = time.monotonic() + 15
            try:
                def cleanup_call(method, path):
                    remaining = cleanup_until - time.monotonic(); need(remaining > 0, 'cleanup-deadline')
                    return api.request(method, path, timeout=min(5, remaining))
                lookup = confirmed_cid or name
                status, observed = cleanup_call('GET', '/v1.44/containers/' + lookup + '/json')
                cleanup['initialLookup'] = {'kind': 'id' if confirmed_cid else 'name', 'reference': lookup,
                    'httpStatus': status, 'observedAt': time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())}
                if status == 404:
                    # A timed-out create can complete after a name lookup. Keep
                    # that point-in-time observation without claiming cleanup.
                    need(cleanup['createCompletionConfirmed'], 'create-completion-unknown-after-name-404')
                if status != 404:
                    need(status == 200, 'owned-container-cleanup-unknown')
                    cid = container_identity(observed, name, image_id, labels)
                    need(confirmed_cid is None or cid == confirmed_cid, 'owned-container-identity-mismatch')
                    cleanup.update(createCompletionConfirmed=True, containerId=cid)
                    status, _ = cleanup_call('DELETE', '/v1.44/containers/' + cid + '?force=1&v=0')
                    need(status in (204, 404), 'owned-container-delete-failed')
                    status, _ = cleanup_call('GET', '/v1.44/containers/' + cid + '/json')
                need(status == 404, 'owned-container-absence-unverified')
                cleanup.update(absenceVerified=True, reconciliationRequired=False)
            except BaseException as error:
                cleanup['failureCategory'] = str(error) if isinstance(error, Refused) else type(error).__name__
                report['passed'] = False
        save(out, 'cleanup.json', cleanup); report['cleanup'] = cleanup
        save(out, 'result.json', report)
    return report


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--run', action='store_true', help='Build only from the cached pinned base and run one local offline capability container')
    parser.add_argument('--out', type=Path, help='New private evidence directory; never reused')
    parser.add_argument('--socket', type=Path, default=Path.home() / '.docker/run/docker.sock', help='Explicit local Docker Unix socket')
    parser.add_argument('--platform', choices=('linux/amd64', 'linux/arm64'), help='Require this cached base, built image and container platform; never pulls')
    parser.add_argument('--prepared-image', help='Use one exact prebuilt local sha256 image ID with --platform; never builds or pulls')
    args = parser.parse_args(argv)
    if not args.run:
        parser.print_help(); return 0
    previous = {}; interrupted = False
    def stop(*_):
        nonlocal interrupted
        if not interrupted:
            interrupted = True; raise Refused('interrupted')
    try:
        need(args.out is not None and args.out.is_absolute(), 'absolute-new-output-required')
        for signum in (signal.SIGTERM, signal.SIGINT): previous[signum] = signal.signal(signum, stop)
        report = smoke(args.out, args.socket, platform=args.platform, prepared_image=args.prepared_image)
        print(json.dumps({'passed': report['passed'], 'evidence': str(args.out), 'qualificationPassed': False}))
        return 0 if report['passed'] else 1
    except Exception:
        print('Local runner packaging refused; preserve any existing evidence. No automatic retry or pull.', file=os.sys.stderr)
        return 1
    finally:
        for signum, handler in previous.items(): signal.signal(signum, handler)


if __name__ == '__main__':
    raise SystemExit(main())
