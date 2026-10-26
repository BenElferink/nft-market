#!/usr/bin/env python3
"""Prepare an offline hosting-cutover review packet, never an execution receipt.

No cloud clients, commands, approval mode or evidence fetching. All supplied
observations and SHA-256 references remain unverified by this program.
"""
import argparse
import copy
from datetime import datetime, timedelta, timezone
from decimal import Decimal
import hashlib
import json
import os
from pathlib import Path
import re
import uuid

MAX_BYTES = 1_048_576
SHA = re.compile(r'[0-9a-f]{64}')
REVISION = re.compile(r'[0-9a-f]{40}')
IDENTIFIER = re.compile(r'[a-z_][a-z0-9_]{0,62}')
IMAGE = re.compile(r'[a-z0-9]+(?:[.-][a-z0-9]+)*(?::[0-9]{1,5})?/[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*@sha256:[0-9a-f]{64}')
REGISTRY = 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/'
FAMILIES = {
    'api': 'aggro_api', 'authorizer': 'aggro_authorizer',
    'indexer': 'aggro_indexer', 'console': 'aggro_console_web',
    'collector': 'aggro_console_collector', 'controller': 'aggro_capacity_controller',
    'migration': 'aggro_migrator', 'operator': 'aggro_operator',
}
GATES = {
    'identity': ('NFT-198', 'Fresh source UID/database OID and target createTime/database OID, schema and immutable release readback.'),
    'writers': ('NFT-198', 'Reconcile every SQL writer and its restart authority: services, chain/market/catalog workers, collectors, schedules, CI/manual jobs, repairs and provider admission.'),
    'nativeRecovery': ('NFT-192', 'Actual native daily backups and seven-day recoverable window; synthetic SQL recovery alone does not prove application recovery.'),
    'canonicalReplay': ('NFT-180', 'Fresh source-bound restore and canonical slot/block_hash replay proof, including application and archive invariants.'),
    'targetCapacity': ('NFT-197', 'Actual named-target concurrency, pool/revision-overlap budgets, max_connections, storage/WAL/restore scratch and at least 30% free headroom.'),
    'rolesAndNetwork': ('NFT-191', 'Actual scoped privileges/defaults, owner rebinding and private connector/SQL routing; no privileged runtime fallback.'),
    'quiescence': ('NFT-195', 'Exact durable maintenance owner/token plus separately verified stop/drain of all SQL writers, leases, schedules and unresolved capacity intent.'),
    'transfer': ('NFT-198', 'Approved final full logical transfer into an empty destination, migrate and reconcile schema, owners/ACLs, data, original bytes and NULL/known-empty semantics.'),
    'handoff': ('NFT-180', 'Fresh frozen-source canonical checkpoint, drained claims and unknown submission/signing outcomes; start one fenced target writer using the verified existing ingestion source.'),
    'imageRetention': ('NFT-264', 'Complete GKE/Run/revision/job/recovery/rollback digest pins and shared publisher/deployer/pruner lock; pruning disabled or safely handed off.'),
    'cutoverApproval': ('NFT-198', 'Separate human authorization for the exact identities, final transfer, traffic and single-writer cutover; stage funding does not grant it.'),
    'rollbackApproval': ('NFT-198', 'Exact maintenance recovery approval before source resume; a separate reconciled rollback decision after any target write or uncertainty.'),
    'retirement': ('NFT-200', 'At least seven stable days after actual cutover, retained source/backups and complete dependency/cost inventory before separately approved GKE retirement.'),
}
COSTS = ('sourceHosting', 'targetSql', 'targetServices', 'network', 'providers',
         'archiveAndBackups', 'registryAndCollectors', 'frontend', 'rollbackRetention')


class PlanError(ValueError):
    """Only fixed field labels, never input values, may appear in these errors."""


def require(ok, message):
    if not ok:
        raise PlanError(message)


def keys(value, expected, label):
    require(isinstance(value, dict) and set(value) == set(expected), label + ': missing or unsupported fields')


def integer(value, lower, upper, label):
    require(type(value) is int and lower <= value <= upper, label + ': invalid integer')


def match(value, pattern, label):
    require(isinstance(value, str) and pattern.fullmatch(value) is not None, label + ': invalid format')


def digest(value, label, nullable=False):
    if nullable and value is None:
        return
    match(value, SHA, label)


def image_digest(value):
    match(value, IMAGE, 'immutable image')
    require(len(value) <= 512, 'immutable image reference is too long')


