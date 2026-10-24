"""Pure API request plans. These objects are never automatically applied."""
from __future__ import annotations

from urllib.parse import urlsplit

from config import (PROJECT, PROJECT_NUMBER, REGION, PROFILES, ROLE_WORKLOADS,
                    canonical, connection_name, fingerprint, identity,
                    instance_name, service_name, validate, validate_cache_policy)

RUN = 'https://run.googleapis.com/v2'
COMPUTE = 'https://compute.googleapis.com/compute/v1'
SQL = 'https://sqladmin.googleapis.com/sql/v1beta4'
CERT = 'https://certificatemanager.googleapis.com/v1'
VIP = ['199.36.153.8', '199.36.153.9', '199.36.153.10', '199.36.153.11']


def request(key, kind, url, body, depends=(), method='POST'):
    return dict(key=key, kind=kind, method=method, url=url, body=body,
                dependsOn=list(depends), execution='not-authorized')


def run_name(c, workload):
    kind = 'workerPools' if workload == 'worker' else 'services'
    return f'projects/{PROJECT}/locations/{REGION}/{kind}/{service_name(c, workload)}'


def network_name(c):
    return f'projects/{PROJECT}/global/networks/{c["network"]["name"]}'


def subnet_name(c):
    return f'projects/{PROJECT}/regions/{REGION}/subnetworks/{c["network"]["subnet"]}'


def labels(c):
    return {'managed-by': 'aggro-cloudrun', 'source-revision': c['target']['sourceRevision']}


def env(c, workload):
    p = c['services'][workload]
    values = {
        'RUNTIME_PLATFORM': 'cloud-run', 'DATABASE_CONNECTION_MODE': 'cloud-sql-connector',
        'CLOUD_SQL_INSTANCE_CONNECTION_NAME': connection_name(c),
        'DATABASE_ROLE_BUDGET_JSON': canonical(c['sql']['roleBudget']),
        'DATABASE_MAX_CONNECTIONS': str(p['poolSize']),
        'NETWORK': 'mainnet', 'PROVIDER_PLAN': 'free',
        'KUPO_REQUESTS_PER_SECOND': '5', 'UTXORPC_REQUESTS_PER_SECOND': '5',
    }
    if workload == 'api':
        values.update(API_ORIGIN='https://' + c['target']['apiHost'], STOREFRONT_ORIGIN=c['target']['storefrontOrigin'])
    if workload == 'console':
        values.update(CONSOLE_ORIGIN='https://' + c['target']['consoleHost'],
                      CONSOLE_CLOUD_PROJECT=PROJECT, CONSOLE_CLOUD_REGION=REGION,
                      CONSOLE_CLOUD_RUN_SERVICES=','.join(service_name(c, w) for w in ('api', 'console')),
                      CONSOLE_CLOUD_RUN_WORKER_POOL=service_name(c, 'worker'))
    if workload == 'worker':
        values.update(WORKER_DATABASE_MAX_CONNECTIONS='4', HISTORY_SOURCE='ogmios',
                      ADDER_BRIDGE_PATH='/aggro-adder',
                      EVIDENCE_ARCHIVE_ENABLED='false', EVIDENCE_ARCHIVE_EVICTION_ENABLED='false',
                      EVIDENCE_ARCHIVE_BUCKET=c['archive']['bucket'], EVIDENCE_ARCHIVE_PREFIX=c['archive']['prefix'] + '/')
    if workload == 'controller':
        # No scheduler definition or resize IAM is installed by the default plan.
        values.update(CAPACITY_TARGET_JSON=canonical(c['controllerTarget']), CAPACITY_EXECUTION_ENABLED='false', CAPACITY_AUDIENCE=c['target']['controllerUri'],
                      CAPACITY_CALLER_SERVICE_ACCOUNT=identity(c, 'scheduler'),
                      CAPACITY_CONTROLLER_SERVICE_ACCOUNT=identity(c, 'controller'))
    if workload in ('api', 'authorizer'):
        # Platform TLS is explicit on both ends; signing/release remain gated.
        values.update(FEE_AUTHORIZER_TRANSPORT='cloud-run',
                      FEE_AUTHORIZER_URL=c['target']['authorizerUri'],
                      FEE_AUTHORIZER_AUDIENCE=c['target']['authorizerUri'],
                      FEE_AUTHORIZER_CALLER_EMAIL=identity(c, 'api'))
    if workload == 'authorizer':
        values['FEE_AUTHORIZER_LISTEN'] = ':8080'
    result = [dict(name=k, value=v) for k, v in sorted(values.items())]
    references = dict(c['secrets'][workload])
    if workload == 'worker':
        references.update(c['secrets']['collector'])
    result.extend(dict(name=name, valueSource={'secretKeyRef': reference}) for name, reference in sorted(references.items()))
    return result


