#!/usr/bin/env python3
"""Offline render/diff/preflight/recovery plans. Deliberately no apply command."""
from __future__ import annotations

import argparse
from datetime import datetime, timezone
import difflib
import json
from pathlib import Path
import re
import sys
from urllib.parse import parse_qs, urlsplit

from config import (PROJECT, REGION, ROLE_WORKLOADS, SafetyError, fingerprint,
                    instance_name, read_json, read_json_with_sha256, require, service_name, timestamp,
                    validate, validate_budget, validate_cache_policy)
from resources import COMPUTE, RUN, SQL, render, run_name
from preflight import inspect

ROOT = Path(__file__).resolve().parents[3]
DEFAULT_CACHE_POLICY = ROOT / 'backend/internal/api/cache-policy.json'


def formatted(value):
    return json.dumps(value, sort_keys=True, indent=2, allow_nan=False) + '\n'


def rollback_plan(c, previous, policy, now, policy_sha):
    current, old = render(c, policy, now, policy_sha, recovery=True), render(previous, policy, now, policy_sha, recovery=True)
    require(current['target']['resourcePrefix'] == old['target']['resourcePrefix'], 'rollback: target identity differs')
    steps = []
    for workload in ('api', 'console', 'worker'):
        old_body = next(r['body'] for r in old['resources'] if r['key'] == workload)
        steps.append({'workload': workload, 'method': 'PATCH',
                      'url': RUN + '/' + run_name(c, workload) + '?updateMask=template.containers',
                      'body': {'template': {'containers': old_body['template']['containers']}},
                      'requiresFreshResourceEtag': True, 'execution': 'not-authorized'})
    return {'kind': 'AggroOfflineRollbackPlan', 'execution': 'not-authorized',
            'currentConfigSha256': current['configSha256'], 'previousConfigSha256': old['configSha256'],
            'historicalManifests': True, 'requiresFreshEvidenceForExecution': True,
            'requires': ['Explicit exact-target rollback approval', 'Fresh target/image/etag and schema compatibility evidence',
                         'After target writes: reconcile SQL/checkpoint/receipt changes before any old writer is resumed',
                         'Preserve one fenced source and global provider admission', 'Revalidate current SQL capacity and private routing'],
            'steps': steps, 'sqlRewind': False, 'dnsOnlyRollbackSufficient': False,
            'signingOrActivationChanges': False}


def _delete_url(c, row):
    key, url, body = row['key'], row['url'].split('?')[0], row['body']
    if key in ('api', 'console', 'worker'):
        return RUN + '/' + run_name(c, key)
    if key.startswith('service-account-'):
        workload = key.removeprefix('service-account-')
        return f'https://iam.googleapis.com/v1/projects/{PROJECT}/serviceAccounts/{service_name(c, workload)}@{PROJECT}.iam.gserviceaccount.com'
    if key in ('private-service-access', 'private-sql-range', 'subnet', 'archive'):
        return None
    if key == 'authorizer-dns-record':
        return None
    query = parse_qs(urlsplit(row['url']).query)
    if query:
        values = [values[0] for name, values in query.items() if name.endswith('Id')]
        require(len(values) == 1, 'cleanup: unknown resource naming contract')
        return url + '/' + values[0]
    name = body.get('name')
    require(isinstance(name, str) and name, 'cleanup: unknown resource naming contract')
    return url + '/' + name


def _creation_fingerprint(record, config_sha):
    if isinstance(record, dict) and record.get('configSha256') == config_sha:
        value = record.get('identityFingerprint')
        if isinstance(value, str) and re.fullmatch(r'[a-f0-9]{64}', value) is not None:
            return value
    return None