def stamp(value):
    require(isinstance(value, str) and re.fullmatch(r'\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z', value) is not None,
            'timestamp must be bounded UTC RFC3339')
    try:
        return datetime.fromisoformat(value.replace('Z', '+00:00'))
    except ValueError:
        raise PlanError('invalid UTC timestamp') from None


def usd(value):
    require(isinstance(value, str) and re.fullmatch(r'[0-9]{1,6}(?:\.[0-9]{1,6})?', value) is not None,
            'cost must be a bounded nonnegative decimal USD string')
    return Decimal(value)


def pairs(items):
    result = {}
    for key, value in items:
        require(key not in result, 'duplicate JSON field')
        result[key] = value
    return result


def read(path):
    try:
        with Path(path).open('rb') as stream:
            raw = stream.read(MAX_BYTES + 1)
        require(len(raw) <= MAX_BYTES, 'inventory exceeds 1MiB')
        value = json.loads(raw, object_pairs_hook=pairs,
                           parse_float=lambda _: (_ for _ in ()).throw(PlanError('fractional JSON numbers are unsupported')),
                           parse_constant=lambda _: (_ for _ in ()).throw(PlanError('nonfinite JSON')))
    except (OSError, UnicodeError, json.JSONDecodeError, RecursionError):
        raise PlanError('unable to read bounded JSON inventory') from None
    return value, hashlib.sha256(raw).hexdigest()


