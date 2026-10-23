#!/usr/bin/env python3
"""Strict three-release Artifact Registry retention, read-only unless --apply.

Only the five named Aggro packages in the fixed repository/cluster are eligible.
A Kubernetes Lease serializes cooperating build/deploy/cleanup tools. It cannot
fence actors that bypass that Lease; catalog/workload revalidation narrows, but
cannot eliminate, that external race. The pure planner never performs I/O.

Only obsolete tagged roots and their exclusively owned OCI manifest descendants
are eligible. Other untagged versions are preserved. Config/layer blobs belong
to their registry version and are never deleted separately. Manifest response
bytes are SHA256 verified before any dependency is trusted.
"""
from __future__ import annotations

import argparse
import base64
from contextlib import contextmanager
from dataclasses import dataclass
from concurrent.futures import ThreadPoolExecutor
from datetime import datetime, timedelta, timezone
import hashlib
import json
from pathlib import Path
import re
import signal
import ssl
import subprocess
import sys
import threading
import time
from typing import Callable
import urllib.error
import urllib.parse
import urllib.request
import uuid

PROJECT = 'ben-gcloud'
REGION = 'us-central1'
REPOSITORY = 'nft-market'
CLUSTER = 'aggro'
CONTEXT = f'gke_{PROJECT}_{REGION}_{CLUSTER}'
HOST = f'{REGION}-docker.pkg.dev'
PREFIX = f'{HOST}/{PROJECT}/{REPOSITORY}/'
RESOURCE = f'projects/{PROJECT}/locations/{REGION}/repositories/{REPOSITORY}'
API = 'https://artifactregistry.googleapis.com/v1/'
NAMESPACES = ('public', 'cardano', 'console', 'postgres', 'registry-cleanup')
PACKAGES = ('admin-console', 'public-api', 'cardano-chain-indexer', 'cardano-market-indexer', 'registry-retention')
INDEX_TYPES = {'application/vnd.oci.image.index.v1+json', 'application/vnd.docker.distribution.manifest.list.v2+json'}
MANIFEST_TYPES = {'application/vnd.oci.image.manifest.v1+json', 'application/vnd.docker.distribution.manifest.v2+json'}
MEDIA_TYPES = INDEX_TYPES | MANIFEST_TYPES
DIGEST_RE = re.compile(r'sha256:[0-9a-f]{64}\Z')
TAG_RE = re.compile(r'[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}\Z')
PACKAGE_RE = re.compile(r'[a-z0-9][a-z0-9_.-]{0,127}\Z')
MAX_IMAGES = 1000
MAX_TAGS = 1000
MAX_PAGES = 20
MAX_BODY = 8 * 1024 * 1024
MAX_MANIFEST_BYTES = 2 * 1024 * 1024
MAX_GRAPH_BYTES = 64 * 1024 * 1024
MAX_OBJECTS = 5000
MAX_DELETIONS = 1000
HTTP_TIMEOUT = 20
READ_WORKERS = 8
LEASE_SECONDS = 120
LEASE_RENEW_SECONDS = 20
RUN_SECONDS = 3300


class SafetyError(RuntimeError):
    """Evidence is incomplete or an operation cannot be safely continued."""


class CatalogMismatch(SafetyError):
    """Independent list endpoints disagree; permitted only in owned readback."""
    def __init__(self, fingerprint, tags):
        self.fingerprint, self.tags = fingerprint, tags
        super().__init__('Registry image and tag catalogs disagree; possible concurrent push')


class HTTPFailure(SafetyError):
    def __init__(self, code, status=''):
        self.code, self.status = code, status
        super().__init__(f'HTTP request failed ({code}, {status or "unclassified"}); response body withheld')


_READ_BATCH = threading.local()


def read_guard(guard=None):
    """Cancel a read batch between requests/pages, never restoration writes."""
    cancelled = getattr(_READ_BATCH, 'cancelled', None)
    require(cancelled is None or not cancelled.is_set(), 'Parallel read batch cancelled')
    if guard:
        guard()


@contextmanager
def parallel_reads(function, values, label):
    """Cancel queued work even if termination interrupts initial submission.

    Unlike relying on an Executor.map iterator's finally, this cleanup also
    covers exceptions before that iterator exists. Active paginated readers see
    the same cancellation flag at their next request boundary. Requests already
    in flight retain their transport/subprocess timeout.
    """
    cancelled = threading.Event()
    pool = ThreadPoolExecutor(max_workers=READ_WORKERS, thread_name_prefix=label)
    futures = []

    def run(value):
        previous = getattr(_READ_BATCH, 'cancelled', None)
        _READ_BATCH.cancelled = cancelled
        try:
            read_guard()
            return function(value)
        except BaseException:
            cancelled.set()
            raise
        finally:
            _READ_BATCH.cancelled = previous

    try:
        for value in values:
            if cancelled.is_set():
                break
            futures.append(pool.submit(run, value))
        yield (future.result() for future in futures)
    except BaseException:
        cancelled.set()
        raise
    finally:
        cancelled.set()
        for future in futures:
            future.cancel()
        pool.shutdown(wait=True, cancel_futures=True)


def require(condition, message):
    if not condition:
        raise SafetyError(message)


def timestamp(value):
    require(isinstance(value, str), 'Missing timestamp')
    try:
        parsed = datetime.fromisoformat(value.replace('Z', '+00:00'))
        require(parsed.tzinfo is not None, 'Timestamp has no timezone')
        return parsed.astimezone(timezone.utc)
    except (ValueError, OverflowError) as exc:
        raise SafetyError('Malformed timestamp') from exc


def utcnow():
    return datetime.now(timezone.utc)


def isotime(value=None):
    return (value or utcnow()).isoformat(timespec='microseconds').replace('+00:00', 'Z')


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(',', ':'), allow_nan=False)


def decode_json(data):
    def unique(pairs):
        result = {}
        for key, value in pairs:
            require(key not in result, 'Duplicate JSON key')
            result[key] = value
        return result
    try:
        return json.loads(data, object_pairs_hook=unique,
                          parse_constant=lambda _: (_ for _ in ()).throw(SafetyError('Non-finite JSON number')))
    except (UnicodeError, ValueError) as exc:
        raise SafetyError('Malformed JSON response') from exc


@dataclass(frozen=True)
class Version:
    package: str
    digest: str
    tags: tuple[str, ...]
    created: str
    media_type: str


@dataclass(frozen=True)
class Manifest:
    digest: str
    media_type: str
    size: int
    children: tuple[str, ...]
    subject: str | None = None
    # Descriptors retain expected size/type so a valid digest cannot hide an
    # inconsistent graph declaration.
    descriptors: tuple[tuple[str, str, int], ...] = ()


@dataclass(frozen=True)
class PackagePlan:
    package: str
    keep_roots: tuple[str, ...]
    protected_roots: tuple[str, ...]
    delete_tags: tuple[tuple[str, str], ...]
    delete_versions: tuple[str, ...]
    preserved_untagged: tuple[str, ...]


