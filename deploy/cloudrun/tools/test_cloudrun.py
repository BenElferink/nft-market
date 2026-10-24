"""Behavioral source/receipt/CLI checks with synthetic data and no cloud requests."""
import copy
from datetime import timedelta
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import config
from config import SafetyError, canonical, fingerprint, read_json, validate, validate_cache_policy
from fixtures import NOW, configuration, cache_policy
import operations
import preflight
import resources

ROOT = Path(__file__).resolve().parents[3]
POLICY_BYTES = (json.dumps(cache_policy(), indent=2) + '\n').encode()
POLICY_SHA = hashlib.sha256(POLICY_BYTES).hexdigest()


def plan(c=None):
    return resources.render(c or configuration(), cache_policy(), NOW, POLICY_SHA)


def observed(p=None):
    p = p or plan()
    expected = next(r['body']['settings'] for r in p['resources'] if r['key'] == 'sql')
    sql = dict(connectionName=p['roleBudget']['instanceConnectionName'], databaseVersion='POSTGRES_16', edition='ENTERPRISE',
               tier=expected['tier'], availabilityType='ZONAL', ipv4Enabled=False, dataApiAccess='DISALLOW_DATA_API',
               connectorEnforcement='REQUIRED', sslMode='TRUSTED_CLIENT_CERTIFICATE_REQUIRED', storageAutoResize=True,
               storageAutoResizeLimitGiB=500, backupEnabled=True, backupTier='STANDARD', pitrEnabled=True,
               transactionLogRetentionDays=7, deletionProtectionEnabled=True, maxConnections=200, retainedBackups=8,
               diskGiB=100, usedGiB=48, maintenanceOverrideAcknowledged=True, diagnosticsRoleLogin=False)
    services = {}
    for key in ('api', 'console', 'worker'):
        d = next(r['body'] for r in p['resources'] if r['key'] == key)
        value = dict(image=d['template']['containers'][0]['image'], serviceAccount=d['template']['serviceAccount'],
                     egress='PRIVATE_RANGES_ONLY', subnetwork=d['template']['vpcAccess']['networkInterfaces'][0]['subnetwork'],
                     cpu=1, memoryMiB={'api': 512, 'console': 512, 'worker': 2048}[key])
        if key == 'worker':
            value.update(manualInstanceCount=1, shutdownBudgetSeconds=7, cleanupBudgetSeconds=1,
                         forcedTerminationCheckpointProved=True, regionalCapabilityVerified=True)
        else:
            value.update(ingress=d['ingress'], minInstances=0, maxInstances=d['scaling']['maxInstanceCount'], concurrency=20)
        services[key] = value
    return dict(schemaVersion=1, configSha256=p['configSha256'], project=config.PROJECT, region=config.REGION,
                sourceRevision=p['target']['sourceRevision'], evidenceRef='offline fixture, not target verification', observedAt='2026-10-24T08:59:00Z',
                sql=sql, sqlRoles=[dict(copy.deepcopy(row), membershipClosureComplete=True) for row in p['sqlRoles']], services=services,
                privateAuthorizer=dict(uri=p['target']['authorizerUri'], addresses=resources.VIP, privateGoogleAccess=True,
                                       publicValidTokenDenied=True, brokenPrivateRouteDenied=True, privateIdentityRequestPassed=True),
                gateway=dict(cachePolicySha256=p['cachePolicySha256'], gkeOwnershipSeparated=True, directOriginDenied=True,
                             consoleWrongHostDenied=True, corsPassed=True, privateCacheBypassPassed=True, originKeyIsolationPassed=True),
                archive=dict(private=True, versioningEnabled=True, noAgeDeletion=True, generationBoundWrites=True, referencesRetained=True),
                recovery=dict(nativeRestoreProved=True, recoverableSeconds=604800, rpoSeconds=300, rtoSeconds=14400),
                registryReplacementQualified=True, oldWriterFenced=True)