def run_resource(c, workload):
    profile = c['services'][workload]
    command = {'api': 'api', 'console': 'admin', 'worker': 'worker',
               'authorizer': 'fee-authorizer', 'controller': 'capacity-controller'}[workload]
    image = c['images'][workload]['uri']
    container = dict(image=image, args=[command], env=env(c, workload),
                     resources={'limits': {'cpu': str(profile['cpu']), 'memory': str(profile['memoryMiB']) + 'Mi'}})
    if workload == 'controller':
        container.update(command=['/capacity-controller'], args=[])
    template = dict(serviceAccount=identity(c, workload), containers=[container],
                    vpcAccess={'egress': 'PRIVATE_RANGES_ONLY', 'networkInterfaces': [
                        {'network': network_name(c), 'subnetwork': subnet_name(c)}]})
    body = dict(labels=labels(c), template=template)
    if workload == 'worker':
        body['name'] = run_name(c, workload)
        body['scaling'] = {'manualInstanceCount': profile['instances']}
        kind, resource = 'CloudRunWorkerPool', 'workerPools'
    else:
        # Service creation takes its ID from serviceId; the native API rejects
        # even a matching resource name in CreateServiceRequest.service.name.
        container.update(ports=[{'containerPort': 8080}],
                         startupProbe={'httpGet': {'path': '/health/live', 'port': 8080},
                                       'periodSeconds': 5, 'failureThreshold': 40, 'timeoutSeconds': 2})
        container['resources']['cpuIdle'] = True
        container['resources']['startupCpuBoost'] = False
        if workload in {'controller', 'authorizer'}:
            # Native probes carry no API identity. TCP observes listener startup
            # without weakening authenticated Host/proxy checks on HTTP routes.
            container['startupProbe'] = {'tcpSocket': {'port': 8080}, 'periodSeconds': 5, 'failureThreshold': 40, 'timeoutSeconds': 2}
        template['maxInstanceRequestConcurrency'] = profile['concurrency']
        template['timeout'] = '60s'
        body['scaling'] = {'minInstanceCount': 0, 'maxInstanceCount': profile['maxInstances']}
        body['ingress'] = ('INGRESS_TRAFFIC_INTERNAL_LOAD_BALANCER' if workload in {'api', 'console'} else 'INGRESS_TRAFFIC_INTERNAL_ONLY')
        kind, resource = 'CloudRunService', 'services'
    return request(workload, kind,
                   f'{RUN}/projects/{PROJECT}/locations/{REGION}/{resource}?{ "workerPoolId" if workload == "worker" else "serviceId"}={service_name(c, workload)}',
                   body, ('sql', 'subnet', 'sql-role-provisioning', 'service-account-' + workload))