@dataclass(frozen=True)
class Plan:
    packages: tuple[PackagePlan, ...]

    def report(self):
        return {'keep': 3, 'packages': [
            {'package': row.package, 'retained_roots': list(row.keep_roots),
             'protected_roots': list(row.protected_roots),
             'delete_tags': [{'tag': tag, 'digest': digest} for tag, digest in row.delete_tags],
             'delete_versions': list(row.delete_versions),
             'preserved_untagged_versions': len(row.preserved_untagged)} for row in self.packages]}


def descriptor(value):
    require(isinstance(value, dict) and DIGEST_RE.fullmatch(value.get('digest', '')) is not None,
            'Malformed OCI descriptor digest')
    require(isinstance(value.get('mediaType'), str) and value['mediaType'], 'Missing OCI descriptor media type')
    require(type(value.get('size')) is int and value['size'] >= 0, 'Malformed OCI descriptor size')
    require('urls' not in value or isinstance(value['urls'], list) and not value['urls'],
            'External or malformed OCI descriptor URLs are unsupported')
    if 'data' in value:
        embedded = value['data']
        require(isinstance(embedded, str) and len(embedded) <= MAX_MANIFEST_BYTES * 2, 'Embedded OCI data exceeds bound')
        try:
            decoded = base64.b64decode(embedded, validate=True)
        except (ValueError, TypeError) as exc:
            raise SafetyError('Malformed embedded OCI descriptor data') from exc
        require(base64.b64encode(decoded).decode() == embedded, 'Noncanonical embedded OCI base64 data')
        require(len(decoded) == value['size'] and 'sha256:' + hashlib.sha256(decoded).hexdigest() == value['digest'],
                'Embedded OCI descriptor size/digest verification failed')
    return value['digest'], value['mediaType'], value['size']


def parse_manifest(digest, data, expected_type):
    require(isinstance(data, bytes) and len(data) <= MAX_MANIFEST_BYTES, 'Manifest exceeds byte bound')
    require(DIGEST_RE.fullmatch(digest) is not None and
            'sha256:' + hashlib.sha256(data).hexdigest() == digest, 'Manifest digest verification failed')
    obj = decode_json(data)
    require(isinstance(obj, dict) and type(obj.get('schemaVersion')) is int and obj['schemaVersion'] == 2,
            'Unsupported OCI schema')
    media = obj.get('mediaType')
    require(media in MEDIA_TYPES and media == expected_type, 'Unknown or inconsistent manifest media type')
    subject = descriptor(obj['subject']) if 'subject' in obj else None
    refs = []
    if media in INDEX_TYPES:
        require(isinstance(obj.get('manifests'), list) and 0 < len(obj['manifests']) <= 100,
                'Malformed or excessive OCI index')
        require('config' not in obj and 'layers' not in obj, 'Conflicting OCI index fields')
        for row in obj['manifests']:
            ref = descriptor(row)
            require(ref[1] in MEDIA_TYPES, 'Unsupported OCI index child media type')
            refs.append(ref)
    else:
        require('manifests' not in obj, 'Conflicting OCI manifest fields')
        require(descriptor(obj.get('config'))[1] not in MEDIA_TYPES, 'Manifest used as an OCI config blob')
        require(isinstance(obj.get('layers'), list) and len(obj['layers']) <= 1000, 'Malformed OCI layer list')
        for row in obj['layers']:
            require(descriptor(row)[1] not in MEDIA_TYPES, 'Manifest used as an OCI layer blob')
    if subject:
        require(subject[1] in MEDIA_TYPES, 'Unsupported OCI subject media type')
        refs.append(subject)
    require(len({row[0] for row in refs}) == len(refs), 'Duplicate OCI dependency')
    return Manifest(digest, media, len(data), tuple(row[0] for row in refs),
                    subject[0] if subject else None, tuple(refs))


def closure(roots, graph, referrers=None):
    seen, pending = set(), list(roots)
    while pending:
        node = pending.pop()
        if node in seen:
            continue
        require(node in graph, 'OCI graph has a missing manifest')
        seen.add(node)
        pending.extend(graph[node].children)
        if referrers:
            pending.extend(referrers.get(node, ()))
    return seen


def deletion_order(candidates, graph):
    # Parent first: a child can remain in use until the parent's async deletion
    # completes. Referrers precede their subjects as well.
    incoming = {node: 0 for node in candidates}
    for node in candidates:
        for child in graph[node].children:
            if child in incoming:
                incoming[child] += 1
    ready = sorted(node for node, count in incoming.items() if count == 0)
    result = []
    while ready:
        node = ready.pop(0)
        result.append(node)
        newly_ready = []
        for child in graph[node].children:
            if child in incoming:
                incoming[child] -= 1
                if incoming[child] == 0:
                    newly_ready.append(child)
        ready = sorted(newly_ready) + ready
    require(len(result) == len(candidates), 'Cyclic OCI dependency graph')
    return tuple(result)


def plan_retention(versions, manifests, live, packages=PACKAGES, keep=3):
    """Pure, fail-closed plan. live maps package to resolved manifest digests."""
    require(keep == 3, 'Only strict three-release retention is supported')
    require(bool(packages) and set(packages) <= set(PACKAGES) and len(set(packages)) == len(packages),
            'Invalid package scope')
    require(len(versions) <= MAX_IMAGES, 'Catalog exceeds image bound')
    require(set(live) <= set(PACKAGES), 'Unexpected live package')
    grouped = {package: {} for package in PACKAGES}
    for row in versions:
        require(isinstance(row, Version) and row.package in PACKAGES, 'Invalid catalog version')
        require(DIGEST_RE.fullmatch(row.digest) is not None and row.media_type in MEDIA_TYPES,
                'Unknown catalog digest or media type')
        timestamp(row.created)
        require(row.digest not in grouped[row.package], 'Duplicate catalog version')
        require(isinstance(row.tags, tuple) and len(set(row.tags)) == len(row.tags)
                and all(isinstance(tag, str) and TAG_RE.fullmatch(tag) for tag in row.tags), 'Malformed catalog tags')
        grouped[row.package][row.digest] = row
    result = []
    for package in packages:
        rows = grouped[package]
        graph = manifests.get(package, {})
        if not rows:
            require(not live.get(package) and not graph, f'Missing catalog evidence for live package {package}')
            result.append(PackagePlan(package, (), (), (), (), ()))
            continue
        require(set(rows) == set(graph), f'Incomplete OCI graph for {package}')
        tags = {}
        referrers = {}
        for digest, manifest in graph.items():
            require(isinstance(manifest, Manifest) and manifest.digest == digest
                    and manifest.media_type == rows[digest].media_type, 'Inconsistent manifest identity')
            for child, media, size in manifest.descriptors:
                require(child in graph and graph[child].media_type == media and graph[child].size == size,
                        'OCI descriptor does not match fetched child')
            require(set(manifest.children) == {row[0] for row in manifest.descriptors}, 'Incomplete OCI dependency evidence')
            if manifest.subject:
                referrers.setdefault(manifest.subject, set()).add(digest)
            for tag in rows[digest].tags:
                require(tag not in tags, 'Ambiguous registry tag')
                tags[tag] = digest
        # Validate all nodes, including retained and unrelated untagged nodes.
        deletion_order(set(graph), graph)
        roots = {digest for digest, row in rows.items() if row.tags}
        require(bool(roots), f'No tagged releases for {package}')
        ordered = sorted(roots, key=lambda node: (timestamp(rows[node].created), node), reverse=True)
        # Equal upload times do not establish which tagged root is newest.
        if len(ordered) > 1:
            require(timestamp(rows[ordered[0]].created) != timestamp(rows[ordered[1]].created),
                    'Newest tagged release is ambiguous')
        root_closures = {root: closure({root}, graph, referrers) for root in roots}
        live_digests = set(live.get(package, ()))
        require(live_digests <= set(rows), f'Live reference missing from registry for {package}')
        protected = {ordered[0]} | {tags[tag] for tag in ('current', 'latest') if tag in tags}
        protected.update(live_digests & roots)
        covered = set().union(*(root_closures[root] for root in protected))
        for digest in live_digests - covered:
            ancestors = {root for root in roots if digest in root_closures[root]}
            require(bool(ancestors), f'Live image has no tagged release root for {package}')
            protected.update(ancestors)
        require(len(protected) <= keep, f'Protected release roots exceed three for {package}')
        kept = set(protected)
        for root in ordered:
            if len(kept) == keep:
                break
            kept.add(root)
        obsolete = roots - kept
        obsolete_graph = set().union(*(root_closures[root] for root in obsolete)) if obsolete else set()
        # Untagged nodes not proven descendants of obsolete releases are never
        # swept. Their dependencies may also be shared by an obsolete release.
        outside = set(graph) - obsolete_graph
        retained = closure(outside | kept | live_digests, graph, referrers)
        candidates = obsolete_graph - retained
        delete_tags = tuple(sorted((tag, root) for root in obsolete for tag in rows[root].tags))
        result.append(PackagePlan(package, tuple(root for root in ordered if root in kept),
                                  tuple(sorted(protected)), delete_tags,
                                  deletion_order(candidates, graph),
                                  tuple(sorted(node for node in set(graph) - candidates if not rows[node].tags))))
    require(sum(len(row.delete_tags) + len(row.delete_versions) for row in result) <= MAX_DELETIONS,
            'Plan exceeds deletion bound')
    return Plan(tuple(result))


