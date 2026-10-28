#!/usr/bin/env python3
"""Offline NFT-200 inventory review. No cloud clients, subprocesses or apply mode."""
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

CONTEXT = 'gke_ben-gcloud_us-central1_aggro'
CLUSTER = 'gcp/container/projects/ben-gcloud/locations/us-central1/clusters/aggro'
READS = {'workloads', 'postgres', 'storage', 'routing', 'disks', 'forwardingRules', 'addresses', 'sqlInstances'}
COVERAGE = {'workloads', 'operators', 'poolers', 'routing', 'cluster', 'storage', 'disks',
            'sql-instances', 'network', 'buckets-backups-archive', 'registry-images', 'external-consumers'}
COSTS = {'compute', 'sql', 'disks', 'network-ips', 'backup', 'storage-soft-delete', 'archive',
         'registry-collector', 'provider', 'other-cloud', 'media-storefront-engineering', 'migration-backfill'}
PROTECTED_KINDS = {'CloudSQL', 'Backup', 'ScheduledBackup', 'ObjectStore', 'VolumeSnapshot', 'VolumeSnapshotContent'}
OBLIGATIONS = {'rollback', 'retained-backup', 'soft-delete', 'archive', 'shared-network', 'media', 'console', 'registry', 'recovery-config', 'recovery-images', 'migration-checkpoints', 'source-required'}
CANDIDATE_KINDS = {'GKECluster', 'Deployment', 'StatefulSet', 'DaemonSet', 'ReplicaSet', 'Pod', 'Job', 'CronJob', 'Cluster', 'Pooler', 'Service', 'Gateway', 'HTTPRoute', 'HealthCheckPolicy', 'GCPBackendPolicy', 'Certificate', 'CertificateMap', 'CertificateMapEntry', 'PersistentVolumeClaim', 'PersistentVolume', 'PodDisruptionBudget', 'ServiceAccount', 'Role', 'RoleBinding', 'ClusterRole', 'ClusterRoleBinding', 'Secret', 'ConfigMap', 'NetworkPolicy', 'disks', 'forwardingRules', 'addresses'}
PRUNER = 'k8s/registry-cleanup/CronJob/registry-retention'
RECORD_KEYS = {'id', 'expectedUID', 'ownership', 'ownershipSHA256', 'superseded', 'dependsOn',
               'activeReferences', 'referencesComplete', 'obligations', 'writer', 'frozen',
               'freezeSHA256', 'freezeObservedAt'}
SHA = re.compile(r'[a-f0-9]{64}\Z')
PART = re.compile(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,252}\Z')


def require(ok, message):
    if not ok:
        raise ValueError(message)


def hashed(value):
    return isinstance(value, str) and SHA.fullmatch(value) is not None


def fields(value, allowed):
    require(isinstance(value, dict) and not set(value) - set(allowed), 'Unexpected input fields')


def pairs(values):
    result = {}
    for key, value in values:
        require(key not in result, 'Duplicate JSON key')
        result[key] = value
    return result


def read(path):
    path = Path(path)
    before = path.lstat()
    require(stat.S_ISREG(before.st_mode) and before.st_size <= 8 * 1024 * 1024, 'Bounded regular input required')
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), 'rb') as handle:
        opened = os.fstat(handle.fileno())
        require((opened.st_dev, opened.st_ino) == (before.st_dev, before.st_ino), 'Input replaced')
        raw = handle.read(8 * 1024 * 1024 + 1)
        after = os.fstat(handle.fileno())
        require(len(raw) == opened.st_size and (opened.st_size, opened.st_mtime_ns, opened.st_ctime_ns) ==
                (after.st_size, after.st_mtime_ns, after.st_ctime_ns), 'Input changed')
    def constant(_):
        raise ValueError('Nonfinite JSON')
    return json.loads(raw, object_pairs_hook=pairs, parse_constant=constant), hashlib.sha256(raw).hexdigest()


