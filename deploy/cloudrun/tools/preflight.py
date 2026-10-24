"""Compare operator-provided target receipts offline; never query a live target."""
from __future__ import annotations

from datetime import datetime, timezone

from config import (PROJECT, REGION, ROLE_WORKLOADS, SafetyError, connection_name,
                    fingerprint, identity, require, timestamp)
from resources import VIP, run_name


def inspect(plan, observed=None, now=None):
    now = now or datetime.now(timezone.utc)
    checks = []

    def check(name, ok):
        checks.append({'name': name, 'matches': ok is True})

    if observed is None:
        return {'status': 'blocked', 'execution': 'not-authorized',
                'controllerGrowthAllowed': False,
                'gaps': ['No target receipt supplied; no live state or recovery/routing proof was inspected.'],
                'checks': []}
    require(isinstance(observed, dict) and type(observed.get('schemaVersion')) is int and observed.get('schemaVersion') == 1, 'preflight: unsupported receipt')
    check('manifest identity', observed.get('configSha256') == plan['configSha256'])
    check('project/region', observed.get('project') == PROJECT and observed.get('region') == REGION)
    check('source revision', observed.get('sourceRevision') == plan['target']['sourceRevision'])
    check('evidence provenance', isinstance(observed.get('evidenceRef'), str) and bool(observed['evidenceRef']))
    try:
        age = (now - timestamp(observed.get('observedAt'), 'preflight.observedAt')).total_seconds()
        check('fresh target observations', 0 <= age <= 600)
    except SafetyError:
        check('fresh target observations', False)
    sql = observed.get('sql', {})
    if not isinstance(sql, dict):
        sql = {}
    expected = next(r['body']['settings'] for r in plan['resources'] if r['key'] == 'sql')
    expected_values = {
        'connectionName': plan['roleBudget']['instanceConnectionName'],
        'databaseVersion': 'POSTGRES_16', 'edition': 'ENTERPRISE',
        'tier': expected['tier'], 'availabilityType': 'ZONAL',
        'ipv4Enabled': False, 'dataApiAccess': 'DISALLOW_DATA_API',
        'connectorEnforcement': 'REQUIRED', 'sslMode': 'TRUSTED_CLIENT_CERTIFICATE_REQUIRED',
        'storageAutoResize': True, 'storageAutoResizeLimitGiB': 500,
        'backupEnabled': True, 'backupTier': 'STANDARD', 'pitrEnabled': True,
        'transactionLogRetentionDays': 7, 'deletionProtectionEnabled': True,
    }
    for key, value in expected_values.items():
        check('SQL ' + key, type(sql.get(key)) is type(value) and sql.get(key) == value)
    actual_maximum = sql.get('maxConnections')
    cap = sum(row['connectionLimit'] for row in plan['roleBudget']['roles']) + plan['roleBudget']['reservedConnections']
    check('SQL conservative connection minimum', type(actual_maximum) is int and actual_maximum >= plan['roleBudget']['maxConnections'])
    check('SQL aggregate connection reserve', type(actual_maximum) is int and cap * 10 <= actual_maximum * 7)
    check('SQL backup count protects seven-day logs', type(sql.get('retainedBackups')) is int and sql['retainedBackups'] >= 8)
    actual_disk, used = sql.get('diskGiB'), sql.get('usedGiB')
    check('SQL allocation inside configured guardrail', type(actual_disk) is int and int(expected['dataDiskSizeGb']) <= actual_disk <= 500)
    check('SQL actual free headroom', type(actual_disk) is int and type(used) in (int, float) and 0 <= used <= actual_disk * 0.70)
    check('SQL maintenance exception accepted', sql.get('maintenanceOverrideAcknowledged') is True)
    role_rows = observed.get('sqlRoles', [])
    roles = {}
    valid_roles = isinstance(role_rows, list)
    if valid_roles:
        for row in role_rows:
            if not isinstance(row, dict) or not isinstance(row.get('role'), str) or row['role'] in roles:
                valid_roles = False
                break
            roles[row.get('role')] = row
    check('SQL diagnostics remains NOLOGIN', sql.get('diagnosticsRoleLogin') is False)
    check('SQL complete unambiguous role evidence', valid_roles and set(roles) == set(ROLE_WORKLOADS))
    for row in plan['roleBudget']['roles']:
        actual = roles.get(row['role'], {})
        check('SQL role ' + row['role'], actual.get('login') is True and all(actual.get(flag) is False for flag in ('superuser', 'createDb', 'createRole', 'replication', 'bypassRls')) and type(actual.get('connectionLimit')) is int and actual['connectionLimit'] == row['connectionLimit'] and actual.get('membershipClosureComplete') is True and isinstance(actual.get('memberOf'), list) and not actual['memberOf'])
    services = observed.get('services', {})
    if not isinstance(services, dict):
        services = {}
    for key in ('api', 'console', 'worker'):
        desired = next(r['body'] for r in plan['resources'] if r['key'] == key)
        actual = services.get(key, {})
        if not isinstance(actual, dict):
            actual = {}
        check(key + ' immutable image', actual.get('image') == desired['template']['containers'][0]['image'])
        check(key + ' workload identity', actual.get('serviceAccount') == desired['template']['serviceAccount'])
        check(key + ' private egress', actual.get('egress') == 'PRIVATE_RANGES_ONLY' and actual.get('subnetwork') == desired['template']['vpcAccess']['networkInterfaces'][0]['subnetwork'])
        if key == 'worker':
            check('worker manual count', type(actual.get('manualInstanceCount')) is int and actual['manualInstanceCount'] in (1, 2))
            check('worker target shutdown proof', type(actual.get('shutdownBudgetSeconds')) is int and actual['shutdownBudgetSeconds'] == 7 and type(actual.get('cleanupBudgetSeconds')) is int and actual['cleanupBudgetSeconds'] == 1 and actual.get('forcedTerminationCheckpointProved') is True)
            check('worker pool regional capability', actual.get('regionalCapabilityVerified') is True)
        else:
            check(key + ' gateway ingress', actual.get('ingress') == 'INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER')
            check(key + ' min/max', type(actual.get('minInstances')) is int and type(actual.get('maxInstances')) is int and actual['minInstances'] == 0 and actual['maxInstances'] == desired['scaling']['maxInstanceCount'])
            check(key + ' concurrency', type(actual.get('concurrency')) is int and actual['concurrency'] == desired['template']['maxInstanceRequestConcurrency'])
        check(key + ' resource bounds', type(actual.get('cpu')) is int and actual['cpu'] == 1 and type(actual.get('memoryMiB')) is int and actual['memoryMiB'] == {'api': 512, 'console': 512, 'worker': 2048}[key])
    private = observed.get('privateAuthorizer', {})
    if not isinstance(private, dict):
        private = {}
    check('authorizer exact private DNS', private.get('uri') == plan['target']['authorizerUri'] and private.get('addresses') == VIP and private.get('privateGoogleAccess') is True)
    for key in ('publicValidTokenDenied', 'brokenPrivateRouteDenied', 'privateIdentityRequestPassed'):
        check('authorizer ' + key, private.get(key) is True)
    gateway = observed.get('gateway', {})
    if not isinstance(gateway, dict):
        gateway = {}
    check('gateway cache contract identity', gateway.get('cachePolicySha256') == plan['cachePolicySha256'])
    for key in ('gkeOwnershipSeparated', 'directOriginDenied', 'consoleWrongHostDenied', 'corsPassed', 'privateCacheBypassPassed', 'originKeyIsolationPassed'):
        check('gateway ' + key, gateway.get(key) is True)
    archive = observed.get('archive', {})
    if not isinstance(archive, dict):
        archive = {}
    for key in ('private', 'versioningEnabled', 'noAgeDeletion', 'generationBoundWrites', 'referencesRetained'):
        check('archive ' + key, archive.get(key) is True)
    recovery = observed.get('recovery', {})
    if not isinstance(recovery, dict):
        recovery = {}
    check('native restore demonstrated', recovery.get('nativeRestoreProved') is True)
    for key, minimum, maximum in (('recoverableSeconds', 604800, None), ('rpoSeconds', 0, 300), ('rtoSeconds', 0, 14400)):
        value = recovery.get(key)
        check('recovery ' + key, type(value) is int and value >= minimum and (maximum is None or value <= maximum))
    check('registry inventory and lock replacement', observed.get('registryReplacementQualified') is True)
    check('old source writer fenced', observed.get('oldWriterFenced') is True)
    gaps = [row['name'] for row in checks if not row['matches']]
    return {'status': 'blocked' if gaps else 'provided-receipts-match',
            'execution': 'not-authorized', 'controllerGrowthAllowed': False,
            'observedMaxConnections': actual_maximum if type(actual_maximum) is int else None, 'reviewedMinimumMaxConnections': plan['roleBudget']['maxConnections'],
            'checks': checks, 'gaps': gaps,
            'meaning': 'Offline consistency of supplied evidence only; no cloud verification or activation was performed.'}