def resolve_image(image, versions):
    """Return allowlisted package/digest, or None for a different repository."""
    require(isinstance(image, str) and image and not any(c.isspace() for c in image), 'Malformed workload image reference')
    if not image.startswith(PREFIX):
        require(not image.startswith(f'{HOST}/{PROJECT}/{REPOSITORY}'), 'Malformed target registry image reference')
        return None
    value = image[len(PREFIX):]
    match = re.fullmatch(r'([a-z0-9_.-]+)(?::([A-Za-z0-9_][A-Za-z0-9_.-]{0,127}))?(?:@(sha256:[0-9a-f]{64}))?', value)
    require(match is not None and (match[2] or match[3]), 'Target image must have an explicit tag or digest')
    package, tag, digest = match.groups()
    require(package in PACKAGES, 'Unallowlisted image in target repository')
    rows = {row.digest: row for row in versions if row.package == package}
    if tag:
        matches = [row.digest for row in rows.values() if tag in row.tags]
        require(len(matches) == 1, 'Workload tag is missing or ambiguous')
        require(not digest or digest == matches[0], 'Workload tag and digest disagree')
        digest = matches[0]
    require(digest in rows, 'Workload digest missing from registry')
    return package, digest


def count(value, default=None):
    if value is None and default is not None:
        return default
    require(type(value) is int and value >= 0, 'Missing or malformed Kubernetes counter')
    return value


def workload_snapshot(objects, versions):
    """Protect desired templates and live Pods, refusing rollout/unready evidence.

    Historical ReplicaSets at zero desired/actual replicas and terminal Jobs/Pods
    are ignored. Restartable init containers are included through initContainers.
    """
    require(isinstance(objects, list) and len(objects) <= MAX_OBJECTS, 'Workload list exceeds bound')
    live = {package: set() for package in PACKAGES}
    identities = []
    seen = set()
    for obj in objects:
        require(isinstance(obj, dict), 'Malformed Kubernetes object')
        kind, meta, spec, status = (obj.get('kind'), obj.get('metadata', {}), obj.get('spec', {}), obj.get('status', {}))
        require(kind in {'Deployment', 'StatefulSet', 'DaemonSet', 'ReplicaSet', 'ReplicationController', 'Pod', 'Job', 'CronJob'},
                'Unexpected Kubernetes workload kind')
        key = (kind, meta.get('namespace'), meta.get('name'))
        require(key not in seen and key[1] in NAMESPACES and isinstance(key[2], str), 'Ambiguous workload identity')
        seen.add(key)
        if kind == 'Pod':
            if status.get('phase') in ('Succeeded', 'Failed'):
                continue
            template = spec
        elif kind == 'CronJob':
            if spec.get('suspend') is True:
                continue
            template = spec.get('jobTemplate', {}).get('spec', {}).get('template', {}).get('spec', {})
        else:
            if kind == 'Job' and not count(status.get('active'), 0) and any(
                    row.get('type') in ('Complete', 'Failed') and row.get('status') == 'True' for row in status.get('conditions', [])):
                continue
            if kind == 'ReplicaSet' and count(spec.get('replicas'), 1) == 0 and count(status.get('replicas'), 0) == 0:
                continue
            template = spec.get('template', {}).get('spec', {})
        refs, container_refs = [], {}
        for field in ('containers', 'initContainers', 'ephemeralContainers'):
            containers = template.get(field, [])
            require(isinstance(containers, list), 'Malformed container list')
            for container in containers:
                require(isinstance(container, dict) and isinstance(container.get('name'), str), 'Malformed container')
                resolved = resolve_image(container.get('image'), versions)
                if resolved:
                    require(container['name'] not in container_refs, 'Duplicate container name')
                    container_refs[container['name']] = resolved
                    refs.append(resolved)
        if not refs:
            continue
        require(isinstance(meta.get('uid'), str) and meta['uid'], 'Missing workload UID')
        require(not meta.get('deletionTimestamp'), 'Target workload is terminating')
        health = []
        if kind == 'Pod':
            require(status.get('phase') == 'Running' and any(row.get('type') == 'Ready' and row.get('status') == 'True'
                    for row in status.get('conditions', [])), 'Target Pod is not ready')
            statuses = {}
            for field in ('containerStatuses', 'initContainerStatuses', 'ephemeralContainerStatuses'):
                for row in status.get(field, []):
                    require(row.get('name') not in statuses, 'Duplicate container status')
                    statuses[row.get('name')] = row
            for field in ('containers', 'initContainers', 'ephemeralContainers'):
                for container in template.get(field, []):
                    name = container['name']
                    if name not in container_refs:
                        continue
                    row = statuses.get(name)
                    # An ephemeral container not started yet still has a desired
                    # image protected above. Other live images require imageID.
                    if field == 'ephemeralContainers' and row is None:
                        continue
                    require(isinstance(row, dict), 'Missing target container status')
                    terminated = row.get('state', {}).get('terminated', {})
                    if field == 'initContainers' and container.get('restartPolicy') != 'Always':
                        require(terminated.get('exitCode') == 0, 'Target init container has not completed successfully')
                    elif field != 'ephemeralContainers':
                        require(row.get('ready') is True, 'Target container is not ready')
                    image_id = row.get('imageID')
                    require(isinstance(image_id, str) and image_id, 'Missing running image digest')
                    for prefix in ('docker-pullable://', 'docker://', 'containerd://'):
                        if image_id.startswith(prefix):
                            image_id = image_id[len(prefix):]
                            break
                    if DIGEST_RE.fullmatch(image_id):
                        package = container_refs[name][0]
                        runtime = resolve_image(PREFIX + package + '@' + image_id, versions)
                    else:
                        runtime = resolve_image(image_id, versions)
                        require(runtime is not None and runtime[0] == container_refs[name][0], 'Running image identity disagrees with template')
                    refs.append(runtime)
                    health.append((name, runtime))
        elif kind in ('Deployment', 'StatefulSet', 'ReplicaSet', 'ReplicationController'):
            desired = count(spec.get('replicas'), 1)
            require(count(status.get('observedGeneration')) >= count(meta.get('generation')), 'Controller has not observed desired generation')
            require(count(status.get('replicas'), 0) == desired and count(status.get('readyReplicas'), 0) == desired,
                    'Target controller has unready replicas or a rollout')
            if kind == 'Deployment':
                require(spec.get('paused') is not True and count(status.get('updatedReplicas'), 0) == desired
                        and count(status.get('availableReplicas'), 0) == desired, 'Deployment rollout is incomplete')
            if kind == 'StatefulSet' and desired:
                require(count(status.get('updatedReplicas'), 0) == desired and status.get('currentRevision')
                        and status.get('currentRevision') == status.get('updateRevision'), 'StatefulSet rollout is incomplete')
            health = [desired]
        elif kind == 'DaemonSet':
            require(count(status.get('observedGeneration')) >= count(meta.get('generation')), 'DaemonSet generation is unobserved')
            desired = count(status.get('desiredNumberScheduled'))
            require(all(count(status.get(field), 0) == desired for field in
                        ('currentNumberScheduled', 'updatedNumberScheduled', 'numberReady', 'numberAvailable'))
                    and count(status.get('numberMisscheduled'), 0) == 0, 'DaemonSet rollout is incomplete')
            health = [desired]
        elif kind == 'Job':
            require(count(status.get('active'), 0) > 0 and count(status.get('failed'), 0) == 0, 'Target Job is pending or failing')
            health = [count(status.get('active'))]
        for package, digest in refs:
            live[package].add(digest)
        identities.append((key, meta['uid'], meta.get('generation'), sorted(set(refs)), health))
    return live, canonical(sorted(identities, key=lambda row: row[0]))


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise SafetyError('HTTP redirect refused')