class ConfigTests(unittest.TestCase):
    def test_current_synthetic_fixture_and_boundary_headroom(self):
        c = configuration()
        validate(c, NOW)
        self.assertEqual(config.validate_budget(c['sql']['roleBudget'], c), 86)
        c['sql']['postMigrationUsedGiB'] = '70.000000000'
        validate(c, NOW)
        c['sql']['postMigrationUsedGiB'] = '70.000000001'
        with self.assertRaisesRegex(SafetyError, 'headroom'):
            validate(c, NOW)
        c['sql']['diskGiB'] = 150
        validate(c, NOW)
        c['sql'].update(diskGiB=500, postMigrationUsedGiB='350.000000001')
        with self.assertRaisesRegex(SafetyError, 'headroom'):
            validate(c, NOW)

    def test_unsafe_config_variants_fail_closed(self):
        mutations = [
            lambda c: c['target'].update(project='wrong-project'), lambda c: c['target'].update(region='europe-west1'),
            lambda c: c['target'].update(resourcePrefix='x;touch-file'), lambda c: c['target'].update(sourceRevision='main'),
            lambda c: c['target'].update(apiHost='evil.invalid'), lambda c: c['target'].update(authorizerUri='http://unsafe.run.app'),
            lambda c: c['target'].update(authorizerUri='https://wrong.run.app'),
            lambda c: c['target'].update(authorizerUri='https://offline-fixture-authorizer-x.run.app?token=secret'),
            lambda c: c['target'].update(authorizerUri='https://user:secret@offline-fixture-authorizer-x.run.app'),
            lambda c: c['network'].update(egress='ALL_TRAFFIC'), lambda c: c['network'].update(privateGoogleAccess=False),
            lambda c: c['network'].update(subnetCidr='0.0.0.0/0'), lambda c: c['network'].update(subnetCidr='10.0.0.0/26'),
            lambda c: c['network'].update(psaCidr='10.200.0.0/24'), lambda c: c['network'].update(existingCidrs=[]),
            lambda c: c['sql'].update(databaseVersion='POSTGRES_17'), lambda c: c['sql'].update(edition='ENTERPRISE_PLUS'),
            lambda c: c['sql'].update(tier='db-f1-micro'), lambda c: c['sql'].update(availabilityType='REGIONAL'),
            lambda c: c['sql'].update(diskGiB=550), lambda c: c['sql'].update(diskGiB=105),
            lambda c: c['sql'].update(postMigrationUsedGiB='NaN'), lambda c: c['sql'].update(measurementAt='2026-10-01T00:00:00Z'),
            lambda c: c['archive'].update(ageDeletion=True), lambda c: c['archive'].update(versioning=False),
            lambda c: c['archive'].update(publicAccessPrevention='inherited'), lambda c: c['archive'].update(uniformBucketLevelAccess=False),
            lambda c: c['archive'].update(bucket='ben-gcloud-nft-market-pg-backups'),
            lambda c: c['budget'].update(monthlyForecastUsd='450.01'), lambda c: c['budget'].update(currency='ILS'),
            lambda c: c['budget'].update(maximumOverlapUsd='1.00'), lambda c: c['budget'].update(overlapHours=0),
            lambda c: c['budget'].update(expiresAt='2026-10-24T08:59:00Z'), lambda c: c['budget'].update(costEvidenceAt='2026-10-01T00:00:00Z'),
            lambda c: c['budget'].update(approvalRef='a config file cannot authorize cloud writes'),
            lambda c: c['services']['api'].update(maxInstances=9), lambda c: c['services']['worker'].update(instances=0),
            lambda c: c['services']['worker'].update(instances=3), lambda c: c['services']['worker'].update(drainSeconds=35),
            lambda c: c['services']['api'].update(cpu=True), lambda c: c['services']['collector'].update(poolSize=2),
            lambda c: c['images']['api'].update(uri='us-central1-docker.pkg.dev/ben-gcloud/nft-market/api:latest'),
            lambda c: c['images']['worker'].update(sourceRevision='a' * 40),
            lambda c: c['images']['api'].update(reviewRef='https://user:secret@review.invalid'),
            lambda c: c['secrets']['api']['DATABASE_URL'].update(version='latest'),
            lambda c: c['secrets']['api'].update(DATABASE_URL='postgres://plaintext:secret@host/db'),
            lambda c: c['secrets']['api'].update(KMS_PRIVATE_KEY={'secret': 'wrong', 'version': '1'}),
            lambda c: c['secrets']['collector'].update(DATABASE_URL={'secret': 'wrong', 'version': '1'}),
            lambda c: c['secrets']['console'].pop('CONSOLE_PASSWORD_HASH'),
            lambda c: c['secrets']['console'].update(DATABASE_URL=copy.deepcopy(c['secrets']['api']['DATABASE_URL'])),
            lambda c: c.update(unknown='secret'), lambda c: c['sql']['roleBudget'].update(maxConnections=100),
            lambda c: c['sql']['roleBudget'].update(instanceConnectionName='ben-gcloud:us-central1:wrong'),
            lambda c: c['sql']['roleBudget']['roles'][0].update(connectionLimit=-1),
            lambda c: c['sql']['roleBudget']['roles'][0].update(role='aggro_migrator'),
            lambda c: c['sql']['roleBudget']['roles'][0]['workloads'][0].update(revisionOverlap=1),
            lambda c: c['sql']['roleBudget']['roles'].pop(),
        ]
        mutations.extend(lambda c, name=name: c['gates'].update({name: True}) for name in config.GATES)
        for index, mutate in enumerate(mutations):
            with self.subTest(index=index):
                c = configuration()
                mutate(c)
                with self.assertRaises((SafetyError, ValueError, TypeError)):
                    validate(c, NOW)

    def test_duplicate_oversized_and_nonfinite_json_are_rejected(self):
        for raw in ('{"schemaVersion":1,"schemaVersion":2}', '{"number":NaN}', 'x' * (config.MAX_FILE_BYTES + 1)):
            with self.subTest(size=len(raw)), tempfile.TemporaryDirectory() as directory:
                path = Path(directory) / 'input.json'
                path.write_text(raw)
                with self.assertRaises(SafetyError):
                    read_json(path)

    def test_cache_allowlist_rejects_privacy_and_ttl_expansion(self):
        variants = [dict(method='POST'), dict(path='/wallet/{chain}/holdings'), dict(path='/chain/context'),
                    dict(path='/assets/{chain}/{unit}/owner'), dict(path='/config'), dict(path='/*'),
                    dict(path='/collections/{content...}'), dict(ttlSeconds=61), dict(category='private')]
        for variant in variants:
            with self.subTest(variant=variant):
                p = cache_policy()
                p['routes'][0].update(variant)
                with self.assertRaises(SafetyError):
                    validate_cache_policy(p)
        validate_cache_policy(read_json(ROOT / 'backend/internal/api/cache-policy.json'))


