"""Offline-only test inputs. Names/digests/measurements are synthetic, never resources."""
import copy
from datetime import datetime, timezone

from config import PROFILES, ROLE_WORKLOADS, connection_name

NOW = datetime(2026, 10, 24, 9, 0, tzinfo=timezone.utc)
REVISION = '1f20356d001e81e3f2795b5c7b9e2b58987f4320'


def configuration():
    c = {
        'schemaVersion': 1,
        'target': {'project': 'ben-gcloud', 'region': 'us-central1', 'resourcePrefix': 'offline-fixture', 'idStatus': 'proposed', 'sourceRevision': REVISION,
                   'apiHost': 'api.aggro.pro', 'consoleHost': 'console.aggro.pro', 'storefrontOrigin': 'https://aggro.pro',
                   'authorizerUri': 'https://offline-fixture-authorizer-436948270663.us-central1.run.app',
                   'controllerUri': 'https://offline-fixture-scaler-436948270663.us-central1.run.app'},
        'images': {w: {'uri': 'us-central1-docker.pkg.dev/ben-gcloud/nft-market/' + w + '@sha256:' + str(i) * 64,
                       'sourceRevision': REVISION, 'reviewRef': 'https://linear.app/yulegent/issue/NFT-191'}
                   for i, w in enumerate(('api', 'console', 'worker', 'authorizer', 'controller'), 1)},
        'network': {'name': 'aggro', 'subnet': 'offline-fixture-subnet', 'subnetCidr': '10.200.0.0/26',
                    'psaRange': 'offline-fixture-sql-range', 'psaCidr': '10.201.0.0/16', 'existingCidrs': ['10.0.0.0/16', '172.16.0.0/28'],
                    'privateGoogleAccess': True, 'egress': 'PRIVATE_RANGES_ONLY'},
        'sql': {'databaseVersion': 'POSTGRES_16', 'edition': 'ENTERPRISE', 'tier': 'db-custom-1-3840', 'availabilityType': 'ZONAL',
                'diskGiB': 100, 'postMigrationUsedGiB': '47.9615', 'measurementAt': '2026-10-24T08:59:00Z', 'roleBudget': {}},
        'services': copy.deepcopy(PROFILES),
        'archive': {'bucket': 'offline-fixture-evidence', 'prefix': 'selective/mainnet', 'versioning': True,
                    'publicAccessPrevention': 'enforced', 'uniformBucketLevelAccess': True, 'ageDeletion': False},
        'secrets': {},
        'gates': {k: False for k in ('controller', 'scheduler', 'archiveWrites', 'archiveEviction', 'authorizerRelease', 'adderSource')},
        'controllerTarget': None, 'controllerTargetReceiptSha256': None,
        'budget': {'currency': 'USD', 'monthlyForecastUsd': '200.00', 'overlapForecastUsd': '80.00', 'maximumOverlapUsd': '100.00',
                   'overlapHours': 168, 'createdAt': '2026-10-24T08:00:00Z', 'expiresAt': '2026-10-31T08:00:00Z',
                   'costEvidenceAt': '2026-10-24T08:59:00Z', 'costEvidenceRef': 'offline fixture only; not a bill or forecast',
                   'cleanupOwner': 'offline-test-owner', 'approvalRef': None},
    }
    for workload in ('api', 'worker', 'authorizer', 'console', 'collector', 'controller'):
        db_key = 'CONSOLE_COLLECTOR_DATABASE_URL' if workload == 'collector' else 'DATABASE_URL'
        references = {db_key: {'secret': 'offline-fixture-' + workload + '-db', 'version': '1'}}
        if workload in ('api', 'worker', 'authorizer'):
            references.update(OGMIOS_URL={'secret': 'offline-fixture-ogmios', 'version': '1'}, KUPO_URL={'secret': 'offline-fixture-kupo', 'version': '1'})
        if workload == 'console':
            references['CONSOLE_PASSWORD_HASH'] = {'secret': 'offline-fixture-console-password', 'version': '1'}
        c['secrets'][workload] = references
    c['sql']['roleBudget'] = {'schemaVersion': 1, 'instanceConnectionName': connection_name(c), 'maxConnections': 200,
                              'reservedConnections': 10,
                              'roles': [{'role': role, 'connectionLimit': cap,
                                         'workloads': [{'name': name, **{key: c['services'].get(name, {'poolSize': 1, 'maxInstances': 1, 'revisionOverlap': 1})[key]
                                                                      for key in ('poolSize', 'maxInstances', 'revisionOverlap')}}]}
                                        for role, (name, cap) in ROLE_WORKLOADS.items()]}
    return c


def cache_policy():
    return {'schemaVersion': 1, 'routes': [{'method': 'GET', 'path': '/home', 'ttlSeconds': 5, 'category': 'market'},
                                          {'method': 'GET', 'path': '/sitemap/page', 'ttlSeconds': 60, 'category': 'metadata'}]}