class HTTP:
    """Bounded HTTP to explicitly trusted origins; credentials never enter logs."""
    def __init__(self, origins, token: Callable[[], str] | None = None, ca=None, basic=False):
        self.origins, self.token, self.basic = set(origins), token, basic
        self.context = ssl.create_default_context(cafile=ca)
        self.local = threading.local()

    @property
    def opener(self):
        # urllib opener handlers are per thread; only the read-only SSL context
        # is shared across the bounded read pool.
        if not hasattr(self.local, 'opener'):
            self.local.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(),
                                                           urllib.request.HTTPSHandler(context=self.context))
        return self.local.opener

    def request(self, method, url, body=None, headers=None, limit=MAX_BODY):
        read_guard()
        parsed = urllib.parse.urlsplit(url)
        require(f'{parsed.scheme}://{parsed.netloc}' in self.origins and not parsed.username
                and not parsed.password and not parsed.fragment, 'Untrusted HTTP endpoint')
        request_headers = dict(headers or {})
        if self.token:
            token = self.token()
            require(isinstance(token, str) and token and '\n' not in token and '\r' not in token, 'Invalid access token')
            request_headers['Authorization'] = ('Basic ' + base64.b64encode(('oauth2accesstoken:' + token).encode()).decode()
                                                if self.basic else 'Bearer ' + token)
        if body is not None:
            body = canonical(body).encode()
            request_headers['Content-Type'] = 'application/json'
        req = urllib.request.Request(url, data=body, method=method, headers=request_headers)
        read_guard()
        try:
            with self.opener.open(req, timeout=HTTP_TIMEOUT) as response:
                require(200 <= response.status < 300, 'Unexpected HTTP response')
                data = response.read(limit + 1)
                require(len(data) <= limit, 'HTTP response exceeds byte bound')
                return data
        except urllib.error.HTTPError as exc:
            # Never echo response bodies, URLs carrying credentials, or headers.
            status = ''
            try:
                obj = decode_json(exc.read(4096))
                value = obj.get('error', {}).get('status', '') if isinstance(obj, dict) else ''
                status = value if value in {'FAILED_PRECONDITION', 'NOT_FOUND', 'PERMISSION_DENIED', 'UNAUTHENTICATED', 'ABORTED', 'CONFLICT'} else ''
            except (SafetyError, AttributeError):
                pass
            raise HTTPFailure(exc.code, status) from None
        except (urllib.error.URLError, TimeoutError, OSError) as exc:
            raise SafetyError('HTTP transport failed; details withheld') from None

    def json(self, method, url, body=None, headers=None):
        data = self.request(method, url, body, headers)
        obj = decode_json(data) if data else {}
        require(isinstance(obj, dict), 'Expected a JSON object')
        return obj


def command_json(args, body=None, runner=None, allow_empty=False):
    try:
        if runner:
            result = runner(args, data=canonical(body) if body is not None else None)
        else:
            result = subprocess.run(args, input=canonical(body) if body is not None else None, text=True,
                                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=HTTP_TIMEOUT + 5, check=False)
    except (OSError, RuntimeError, subprocess.TimeoutExpired):
        raise SafetyError('Local command unavailable or timed out; details withheld') from None
    require(result.returncode == 0, 'Local command failed; stderr withheld to avoid credential disclosure')
    require(len(result.stdout) <= MAX_BODY, 'Local command response exceeds byte bound')
    if allow_empty and not result.stdout.strip():
        return None
    return decode_json(result.stdout)


class AccessToken:
    def __init__(self, in_cluster=False):
        self.in_cluster, self.value, self.expires = in_cluster, None, 0.0
        self.lock = threading.Lock()
        self.metadata = HTTP({'http://metadata.google.internal'})

    def __call__(self):
        with self.lock:
            read_guard()
            if self.value is None or time.monotonic() >= self.expires:
                if self.in_cluster:
                    obj = self.metadata.json('GET', 'http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token',
                                             headers={'Metadata-Flavor': 'Google'})
                    value, lifetime = obj.get('access_token'), obj.get('expires_in')
                    require(isinstance(value, str) and type(lifetime) is int and 60 < lifetime <= 7200, 'Invalid metadata token response')
                    self.value, self.expires = value, time.monotonic() + lifetime - 60
                else:
                    # Capture in memory; never put the token in subprocess argv.
                    try:
                        proc = subprocess.run(['gcloud', 'auth', 'print-access-token', '--quiet'], text=True,
                                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=25, check=False)
                    except (OSError, subprocess.TimeoutExpired):
                        raise SafetyError('Unable to obtain gcloud access token; details withheld') from None
                    require(proc.returncode == 0 and len(proc.stdout) <= 8192, 'Unable to obtain gcloud access token; stderr withheld')
                    self.value, self.expires = proc.stdout.strip(), time.monotonic() + 3000
                require(self.value and not any(c.isspace() for c in self.value), 'Invalid access token response')
            return self.value