class ResourceTests(unittest.TestCase):
    def test_native_shapes_limits_and_gates(self):
        p = plan()
        rows = {r['key']: r['body'] for r in p['resources']}
        for key, maximum in (('api', 8), ('console', 2)):
            self.assertEqual(rows[key]['scaling'], dict(minInstanceCount=0, maxInstanceCount=maximum))
            self.assertEqual(rows[key]['ingress'], 'INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER')
            self.assertEqual(rows[key]['template']['maxInstanceRequestConcurrency'], 20)
            self.assertEqual(rows[key]['template']['containers'][0]['resources']['limits'], {'cpu': '1', 'memory': '512Mi'})
        self.assertEqual(rows['worker']['scaling'], {'manualInstanceCount': 1})
        self.assertNotIn('minInstanceCount', rows['worker']['scaling'])
        self.assertNotIn('timeout', rows['worker']['template'])
        self.assertNotIn('ports', rows['worker']['template']['containers'][0])
        self.assertIsNone(p['gated']['controller']['definition'])
        self.assertEqual(p['gated']['scheduler']['definitions'], [])
        self.assertFalse(p['gated']['scheduler']['apiEnablementAuthorized'])
        self.assertFalse(p['gated']['authorizer']['signing']['installed'])
        self.assertNotIn('authorizer', rows)
        self.assertNotIn('controller', rows)
        self.assertFalse(p['providerPolicy']['automaticPaidTransition'])
        self.assertEqual(p['providerPolicy']['ogmiosConcurrentConnections'], 1)
        self.assertEqual(p['cachePolicySha256'], POLICY_SHA)

    def test_worker_archive_prefix_matches_runtime_and_iam_scope(self):
        # The archive runtime's Policy requires a canonical trailing slash and
        # caps the complete prefix at 200 bytes, including that separator.
        for prefix in ('selective/mainnet', 'isolated-evidence', 'a/b/c', 'x' * 199):
            with self.subTest(prefix=prefix):
                c = configuration()
                c['archive']['prefix'] = prefix
                p = plan(c)
                worker = next(r['body'] for r in p['resources'] if r['key'] == 'worker')
                env = {row['name']: row['value'] for row in worker['template']['containers'][0]['env'] if 'value' in row}
                self.assertEqual(env['EVIDENCE_ARCHIVE_PREFIX'], prefix + '/')
                self.assertEqual(env['EVIDENCE_ARCHIVE_PREFIX'], p['gated']['archive']['prefix'])
                self.assertLessEqual(len(env['EVIDENCE_ARCHIVE_PREFIX']), 200)
                self.assertEqual(env['EVIDENCE_ARCHIVE_BUCKET'], c['archive']['bucket'])
                self.assertEqual(env['EVIDENCE_ARCHIVE_ENABLED'], 'false')
                self.assertEqual(env['EVIDENCE_ARCHIVE_EVICTION_ENABLED'], 'false')
                self.assertFalse(p['gated']['archive']['installed'])

    def test_unsafe_or_runtime_oversized_archive_prefix_is_rejected(self):
        for prefix in ('../outside', '/selective/mainnet', 'selective//mainnet',
                       'selective/mainnet/', 'selective/mainnet?unsafe', 'a\\b', '', 'x' * 200):
            with self.subTest(prefix=prefix):
                c = configuration()
                c['archive']['prefix'] = prefix
                with self.assertRaises(SafetyError):
                    plan(c)

    def test_service_creates_omit_name_and_bind_exact_service_id(self):
        c = configuration()
        for workload in ('api', 'console', 'authorizer', 'controller'):
            with self.subTest(workload=workload):
                row = resources.run_resource(c, workload)
                self.assertEqual(row['kind'], 'CloudRunService')
                self.assertEqual(row['method'], 'POST')
                self.assertEqual(row['url'],
                                 f'{resources.RUN}/projects/{config.PROJECT}/locations/{config.REGION}/services?serviceId={config.service_name(c, workload)}')
                # Native CreateServiceRequest rejects even the matching name.
                self.assertNotIn('name', row['body'])
        worker = resources.run_resource(c, 'worker')
        self.assertEqual(worker['kind'], 'CloudRunWorkerPool')
        self.assertEqual(worker['body']['name'], resources.run_name(c, 'worker'))
        self.assertEqual(worker['url'],
                         f'{resources.RUN}/projects/{config.PROJECT}/locations/{config.REGION}/workerPools?workerPoolId={config.service_name(c, "worker")}')

    def test_native_service_and_https_redirect_schema_constraints(self):
        p = plan()
        services = [r for r in p['resources'] if r['kind'] == 'CloudRunService']
        services.append(p['gated']['authorizer']['definition'])
        for row in services:
            # Cloud Run v2 Service has no Terraform deletionProtection field.
            self.assertNotIn('deletionProtection', row['body'])
        rows = {r['key']: r for r in p['resources']}
        self.assertEqual(rows['gateway-proxy']['kind'], 'ComputeTargetHTTPSProxy')
        # Compute rejects httpsRedirect=true on URL maps used by HTTPS proxies.
        self.assertIsNot(rows['gateway-url-map']['body']['defaultUrlRedirect'].get('httpsRedirect'), True)
        self.assertEqual(rows['gateway-url-map']['body']['defaultUrlRedirect']['hostRedirect'], 'api.aggro.pro')

    def test_sql_archive_and_private_route(self):
        p = plan()
        rows = {r['key']: r['body'] for r in p['resources']}
        sql = rows['sql']['settings']
        self.assertEqual((rows['sql']['databaseVersion'], sql['edition'], sql['availabilityType']), ('POSTGRES_16', 'ENTERPRISE', 'ZONAL'))
        self.assertFalse(sql['ipConfiguration']['ipv4Enabled'])
        self.assertEqual(sql['ipConfiguration']['authorizedNetworks'], [])
        self.assertEqual(sql['ipConfiguration']['sslMode'], 'TRUSTED_CLIENT_CERTIFICATE_REQUIRED')
        self.assertEqual(sql['connectorEnforcement'], 'REQUIRED')
        self.assertEqual(sql['dataApiAccess'], 'DISALLOW_DATA_API')
        self.assertEqual(sql['storageAutoResizeLimit'], '500')
        self.assertTrue(sql['deletionProtectionEnabled'])
        self.assertEqual(sql['backupConfiguration']['transactionLogRetentionDays'], 7)
        self.assertEqual(sql['backupConfiguration']['backupRetentionSettings']['retainedBackups'], 8)
        self.assertNotIn('backupTier', sql['backupConfiguration'])
        self.assertTrue(p['storageGuardrail']['maintenanceOverridePossible'])
        self.assertFalse(p['storageGuardrail']['hardBillingCeiling'])
        self.assertEqual(rows['archive']['lifecycle']['rule'], [])
        self.assertTrue(rows['archive']['versioning']['enabled'])
        self.assertEqual(rows['archive']['iamConfiguration']['publicAccessPrevention'], 'enforced')
        self.assertEqual(rows['authorizer-dns-record']['additions'][0]['rrdatas'], resources.VIP)
        self.assertEqual(rows['authorizer-dns-zone']['dnsName'], 'offline-fixture-authorizer-436948270663.us-central1.run.app.')
        self.assertTrue(rows['subnet']['privateIpGoogleAccess'])
        for key in ('api', 'console', 'worker'):
            self.assertEqual(rows[key]['template']['vpcAccess']['egress'], 'PRIVATE_RANGES_ONLY')
            self.assertNotIn('connector', rows[key]['template']['vpcAccess'])

    def test_cdn_keys_do_not_share_private_or_origin_representations(self):
        p = plan()
        backend = next(r['body'] for r in p['resources'] if r['key'] == 'api-backend')
        cdn = backend['cdnPolicy']
        self.assertEqual(cdn['cacheMode'], 'USE_ORIGIN_HEADERS')
        self.assertEqual(cdn['cacheKeyPolicy'], {'includeHost': True, 'includeProtocol': True, 'includeQueryString': True, 'includeHttpHeaders': ['Origin']})
        self.assertEqual(cdn['bypassCacheOnRequestHeaders'], [{'headerName': 'Authorization'}, {'headerName': 'Cookie'}])
        self.assertEqual(cdn['serveWhileStale'], 0)
        # Google supports TTL overrides only in other modes. Origin JSON 5/60
        # and the existing media max-age=300 must both survive this backend.
        for field in ('defaultTtl', 'maxTtl', 'clientTtl'):
            self.assertNotIn(field, cdn)
        self.assertFalse(cdn['negativeCaching'])
        self.assertNotIn('healthChecks', backend)
        self.assertNotIn('timeoutSec', backend)
        console = next(r['body'] for r in p['resources'] if r['key'] == 'console-backend')
        self.assertFalse(console['enableCDN'])
        self.assertNotIn('cdnPolicy', console)
        negs = [r for r in p['resources'] if r['kind'] == 'ServerlessNEG']
        self.assertEqual(len(negs), 2)

    def test_identity_secret_and_role_boundaries(self):
        p = plan()
        installed = json.dumps({'resources': p['resources'], 'iam': p['iam']})
        for forbidden in ('roles/owner', 'roles/editor', 'roles/run.admin', 'roles/cloudsql.admin', 'roles/cloudkms.signerVerifier', 'useToSign', 'terraform', 'CloudNAT'):
            self.assertNotIn(forbidden, installed)
        bindings = p['iam']['bindings']
        public = [b for b in bindings if b['member'] == 'allUsers']
        self.assertEqual({b['resource'] for b in public}, {resources.run_name(configuration(), w) for w in ('api', 'console')})
        self.assertTrue(all(b['role'] == 'roles/run.invoker' for b in public))
        console = next(r['body'] for r in p['resources'] if r['key'] == 'console')
        console_env = {e['name']: e for e in console['template']['containers'][0]['env']}
        self.assertNotIn('OGMIOS_URL', console_env)
        self.assertNotIn('EVIDENCE_ARCHIVE_BUCKET', console_env)
        self.assertEqual(console_env['CONSOLE_CLOUD_PROJECT']['value'], 'ben-gcloud')
        worker_env = {e['name']: e for e in next(r['body'] for r in p['resources'] if r['key'] == 'worker')['template']['containers'][0]['env']}
        self.assertIn('CONSOLE_COLLECTOR_DATABASE_URL', worker_env)
        self.assertEqual(worker_env['HISTORY_SOURCE']['value'], 'ogmios')
        self.assertEqual(worker_env['EVIDENCE_ARCHIVE_ENABLED']['value'], 'false')
        self.assertEqual(worker_env['EVIDENCE_ARCHIVE_EVICTION_ENABLED']['value'], 'false')
        self.assertEqual(len(p['sqlRoles']), 8)
        self.assertIn('aggro_migrator', p['sqlRoleProvisioning']['sql'])
        self.assertIn('CONNECTION LIMIT 4', p['sqlRoleProvisioning']['sql'])
        self.assertIn('REVOKE cloudsqlsuperuser FROM aggro_api', p['sqlRoleProvisioning']['sql'])
        self.assertIn('Unreviewed workload role membership', p['sqlRoleProvisioning']['sql'])
        self.assertTrue(p['sqlRoleProvisioning']['sql'].startswith('BEGIN;'))
        self.assertTrue(p['sqlRoleProvisioning']['sql'].endswith('COMMIT;'))
        self.assertEqual(p['gated']['archive']['deletionPermissions'], [])
        roles = {r['roleId']: set(r['includedPermissions']) for r in p['iam']['customRoleDefinitions']}
        self.assertEqual(set.union(*roles.values()), {'run.services.get', 'run.workerpools.get', 'cloudsql.instances.get', 'cloudsql.backupRuns.list', 'monitoring.timeSeries.list'})

    def test_platform_authorizer_settings_are_bound_on_both_ends_and_gated(self):
        c = configuration()
        p = plan(c)
        api = next(r for r in p['resources'] if r['key'] == 'api')
        authorizer = p['gated']['authorizer']['definition']
        self.assertFalse(p['gated']['authorizer']['installed'])
        self.assertNotIn('authorizer', {r['key'] for r in p['resources']})
        for row in (api, authorizer):
            env = {e['name']: e for e in row['body']['template']['containers'][0]['env']}
            self.assertEqual(env['FEE_AUTHORIZER_TRANSPORT']['value'], 'cloud-run')
            self.assertEqual(env['FEE_AUTHORIZER_URL']['value'], c['target']['authorizerUri'])
            self.assertEqual(env['FEE_AUTHORIZER_AUDIENCE']['value'], c['target']['authorizerUri'])
            self.assertEqual(env['FEE_AUTHORIZER_CALLER_EMAIL']['value'], config.identity(c, 'api'))
            self.assertEqual(env['DATABASE_MAX_CONNECTIONS']['value'], '2')
            for forbidden in ('FEE_AUTHORIZER_CA_FILE', 'FEE_AUTHORIZER_TLS_CERT', 'FEE_AUTHORIZER_TLS_KEY', 'K_SERVICE', 'FEE_AUTHORIZER_KMS_KEY_VERSION'):
                self.assertNotIn(forbidden, env)
        body = authorizer['body']
        self.assertEqual(body['ingress'], 'INGRESS_TRAFFIC_INTERNAL_ONLY')
        self.assertEqual(body['scaling'], {'minInstanceCount': 0, 'maxInstanceCount': 2})
        self.assertEqual(body['template']['maxInstanceRequestConcurrency'], 4)
        container = body['template']['containers'][0]
        self.assertEqual(container['startupProbe']['tcpSocket'], {'port': 8080})
        self.assertNotIn('httpGet', container['startupProbe'])
        self.assertEqual(container['resources']['limits'], {'cpu': '1', 'memory': '1024Mi'})
        self.assertEqual(next(e['value'] for e in container['env'] if e['name'] == 'FEE_AUTHORIZER_LISTEN'), ':8080')
        self.assertEqual(p['gated']['authorizer']['invoker']['member'], 'serviceAccount:' + config.identity(c, 'api'))

    def test_real_controller_binding_remains_disarmed(self):
        c = configuration()
        c['controllerTarget'] = dict(network='mainnet', project=config.PROJECT, region=config.REGION,
                                     workerPool=config.service_name(c, 'worker'), workerUid='01234567-0123-4123-8123-0123456789ab',
                                     workerRevision=resources.run_name(c, 'worker') + '/revisions/offline-fixture-worker-00001',
                                     sqlInstance=config.instance_name(c), sqlConnectionName=config.connection_name(c),
                                     sqlCreateTime='2026-10-24T08:00:00Z', sourceRevision=c['target']['sourceRevision'])
        c['controllerTargetReceiptSha256'] = 'a' * 64
        p = plan(c)
        d = p['gated']['controller']['definition']['body']
        self.assertEqual(d['ingress'], 'INGRESS_TRAFFIC_INTERNAL_ONLY')
        self.assertEqual(d['template']['containers'][0]['command'], ['/capacity-controller'])
        env = {e['name']: e for e in d['template']['containers'][0]['env']}
        self.assertEqual(env['CAPACITY_EXECUTION_ENABLED']['value'], 'false')
        self.assertEqual(json.loads(env['CAPACITY_TARGET_JSON']['value']), c['controllerTarget'])
        self.assertFalse(p['gated']['controller']['installed'])
        c['controllerTarget']['workerUid'] = 'invented-ready-placeholder'
        with self.assertRaises(SafetyError):
            plan(c)

    def test_no_socket_or_process_is_needed_for_render_or_receipt_comparison(self):
        with patch('socket.socket', side_effect=AssertionError('network prohibited')), patch('subprocess.run', side_effect=AssertionError('process prohibited')), patch('subprocess.Popen', side_effect=AssertionError('process prohibited')):
            p = plan()
            self.assertEqual(preflight.inspect(p, observed(p), NOW)['status'], 'provided-receipts-match')


