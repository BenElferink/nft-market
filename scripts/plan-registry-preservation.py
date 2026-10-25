#!/usr/bin/env python3
"""Strict offline required-image metadata review; never a pruning/enable plan."""
import argparse
from collections import deque
from datetime import datetime, timedelta, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys

REPOSITORY = 'projects/ben-gcloud/locations/us-central1/repositories/nft-market'
PREFIX = 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/'
CONTEXT = 'gke_ben-gcloud_us-central1_aggro'
PRUNER = 'k8s/registry-cleanup/CronJob/registry-retention'
PRUNER_UID = '9c734ff7-f6ee-4822-9126-81ff9103f75f'
SCOPES = ('gkeWorkloads', 'runServices', 'runRevisions', 'runJobs', 'runExecutions', 'workerPools', 'workerPoolRevisions', 'otherConsumers')
PARENTS = {'runRevisions': 'runServices', 'runExecutions': 'runJobs', 'workerPoolRevisions': 'workerPools'}
PIN_REASONS = {'migration', 'recovery', 'rollback', 'published-static', 'frozen-release'}
MAX_BYTES = 8 * 1024 * 1024
MAX_ITEMS = 5000


def require(ok, label):
    if not ok:
        raise ValueError(label)


def keys(value, expected):
    require(isinstance(value, dict) and set(value) == set(expected), 'Missing or unsupported metadata fields')


def sha(value):
    return isinstance(value, str) and re.fullmatch(r'[a-f0-9]{64}', value) is not None


def evidence(value):
    require(value is None or sha(value), 'Evidence must be a SHA256 or unknown')


def text_id(value):
    return isinstance(value, str) and re.fullmatch(r'[A-Za-z0-9_][A-Za-z0-9/_.:@-]{0,1023}', value) is not None and '://' not in value


def stamp(value):
    require(isinstance(value, str) and re.fullmatch(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?(?:Z|\+00:00)', value), 'UTC metadata timestamp required')
    return datetime.fromisoformat(value.replace('Z', '+00:00'))


def fresh(value, now, collected):
    return value is not None and now - timedelta(hours=24) <= stamp(value) <= collected <= now


def reference(value, immutable=False):
    require(isinstance(value, str) and len(value) <= 512 and re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9./:_-]*(?:@sha256:[0-9a-f]{64})?', value) and '://' not in value,
            'Image reference is not secret-free canonical metadata')
    if immutable:
        require('/' in value and '@sha256:' in value, 'Immutable full image reference required')
    return value


def image_repository(value):
    base = value.split('@', 1)[0]
    head, separator, tail = base.rpartition('/')
    return head + separator + tail.split(':', 1)[0]


def pairs(items):
    result = {}
    for key, value in items:
        require(key not in result, 'Duplicate JSON field')
        result[key] = value
    return result


def read(path):
    path = Path(path); before = path.lstat()
    require(stat.S_ISREG(before.st_mode) and before.st_size <= MAX_BYTES, 'Bounded regular JSON required')
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), 'rb') as stream:
        opened = os.fstat(stream.fileno())
        require((opened.st_dev, opened.st_ino) == (before.st_dev, before.st_ino), 'Input replaced')
        raw = stream.read(MAX_BYTES + 1); after = os.fstat(stream.fileno())
        require(len(raw) == opened.st_size and len(raw) <= MAX_BYTES and
                (opened.st_size, opened.st_mtime_ns, opened.st_ctime_ns) == (after.st_size, after.st_mtime_ns, after.st_ctime_ns), 'Input changed')
    def constant(_):
        raise ValueError('Nonfinite JSON')
    return json.loads(raw, object_pairs_hook=pairs, parse_constant=constant), hashlib.sha256(raw).hexdigest()