class Kubernetes:
    RESOURCES = (('apps/v1', 'deployments'), ('apps/v1', 'statefulsets'), ('apps/v1', 'daemonsets'),
                 ('apps/v1', 'replicasets'), ('v1', 'replicationcontrollers'), ('v1', 'pods'),
                 ('batch/v1', 'jobs'), ('batch/v1', 'cronjobs'))

    def __init__(self, context=CONTEXT, in_cluster=False, command_runner=None):
        require(context == CONTEXT, 'Kubernetes context is outside the fixed target')
        self.context, self.in_cluster, self.command_runner = context, in_cluster, command_runner
        self.guard = lambda: None
        self.base = 'https://kubernetes.default.svc'
        if in_cluster:
            mount = Path('/var/run/secrets/kubernetes.io/serviceaccount')
            self.http = HTTP({self.base}, lambda: (mount / 'token').read_text().strip(), ca=str(mount / 'ca.crt'))

    @staticmethod
    def path(api, namespace, resource):
        return ('/api/v1' if api == 'v1' else '/apis/' + api) + '/namespaces/' + namespace + '/' + resource

    @staticmethod
    def normalize_objects(resource, rows):
        kinds = {'deployments': 'Deployment', 'statefulsets': 'StatefulSet', 'daemonsets': 'DaemonSet',
                 'replicasets': 'ReplicaSet', 'replicationcontrollers': 'ReplicationController',
                 'pods': 'Pod', 'jobs': 'Job', 'cronjobs': 'CronJob'}
        result = []
        for row in rows:
            require(isinstance(row, dict) and row.get('kind', kinds[resource]) == kinds[resource],
                    'Kubernetes list item has an unexpected kind')
            result.append({**row, 'kind': kinds[resource]})
        return result

    def list_resource(self, target):
        namespace, api, resource = target
        read_guard(self.guard)
        if not self.in_cluster:
            obj = command_json(['kubectl', '--context', self.context, '--request-timeout=20s', '-n', namespace,
                                'get', resource, '-o', 'json', '--chunk-size=500'], runner=self.command_runner)
            require(isinstance(obj, dict) and isinstance(obj.get('items'), list), 'Malformed kubectl list')
            return self.normalize_objects(resource, obj['items'])
        token, pages, result = '', set(), []
        for _ in range(MAX_PAGES):
            read_guard(self.guard)
            url = self.base + self.path(api, namespace, resource) + '?' + urllib.parse.urlencode({'limit': 500, 'continue': token})
            obj = self.http.json('GET', url)
            rows = obj.get('items')
            require(isinstance(rows, list), 'Malformed Kubernetes list')
            result.extend(self.normalize_objects(resource, rows))
            require(len(result) <= MAX_OBJECTS, 'Too many Kubernetes objects')
            token = obj.get('metadata', {}).get('continue', '')
            require(isinstance(token, str) and token not in pages, 'Invalid Kubernetes pagination')
            if not token:
                return result
            pages.add(token)
        raise SafetyError('Kubernetes pagination exceeds bound')

    def objects(self, namespaces=NAMESPACES):
        require(set(namespaces) == set(NAMESPACES) and len(namespaces) == len(NAMESPACES), 'All protected namespaces must be inspected')
        objects = []
        targets = [(namespace, api, resource) for namespace in namespaces for api, resource in self.RESOURCES]
        with parallel_reads(self.list_resource, targets, 'registry-workload-read') as results:
            for rows in results:
                objects.extend(rows)
                require(len(objects) <= MAX_OBJECTS, 'Too many Kubernetes objects')
        return objects

    def get_lease(self, namespace, name):
        if self.in_cluster:
            return self.http.json('GET', self.base + self.path('coordination.k8s.io/v1', namespace, 'leases/' + name))
        return command_json(['kubectl', '--context', self.context, '--request-timeout=20s', '-n', namespace,
                             'get', 'lease', name, '-o', 'json', '--ignore-not-found'], runner=self.command_runner, allow_empty=True)

    def put_lease(self, namespace, name, obj):
        if self.in_cluster:
            return self.http.json('PUT', self.base + self.path('coordination.k8s.io/v1', namespace, 'leases/' + name), obj)
        return command_json(['kubectl', '--context', self.context, '--request-timeout=20s', '-n', namespace,
                             'replace', '-f', '-', '-o', 'json'], obj, runner=self.command_runner)


    def get_cleanup_cronjob(self, namespace, name):
        if self.in_cluster:
            try:
                return self.http.json('GET', self.base + self.path('batch/v1', namespace, 'cronjobs/' + name))
            except HTTPFailure as exc:
                if exc.code == 404:
                    return None
                raise
        return command_json(['kubectl', '--context', self.context, '--request-timeout=20s', '-n', namespace,
                             'get', 'cronjob', name, '-o', 'json', '--ignore-not-found'],
                            runner=self.command_runner, allow_empty=True)