def build(inventory, inventory_sha, now):
    """Check internal consistency only; none of the inputs become live proof."""
    require(isinstance(now, datetime) and now.utcoffset() == timedelta(0), 'planner clock must be UTC')
    keys(inventory, ('schemaVersion', 'observedAt', 'release', 'source', 'target',
                     'writers', 'transfer', 'rollback', 'budget', 'evidence'), 'inventory')
    require(type(inventory['schemaVersion']) is int and inventory['schemaVersion'] == 1, 'unsupported schemaVersion')
    digest(inventory_sha, 'inventory hash')
    observed = stamp(inventory['observedAt'])
    require(now - timedelta(hours=24) <= observed <= now, 'inventory must be observed within the last 24 hours')
    gaps = []

    def gap(code, issue, detail):
        gaps.append({'code': code, 'issue': issue, 'detail': detail})

    release = inventory['release']
    keys(release, ('revision', 'schemaSha256', 'migrationSetSha256', 'indexSetSha256', 'images'), 'release')
    match(release['revision'], REVISION, 'release revision')
    for field in ('schemaSha256', 'migrationSetSha256', 'indexSetSha256'):
        digest(release[field], 'release.' + field, nullable=field != 'migrationSetSha256')
        if release[field] is None:
            gap('release.' + field, 'NFT-198', 'The desired catalog fingerprint is unknown; source-file/DDL hashes are not observed catalog proof.')
    image_keys = {'api', 'worker', 'console', 'authorizer', 'controller'}
    require(isinstance(release['images'], dict) and set(release['images']) in
            (image_keys, image_keys | {'chainIndexer', 'marketIndexer'}), 'release.images: unsupported or incomplete image map')
    for component, image in release['images'].items():
        if image is None:
            if component in ('api', 'console'):
                gap('release.images.' + component, 'NFT-198', 'The desired release has no published immutable image pin. A local image/config ID is preparation evidence only.')
            elif component not in ('authorizer', 'controller'):
                gap('release.images.' + component, 'NFT-198', 'This target worker/indexer image and its exact process/manifest have not been selected and qualified.')
        else:
            image_digest(image)
            require(image.startswith(REGISTRY), 'release image must belong to the reviewed registry')

    source, target = inventory['source'], inventory['target']
    common = ('database', 'databaseOID', 'schemaSha256', 'migrationSetSha256', 'indexSetSha256', 'evidenceSha256', 'observedAt')
    keys(source, (*common, 'clusterResource', 'primaryUID', 'checkpoint'), 'source')
    keys(target, (*common, 'resource', 'createTime', 'connectionName', 'dataState'), 'target')
    match(source['clusterResource'], re.compile(r'projects/ben-gcloud/locations/[a-z0-9-]{1,63}/clusters/[a-z][a-z0-9-]{0,62}'), 'source cluster')
    try:
        require(isinstance(source['primaryUID'], str) and str(uuid.UUID(source['primaryUID'])) == source['primaryUID'], 'source primary UID must be canonical')
    except (ValueError, AttributeError):
        raise PlanError('source primary UID must be canonical') from None
    match(target['resource'], re.compile(r'projects/ben-gcloud/instances/[a-z][a-z0-9-]{0,97}'), 'target resource')
    require(target['connectionName'] == 'ben-gcloud:us-central1:' + target['resource'].split('/')[-1], 'target connection name does not match resource')
    created = stamp(target['createTime'])
    require(created <= stamp(target['observedAt']), 'target creation cannot follow its observation')
    require(target['dataState'] in ('unknown', 'empty', 'qualification-fixture', 'production'), 'target dataState is invalid')
    native_observations = {}
    for side, database in (('source', source), ('target', target)):
        database_observed = stamp(database['observedAt'])
        require(database_observed <= observed, 'database observation follows inventory')
        within_age_bound = now - timedelta(hours=24) <= database_observed
        native_observations[side] = {'observedAt': database['observedAt'], 'ageWithin24Hours': within_age_bound,
                                     'status': 'supplied-unverified' if within_age_bound else 'stale-supplied-unverified',
                                     'nativeIdentityVerified': False}
        if not within_age_bound:
            gap(side + '.observedAt.stale', 'NFT-198', 'Historical native observation is preserved for review only; obtain fresh exact readback before any cutover gate.')
        require(database['database'] == 'aggro', 'only the named aggro database is in scope')
        if database['databaseOID'] is None:
            gap(side + '.databaseOID', 'NFT-198', 'Fresh exact database OID is missing.')
        else:
            integer(database['databaseOID'], 1, 4_294_967_295, 'database OID')
        for field in ('schemaSha256', 'migrationSetSha256', 'indexSetSha256', 'evidenceSha256'):
            digest(database[field], side + '.' + field, nullable=True)
            if database[field] is None:
                gap(side + '.' + field, 'NFT-198', 'Named-database observation/fingerprint is missing.')
        if any(database[field] != release[field] for field in ('schemaSha256', 'migrationSetSha256', 'indexSetSha256')):
            gap(side + '.schemaReconciliation', 'NFT-198', 'The observed schema does not establish the final release schema; restore/migrate and verify it explicitly.')
    checkpoint = source['checkpoint']
    if checkpoint is not None:
        keys(checkpoint, ('slot', 'blockHash', 'observedAt', 'evidenceSha256'), 'checkpoint')
        integer(checkpoint['slot'], 0, 9_223_372_036_854_775_807, 'checkpoint slot')
        digest(checkpoint['blockHash'], 'checkpoint block hash')
        digest(checkpoint['evidenceSha256'], 'checkpoint evidence')
        require(stamp(checkpoint['observedAt']) <= stamp(source['observedAt']), 'checkpoint observation cannot follow source observation')

    writers = inventory['writers']
    keys(writers, FAMILIES, 'writers: all eight SQL families required')
    seen, count = set(), 0
    for family, role in FAMILIES.items():
        keys(writers[family], ('source', 'target'), 'writer family')
        for side in ('source', 'target'):
            coverage = writers[family][side]
            keys(coverage, ('state', 'resources', 'evidenceSha256'), 'writer coverage')
            require(coverage['state'] in ('unknown', 'absent', 'present'), 'writer coverage state is invalid')
            resources = coverage['resources']
            require(isinstance(resources, list) and len(resources) <= 16, 'writer resource list must be bounded')
            require((coverage['state'] != 'absent' or not resources) and (coverage['state'] != 'present' or resources), 'writer state contradicts its resource list')
            digest(coverage['evidenceSha256'], 'writer evidence', nullable=True)
            if coverage['state'] == 'unknown' or coverage['evidenceSha256'] is None:
                gap('writers.' + family + '.' + side, 'NFT-198', 'Writer presence, absence or restart authority still needs a complete reviewed inventory.')
            for resource in resources:
                count += 1
                keys(resource, ('resource', 'sqlRole', 'image', 'startAuthority', 'state'), 'writer resource')
                match(resource['resource'], re.compile(r'(?:projects/ben-gcloud/|github/BenElferink/nft-market/|operator/)[a-zA-Z0-9_./-]{1,480}'), 'writer resource reference')
                identity = (family, side, resource['resource'])
                require('..' not in resource['resource'] and identity not in seen, 'writer resource is ambiguous or duplicated within a SQL family')
                seen.add(identity)
                if resource['sqlRole'] is None:
                    gap('writers.' + family + '.' + side + '.sqlRole', 'NFT-198', 'The actual SQL role is unknown; do not infer it from a workload or secret name.')
                else:
                    match(resource['sqlRole'], IDENTIFIER, 'observed writer SQL role')
                    require(side != 'target' or resource['sqlRole'] == role, 'target writer must use its fixed scoped role')
                require(resource['startAuthority'] in ('request', 'continuous', 'schedule', 'ci', 'manual'), 'writer restart authority is invalid')
                require(resource['state'] in ('running', 'stopped', 'unknown'), 'writer runtime state is invalid')
                if resource['image'] is None:
                    gap('writers.' + family + '.' + side + '.image', 'NFT-264', 'An immutable writer/recovery/rollback image pin is missing.')
                else:
                    image_digest(resource['image'])
    require(count <= 128, 'combined writer resource inventory exceeds 128')

    transfer = inventory['transfer']
    keys(transfer, ('method', 'destinationPreparation', 'destinationApprovalEvidenceSha256',
                    'emptyDestinationEvidenceSha256', 'dumpEvidenceSha256', 'postRestoreEvidenceSha256'), 'transfer')
    require(transfer['method'] in ('unselected', 'full-logical-restore-then-migrate'), 'unsupported transfer method')
    require(transfer['destinationPreparation'] in ('unselected', 'use-verified-empty-database', 'replace-exact-cold-database'), 'unsupported destination preparation')
    require(transfer['destinationPreparation'] != 'use-verified-empty-database' or target['dataState'] == 'empty', 'selected destination is not empty')
    require(transfer['destinationPreparation'] != 'replace-exact-cold-database' or target['dataState'] == 'qualification-fixture', 'replacement plan requires the exact cold qualification database')
    for field in ('destinationApprovalEvidenceSha256', 'emptyDestinationEvidenceSha256', 'dumpEvidenceSha256', 'postRestoreEvidenceSha256'):
        digest(transfer[field], 'transfer.' + field, nullable=True)
        if transfer[field] is None:
            gap('transfer.' + field, 'NFT-198', 'Final transfer evidence is missing; do not restore into an existing populated database.')
    require(transfer['emptyDestinationEvidenceSha256'] is None or target['dataState'] == 'empty', 'empty-destination claim contradicts target data state')
    if transfer['method'] == 'unselected' or transfer['destinationPreparation'] == 'unselected' or target['dataState'] != 'empty':
        gap('transfer.destination', 'NFT-198', 'Separately approve replacement of the exact cold qualification database while retaining its SQL instance/protection/backups, then prove it empty. A different receiving database needs its own reviewed identity/plan. No data-only merge into the existing schema.')

    rollback = inventory['rollback']
    keys(rollback, ('targetWriteState', 'handoffAt', 'handoffEvidenceSha256', 'firstTargetWriteAt', 'observationEvidenceSha256'), 'rollback')
    require(rollback['targetWriteState'] in ('unknown', 'none-since-handoff', 'writes-since-handoff'), 'invalid target-write state')
    for field in ('handoffEvidenceSha256', 'observationEvidenceSha256'):
        digest(rollback[field], 'rollback.' + field, nullable=True)
    if rollback['handoffAt'] is None:
        require(rollback['handoffEvidenceSha256'] is None and rollback['targetWriteState'] == 'unknown', 'unobserved handoff cannot establish a target-write boundary')
    else:
        require(created <= stamp(rollback['handoffAt']) <= observed and rollback['handoffEvidenceSha256'] is not None, 'handoff needs an identity-bound observation')
    if rollback['targetWriteState'] == 'writes-since-handoff':
        require(rollback['firstTargetWriteAt'] is not None and rollback['observationEvidenceSha256'] is not None, 'target write needs a timestamp and observation reference')
        require(stamp(rollback['handoffAt']) <= stamp(rollback['firstTargetWriteAt']) <= observed, 'target-write time contradicts handoff')
    else:
        require(rollback['firstTargetWriteAt'] is None, 'first-write timestamp contradicts target-write state')
        require(rollback['targetWriteState'] != 'none-since-handoff' or rollback['observationEvidenceSha256'] is not None, 'no-write claim needs an observation reference')

    budget = inventory['budget']
    keys(budget, ('costEvidenceAt', 'reviewExpiresAt', 'overlapExpiresAt', 'maximumUsd', 'overlapCostsUsd', 'retainedTargetMonthlyUsd', 'retainedSourceMonthlyUsd', 'cleanupOwner'), 'budget')
    if budget['costEvidenceAt'] is None:
        gap('budget.costEvidenceAt', 'NFT-198', 'No current complete production-overlap cost evidence has been supplied.')
    else:
        require(now - timedelta(hours=48) <= stamp(budget['costEvidenceAt']) <= observed, 'cost evidence is future or older than 48 hours')
    review_end = stamp(budget['reviewExpiresAt'])
    require(now < review_end <= now + timedelta(hours=24), 'review deadline is expired or more than 24 hours away')
    if budget['overlapExpiresAt'] is None:
        gap('budget.overlapExpiresAt', 'NFT-198', 'No production overlap TTL has been proposed or approved; review expiry is not a cutover date.')
    else:
        require(review_end <= stamp(budget['overlapExpiresAt']) <= now + timedelta(days=31), 'overlap deadline is expired or more than 31 days away')
    maximum = None if budget['maximumUsd'] is None else usd(budget['maximumUsd'])
    if maximum is None:
        gap('budget.maximumUsd', 'NFT-198', 'Production overlap ceiling is undecided and no spending authority is inferred from the cold-stage budget.')
    else:
        require(0 < maximum <= Decimal('450'), 'overlap ceiling exceeds reviewed refusal threshold')
    keys(budget['overlapCostsUsd'], COSTS, 'budget.overlapCostsUsd')
    subtotal = Decimal('0')
    for category, amount in budget['overlapCostsUsd'].items():
        if amount is None:
            gap('budget.' + category, 'NFT-198', 'This overlap cost component is unknown; a total forecast has not been established.')
        else:
            subtotal += usd(amount)
    require(maximum is None or subtotal <= maximum, 'known overlap costs exceed the stated maximum')
    for field in ('retainedTargetMonthlyUsd', 'retainedSourceMonthlyUsd'):
        if budget[field] is None:
            gap('budget.' + field, 'NFT-198', 'Ongoing retained SQL/source/backup cost needs a current forecast.')
        else:
            usd(budget[field])
    if budget['cleanupOwner'] is None:
        gap('budget.cleanupOwner', 'NFT-198', 'The production-overlap cleanup owner has not been selected.')
    else:
        match(budget['cleanupOwner'], re.compile(r'[A-Za-z][A-Za-z0-9_.-]{0,63}'), 'cleanup owner')

    keys(inventory['evidence'], GATES, 'evidence gates')
    gates = []
    phases = {'first-cutover': [], 'rollback-only': [], 'retirement-only': []}
    for name, (issue, detail) in GATES.items():
        reference = inventory['evidence'][name]
        digest(reference, 'gate evidence', nullable=True)
        phase = {'rollbackApproval': 'rollback-only', 'retirement': 'retirement-only'}.get(name, 'first-cutover')
        phases[phase].append(name)
        gates.append({'gate': name, 'phase': phase, 'issue': issue, 'evidenceSha256': reference,
                      'status': 'missing' if reference is None else 'supplied-unverified', 'requirement': detail})
        if reference is None:
            gap('gate.' + name, issue, detail)

    return {
        'schemaVersion': 1, 'kind': 'AggroPlatformCutoverReviewPacket',
        'execution': 'not-authorized', 'preparation': 'review-packet-only',
        'readiness': {'status': 'not-established', 'liveEvidenceVerified': False,
                      'approvalVerified': False, 'launchQualified': False},
        'generatedAt': now.isoformat().replace('+00:00', 'Z'), 'inventorySha256': inventory_sha,
        'generatorSha256': hashlib.sha256(Path(__file__).read_bytes()).hexdigest(),
        'inventory': copy.deepcopy(inventory), 'nativeObservationReview': native_observations,
        'gates': gates, 'gatePhases': phases, 'missingEvidence': gaps,
        'costReview': {'knownOverlapSubtotalUsd': str(subtotal) if any(v is not None for v in budget['overlapCostsUsd'].values()) else None,
                       'forecastTotalUsd': str(subtotal) if all(v is not None for v in budget['overlapCostsUsd'].values()) else None,
                       'maximumIsApproved': False,
                       'ceilingIsBillingCap': False, 'expiryCausesAutomaticDeletion': False},
        'checkpointUse': 'Observation only. Obtain a fresh frozen-source slot/block_hash at the approved final handoff; never resume from this snapshot automatically.',
        'transferBoundary': {'databaseReplacementAuthorized': False, 'sqlInstanceDeletionPlanned': False,
                             'retainInstanceProtectionAndBackups': True, 'dataOnlyMergePlanned': False},
        'nativeWindow': {'sevenDayInstanceAgeAt': (created + timedelta(days=7)).isoformat().replace('+00:00', 'Z'),
                         'instanceAgeProvesRecoverableWindow': False},
        'sequence': [
            'Refresh exact identities, schemas, immutable images, complete writer/restart inventory and cost/retention evidence; resolve every supplied reference independently.',
            'Before any production quiescence, database replacement, transfer/migration or traffic change, verify fresh source-bound NFT-180 recovery/canonical acceptance and obtain separate exact cutover/transfer authorization; preserve current provider, authorizer, controller, archive and trading gates.',
            'Disable or hand off registry pruning under the shared publisher/deployer/pruner lock; retain every overlap, recovery and rollback digest.',
            'Acquire the exact durable maintenance owner/token and separately stop every source and target writer/schedule/CI/manual restart path; drain claims and unresolved capacity intents. A fence alone does not stop writers.',
            'Capture the fresh frozen-source checkpoint and final dump. Separately approve any replacement of the exact cold qualification database, retaining its SQL instance/protection/backups; a different receiving database requires a separate identity-bound plan. Restore only into the verified empty destination with ACLs, explicit owner/default rebinding and scoped roles; migrate and reconcile the final release schema. Never data-only merge into the existing schema.',
            'Verify original evidence and signed bytes, NULL versus known-empty, receipts/credits/unknown outcomes, archive generations, restored data and canonical replay, actual private routing and target capacity.',
            'Keep source frozen. After the exact first-cutover gates and approval, start one fenced target writer from the final checkpoint using the already verified ingestion source; verify it before routing approved traffic. Rollback-only and retirement-only gates apply at their later boundaries.',
            'Record the first target write. Any write or uncertain outcome selects the preserve-both-and-reconcile rollback path; an image/DNS change or schema downgrade does not reverse data.',
            'Retain source and backup/Barman/soft-delete obligations for at least seven stable days AFTER actual cutover under the approved budget; review costs and only exact separately approved retirement resources.',
        ],
        'rollbackBoundary': {
            'selectedReviewPath': 'conditional-source-resume' if rollback['targetWriteState'] == 'none-since-handoff' else 'preserve-both-and-reconcile',
            'selectionIsVerified': False,
            'beforeAnyTargetWrite': ['Reverify no target write since the exact final handoff, including jobs, migration/repair and provider-admission accounting.', 'Prove source unchanged and the old checkpoint valid; stop target/restart paths and complete exact maintenance recovery before separately approved source resume.'],
            'afterAnyTargetWriteOrUncertainty': ['Stop target writers/restart paths; preserve BOTH databases, backups and all receipts.', 'Reconcile credits, signed bytes, unknown submissions/candidates, claims, canonical checkpoints and archive evidence before any separately reviewed rollback.'],
            'automaticSourceResume': False, 'blindSchemaDowngrade': False,
        },
        'retirement': {'authorized': False, 'minimumStableDaysAfterActualCutover': 7,
                       'earliestRetirementAt': None, 'sourceDeletionPlanned': False},
        'separateActivationGates': {'feeAuthorizerRelease': 'NFT-119', 'providerAndArchiveActivation': 'NFT-199',
                                    'trading': 'NFT-9', 'capacityControllerAndScheduler': 'Separate exact activation approval and target qualification required.'},
        'limitations': ['Syntax and supplied hashes establish internal consistency only; no referenced artifact was fetched or verified.',
                        'Family coverage does not prove inventory completeness, physical quiescence, permissions, ingress, provider readiness or live capacity.',
                        'The packet performs no transfer, SQL, restore/clone, migration, rollout, approval, signing, activation, cleanup or monitoring.',
                        'Stage funding, retained SQL and a synthetic recovery proof do not authorize production transfer, cutover, provider/archive activation or GKE retirement.'],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--inventory', required=True, type=Path)
    parser.add_argument('--out', required=True, type=Path)
    args = parser.parse_args()
    inventory, fingerprint = read(args.inventory)
    packet = build(inventory, fingerprint, datetime.now(timezone.utc))
    payload = (json.dumps(packet, indent=2, allow_nan=False) + '\n').encode('utf-8')
    fd = os.open(args.out, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, 'wb') as stream:
        stream.write(payload)


if __name__ == '__main__':
    try:
        main()
    except PlanError as error:
        raise SystemExit('Cutover packet refused: ' + str(error)) from None
    except (OSError, ValueError, KeyError, TypeError, OverflowError, RecursionError):
        # Do not echo caller-provided values, paths, credentials or JSON snippets.
        raise SystemExit('Cutover packet refused: invalid, stale or contradictory inventory, or output already exists.') from None