def cleanup_plan(c, policy, observed, now, policy_sha):
    plan = render(c, policy, now, policy_sha, recovery=True)
    records = observed.get('createdResources', {}) if isinstance(observed, dict) else {}
    require(isinstance(records, dict), 'cleanup: malformed creation receipts')
    gaps, steps = [], []
    # Reverse explicit dependency order instead of relying on the input list order.
    remaining = {row['key']: row for row in plan['resources']}
    ordered, emitted = [], set()
    while remaining:
        ready = [row for row in remaining.values() if all(dep in emitted or dep not in remaining for dep in row['dependsOn'])]
        require(ready, 'cleanup: cyclic resource dependencies')
        for row in ready:
            ordered.append(row)
            emitted.add(row['key'])
            remaining.pop(row['key'])
    for row in reversed(ordered):
        endpoint = _delete_url(c, row)
        if endpoint is None:
            continue
        record = records.get(row['key'])
        require(record is None or isinstance(record, dict), 'cleanup: malformed resource receipt')
        creation_fingerprint = _creation_fingerprint(record, plan['configSha256'])
        if creation_fingerprint is None:
            gaps.append(row['key'] + ': creation/ownership fingerprint missing')
        step = {'key': row['key'], 'method': 'DELETE', 'url': endpoint,
                'expectedCreationFingerprint': creation_fingerprint,
                'requiresFreshMatchingOwnershipReadback': True, 'execution': 'not-authorized'}
        if row['key'] == 'sql':
            step['requires'] = ['Explicit SQL deletion/protection-change approval', 'All source/target writers stopped or reconciled',
                                'Recovery/rollback and retained-backup obligations accepted', 'Fresh settingsVersion CAS before separately disabling deletion protection']
        steps.append(step)
    # Custom A records must be removed before deleting the exact private zone.
    dns = next(row for row in plan['resources'] if row['key'] == 'authorizer-dns-record')
    dns_fingerprint = _creation_fingerprint(records.get('authorizer-dns-record'), plan['configSha256'])
    if dns_fingerprint is None:
        gaps.append('authorizer-dns-record: creation/ownership fingerprint missing')
    zone_index = next(i for i, step in enumerate(steps) if step['key'] == 'authorizer-dns-zone')
    steps.insert(zone_index, {'key': 'authorizer-dns-record', 'method': 'POST', 'url': dns['url'],
                              'body': {'deletions': dns['body']['additions']}, 'expectedCreationFingerprint': dns_fingerprint, 'requiresFreshMatchingOwnershipReadback': True,
                              'execution': 'not-authorized'})
    return {'kind': 'AggroOfflineCleanupPlan', 'status': 'blocked' if gaps else 'ownership-receipts-supplied',
            'execution': 'not-authorized', 'configSha256': plan['configSha256'], 'budget': plan['budget'],
            'historicalManifest': True, 'requiresFreshEvidenceForExecution': True,
            'requires': ['Named-target/time/budget/cleanup approval', 'Suspend/drain future invokers and registry mutations first',
                         'Recheck every exact target fingerprint immediately before each change', 'Remove only matching additive IAM fragments with fresh policy etags'],
            'iamRemovalCandidates': plan['iam'], 'steps': steps, 'gaps': gaps,
            'preserve': ['Evidence bucket and every referenced/retained generation', 'Shared VPC and private service access connection until all consumers are reconciled',
                         'GKE/source database/PVC/PD/gateway/NAT', 'Shared Artifact Registry/images', 'Source backup/media/build buckets'],
            'conditionalNetworkCleanup': {
                'requires': ['Separate network cleanup approval', 'Every PSA/subnet consumer reconciled', 'Fresh creation/ownership fingerprints'],
                'execution': 'not-authorized',
                'disconnectPrivateServiceAccessArgv': ['gcloud', 'services', 'vpc-peerings', 'delete', '--service=servicenetworking.googleapis.com', '--network=' + c['network']['name'], '--project=' + PROJECT],
                'deleteSubnetRequest': {'method': 'DELETE', 'url': f'{COMPUTE}/projects/{PROJECT}/regions/{REGION}/subnetworks/{c["network"]["subnet"]}'},
                'deleteRangeRequest': {'method': 'DELETE', 'url': f'{COMPUTE}/projects/{PROJECT}/global/addresses/{c["network"]["psaRange"]}'}},
            'automaticTtlDeletion': False, 'ttlExpiryAction': 'refuse new growth and require operator cleanup/reapproval'}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('command', choices=['validate', 'render', 'diff', 'preflight', 'rollback-plan', 'cleanup-plan'])
    parser.add_argument('--config', required=True)
    parser.add_argument('--cache-policy', default=str(DEFAULT_CACHE_POLICY))
    parser.add_argument('--previous', help='previous complete target configuration, never a live target')
    parser.add_argument('--observed', help='operator-provided bounded JSON receipts; no live reads')
    parser.add_argument('--now', help='UTC clock for reproducible offline validation')
    args = parser.parse_args(argv)
    now = timestamp(args.now, 'now') if args.now else datetime.now(timezone.utc)
    historical = args.command in ('rollback-plan', 'cleanup-plan')
    c = validate(read_json(args.config), now, recovery=historical)
    policy, policy_sha = read_json_with_sha256(args.cache_policy)
    validate_cache_policy(policy)
    if args.command == 'validate':
        print(formatted({'status': 'source-valid', 'execution': 'not-authorized',
                         'configSha256': fingerprint(c), 'cachePolicySha256': policy_sha,
                         'sqlAllocatedConnectionsIncludingReserve': validate_budget(c['sql']['roleBudget'], c),
                         'reviewedMinimumMaxConnections': c['sql']['roleBudget']['maxConnections']}), end='')
        return 0
    plan = render(c, policy, now, policy_sha, recovery=historical)
    if args.command == 'render':
        result, code = plan, 0
    elif args.command == 'diff':
        require(args.previous is not None, 'diff: --previous configuration required')
        old = render(read_json(args.previous), policy, now, policy_sha)
        before, after = formatted(old), formatted(plan)
        sys.stdout.writelines(difflib.unified_diff(before.splitlines(True), after.splitlines(True), fromfile='previous-offline-plan', tofile='proposed-offline-plan'))
        return 2 if before != after else 0
    elif args.command == 'preflight':
        result = inspect(plan, read_json(args.observed) if args.observed else None, now)
        code = 1 if result['gaps'] else 0
    elif args.command == 'rollback-plan':
        require(args.previous is not None, 'rollback: --previous configuration required')
        result, code = rollback_plan(c, read_json(args.previous), policy, now, policy_sha), 0
    else:
        result = cleanup_plan(c, policy, read_json(args.observed) if args.observed else None, now, policy_sha)
        code = 1 if result['gaps'] else 0
    print(formatted(result), end='')
    return code


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except SafetyError as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
    except (ValueError, TypeError, KeyError, OverflowError):
        print('Unsafe or malformed source/receipt input; no command was executed.', file=sys.stderr)
        raise SystemExit(1)