class RegistryLease:
    """Existing Lease, optimistic resourceVersion CAS, bounded renewal/release."""
    def __init__(self, kube, namespace='registry-cleanup', name='registry-retention', allow_missing=False):
        require(namespace == 'registry-cleanup' and name == 'registry-retention', 'Unexpected registry Lease scope')
        self.kube, self.namespace, self.name = kube, namespace, name
        self.holder = 'registry-retention-' + uuid.uuid4().hex
        self.stop = threading.Event()
        self.failure = None
        self.thread = None
        self.mutex = threading.Lock()
        self.uid = None
        self.confirmed_until = None
        self.allow_missing, self.missing = allow_missing, False

    def read(self):
        obj = self.kube.get_lease(self.namespace, self.name)
        if obj is None and self.allow_missing:
            require(self.kube.get_cleanup_cronjob(self.namespace, self.name) is None,
                    'Cleanup CronJob exists but the shared registry Lease is missing')
            return None
        require(isinstance(obj, dict) and obj.get('kind') == 'Lease', 'Missing registry Lease; provision it before apply')
        meta, spec = obj.get('metadata', {}), obj.get('spec', {})
        require(meta.get('name') == self.name and meta.get('namespace') == self.namespace and meta.get('resourceVersion')
                and meta.get('uid'), 'Invalid registry Lease identity')
        require(self.uid is None or meta['uid'] == self.uid, 'Registry Lease was replaced')
        require(isinstance(spec, dict), 'Malformed registry Lease spec')
        return obj

    def owned(self, obj):
        spec = obj['spec']
        require(spec.get('holderIdentity') == self.holder, 'Registry Lease ownership lost')
        duration = count(spec.get('leaseDurationSeconds'))
        renewed = timestamp(spec.get('renewTime'))
        require(0 < duration <= 300 and renewed <= utcnow() + timedelta(seconds=5)
                and utcnow() < renewed + timedelta(seconds=duration), 'Registry Lease expired or has invalid clock evidence')
        self.confirmed_until = time.monotonic() + (renewed + timedelta(seconds=duration) - utcnow()).total_seconds()

    def update(self, obj, release=False):
        # Keep the observed resourceVersion: conflicting writes fail closed.
        obj['spec'] = {**obj.get('spec', {}), 'holderIdentity': '' if release else self.holder,
                       'leaseDurationSeconds': LEASE_SECONDS, 'renewTime': isotime()}
        response = self.kube.put_lease(self.namespace, self.name, obj)
        if not release:
            self.owned(response)
        return response

    def __enter__(self):
        with self.mutex:
            obj = self.read()
            if obj is None:
                self.missing = True
                return self
            self.uid = obj['metadata']['uid']
            spec = obj['spec']
            if spec.get('holderIdentity'):
                duration = count(spec.get('leaseDurationSeconds'))
                renewed = timestamp(spec.get('renewTime'))
                require(0 < duration <= 300 and renewed <= utcnow() + timedelta(seconds=5), 'Invalid existing registry Lease')
                require(utcnow() >= renewed + timedelta(seconds=duration), 'Registry is locked by another cooperating operation')
            obj['spec']['acquireTime'] = isotime()
            self.update(obj)
            self.owned(self.read())
        self.thread = threading.Thread(target=self.renew_loop, name='registry-lease-renewal', daemon=True)
        self.thread.start()
        return self

    def renew_loop(self):
        while not self.stop.wait(LEASE_RENEW_SECONDS):
            try:
                with self.mutex:
                    obj = self.read()
                    self.owned(obj)
                    self.update(obj)
            except BaseException:
                self.failure = SafetyError('Registry Lease renewal failed; refusing further mutations')
                self.stop.set()
                return

    def check_health(self):
        """No I/O; safe inside an operator's subprocess command boundary."""
        require(self.failure is None, 'Registry Lease renewal failed')
        require(self.missing or self.confirmed_until is not None and time.monotonic() < self.confirmed_until,
                'Registry Lease has no current ownership evidence')

    def check(self):
        self.check_health()
        with self.mutex:
            obj = self.read()
            if self.missing:
                require(obj is None, 'Registry Lease was installed during this operation; retry while holding it')
            else:
                require(obj is not None, 'Registry Lease disappeared')
                self.owned(obj)
        require(self.failure is None, 'Registry Lease renewal failed')

    def __exit__(self, exc_type, exc, tb):
        if self.missing:
            return False
        try:
            self.stop.set()
            if self.thread:
                self.thread.join(HTTP_TIMEOUT + 6)
                require(not self.thread.is_alive(), 'Registry Lease renewal did not stop')
            with self.mutex:
                obj = self.read()
                require(obj is not None, 'Registry Lease disappeared before release')
                # Never clear a replacement holder, including after lease expiry.
                if obj['spec'].get('holderIdentity') == self.holder:
                    self.update(obj, release=True)
        except (SafetyError, OSError):
            if exc is not None:
                message = str(exc) if isinstance(exc, SafetyError) else 'Operation interrupted'
                raise SafetyError(message + '; registry Lease release could not be verified') from None
            raise
        return False


def registry_lock(context: str, namespace='registry-cleanup', name='registry-retention', allow_missing=False, command_runner=None):
    """Context manager for local build/deploy tooling; Lease must be precreated.

    Call the returned lock.check() immediately before registry/workload mutations.
    All cooperating actors must hold this same Lease for their entire operation.
    Explicit allow_missing supports pre-install operator tooling only after both
    the named Lease and cleanup CronJob are confirmed absent. Forbidden/transport
    errors never count as absence. command_runner(argv, data=None) may reuse an
    operator subprocess boundary and must return a CompletedProcess-like result.
    """
    return RegistryLease(Kubernetes(context=context, command_runner=command_runner), namespace, name, allow_missing)