def stamp(value):
    require(isinstance(value, str) and re.fullmatch(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?(?:Z|\+00:00)', value), 'UTC timestamp required')
    return datetime.fromisoformat(value.replace('Z', '+00:00'))


def fresh(value, now):
    return isinstance(value, str) and now - timedelta(hours=24) <= stamp(value) <= now


def uid(value):
    return isinstance(value, str) and re.fullmatch(r'[A-Za-z0-9_.:-]{1,128}', value) is not None


def part(value):
    require(isinstance(value, str) and PART.fullmatch(value), 'Invalid resource metadata')
    return value


def strings(value):
    require(isinstance(value, list) and len(value) <= 1024 and len(value) == len(set(value)) and
            all(isinstance(x, str) and 0 < len(x) <= 1024 and not any(ord(c) < 32 for c in x) for x in value), 'Bounded unique strings required')
    return value


def compute_id(link):
    prefix = 'https://www.googleapis.com/compute/v1/'
    require(isinstance(link, str) and link.startswith(prefix + 'projects/ben-gcloud/') and
            re.fullmatch(r'[A-Za-z0-9/_.-]+', link[len(prefix):]), 'Exact project resource link required')
    return 'gcp/compute/' + link[len(prefix):]


def inventory_rows(inventory, cluster_uid):
    require(isinstance(inventory, dict), 'Inventory object required')
    require(inventory.get('schemaVersion') == 1 and type(inventory['schemaVersion']) is int and
            inventory.get('kind') == 'P-NFT-13-safe-preparation-inventory' and
            inventory.get('context') == CONTEXT and inventory.get('project') == 'ben-gcloud', 'Wrong inventory target or format')
    require(isinstance(inventory.get('reads'), dict) and set(inventory['reads']) == READS, 'All bounded snapshot sections required')
    rows, native, observations = {}, {}, []
    def add(key, kind, observed_uid, raw, category):
        row = {'id': key, 'kind': kind, 'observedUID': observed_uid, 'categories': [category],
               'dependsOn': [], 'coupledWith': [], 'nativeActiveReferences': [], 'identityGaps': [],
               'images': sorted({c['image'] for c in (raw.get('pod') or {}).get('containers', []) if isinstance(c, dict) and isinstance(c.get('image'), str)} | ({raw['imageName']} if isinstance(raw.get('imageName'), str) else set()))}
        require(all(re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9./:_-]*(?:@sha256:[0-9a-f]{64})?', image) and '://' not in image for image in row['images']), 'Invalid image metadata')
        if kind == 'PersistentVolume':
            row['providerCascadePolicy'] = raw.get('persistentVolumeReclaimPolicy')
        if key == PRUNER:
            row['registryPrunerSuspended'] = raw.get('suspend')
        if key in rows:
            require(rows[key]['observedUID'] == observed_uid, 'Conflicting inventory incarnations')
            rows[key]['categories'].append(category)
            if native[key] != raw:
                rows[key]['identityGaps'].append('duplicate inventory views differ; reconcile dependencies')
        else:
            rows[key], native[key] = row, raw
    add(CLUSTER, 'GKECluster', cluster_uid, {}, 'cluster-identity-receipt')
    for category, section in inventory['reads'].items():
        require(isinstance(section, dict) and section.get('status') == 'observed', 'Missing native snapshot section')
        observations.append(stamp(section['observedAt']))
        items = section.get('data')
        if category in {'workloads', 'postgres', 'storage', 'routing'}:
            require(isinstance(items, dict), 'Kubernetes list required')
            items = items.get('items')
        require(isinstance(items, list) and len(items) <= 5000, 'Bounded inventory list required')
        for obj in items:
            require(isinstance(obj, dict), 'Resource object required')
            if category in {'workloads', 'postgres', 'storage', 'routing'}:
                meta = obj['metadata']; namespace = meta.get('namespace') or '_cluster'
                key = 'k8s/' + namespace + '/' + part(obj['kind']) + '/' + part(meta['name'])
                require(namespace == '_cluster' or PART.fullmatch(namespace), 'Invalid namespace')
                add(key, obj['kind'], meta.get('uid'), obj, category)
            elif category == 'sqlInstances':
                connection = obj['connectionName']
                require(isinstance(connection, str) and re.fullmatch(r'ben-gcloud:us-central1:[a-z][a-z0-9-]{0,97}', connection), 'Exact SQL connection identity required')
                add('gcp/sql/' + connection, 'CloudSQL', None, obj, category)
            else:
                add(compute_id(obj['selfLink']), category, obj.get('id'), obj, category)
    require(len(rows) <= 5000, 'Inventory too large')
    by_uid = {row['observedUID']: key for key, row in rows.items() if key.startswith('k8s/') and uid(row['observedUID'])}
    require(len(by_uid) == sum(key.startswith('k8s/') and uid(row['observedUID']) for key, row in rows.items()), 'Duplicate Kubernetes UID')
    def dependency(key, target):
        if target in rows:
            rows[key]['dependsOn'].append(target)
        else:
            rows[key]['identityGaps'].append('referenced resource absent from bounded inventory')
    def couple(left, right):
        if right in rows:
            rows[left]['coupledWith'].append(right); rows[right]['coupledWith'].append(left)
        else:
            rows[left]['identityGaps'].append('storage binding is not fully inventoried')
    for key, row in rows.items():
        obj = native[key]
        if key.startswith('k8s/'):
            dependency(key, CLUSTER)
            for owner in obj['metadata'].get('ownerReferences') or []:
                if owner.get('uid') in by_uid:
                    target = by_uid[owner['uid']]
                    dependency(key, target)
                    if target.split('/')[-2:] != [owner.get('kind'), owner.get('name')]:
                        row['identityGaps'].append('owner UID/kind/name binding mismatch')
                else:
                    row['identityGaps'].append('owner UID is not inventoried')
        for reference in obj.get('users') or []:
            require(isinstance(reference, str) and re.fullmatch(r'https://www\.googleapis\.com/compute/v1/projects/ben-gcloud/[A-Za-z0-9/_.-]+', reference), 'Invalid native consumer reference')
            row['nativeActiveReferences'].append(reference)
        if row['kind'] == 'PersistentVolumeClaim' and obj.get('volumeName'):
            couple(key, 'k8s/_cluster/PersistentVolume/' + part(obj['volumeName']))
        if row['kind'] == 'PersistentVolume':
            claim = obj.get('claimRef') or {}
            claim_id = by_uid.get(claim.get('uid'))
            if claim_id:
                couple(key, claim_id)
                expected_claim = 'k8s/' + str(claim.get('namespace')) + '/PersistentVolumeClaim/' + str(claim.get('name'))
                if expected_claim != claim_id:
                    row['identityGaps'].append('PV claim UID/name binding mismatch')
            else:
                row['identityGaps'].append('PV claim UID is not inventoried')
            handle = (obj.get('csi') or {}).get('volumeHandle')
            if handle:
                couple(key, 'gcp/compute/' + handle)
        if row['kind'] == 'HTTPRoute':
            ns = obj['metadata'].get('namespace')
            for parent in (obj.get('spec') or {}).get('parentRefs') or []:
                target = 'k8s/' + (parent.get('namespace') or ns) + '/' + part(parent.get('kind', 'Gateway')) + '/' + part(parent['name'])
                dependency(key, target)
                if target in rows:
                    rows[target]['nativeActiveReferences'].append(key)
    for row in rows.values():
        for field in ['dependsOn', 'coupledWith', 'nativeActiveReferences', 'identityGaps']:
            row[field] = sorted(set(row[field]))
    return rows, observations


def billing_gaps(value, cluster_uid, rows, cutover, now, inventory_at):
    gaps = []
    if value is None:
        return ['actual retirement, comparable baseline and seven fully ingested post-retirement billing days missing']
    fields(value, {'retirement', 'baseline', 'post', 'comparisonSHA256', 'loadComparabilitySHA256', 'adjustmentsSeparated'})
    retirement = value.get('retirement') or {}
    fields(retirement, {'clusterUID', 'completedAt', 'receiptSHA256', 'afterInventorySHA256', 'residualsReconciled', 'removed'})
    if not (uid(cluster_uid) and retirement.get('clusterUID') == cluster_uid and hashed(retirement.get('receiptSHA256')) and
            hashed(retirement.get('afterInventorySHA256')) and retirement.get('residualsReconciled') is True and retirement.get('completedAt')):
        gaps.append('actual UID-bound retirement/after-inventory and residual reconciliation missing')
    actual_cutover = cutover.get('completedAt')
    if not (actual_cutover and hashed(cutover.get('receiptSHA256')) and uid(cluster_uid) and
            cutover.get('clusterUID') == cluster_uid and stamp(actual_cutover) <= now):
        gaps.append('actual UID-bound cutover receipt required for baseline ordering')
    completed = stamp(retirement['completedAt']) if retirement.get('completedAt') else None
    if completed and completed > now:
        gaps.append('retirement timestamp is in the future')
    stable_retirement = False
    if completed and hashed(cutover.get('stabilitySHA256')) and all(
            cutover.get(key) for key in ['completedAt', 'stableSince', 'stableThrough', 'rollbackClosedAt']):
        actual, since, through, closed = (stamp(cutover[key]) for key in
                                         ['completedAt', 'stableSince', 'stableThrough', 'rollbackClosedAt'])
        # Historical billing can use an old ending observation, but the supplied
        # continuous interval must cover retirement and precede today's clock.
        stable_retirement = (actual <= since <= closed <= completed <= through <= now and
                             closed - since >= timedelta(days=7))
    if not stable_retirement:
        gaps.append('retirement requires seven stable post-cutover days and closed rollback window')
    removed = retirement.get('removed') or []
    require(isinstance(removed, list), 'Removed identity list required')
    seen = set()
    for item in removed:
        fields(item, {'id', 'uid'})
        key = item.get('id')
        require(key not in seen, 'Duplicate removed identity'); seen.add(key)
        if key not in rows or not uid(item.get('uid')) or rows[key]['observedUID'] != item.get('uid') or rows[key]['kind'] in PROTECTED_KINDS or rows[key].get('classification') == 'retain':
            gaps.append('retired identity is unaccounted for or protected')
        if completed and inventory_at > completed and key in rows and rows[key]['observedUID'] == item.get('uid'):
            gaps.append('retired UID is still present in a newer supplied inventory')
    if not removed:
        gaps.append('exact removed UID inventory missing')
    lengths, windows = [], []
    for label in ['baseline', 'post']:
        window = value.get(label)
        if window is None:
            gaps.append(label + ': actual billing window missing'); continue
        fields(window, {'startUTC', 'endUTC', 'fullyIngestedDays', 'ingestedThroughUTC', 'evidenceSHA256', 'basis', 'currency', 'scopeSHA256', 'costCategories', 'attributionComplete'})
        start, end = stamp(window['startUTC']), stamp(window['endUTC'])
        length = (end - start).days
        if not (start.time() == end.time() == datetime.min.time() and end - start == timedelta(days=length) and 7 <= length <= 31 and end <= now):
            gaps.append(label + ': seven complete UTC billing days required')
        expected = [(start + timedelta(days=day)).date().isoformat() for day in range(max(0, min(length, 31)))]
        if window.get('fullyIngestedDays') != expected or not (end <= stamp(window['ingestedThroughUTC']) <= now):
            gaps.append(label + ': fully ingested consecutive day evidence missing')
        if not (hashed(window.get('evidenceSHA256')) and hashed(window.get('scopeSHA256')) and
                window.get('basis') in ['billed-export', 'invoice'] and window.get('currency') in ['USD', 'ILS'] and
                set(strings(window.get('costCategories', []))) == COSTS and window.get('attributionComplete') is True):
            gaps.append(label + ': attributable actual billing scope/categories missing; estimates cannot qualify')
        if label == 'post' and (completed is None or start < completed):
            gaps.append('post window must start after actual retirement')
        if label == 'baseline' and cutover.get('completedAt') and end > stamp(cutover['completedAt']):
            gaps.append('baseline must precede actual cutover')
        lengths.append(length); windows.append(window)
    if len(windows) == 2 and stamp(windows[0]['endUTC']) > stamp(windows[1]['startUTC']):
        gaps.append('baseline and post billing windows overlap')
    if len(windows) != 2 or len(set(lengths)) != 1 or windows[0]['currency'] != windows[1]['currency'] or windows[0]['scopeSHA256'] != windows[1]['scopeSHA256']:
        gaps.append('comparable baseline/post duration, currency and scope missing')
    if not (hashed(value.get('comparisonSHA256')) and hashed(value.get('loadComparabilitySHA256')) and value.get('adjustmentsSeparated') is True):
        gaps.append('comparable load/scope and credits/prices/one-time/overlap adjustment evidence missing')
    return sorted(set(gaps))


def build(inventory, evidence, inventory_sha, evidence_sha, now):
    fields(evidence, {'schemaVersion', 'inventorySHA256', 'clusterIdentity', 'inventoryComplete', 'scopeCoverage',
                      'dependencyInventorySHA256', 'records', 'cutover', 'billing', 'preparation'})
    require(evidence.get('schemaVersion') == 1 and type(evidence['schemaVersion']) is int and
            evidence.get('inventorySHA256') == inventory_sha and hashed(inventory_sha), 'Review evidence must bind exact inventory bytes')
    cluster = evidence.get('clusterIdentity') or {}
    fields(cluster, {'resource', 'expectedUID', 'observedUID', 'receiptSHA256'})
    require(not cluster or cluster.get('resource') == CLUSTER, 'Wrong cluster identity')
    rows, observed_times = inventory_rows(inventory, cluster.get('observedUID'))
    gaps = []
    preparation = evidence.get('preparation') or {}
    fields(preparation, {'registrySuspension', 'imageClosure'})
    suspension = preparation.get('registrySuspension') or {}
    fields(suspension, {'id', 'uid', 'observedAt', 'receiptSHA256', 'suspended', 'idleVerified'})
    suspension_matches = bool(suspension) and suspension.get('id') == PRUNER and PRUNER in rows and suspension.get('uid') == rows[PRUNER]['observedUID'] and uid(suspension.get('uid'))
    require(not suspension or suspension_matches and hashed(suspension.get('receiptSHA256')) and suspension.get('suspended') is True and suspension.get('idleVerified') is True, 'Suspension preparation identity/proof mismatch')
    suspension_newer = suspension_matches and fresh(suspension.get('observedAt'), now) and stamp(suspension['observedAt']) >= stamp(inventory['observedAt'])
    closure = preparation.get('imageClosure') or {}
    fields(closure, {'receiptSHA256', 'roots', 'digests', 'completeRunGKEOverlap', 'sharedPublisherLockQualified'})
    require(not closure or hashed(closure.get('receiptSHA256')) and all(type(closure.get(k)) is int and 0 <= closure[k] <= 10000 for k in ['roots', 'digests']) and all(type(closure.get(k)) is bool for k in ['completeRunGKEOverlap', 'sharedPublisherLockQualified']), 'Invalid image-closure preparation metadata')
    if not (fresh(inventory.get('observedAt'), now) and all(now - timedelta(hours=24) <= at <= now for at in observed_times)):
        gaps.append('fresh bounded inventory required')
    if not (uid(cluster.get('expectedUID')) and cluster['expectedUID'] == cluster.get('observedUID') and hashed(cluster.get('receiptSHA256'))):
        gaps.append('fresh matching original/native cluster UID receipt missing')
    if not (evidence.get('inventoryComplete') is True and set(strings(evidence.get('scopeCoverage', []))) == COVERAGE and hashed(evidence.get('dependencyInventorySHA256'))):
        gaps.append('complete ownership/dependency/external-consumer inventory evidence missing')
    records = evidence.get('records', [])
    require(isinstance(records, list) and len(records) <= 5000, 'Bounded review records required')
    facts = {}
    for record in records:
        fields(record, RECORD_KEYS)
        key = record.get('id')
        require(key in rows and key not in facts, 'Unknown or duplicate review identity')
        facts[key] = record
    if set(facts) != set(rows):
        gaps.append('every inventoried resource requires explicit ownership/writer/reference review')
    cutover = evidence.get('cutover') or {}
    fields(cutover, {'clusterUID', 'completedAt', 'receiptSHA256', 'stableSince', 'stableThrough', 'stabilitySHA256',
                     'writerInventorySHA256', 'recoverySHA256', 'rollbackClosedAt', 'retirementAuthoritySHA256',
                     'authorityResourceUIDs', 'imagePinsSHA256', 'recoveryClosureSHA256', 'registryPrunerDisabled',
                     'registryOverlapInventorySHA256', 'sharedPublisherLockSHA256', 'imagePins'})
    if not (uid(cluster.get('observedUID')) and cutover.get('clusterUID') == cluster.get('observedUID') and hashed(cutover.get('receiptSHA256')) and cutover.get('completedAt')):
        gaps.append('actual NFT198 hosting cutover receipt missing; cold qualification is insufficient')
    if not all(cutover.get(key) for key in ['completedAt', 'stableSince', 'stableThrough']):
        gaps.append('seven stable days after actual cutover missing')
    else:
        completed, since, through = (stamp(cutover[key]) for key in ['completedAt', 'stableSince', 'stableThrough'])
        if not (completed <= since and through - since >= timedelta(days=7) and fresh(cutover['stableThrough'], now) and hashed(cutover.get('stabilitySHA256'))):
            gaps.append('seven stable days after actual cutover missing')
    if not (hashed(cutover.get('writerInventorySHA256')) and hashed(cutover.get('recoverySHA256')) and
            cutover.get('rollbackClosedAt') and cutover.get('completedAt') and
            stamp(cutover['completedAt']) + timedelta(days=7) <= stamp(cutover['rollbackClosedAt']) <= now):
        gaps.append('complete frozen-writer inventory and verified recovery/rollback closure missing')
    if not (hashed(cutover.get('imagePinsSHA256')) and hashed(cutover.get('recoveryClosureSHA256')) and
            cutover.get('registryPrunerDisabled') is True and hashed(cutover.get('registryOverlapInventorySHA256')) and hashed(cutover.get('sharedPublisherLockSHA256'))):
        gaps.append('immutable recovery image pins, recovery closure, disabled pruner and shared publisher/deployer/pruner lock evidence missing')
    image_pins = cutover.get('imagePins') or {}
    require(isinstance(image_pins, dict) and len(image_pins) <= 1000, 'Bounded image pins required')
    immutable = lambda ref: isinstance(ref, str) and re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9./:_-]*@sha256:[0-9a-f]{64}', ref) is not None
    images = {image for row in rows.values() for image in row['images']}
    if not all(immutable(image) or immutable(image_pins.get(image)) for image in images):
        gaps.append('observed workload/rollback images require explicit immutable digest pins')
    if PRUNER in rows and rows[PRUNER].get('registryPrunerSuspended') is not True and not suspension_newer:
        gaps.append('native snapshot still shows the GKE registry pruner enabled or unknown')
    authority = cutover.get('authorityResourceUIDs') or {}
    require(isinstance(authority, dict) and not set(authority) - set(rows), 'Unknown retirement authority identity')
    if not hashed(cutover.get('retirementAuthoritySHA256')):
        gaps.append('separate exact-resource retirement authority missing')
    for key, value in authority.items():
        if not uid(value) or value != rows[key]['observedUID'] or rows[key]['kind'] == 'CloudSQL':
            gaps.append('retirement authority UID mismatch or protected SQL scope')
    for key, row in rows.items():
        record = facts.get(key, {})
        reasons = list(row['identityGaps'])
        dependencies = strings(record.get('dependsOn', []))
        references = strings(record.get('activeReferences', []))
        obligations = strings(record.get('obligations', []))
        require(not set(obligations) - OBLIGATIONS, 'Unknown retention obligation')
        require(all(re.fullmatch(r'[A-Za-z0-9/_.:@-]+', value) for value in dependencies + references), 'Invalid review reference identity')
        if set(dependencies) - set(rows):
            reasons.append('dependency is not inventoried')
        row['dependsOn'] = sorted(set(row['dependsOn']) | set(dependencies))
        if not (uid(row['observedUID']) and record.get('expectedUID') == row['observedUID'] and hashed(record.get('ownershipSHA256'))):
            reasons.append('original ownership/native UID missing or changed')
        if record.get('ownership') not in ['dedicated', 'shared']:
            reasons.append('ownership is unknown')
        if record.get('referencesComplete') is not True or references or row['nativeActiveReferences']:
            reasons.append('active references remain or reference coverage is incomplete')
        if row['kind'] not in CANDIDATE_KINDS and row['kind'] not in PROTECTED_KINDS:
            reasons.append('resource kind has no retirement review contract')
        if type(record.get('writer')) is not bool:
            reasons.append('SQL writer classification missing')
            gaps.append('complete explicit SQL writer classification missing')
        if record.get('writer') is True and not (uid(row['observedUID']) and record.get('expectedUID') == row['observedUID'] and record.get('frozen') is True and hashed(record.get('freezeSHA256')) and fresh(record.get('freezeObservedAt'), now)):
            gaps.append('fresh UID-bound freeze evidence missing for an inventoried SQL writer')
            reasons.append('writer freeze evidence missing')
        if authority.get(key) != row['observedUID']:
            reasons.append('exact-resource retirement authority missing')
        retain = row['kind'] in PROTECTED_KINDS or record.get('ownership') == 'shared' or record.get('superseded') is False or bool(obligations)
        if retain:
            row['classification'] = 'retain'
            reasons.append('protected SQL/shared/still-required resource or retention obligation')
        else:
            if record.get('superseded') is not True:
                reasons.append('superseded status unproven')
            row['classification'] = 'defer' if reasons else 'candidate-for-review'
        row['reasons'] = sorted(set(reasons)); row['obligations'] = obligations
    if gaps:
        for row in rows.values():
            if row['classification'] == 'candidate-for-review':
                row['classification'] = 'defer'; row['reasons'].append('retirement gate evidence incomplete')
    def propagate():
        affected = {key: set(row['coupledWith']) for key, row in rows.items()}
        for key, row in rows.items():
            for dependency in row['dependsOn']:
                if dependency in rows:
                    affected[key].add(dependency)
        queue = deque(key for key, row in rows.items() if row['classification'] != 'candidate-for-review')
        while queue:
            blocked = queue.popleft()
            for key in affected[blocked]:
                if rows[key]['classification'] == 'candidate-for-review':
                    rows[key]['classification'] = 'defer'
                    rows[key]['reasons'].append('retained/deferred dependent or coupled resource')
                    queue.append(key)
    propagate()
    remaining = {key for key, row in rows.items() if row['classification'] == 'candidate-for-review'}
    order = []
    while remaining:
        ready = sorted(key for key in remaining if not (set(rows[key]['dependsOn']) & remaining))
        if not ready:
            for key in remaining:
                rows[key]['classification'] = 'defer'; rows[key]['reasons'].append('cyclic candidate dependencies')
            break
        order.extend(ready); remaining.difference_update(ready)
    propagate()
    order = [key for key in reversed(order) if rows[key]['classification'] == 'candidate-for-review']
    bill_gaps = billing_gaps(evidence.get('billing'), cluster.get('observedUID'), rows, cutover, now, stamp(inventory['observedAt']))
    return {'schemaVersion': 1, 'kind': 'AggroGKERetirementReviewPacket', 'reviewOnly': True,
            'execution': 'not-authorized', 'authorizesRetirement': False, 'automaticDeletion': False,
            'inventorySHA256': inventory_sha, 'reviewEvidenceSHA256': evidence_sha, 'context': CONTEXT,
            'preparationEvidence': preparation, 'newerUIDBoundPrunerSuspensionSupplied': bool(suspension_newer),
            'evidenceStatus': 'supplied-evidence-incomplete' if gaps or any(row['classification'] == 'defer' for row in rows.values()) else 'supplied-evidence-consistent',
            'retirementGaps': sorted(set(gaps)), 'resources': [rows[key] for key in sorted(rows)],
            'stages': [{'stage': 'exact-resource dependency review', 'candidateReviewOrder': order},
                       {'stage': 'fresh identity/reference/authority recheck before separately approved retirement'},
                       {'stage': 'exact after-inventory, provider cascades, residual disks/IPs/SQL and backup/platform health reconciliation'},
                       {'stage': 'attributable billing review after seven fully ingested post-retirement days'}],
            'billingReviewStatus': 'supplied-evidence-incomplete' if bill_gaps else 'supplied-evidence-consistent',
            'billingGaps': bill_gaps, 'realizedSavingsClaimed': False,
            'limitations': ['Offline consistency of operator-supplied metadata/receipts only; no native readback or execution permission',
                            'Snapshot/receipt hashes do not prove complete dependencies, no traffic, continuous stability or actual billing attribution',
                            'Retain backup/soft-delete/archive/media/shared network/registry/config/image/checkpoint obligations; never age-prune arbitrary WAL/base objects',
                            'Do not move only the Kubernetes registry-pruner image to Run or restart canceled cleanup automation',
                            'NFT201 full-index/catch-up/Dingo acceptance is separate; it does not extend unused GKE lifetime']}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--inventory', required=True, type=Path)
    parser.add_argument('--evidence', type=Path, help='Bounded metadata-only review facts; omission deliberately leaves gates open')
    parser.add_argument('--now', help='UTC for reproducible local review')
    parser.add_argument('--out', type=Path, help='New local review packet only; existing files are never replaced')
    args = parser.parse_args(argv)
    try:
        inventory, inventory_sha = read(args.inventory)
        if args.evidence:
            evidence, evidence_sha = read(args.evidence)
        else:
            evidence, evidence_sha = {'schemaVersion': 1, 'inventorySHA256': inventory_sha}, None
        now = stamp(args.now) if args.now else datetime.now(timezone.utc)
        result = build(inventory, evidence, inventory_sha, evidence_sha, now)
        raw = (json.dumps(result, sort_keys=True, indent=2, allow_nan=False) + '\n').encode()
        if args.out:
            with os.fdopen(os.open(args.out, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'wb') as handle:
                handle.write(raw)
        else:
            sys.stdout.write(raw.decode())
        return 2 if result['retirementGaps'] or result['billingGaps'] or any(row['classification'] == 'defer' for row in result['resources']) else 0
    except (ValueError, KeyError, TypeError, AttributeError, OSError, OverflowError, RecursionError):
        print('Retirement review input refused; no operation was performed. Raw input withheld.', file=sys.stderr)
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