def sql_resource(c):
    s = c['sql']
    settings = dict(edition='ENTERPRISE', tier=s['tier'], availabilityType='ZONAL',
                    activationPolicy='ALWAYS', dataDiskType='PD_SSD', dataDiskSizeGb=str(s['diskGiB']),
                    storageAutoResize=True, storageAutoResizeLimit='500',
                    deletionProtectionEnabled=True, connectorEnforcement='REQUIRED',
                    dataApiAccess='DISALLOW_DATA_API',
                    ipConfiguration={'ipv4Enabled': False, 'privateNetwork': network_name(c),
                                     'allocatedIpRange': c['network']['psaRange'],
                                     'authorizedNetworks': [], 'sslMode': 'TRUSTED_CLIENT_CERTIFICATE_REQUIRED'},
                    backupConfiguration={'enabled': True, 'startTime': '03:00',
                                         'pointInTimeRecoveryEnabled': True, 'transactionLogRetentionDays': 7,
                                         'backupRetentionSettings': {'retentionUnit': 'COUNT', 'retainedBackups': 8}},
                    userLabels=labels(c))
    # backupTier is output-only. Require STANDARD in later target readback;
    # do not invent a writable selector or provision Backup and DR resources.
    return request('sql', 'CloudSQLInstance', f'{SQL}/projects/{PROJECT}/instances',
                   {'name': instance_name(c), 'region': REGION, 'databaseVersion': 'POSTGRES_16', 'settings': settings},
                   ('private-service-access',))


def subnet_resource(c):
    net = c['network']
    return request('subnet', 'ComputeSubnetwork', f'{COMPUTE}/projects/{PROJECT}/regions/{REGION}/subnetworks',
                   {'name': net['subnet'], 'network': network_name(c), 'region': REGION,
                    'ipCidrRange': net['subnetCidr'], 'privateIpGoogleAccess': True})


def dns_resource(c):
    host = urlsplit(c['target']['authorizerUri']).hostname + '.'
    zone = c['target']['resourcePrefix'] + '-authorizer'
    create = request('authorizer-dns-zone', 'CloudDNSPrivateZone', f'https://dns.googleapis.com/dns/v1/projects/{PROJECT}/managedZones',
                     {'name': zone, 'dnsName': host, 'description': 'Exact private authorizer origin; no wildcard run.app override',
                      'visibility': 'private', 'privateVisibilityConfig': {'networks': [{'networkUrl': network_name(c)}]}})
    record = request('authorizer-dns-record', 'CloudDNSChange', f'https://dns.googleapis.com/dns/v1/projects/{PROJECT}/managedZones/{zone}/changes',
                     {'additions': [{'name': host, 'type': 'A', 'ttl': 60, 'rrdatas': VIP}]}, ('authorizer-dns-zone',))
    return [create, record]


def iam_plan(c):
    """Additive fragments require later policy+etag readback; never replace a project policy."""
    bindings = []
    condition = {'title': 'exact-sql-instance', 'expression': f"resource.name == 'projects/{PROJECT}/instances/{instance_name(c)}' && resource.service == 'sqladmin.googleapis.com'"}
    for workload in ('api', 'console', 'worker'):
        bindings.append(dict(resource=f'projects/{PROJECT}', role='roles/cloudsql.client',
                             member='serviceAccount:' + identity(c, workload), condition=condition))
    for workload in ('api', 'console'):
        # Public browser frontend, bounded by LB-only external ingress; application
        # CORS/owner login/host checks remain mandatory.
        bindings.append(dict(resource=run_name(c, workload), role='roles/run.invoker', member='allUsers'))
    for workload in ('api', 'console', 'worker'):
        references = dict(c['secrets'][workload])
        if workload == 'worker':
            references.update(c['secrets']['collector'])
        for ref in references.values():
            bindings.append(dict(resource=f'projects/{PROJECT}/secrets/{ref["secret"]}', role='roles/secretmanager.secretAccessor', member='serviceAccount:' + identity(c, workload)))
    diag_id = c['target']['resourcePrefix'].replace('-', '_') + '_console_diagnostics'
    monitor_id = c['target']['resourcePrefix'].replace('-', '_') + '_console_metrics'
    custom_roles = [
        {'roleId': diag_id, 'includedPermissions': ['run.services.get', 'run.workerpools.get', 'cloudsql.instances.get', 'cloudsql.backupRuns.list']},
        {'roleId': monitor_id, 'includedPermissions': ['monitoring.timeSeries.list']} ]
    for workload in ('api', 'console', 'worker'):
        bindings.append(dict(resource=run_name(c, workload), role=f'projects/{PROJECT}/roles/{diag_id}', member='serviceAccount:' + identity(c, 'console')))
    bindings.append(dict(resource=f'projects/{PROJECT}', role=f'projects/{PROJECT}/roles/{diag_id}', member='serviceAccount:' + identity(c, 'console'), condition=condition))
    bindings.append(dict(resource=f'projects/{PROJECT}', role=f'projects/{PROJECT}/roles/{monitor_id}', member='serviceAccount:' + identity(c, 'console'), scope='project-read; time-series target filters are application-enforced'))
    return {'mode': 'additive-policy-fragments', 'policyVersion': 3, 'customRoleDefinitions': custom_roles,
            'requiresFreshPolicyEtag': True, 'bindings': bindings}