class Registry:
    def __init__(self, token):
        self.http = HTTP({'https://artifactregistry.googleapis.com'}, token)
        self.oci = HTTP({'https://' + HOST}, token, basic=True)
        self.manifest_bytes = 0
        self.guard = lambda: None

    def get_repository(self):
        obj = self.http.json('GET', API + RESOURCE)
        require(obj.get('name') == RESOURCE and obj.get('format') == 'DOCKER' and obj.get('mode', 'STANDARD_REPOSITORY') == 'STANDARD_REPOSITORY',
                'Unexpected Artifact Registry repository')
        require(isinstance(obj.get('dockerConfig', {}), dict) and isinstance(obj.get('dockerConfig', {}).get('immutableTags', False), bool), 'Unknown repository tag immutability')
        obj['dockerConfig'] = {**obj.get('dockerConfig', {}), 'immutableTags': obj.get('dockerConfig', {}).get('immutableTags', False)}
        # A server cleanup policy could race this guarded custom policy.
        require(not obj.get('cleanupPolicies') or obj.get('cleanupPolicyDryRun') is True,
                'An active server cleanup policy conflicts with guarded retention')
        return obj

    def list_items(self, path, key):
        result, token, seen = [], '', set()
        for _ in range(MAX_PAGES):
            read_guard(self.guard)
            obj = self.http.json('GET', API + path + '?' + urllib.parse.urlencode({'pageSize': 1000, 'pageToken': token}))
            rows = obj.get(key, [])
            require(isinstance(rows, list), 'Malformed Artifact Registry list')
            result.extend(rows)
            require(len(result) <= MAX_IMAGES if key == 'dockerImages' else len(result) <= MAX_TAGS, 'Registry list exceeds bound')
            token = obj.get('nextPageToken', '')
            require(isinstance(token, str) and token not in seen, 'Invalid registry pagination')
            if not token:
                return result
            seen.add(token)
        raise SafetyError('Registry pagination exceeds bound')

    def catalog(self):
        rows = self.list_items(RESOURCE + '/dockerImages', 'dockerImages')
        versions, global_rows = [], []
        for row in rows:
            require(isinstance(row, dict) and isinstance(row.get('uri'), str) and row['uri'].startswith(PREFIX), 'Invalid Docker image catalog URI')
            match = re.fullmatch(r'([a-z0-9_.-]+)@(sha256:[0-9a-f]{64})', row['uri'][len(PREFIX):])
            require(match is not None, 'Malformed Docker image catalog URI')
            package, digest = match.groups()
            require(row.get('name') == RESOURCE + '/dockerImages/' + package + '@' + digest, 'Catalog resource and URI disagree')
            tags = row.get('tags', [])
            require(isinstance(tags, list) and all(isinstance(tag, str) and TAG_RE.fullmatch(tag) for tag in tags)
                    and len(set(tags)) == len(tags), 'Malformed Docker catalog tags')
            created = row.get('uploadTime')
            timestamp(created)
            global_rows.append((package, digest, sorted(tags), created, row.get('mediaType')))
            if package in PACKAGES:
                versions.append(Version(package, digest, tuple(sorted(tags)), created, row.get('mediaType')))
        require(len({(row[0], row[1]) for row in global_rows}) == len(global_rows), 'Duplicate registry catalog entry')
        # Independent tags endpoint must agree; list responses alone may be a
        # non-atomic observation during a push, so disagreement always aborts.
        def check_package_tags(package):
            expected = {tag: row.digest for row in versions if row.package == package for tag in row.tags}
            actual = {}
            base = RESOURCE + '/packages/' + package
            for row in self.list_items(base + '/tags', 'tags'):
                require(isinstance(row, dict) and isinstance(row.get('name'), str) and row['name'].startswith(base + '/tags/'), 'Invalid tag resource')
                tag = row['name'][len(base + '/tags/'):]
                require(TAG_RE.fullmatch(tag) is not None and tag not in actual, 'Malformed or duplicate registry tag')
                version = row.get('version')
                require(isinstance(version, str) and version.startswith(base + '/versions/'), 'Tag points outside its package')
                digest = version[len(base + '/versions/'):]
                require(DIGEST_RE.fullmatch(digest) is not None, 'Malformed tag version')
                actual[tag] = digest
            return package, expected, actual
        present = sorted({row.package for row in versions})
        # A package absent from dockerImages has no versions/tags; avoid a 404
        # when bootstrapping the cleanup worker's own package.
        with parallel_reads(check_package_tags, present, 'registry-tags-read') as results:
            observations = list(results)
        fingerprint = canonical(sorted(global_rows))
        if any(expected != actual for _, expected, actual in observations):
            actual_tags = {package: {} for package in PACKAGES}
            actual_tags.update({package: actual for package, _, actual in observations})
            raise CatalogMismatch(fingerprint, canonical(actual_tags))
        return tuple(sorted(versions, key=lambda row: (row.package, row.digest))), fingerprint

    def graph(self, versions, packages):
        result = {package: {} for package in packages}
        def fetch(row):
            read_guard(self.guard)
            url = 'https://' + HOST + '/v2/' + PROJECT + '/' + REPOSITORY + '/' + row.package + '/manifests/' + row.digest
            data = self.oci.request('GET', url, headers={'Accept': ', '.join(sorted(MEDIA_TYPES)), 'Accept-Encoding': 'identity'}, limit=MAX_MANIFEST_BYTES)
            return row, parse_manifest(row.digest, data, row.media_type)
        selected = [row for row in versions if row.package in result]
        with parallel_reads(fetch, selected, 'registry-manifest-read') as results:
            for row, manifest in results:
                self.manifest_bytes += manifest.size
                require(self.manifest_bytes <= MAX_GRAPH_BYTES, 'OCI graph exceeds total byte bound')
                result[row.package][row.digest] = manifest
        return result

    def immutable(self, enabled):
        # Exact field mask preserves scanning and all other repository policy.
        return self.http.json('PATCH', API + RESOURCE + '?updateMask=dockerConfig.immutableTags',
                              {'name': RESOURCE, 'dockerConfig': {'immutableTags': enabled}})

    def delete_tag(self, package, tag):
        require(package in PACKAGES and TAG_RE.fullmatch(tag) is not None, 'Invalid tag deletion target')
        self.http.json('DELETE', API + RESOURCE + '/packages/' + package + '/tags/' + tag)

    def delete_version(self, package, digest, force=False):
        require(package in PACKAGES and DIGEST_RE.fullmatch(digest) is not None, 'Invalid version deletion target')
        # force is allowed only by execute() after exact obsolete tag-set
        # comparison. Root+tag removal is one operation so remaining obsolete
        # releases stay discoverable if the process stops between roots.
        require(type(force) is bool, 'Invalid deletion force value')
        return self.http.json('DELETE', API + RESOURCE + '/packages/' + package + '/versions/' + digest + '?force=' + str(force).lower())

    def wait_operation(self, obj, check):
        require(isinstance(obj, dict) and isinstance(obj.get('name'), str)
                and re.fullmatch(re.escape(f'projects/{PROJECT}/locations/{REGION}/operations/') + r'[A-Za-z0-9_-]+', obj['name']),
                'Unexpected deletion operation identity')
        for _ in range(30):
            check()
            if obj.get('done') is True:
                require('error' not in obj, 'Registry deletion operation failed; details withheld')
                return
            time.sleep(1)
            obj = self.http.json('GET', API + obj['name'])
        raise SafetyError('Registry deletion operation exceeded wait bound')


def repository_policy(obj):
    # sizeBytes/updateTime legitimately change during deletion; policy does not.
    keys = ('name', 'format', 'mode', 'dockerConfig', 'cleanupPolicies', 'cleanupPolicyDryRun',
            'vulnerabilityScanningConfig', 'kmsKeyName')
    return {key: obj[key] for key in keys if key in obj}


def expected_catalog_fingerprint(global_fingerprint, package, digest, tag=None, expected_tags=()):
    rows = decode_json(global_fingerprint)
    found = False
    result = []
    for row in rows:
        if row[0] == package and row[1] == digest:
            found = True
            if tag is None:
                require(set(row[2]) == set(expected_tags), 'Refusing deletion with an unexpected tag set')
                continue
            require(tag in row[2], 'Planned tag is no longer on its digest')
            row[2].remove(tag)
        result.append(row)
    require(found, 'Deletion target missing from expected catalog')
    return canonical(result)


def catalog_tag_state(fingerprint):
    state = {package: {} for package in PACKAGES}
    for package, digest, tags, created, media in decode_json(fingerprint):
        if package in state:
            for tag in tags:
                state[package][tag] = digest
    return canonical(state)


def root_untagged_state(fingerprint, package, digest, expected_tags):
    state = decode_json(fingerprint)
    for row in state:
        if row[0] == package and row[1] == digest:
            require(set(row[2]) == set(expected_tags), 'Unexpected tags in root transition')
            row[2] = []
            return canonical(state)
    raise SafetyError('Root transition is missing its planned version')


@contextmanager
def termination_guard():
    def stop(signum, frame):
        raise SafetyError('Termination requested; applying cleanup/restoration')
    previous = {sig: signal.getsignal(sig) for sig in (signal.SIGINT, signal.SIGTERM)}
    try:
        for sig in previous:
            signal.signal(sig, stop)
        yield
    finally:
        for sig, handler in previous.items():
            signal.signal(sig, handler)


@contextmanager
def restoration_guard():
    # A second graceful signal must not interrupt restoration. SIGKILL, node loss,
    # and an inaccessible API cannot be recovered by any process-level finally.
    previous = {sig: signal.getsignal(sig) for sig in (signal.SIGINT, signal.SIGTERM)}
    try:
        for sig in previous:
            signal.signal(sig, signal.SIG_IGN)
        yield
    finally:
        for sig, handler in previous.items():
            signal.signal(sig, handler)