class ReceiptAndCliTests(unittest.TestCase):
    def test_missing_partial_stale_and_unsafe_receipts_never_claim_readiness(self):
        p = plan()
        self.assertEqual(preflight.inspect(p, None, NOW)['status'], 'blocked')
        for mutate in (lambda o: o.update(observedAt='2026-10-24T08:00:00Z'),
                       lambda o: o['sql'].update(maxConnections=100), lambda o: o['sql'].update(diskGiB=501),
                       lambda o: o['sql'].update(storageAutoResizeLimitGiB=0), lambda o: o['sql'].update(maintenanceOverrideAcknowledged=False),
                       lambda o: o['sql'].update(retainedBackups=7), lambda o: o['sql'].update(ipv4Enabled=True),
                       lambda o: o['sql'].update(backupTier='ENHANCED'), lambda o: o['sql'].update(diagnosticsRoleLogin=True),
                       lambda o: o['sqlRoles'][0].update(connectionLimit=-1), lambda o: o['sqlRoles'][0].update(superuser=True),
                       lambda o: o['sqlRoles'][0].update(login=False), lambda o: o['services']['worker'].update(manualInstanceCount=0),
                       lambda o: o['services']['worker'].update(shutdownBudgetSeconds=35), lambda o: o['services']['console'].update(memoryMiB=4096),
                       lambda o: o['privateAuthorizer'].update(publicValidTokenDenied=False), lambda o: o['privateAuthorizer'].update(addresses=['8.8.8.8']),
                       lambda o: o['gateway'].update(cachePolicySha256='b' * 64), lambda o: o['gateway'].update(privateCacheBypassPassed=False),
                       lambda o: o['recovery'].update(recoverableSeconds=604799), lambda o: o.update(oldWriterFenced=False)):
            o = observed(p)
            mutate(o)
            result = preflight.inspect(p, o, NOW)
            self.assertEqual(result['status'], 'blocked')
            self.assertFalse(result['controllerGrowthAllowed'])
            self.assertEqual(result['execution'], 'not-authorized')
        o = observed(p)
        o['sql']['maxConnections'] = 250
        self.assertEqual(preflight.inspect(p, o, NOW)['status'], 'provided-receipts-match')

    def test_sql_privilege_drift_and_incomplete_inventory_are_gaps(self):
        p = plan()
        for flag in ('superuser', 'createDb', 'createRole', 'replication', 'bypassRls'):
            for value in (True, 0, None):
                with self.subTest(flag=flag, value=value):
                    o = observed(p)
                    o['sqlRoles'][0][flag] = value
                    self.assertEqual(preflight.inspect(p, o, NOW)['status'], 'blocked')
            o = observed(p)
            del o['sqlRoles'][0][flag]
            self.assertEqual(preflight.inspect(p, o, NOW)['status'], 'blocked')
        for change in (lambda o: o['sqlRoles'].pop(),
                       lambda o: o['sqlRoles'].append(copy.deepcopy(o['sqlRoles'][0])),
                       lambda o: o['services']['api'].update(cpu=True),
                       lambda o: o['sqlRoles'][0].update(memberOf=['cloudsqlsuperuser']),
                       lambda o: o['sqlRoles'][0].update(memberOf=['nested-privileged-group']),
                       lambda o: o['sqlRoles'][0].update(memberOf=None),
                       lambda o: o['sqlRoles'][0].update(membershipClosureComplete=False),
                       lambda o: o['sqlRoles'][0].pop('membershipClosureComplete')):
            o = observed(p)
            change(o)
            self.assertEqual(preflight.inspect(p, o, NOW)['status'], 'blocked')

    def test_recovery_keeps_original_identity_after_evidence_and_ttl_expire(self):
        c = configuration()
        original_sha = fingerprint(c)
        receipts = {'createdResources': {r['key']: {'configSha256': original_sha, 'identityFingerprint': 'a' * 64}
                                        for r in plan(c)['resources']}}
        for days in (2, 8):
            later = NOW + timedelta(days=days)
            with self.subTest(days=days):
                with self.assertRaises(SafetyError):
                    validate(c, later)
                cleanup = operations.cleanup_plan(c, cache_policy(), receipts, later, POLICY_SHA)
                self.assertEqual(cleanup['configSha256'], original_sha)
                self.assertEqual(cleanup['status'], 'ownership-receipts-supplied')
                self.assertTrue(cleanup['historicalManifest'])
                self.assertTrue(cleanup['requiresFreshEvidenceForExecution'])
                self.assertEqual(fingerprint(c), original_sha)
                rollback = operations.rollback_plan(c, copy.deepcopy(c), cache_policy(), later, POLICY_SHA)
                self.assertEqual(rollback['currentConfigSha256'], original_sha)
                self.assertEqual(rollback['previousConfigSha256'], original_sha)
                self.assertTrue(rollback['requiresFreshEvidenceForExecution'])
                self.assertTrue(all(s['execution'] == 'not-authorized' for s in rollback['steps']))
        invalid = copy.deepcopy(c)
        invalid['budget']['expiresAt'] = '2027-10-24T08:00:00Z'
        with self.assertRaises(SafetyError):
            operations.cleanup_plan(invalid, cache_policy(), receipts, NOW + timedelta(days=8), POLICY_SHA)
        invalid = copy.deepcopy(c)
        invalid['services']['worker']['instances'] = 3
        with self.assertRaises(SafetyError):
            operations.rollback_plan(invalid, c, cache_policy(), NOW + timedelta(days=8), POLICY_SHA)
        receipts['createdResources']['api']['identityFingerprint'] = 'sensitive-invalid-fingerprint' + 'x' * 35
        cleanup = operations.cleanup_plan(c, cache_policy(), receipts, NOW + timedelta(days=8), POLICY_SHA)
        self.assertEqual(cleanup['status'], 'blocked')
        self.assertIsNone(next(s for s in cleanup['steps'] if s['key'] == 'api')['expectedCreationFingerprint'])
        self.assertNotIn('sensitive-invalid-fingerprint', json.dumps(cleanup))

    def test_cleanup_and_rollback_preserve_data_and_require_approval(self):
        c = configuration()
        recovery = operations.rollback_plan(c, copy.deepcopy(c), cache_policy(), NOW, POLICY_SHA)
        self.assertFalse(recovery['sqlRewind'])
        self.assertFalse(recovery['dnsOnlyRollbackSufficient'])
        self.assertTrue(all(s['requiresFreshResourceEtag'] for s in recovery['steps']))
        cleanup = operations.cleanup_plan(c, cache_policy(), None, NOW, POLICY_SHA)
        self.assertEqual(cleanup['status'], 'blocked')
        self.assertFalse(cleanup['automaticTtlDeletion'])
        self.assertNotIn('archive', {s['key'] for s in cleanup['steps']})
        self.assertNotIn('private-service-access', {s['key'] for s in cleanup['steps']})
        keys = [s['key'] for s in cleanup['steps']]
        self.assertLess(keys.index('authorizer-dns-record'), keys.index('authorizer-dns-zone'))
        self.assertLess(keys.index('worker'), keys.index('sql'))
        self.assertLess(keys.index('api-neg'), keys.index('api'))
        self.assertEqual(cleanup['conditionalNetworkCleanup']['execution'], 'not-authorized')

    def test_cli_end_to_end_hash_diff_preflight_and_no_apply(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            cfile, pfile = root / 'target.json', root / 'policy.json'
            cfile.write_text(json.dumps(configuration()))
            pfile.write_bytes(POLICY_BYTES)
            base = [sys.executable, str(Path(operations.__file__).resolve()), '--config', str(cfile), '--cache-policy', str(pfile), '--now', NOW.isoformat()]
            run = lambda command, *args: subprocess.run(base + [command, *args], capture_output=True, text=True, timeout=10, env={'PYTHONDONTWRITEBYTECODE': '1'})
            valid = run('validate')
            self.assertEqual(valid.returncode, 0, valid.stderr)
            self.assertEqual(json.loads(valid.stdout)['cachePolicySha256'], POLICY_SHA)
            rendered = run('render')
            self.assertEqual(rendered.returncode, 0, rendered.stderr)
            parsed = json.loads(rendered.stdout)
            self.assertEqual(parsed['cachePolicySha256'], POLICY_SHA)
            self.assertEqual(parsed['execution'], 'not-authorized')
            self.assertEqual(run('diff', '--previous', str(cfile)).returncode, 0)
            missing = run('preflight')
            self.assertEqual(missing.returncode, 1)
            self.assertEqual(json.loads(missing.stdout)['status'], 'blocked')
            receipt = root / 'receipt.json'
            receipt.write_text(json.dumps(observed(parsed)))
            passed = run('preflight', '--observed', str(receipt))
            self.assertEqual(passed.returncode, 0, passed.stderr)
            self.assertEqual(json.loads(passed.stdout)['status'], 'provided-receipts-match')
            changed = configuration()
            changed['images']['api']['uri'] = changed['images']['api']['uri'][:-64] + 'a' * 64
            old = root / 'previous.json'
            old.write_text(json.dumps(changed))
            self.assertEqual(run('diff', '--previous', str(old)).returncode, 2)
            self.assertEqual(run('rollback-plan', '--previous', str(old)).returncode, 0)
            self.assertEqual(run('cleanup-plan').returncode, 1)
            self.assertEqual(run('apply').returncode, 2)
            base[-1] = (NOW + timedelta(days=8)).isoformat()
            self.assertEqual(run('render').returncode, 1)
            historical = run('cleanup-plan')
            self.assertEqual(historical.returncode, 1, historical.stderr)
            self.assertEqual(json.loads(historical.stdout)['configSha256'], parsed['configSha256'])
            self.assertEqual(run('rollback-plan', '--previous', str(old)).returncode, 0)

    def test_docker_targets_keep_graphs_separate_and_linux_binary_paths(self):
        source = (ROOT / 'backend/Dockerfile').read_text()
        self.assertIn('WORKDIR /compat/adder', source)
        self.assertIn('COPY backend/compat/adder/go.mod backend/compat/adder/go.sum ./', source)
        self.assertIn('COPY --from=adder-build /aggro-adder /aggro-adder', source)
        self.assertIn('CMD ["worker"]', source)
        self.assertIn('FROM runtime AS cardano-chain-indexer', source)
        self.assertIn('FROM runtime AS cardano-market-indexer', source)
        self.assertIn('FROM runtime AS public-api', source)
        self.assertIn('FROM runtime AS admin-console', source)
        self.assertIn('ENTRYPOINT ["/capacity-controller"]', source)
        self.assertNotIn('go work', source)
        self.assertNotIn('compat/dingo', source)


if __name__ == '__main__':
    unittest.main()