def gateway_resources(c):
    prefix = c['target']['resourcePrefix']
    global_url = f'{COMPUTE}/projects/{PROJECT}/global'
    regional_url = f'{COMPUTE}/projects/{PROJECT}/regions/{REGION}'
    out = []
    for workload in ('api', 'console'):
        name = service_name(c, workload)
        out.append(request(workload + '-neg', 'ServerlessNEG', regional_url + '/networkEndpointGroups',
                           {'name': name + '-neg', 'networkEndpointType': 'SERVERLESS', 'cloudRun': {'service': name}}, (workload,)))
        backend = {'name': name + '-backend', 'loadBalancingScheme': 'EXTERNAL_MANAGED',
                   'backends': [{'group': regional_url + '/networkEndpointGroups/' + name + '-neg'}],
                   'enableCDN': workload == 'api'}
        if workload == 'api':
            backend['cdnPolicy'] = {
                'cacheMode': 'USE_ORIGIN_HEADERS',
                'negativeCaching': False, 'serveWhileStale': 0, 'requestCoalescing': True,
                'cacheKeyPolicy': {'includeHost': True, 'includeProtocol': True,
                                   'includeQueryString': True, 'includeHttpHeaders': ['Origin']},
                'bypassCacheOnRequestHeaders': [{'headerName': 'Authorization'}, {'headerName': 'Cookie'}]}
        out.append(request(workload + '-backend', 'ComputeBackendService', global_url + '/backendServices', backend, (workload + '-neg',)))
    # New proposed frontend; no import/adoption or mutation of the GKE-owned gateway.
    address = prefix + '-https'
    out.append(request('gateway-address', 'ComputeGlobalAddress', global_url + '/addresses',
                       {'name': address, 'addressType': 'EXTERNAL', 'ipVersion': 'IPV4', 'networkTier': 'PREMIUM'}))
    url_map = {'name': prefix + '-https',
               'defaultUrlRedirect': {'hostRedirect': c['target']['apiHost'], 'stripQuery': True, 'redirectResponseCode': 'PERMANENT_REDIRECT'},
               'hostRules': [], 'pathMatchers': []}
    for workload in ('api', 'console'):
        url_map['hostRules'].append({'hosts': [c['target'][workload + 'Host']], 'pathMatcher': workload})
        url_map['pathMatchers'].append({'name': workload, 'defaultService': global_url + '/backendServices/' + service_name(c, workload) + '-backend'})
    out.append(request('gateway-url-map', 'ComputeURLMap', global_url + '/urlMaps', url_map, ('api-backend', 'console-backend')))
    cert_map = f'projects/{PROJECT}/locations/global/certificateMaps/{prefix}-https'
    out.append(request('certificate-map', 'CertificateMap', f'{CERT}/projects/{PROJECT}/locations/global/certificateMaps?certificateMapId={prefix}-https', {}))
    for workload in ('api', 'console'):
        auth_id, certificate = prefix + '-' + workload, prefix + '-' + workload
        auth_name = f'projects/{PROJECT}/locations/global/dnsAuthorizations/{auth_id}'
        cert_name = f'projects/{PROJECT}/locations/global/certificates/{certificate}'
        out.append(request(workload + '-dns-authorization', 'CertificateDNSAuthorization', f'{CERT}/projects/{PROJECT}/locations/global/dnsAuthorizations?dnsAuthorizationId={auth_id}', {'domain': c['target'][workload + 'Host']}))
        out.append(request(workload + '-certificate', 'ManagedCertificate', f'{CERT}/projects/{PROJECT}/locations/global/certificates?certificateId={certificate}',
                           {'managed': {'domains': [c['target'][workload + 'Host']], 'dnsAuthorizations': [auth_name]}}, (workload + '-dns-authorization',)))
        out.append(request(workload + '-certificate-entry', 'CertificateMapEntry', f'{CERT}/{cert_map}/certificateMapEntries?certificateMapEntryId={workload}',
                           {'hostname': c['target'][workload + 'Host'], 'certificates': [cert_name]}, ('certificate-map', workload + '-certificate')))
    out.append(request('gateway-proxy', 'ComputeTargetHTTPSProxy', global_url + '/targetHttpsProxies',
                       {'name': prefix + '-https', 'urlMap': global_url + '/urlMaps/' + prefix + '-https',
                        'certificateMap': '//certificatemanager.googleapis.com/' + cert_map},
                       ('gateway-url-map', 'certificate-map', 'api-certificate-entry', 'console-certificate-entry')))
    out.append(request('gateway-forwarding-rule', 'ComputeGlobalForwardingRule', global_url + '/forwardingRules',
                       {'name': prefix + '-https', 'loadBalancingScheme': 'EXTERNAL_MANAGED', 'IPProtocol': 'TCP',
                        'portRange': '443', 'networkTier': 'PREMIUM', 'IPAddress': global_url + '/addresses/' + address,
                        'target': global_url + '/targetHttpsProxies/' + prefix + '-https'}, ('gateway-address', 'gateway-proxy')))
    return out