def execute(registry, kube, packages, apply=False, allow_immutability_change=False, namespaces=NAMESPACES, lock=None):
    """Collect/plan/revalidate/apply. Dependency-injected clients enable offline QA."""
    deadline = time.monotonic() + RUN_SECONDS
    def health():
        require(time.monotonic() < deadline, 'Cleanup exceeded run deadline')
        if lock:
            lock.check_health()
    registry.guard = kube.guard = health
    def bounded():
        health()
        if lock:
            lock.check()
    bounded()
    repository = registry.get_repository()
    require(repository['dockerConfig']['immutableTags'] is True, 'Repository must start with immutable tags enabled')
    initial_policy = repository_policy(repository)
    versions, fingerprint = registry.catalog()
    live, workloads = workload_snapshot(kube.objects(namespaces), versions)
    graph = registry.graph(versions, packages)
    plan = plan_retention(versions, graph, live, packages)
    # Bracket the potentially long graph download with fresh evidence.
    fresh_versions, fresh_fingerprint = registry.catalog()
    fresh_live, fresh_workloads = workload_snapshot(kube.objects(namespaces), fresh_versions)
    require(fresh_fingerprint == fingerprint and fresh_workloads == workloads and fresh_live == live,
            'Catalog or workload changed while planning')
    require(repository_policy(registry.get_repository()) == initial_policy, 'Repository policy changed while planning')
    if not apply:
        return plan
    require(lock is not None, 'Apply requires the shared registry Lease')
    require(allow_immutability_change, 'Apply requires --allow-immutability-change')
    if not any(row.delete_tags or row.delete_versions for row in plan.packages):
        return plan
    mutable_policy = {**initial_policy, 'dockerConfig': {**initial_policy['dockerConfig'], 'immutableTags': False}}
    restore_needed = False

    def revalidate(expected):
        bounded()
        current_versions, current_fingerprint = registry.catalog()
        require(current_fingerprint == expected, 'Registry catalog drift detected; refusing further deletion')
        _, current_workloads = workload_snapshot(kube.objects(namespaces), current_versions)
        require(current_workloads == workloads, 'Workload changed; refusing further deletion')
        require(repository_policy(registry.get_repository()) == mutable_policy, 'Repository policy changed during cleanup')
        bounded()

    def observe_removal(before, after, intermediate=None):
        nonlocal versions, fingerprint
        allowed = {before, after} | ({intermediate} if intermediate is not None else set())
        allowed_tags = {catalog_tag_state(state) for state in allowed}
        for _ in range(20):
            bounded()
            try:
                current_versions, observed = registry.catalog()
            except CatalogMismatch as exc:
                require(exc.fingerprint in allowed and exc.tags in allowed_tags,
                        'Unexpected registry catalog drift during deletion readback')
                time.sleep(1)
                continue
            require(observed in allowed, 'Unexpected registry catalog drift during deletion readback')
            if observed == after:
                versions, fingerprint = current_versions, observed
                return
            time.sleep(1)
        raise SafetyError('Deletion catalog readback exceeded wait bound')

    try:
        bounded()
        restore_needed = True  # Includes uncertain failures of the PATCH itself.
        registry.immutable(False)
        require(repository_policy(registry.get_repository()) == mutable_policy, 'Temporary tag policy readback failed')
        for row in plan.packages:
            candidate_versions = set(row.delete_versions)
            for tag, digest in row.delete_tags:
                if digest in candidate_versions:
                    continue  # Removed atomically with its obsolete version.
                revalidate(fingerprint)
                after = expected_catalog_fingerprint(fingerprint, row.package, digest, tag)
                registry.delete_tag(row.package, tag)
                observe_removal(fingerprint, after)
            for digest in row.delete_versions:
                # Parent operations and catalog readback complete before children.
                # Some registries briefly retain internal parent references.
                for attempt in range(4):
                    revalidate(fingerprint)
                    old_tags = tuple(tag for tag, root in row.delete_tags if root == digest)
                    after = expected_catalog_fingerprint(fingerprint, row.package, digest, expected_tags=old_tags)
                    try:
                        operation = registry.delete_version(row.package, digest, force=bool(old_tags))
                        break
                    except HTTPFailure as exc:
                        if exc.code not in (400, 409) or exc.status != 'FAILED_PRECONDITION' or attempt == 3:
                            raise
                        time.sleep(2 ** attempt)
                registry.wait_operation(operation, health)
                intermediate = root_untagged_state(fingerprint, row.package, digest, old_tags) if old_tags else None
                observe_removal(fingerprint, after, intermediate)
        revalidate(fingerprint)
        final_live, _ = workload_snapshot(kube.objects(namespaces), versions)
        final_graph = {package: {digest: manifest for digest, manifest in nodes.items()
                                if any(row.package == package and row.digest == digest for row in versions)}
                       for package, nodes in graph.items()}
        final_plan = plan_retention(versions, final_graph, final_live, packages)
        require(not any(row.delete_tags for row in final_plan.packages), 'Final tagged-release retention verification failed')
    finally:
        if restore_needed:
            with restoration_guard():
                restored = False
                for attempt in range(3):
                    try:
                        registry.immutable(True)
                        require(repository_policy(registry.get_repository()) == initial_policy, 'Repository policy restoration readback failed')
                        restored = True
                        break
                    except (SafetyError, OSError):
                        if attempt < 2:
                            time.sleep(1)
                require(restored, 'CRITICAL: immutableTags=true restoration could not be verified; operator action required')
    return plan


def arguments(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--project', default=PROJECT)
    parser.add_argument('--region', default=REGION)
    parser.add_argument('--repository', default=REPOSITORY)
    parser.add_argument('--cluster', default=CLUSTER)
    parser.add_argument('--context', default=CONTEXT)
    parser.add_argument('--namespaces', default=','.join(NAMESPACES))
    parser.add_argument('--packages', default=','.join(PACKAGES))
    parser.add_argument('--keep', type=int, default=3)
    parser.add_argument('--keep3', dest='keep', action='store_const', const=3)
    parser.add_argument('--apply', action='store_true')
    parser.add_argument('--in-cluster', action='store_true')
    parser.add_argument('--allow-immutability-change', action='store_true')
    args = parser.parse_args(argv)
    require((args.project, args.region, args.repository, args.cluster) == (PROJECT, REGION, REPOSITORY, CLUSTER),
            'Cleanup is restricted to the approved repository and cluster')
    require(args.context == CONTEXT, 'Kubernetes context is outside the fixed target')
    args.namespaces = tuple(args.namespaces.split(','))
    args.packages = tuple(args.packages.split(','))
    require(set(args.namespaces) == set(NAMESPACES) and len(args.namespaces) == len(NAMESPACES), 'All protected namespaces are required')
    require(args.keep == 3 and bool(args.packages) and set(args.packages) <= set(PACKAGES)
            and len(args.packages) == len(set(args.packages)), 'Only allowlisted packages and strict three-release retention are supported')
    require(not args.apply or args.allow_immutability_change, '--apply requires --allow-immutability-change')
    return args


def main(argv=None):
    try:
        args = arguments(argv)
        kube = Kubernetes(context=args.context, in_cluster=args.in_cluster)
        registry = Registry(AccessToken(args.in_cluster))
        with termination_guard():
            if args.apply:
                with RegistryLease(kube) as lock:
                    plan = execute(registry, kube, args.packages, True, args.allow_immutability_change, args.namespaces, lock)
            else:
                plan = execute(registry, kube, args.packages, namespaces=args.namespaces)
        print(json.dumps({'mode': 'applied' if args.apply else 'dry-run', **plan.report()}, sort_keys=True, indent=2))
        return 0
    except (SafetyError, OSError) as exc:
        # All raised messages here are fixed/sanitized; do not print raw HTTP,
        # kubectl, metadata or gcloud response bodies or credential material.
        print(str(exc) if isinstance(exc, SafetyError) else 'Local I/O failed; details withheld', file=sys.stderr)
        return 1


if __name__ == '__main__':
    sys.exit(main())