def build(inventory, inventory_sha, now):
    keys(inventory, {'schemaVersion', 'observedAt', 'repository', 'scopes', 'frozenPins', 'catalog', 'oci', 'pruning'})
    require(type(inventory['schemaVersion']) is int and inventory['schemaVersion'] == 1 and inventory['repository'] == REPOSITORY and sha(inventory_sha), 'Wrong inventory version/repository/hash')
    require(isinstance(now, datetime) and now.utcoffset() == timedelta(0), 'UTC planner clock required')
    collected = stamp(inventory['observedAt'])
    gaps, roots, unresolved, mappings = set(), {}, [], []
    if not now - timedelta(hours=24) <= collected <= now:
        gaps.add('inventory: stale or future collection')

    def collection(value, label, item_keys=None):
        if value is None:
            gaps.add(label + ': inventory unknown'); return []
        extra = {'context', 'clusterUID', 'namespaceCoverage'} if label == 'gkeWorkloads' else set()
        keys(value, {'observedAt', 'complete', 'evidenceSHA256', 'absenceBasis', 'items'} | extra)
        require(value['complete'] is None or type(value['complete']) is bool, 'Explicit completeness required')
        evidence(value['evidenceSHA256'])
        require(isinstance(value['items'], list) and len(value['items']) <= MAX_ITEMS, 'Bounded metadata list required')
        require(value['absenceBasis'] in ['observed-list', 'zero-parents', 'unknown'], 'Explicit absence basis required')
        if value['complete'] is not True or not sha(value['evidenceSHA256']) or not fresh(value['observedAt'], now, collected) or value['absenceBasis'] == 'unknown':
            gaps.add(label + ': incomplete, stale or unsupported collection evidence')
        if value['absenceBasis'] == 'zero-parents' and (label not in PARENTS or value['items']):
            gaps.add(label + ': zero-parent absence is unsupported')
        for item in value['items']:
            if item_keys is not None:
                keys(item, item_keys)
        return value['items']

    def add(image, reason):
        reference(image, immutable=True)
        roots.setdefault(image, []).append(reason)

    keys(inventory['scopes'], SCOPES)
    scope_items, identities = {}, {}
    for label in SCOPES:
        block = inventory['scopes'][label]
        items = collection(block, label, {'resource', 'uid', 'parent', 'containers'})
        scope_items[label] = items; identities[label] = set()
        if label == 'gkeWorkloads' and block is not None:
            if block['context'] != CONTEXT or not text_id(block['clusterUID']) or block['namespaceCoverage'] != 'all-namespaces':
                gaps.add('gkeWorkloads: exact cluster identity/all-namespace coverage missing')
        for ordinal, item in enumerate(items):
            require(text_id(item['resource']) and (item['uid'] is None or text_id(item['uid'])) and (item['parent'] is None or text_id(item['parent'])), 'Invalid metadata identity')
            if label == 'gkeWorkloads':
                require(item['resource'].startswith('k8s/'), 'Wrong GKE resource boundary')
            elif label != 'otherConsumers':
                require(item['resource'].startswith('projects/ben-gcloud/locations/us-central1/'), 'Wrong regional Run resource boundary')
            old_uid = next((row['uid'] for row in items[:ordinal] if row['resource'] == item['resource']), item['uid'])
            if old_uid != item['uid'] or item['uid'] is None:
                gaps.add(label + ': missing or conflicting resource UID')
            identities[label].add(item['resource'])
            if item['containers'] is None or item['containers'] == []:
                gaps.add(label + ': container inventory unknown or empty')
                continue
            require(isinstance(item['containers'], list) and len(item['containers']) <= 256, 'Explicit bounded container metadata required')
            for index, container in enumerate(item['containers']):
                keys(container, {'name', 'source', 'image', 'resolvedImage', 'resolutionSHA256'})
                require(container['name'] is None or text_id(container['name']), 'Invalid container name')
                require(container['source'] in ['template', 'runtime', 'init', 'ephemeral', 'unspecified'], 'Container source required')
                evidence(container['resolutionSHA256'])
                requested = container['image']; resolved = container['resolvedImage']
                if container['source'] == 'unspecified':
                    gaps.add(label + ': container source unknown')
                if requested is not None:
                    reference(requested)
                reason = {'scope': label, 'resource': item['resource'], 'uid': item['uid'], 'recordOrdinal': ordinal,
                          'containerOrdinal': index, 'containerName': container['name'], 'source': container['source']}
                if requested is not None and '@sha256:' in requested:
                    add(requested, {**reason, 'reference': 'requested'})
                if resolved is not None:
                    reference(resolved, immutable=True)
                    require(requested is None or image_repository(requested) == image_repository(resolved), 'Resolved image repository mismatch')
                    add(resolved, {**reason, 'reference': 'resolved'})
                    if resolved != requested and not sha(container['resolutionSHA256']):
                        gaps.add(label + ': requested/resolved provenance missing')
                    if requested is not None and '@sha256:' in requested and resolved != requested:
                        mappings.append((requested, resolved))
                elif requested is None or '@sha256:' not in requested:
                    unresolved.append({**reason, 'image': requested})
                    gaps.add(label + ': mutable/unresolved image reference')
                if requested is None:
                    gaps.add(label + ': requested image unknown')
    for label, parent_label in PARENTS.items():
        block = inventory['scopes'][label]
        if block is not None and block['absenceBasis'] == 'zero-parents':
            parent = inventory['scopes'][parent_label]
            if parent is None or parent['complete'] is not True or not sha(parent['evidenceSHA256']) or not fresh(parent['observedAt'], now, collected) or scope_items[parent_label]:
                gaps.add(label + ': zero-parent absence lacks complete fresh parent evidence')
        for item in scope_items[label]:
            if item['parent'] not in identities[parent_label]:
                gaps.add(label + ': parent inventory/link missing')

    pins = collection(inventory['frozenPins'], 'frozenPins', {'image', 'reason', 'evidenceSHA256'})
    for index, pin in enumerate(pins):
        reference(pin['image'], immutable=True)
        require(pin['reason'] in PIN_REASONS, 'Explicit frozen pin reason required')
        evidence(pin['evidenceSHA256'])
        if not sha(pin['evidenceSHA256']):
            gaps.add('frozenPins: provenance missing')
        add(pin['image'], {'scope': 'frozenPins', 'reason': pin['reason'], 'ordinal': index, 'evidenceSHA256': pin['evidenceSHA256']})

    catalog_items = collection(inventory['catalog'], 'catalog')
    require(len(catalog_items) == len(set(catalog_items)), 'Duplicate catalog image')
    for image in catalog_items:
        reference(image, immutable=True); require(image.startswith(PREFIX), 'Catalog outside fixed repository')
    catalog = set(catalog_items)
    nodes = {}
    for item in collection(inventory['oci'], 'oci', {'image', 'children', 'subject', 'evidenceSHA256'}):
        image = reference(item['image'], immutable=True)
        require(image.startswith(PREFIX) and image not in nodes and isinstance(item['children'], list) and len(item['children']) <= 1000 and len(item['children']) == len(set(item['children'])), 'Invalid/duplicate OCI metadata')
        for child in item['children'] + ([item['subject']] if item['subject'] is not None else []):
            reference(child, immutable=True); require(child.startswith(PREFIX), 'OCI edge outside fixed repository')
        evidence(item['evidenceSHA256'])
        nodes[image] = item
        if not sha(item['evidenceSHA256']):
            gaps.add('OCI: manifest provenance missing')
    reverse = {}
    for image, node in nodes.items():
        for child in node['children'] + ([node['subject']] if node['subject'] else []):
            reverse.setdefault(child, set()).add(image)
    for requested, resolved in mappings:
        pending, seen = [requested], set()
        while pending:
            image = pending.pop()
            if image not in seen:
                seen.add(image); pending.extend(nodes.get(image, {}).get('children', []))
        if resolved not in seen:
            gaps.add('OCI: requested index/resolved child relationship not supplied')
    required = {image for image in roots if image.startswith(PREFIX)}
    queue, seen = deque(sorted(required)), set()
    reasons = {image: [{'kind': 'direct-reference'}] for image in required}
    while queue:
        image = queue.popleft()
        if image in seen:
            continue
        seen.add(image); node = nodes.get(image)
        if image not in catalog:
            gaps.add('catalog: required digest is absent or not inventoried')
        edges = [(parent, 'parent-or-referrer', image) for parent in sorted(reverse.get(image, set()))]
        if node is None:
            gaps.add('OCI: required manifest metadata missing')
        else:
            edges.extend((child, 'child', image) for child in node['children'])
            if node['subject'] is not None:
                edges.append((node['subject'], 'subject', image))
        for related, relation, origin in edges:
            reasons.setdefault(related, []).append({'kind': relation, 'from': origin})
            if related not in required:
                required.add(related); queue.append(related)

    pruning = inventory['pruning']
    keys(pruning, {'disposition', 'dispositionSHA256', 'guard', 'coordination'})
    require(pruning['disposition'] in ['unknown', 'ongoing-disabled', 'reviewed-shared-coordination'], 'Explicit pruning disposition required')
    evidence(pruning['dispositionSHA256'])
    guard = pruning['guard']
    if guard is None:
        gaps.add('pruning: suspension guard unknown')
    else:
        keys(guard, {'context', 'resource', 'expectedUID', 'observedUID', 'suspended', 'idleVerified', 'observedAt', 'evidenceSHA256'})
        evidence(guard['evidenceSHA256'])
        if not (guard['context'] == CONTEXT and guard['resource'] == PRUNER and guard['expectedUID'] == PRUNER_UID and guard['expectedUID'] == guard['observedUID'] and guard['suspended'] is True and guard['idleVerified'] is True and sha(guard['evidenceSHA256']) and fresh(guard['observedAt'], now, collected)):
            gaps.add('pruning: exact-UID fresh suspended/idle guard missing or changed')
    if pruning['disposition'] == 'unknown' or not sha(pruning['dispositionSHA256']):
        gaps.add('pruning: ongoing-disabled disposition or separately reviewed shared coordination undecided')
    if pruning['disposition'] == 'reviewed-shared-coordination':
        coordination = pruning['coordination']
        if coordination is None:
            gaps.add('pruning: outside-GKE shared coordination missing')
        else:
            keys(coordination, {'outsideGKE', 'allActorsCovered', 'lockResource', 'observedAt', 'evidenceSHA256'})
            evidence(coordination['evidenceSHA256'])
            if not (coordination['outsideGKE'] is True and coordination['allActorsCovered'] is True and text_id(coordination['lockResource']) and not coordination['lockResource'].startswith('k8s/') and sha(coordination['evidenceSHA256']) and fresh(coordination['observedAt'], now, collected)):
                gaps.add('pruning: outside-GKE publisher/deployer/pruner coordination unqualified')
    else:
        require(pruning['coordination'] is None, 'Coordination supplied under wrong disposition')

    dispositions = []
    for image in sorted(catalog | required | set(nodes) | set(reverse)):
        dispositions.append({'image': image, 'disposition': 'preserve-required' if image in required else 'preserve-unclassified',
                             'catalogPresent': image in catalog, 'reasons': reasons.get(image, []),
                             'provenanceSHA256': nodes.get(image, {}).get('evidenceSHA256'), 'OCIBytesVerified': False})
    for image in sorted(set(roots) - required):
        dispositions.append({'image': image, 'disposition': 'outside-registry-preserve-reference', 'OCIBytesVerified': False})
    return {'schemaVersion': 1, 'kind': 'AggroRegistryPreservationReview', 'execution': 'not-authorized',
            'inventorySHA256': inventory_sha, 'repository': REPOSITORY, 'regionalBoundary': 'ben-gcloud/us-central1',
            'status': 'supplied-metadata-incomplete' if gaps else 'supplied-metadata-consistent', 'gaps': sorted(gaps),
            'requiredRoots': [{'image': image, 'reasons': roots[image]} for image in sorted(roots)],
            'dispositions': dispositions, 'unresolvedReferences': unresolved, 'pruningDisposition': pruning['disposition'],
            'authorizesDeletion': False, 'authorizesReactivation': False, 'OCIBytesVerified': False, 'providerProvenanceVerified': False,
            'limitations': ['All coverage, UID and provenance receipts are operator-supplied metadata, not native proof from this tool',
                            'All supplied revisions/executions/pins are preserved regardless of traffic, scale or terminal state',
                            'OCI relationships are metadata-only; retain associated parents, children, subjects and referrers conservatively',
                            'Config/layer blobs remain provider-owned components; never standalone deletion candidates',
                            'Unreferenced/unknown digests remain preserved; reactivation requires separate execution review/authority']}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--inventory', required=True, type=Path)
    parser.add_argument('--now', help='UTC for reproducible offline review')
    parser.add_argument('--out', type=Path, help='New mode0600 local review artifact; never overwrites')
    args = parser.parse_args(argv)
    try:
        value, inventory_sha = read(args.inventory)
        result = build(value, inventory_sha, stamp(args.now) if args.now else datetime.now(timezone.utc))
        raw = (json.dumps(result, sort_keys=True, indent=2, allow_nan=False) + '\n').encode()
        if args.out:
            with os.fdopen(os.open(args.out, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'wb') as output:
                output.write(raw)
        else:
            sys.stdout.write(raw.decode())
        return 2 if result['gaps'] else 0
    except (ValueError, TypeError, KeyError, AttributeError, OSError, OverflowError, RecursionError):
        print('Registry preservation input refused; raw metadata withheld. No operation was performed.', file=sys.stderr)
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