def render(c, cache_policy, now=None, cache_policy_sha256=None, *, recovery=False):
    c = validate(c, now, recovery=recovery)
    validate_cache_policy(cache_policy)
    from config import require
    import re
    require(isinstance(cache_policy_sha256, str) and re.fullmatch(r'[a-f0-9]{64}', cache_policy_sha256) is not None, 'cachePolicy: exact raw-file SHA256 required')
    net, prefix = c['network'], c['target']['resourcePrefix']
    resources = [subnet_resource(c),
                 request('private-sql-range', 'ComputePeeringRange', f'{COMPUTE}/projects/{PROJECT}/global/addresses',
                         {'name': net['psaRange'], 'purpose': 'VPC_PEERING', 'addressType': 'INTERNAL',
                          'address': net['psaCidr'].split('/')[0], 'prefixLength': int(net['psaCidr'].split('/')[1]), 'network': network_name(c)}),
                 request('private-service-access', 'PrivateServiceAccessConnection', 'https://servicenetworking.googleapis.com/v1/services/servicenetworking.googleapis.com/connections',
                         {'network': f'projects/{PROJECT_NUMBER}/global/networks/{net["name"]}', 'reservedPeeringRanges': [net['psaRange']]}, ('private-sql-range',)),
                 sql_resource(c),
                 request('archive', 'StorageBucket', f'https://storage.googleapis.com/storage/v1/b?project={PROJECT}',
                         {'name': c['archive']['bucket'], 'location': REGION.upper(), 'storageClass': 'STANDARD',
                          'versioning': {'enabled': True}, 'iamConfiguration': {'uniformBucketLevelAccess': {'enabled': True}, 'publicAccessPrevention': 'enforced'},
                          'lifecycle': {'rule': []}})]
    for workload in ('api', 'console', 'worker'):
        resources.append(request('service-account-' + workload, 'ServiceAccount', f'https://iam.googleapis.com/v1/projects/{PROJECT}/serviceAccounts',
                                 {'accountId': service_name(c, workload), 'serviceAccount': {'displayName': 'Aggro ' + workload + ' target identity'}}))
        resources.append(run_resource(c, workload))
    resources.extend(dns_resource(c))
    resources.extend(gateway_resources(c))
    sql_roles = [{'role': role, 'login': True, 'superuser': False, 'createDb': False, 'createRole': False,
                  'replication': False, 'bypassRls': False, 'memberOf': [], 'connectionLimit': entry['connectionLimit']}
                 for role in ROLE_WORKLOADS for entry in c['sql']['roleBudget']['roles'] if entry['role'] == role]
    statements = ['BEGIN;', 'SET LOCAL search_path = pg_catalog;']
    for row in sql_roles:
        role = row['role']  # Fixed identifiers only; no caller-supplied SQL identifier.
        statements.append("DO $role$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='" + role + "') THEN CREATE ROLE " + role + " LOGIN; END IF; END $role$;")
        # PG16 protects even the negative SUPERUSER/REPLICATION/BYPASSRLS
        # options. Refuse elevated existing roles instead of silently downgrading.
        statements.append("DO $role$ BEGIN IF EXISTS (SELECT FROM pg_roles WHERE rolname='" + role + "' AND (rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)) THEN RAISE EXCEPTION 'Elevated workload role attributes; reconcile before provisioning'; END IF; END $role$;")
        statements.append('ALTER ROLE ' + role + ' LOGIN NOCREATEDB NOCREATEROLE NOINHERIT CONNECTION LIMIT ' + str(row['connectionLimit']) + ';')
        # A nonmember REVOKE still requires ADMIN authority on PG16. Never add it.
        statements.append("DO $role$ BEGIN IF EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles parent ON parent.oid=m.roleid JOIN pg_roles child ON child.oid=m.member WHERE parent.rolname='cloudsqlsuperuser' AND child.rolname='" + role + "') THEN IF NOT pg_has_role(current_user, 'cloudsqlsuperuser', 'MEMBER WITH ADMIN OPTION') THEN RAISE EXCEPTION 'cloudsqlsuperuser removal requires existing ADMIN authority'; END IF; REVOKE cloudsqlsuperuser FROM " + role + "; END IF; END $role$;")
        statements.append("DO $role$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='" + role + "' AND rolcanlogin AND NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole AND NOT rolreplication AND NOT rolbypassrls AND NOT rolinherit AND rolconnlimit=" + str(row['connectionLimit']) + ") THEN RAISE EXCEPTION 'Workload role attribute readback mismatch; reconcile before startup'; END IF; END $role$;")
        # Do not silently remove any other pre-existing group/object grant.
        statements.append("DO $role$ BEGIN IF EXISTS (SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid=m.member WHERE r.rolname='" + role + "') THEN RAISE EXCEPTION 'Unreviewed workload role membership; reconcile before startup'; END IF; END $role$;")
    statements.append('COMMIT;')
    ddl = '\n'.join(statements)
    gated = {
        'authorizer': {'installed': False, 'requires': ['NFT-193 transport proof', 'NFT-109 approved identity/key/release'], 'definition': run_resource(c, 'authorizer'),
                       'invoker': {'resource': run_name(c, 'authorizer'), 'role': 'roles/run.invoker', 'member': 'serviceAccount:' + identity(c, 'api')},
                       'signing': {'key': None, 'member': 'serviceAccount:' + identity(c, 'authorizer'), 'permission': 'cloudkms.cryptoKeyVersions.useToSign', 'installed': False}},
        'controller': {'requires': ['qualified profiles', 'NFT-195 dry-run/reconciliation acceptance', 'explicit operator activation'],
                       'definition': run_resource(c, 'controller') if c['controllerTarget'] is not None else None, 'installed': False,
                       'targetBindingReceiptSha256': c['controllerTargetReceiptSha256'],
                       'requiresObservedTargetBinding': ['workerUid', 'workerRevision', 'sqlCreateTime'] if c['controllerTarget'] is None else [],
                       'permissionPlans': [
                           {'resource': f'projects/{PROJECT}/instances/{instance_name(c)}', 'permissions': ['cloudsql.instances.get', 'cloudsql.instances.update'], 'condition': iam_plan(c)['bindings'][0]['condition']},
                           {'resource': run_name(c, 'worker'), 'permissions': ['run.workerpools.get', 'run.workerpools.update']},
                           {'resource': identity(c, 'worker'), 'permissions': ['iam.serviceAccounts.actAs']},
                           {'resource': f'projects/{PROJECT}/locations/{REGION}/repositories/nft-market', 'role': 'roles/artifactregistry.reader'}],
                       'fieldRestrictionsEnforcedByIAM': False},
        'archive': {'installed': False, 'resource': 'projects/_/buckets/' + c['archive']['bucket'],
                    'prefix': c['archive']['prefix'] + '/', 'writer': identity(c, 'worker'),
                    'writerPermissions': ['storage.objects.create', 'storage.objects.get'],
                    'readerPermissions': ['storage.objects.get'], 'deletionPermissions': []},
        'scheduler': {'installed': False, 'apiEnablementAuthorized': False, 'definitions': []},
    }
    return {'schemaVersion': 1, 'kind': 'AggroOfflineCloudRunPlan', 'execution': 'not-authorized',
            'target': c['target'], 'configSha256': fingerprint(c), 'cachePolicySha256': cache_policy_sha256, 'cachePolicySemanticSha256': fingerprint(cache_policy),
            'cachePolicy': cache_policy, 'roleBudget': c['sql']['roleBudget'], 'sqlRoles': sql_roles, 'sqlRoleProvisioning': {'key': 'sql-role-provisioning', 'requires': ['named-target approval', 'scoped credential provisioning before migrations', 'privileged operator only; never run this as a service identity', 'complete recursive role-membership readback after provisioning'], 'membershipPolicy': 'no workload role memberships', 'sql': ddl},
            'resources': resources, 'iam': iam_plan(c), 'gated': gated, 'budget': c['budget'],
            'dependencies': ['Existing VPC ownership/CIDR inventory', 'Secret Manager numeric versions and per-role credentials',
                             'Public DNS authorization records returned by Certificate Manager',
                             'Native STANDARD backup readback and seven-day restore proof',
                             'Registry cleaner inventory/shared-lock replacement before target image pruning',
                             'Exact target/TTL/overlap budget/cleanup approval'],
            'providerPolicy': {'plan': 'free', 'ogmiosConcurrentConnections': 1, 'kupoRequestsPerSecond': 5, 'utxorpcRequestsPerSecond': 5, 'automaticPaidTransition': False},
            'storageGuardrail': {'configuredAutoIncreaseLimitGiB': 500, 'maintenanceOverridePossible': True, 'hardBillingCeiling': False,
                                 'onDriftOrOverrun': 'preserve data/capacity, refuse controller growth, require operator reconciliation'},
            'retirement': {'existingGatewayOwnedByGKE': True, 'mode': 'proposed-parallel-frontend', 'automaticDeletion': False,
                           'minimumStableRollbackHours': 168, 'oldWriterMustBeFenced': True,
                           'sourceResourcesExcludedFromCleanup': ['GKE aggro', 'aggro-api static address', 'source SQL/PVC/PD', 'shared registry', 'source backup/media/build buckets']}}
