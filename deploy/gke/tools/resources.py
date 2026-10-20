"""Secret-free Kubernetes objects. Rendered JSON is valid Kubernetes manifest syntax."""
import copy
import hashlib
import ipaddress
import json


def obj(kind, name, namespace=None, spec=None, api='v1', **extra):
    value={'apiVersion':api,'kind':kind,'metadata':{'name':name},**extra}
    if namespace: value['metadata']['namespace']=namespace
    if spec is not None: value['spec']=spec
    return value


def namespaces():
    return [obj('Namespace', n, metadata={'name':n,'labels':{'pod-security.kubernetes.io/enforce':'restricted'}}) for n in ['public','cardano','postgres']]


def backend_configuration(a, namespace, authorizer=False):
    config={'GOOGLE_CLOUD_PROJECT':a.project,'NETWORK':'mainnet','HISTORY_SOURCE':'ogmios','STOREFRONT_ORIGIN':f'https://{a.storefront_host}','API_ORIGIN':f'https://{a.api_host}','MEDIA_BUCKET':a.media_bucket,'DATABASE_SSL_CA_FILE':'/db-ca/ca.crt','DATABASE_SSL_SERVERNAME':'aggro-pg-rw.postgres.svc'}
    if getattr(a,'gateway_ip',''):
        config.update(TRUSTED_PROXY_CIDRS='35.191.0.0/16,130.211.0.0/22',TRUSTED_FRONTEND_IP=a.gateway_ip)
    data={k:v for k,v in config.items() if namespace=='public' or k not in ['MEDIA_BUCKET','TRUSTED_PROXY_CIDRS']}
    if a.contract_release: data['CONTRACT_RELEASE_FILE']='/contract-release/release.json'
    name='fee-authorizer-config' if authorizer else 'backend-config'
    release_name='fee-authorizer-release' if authorizer else 'contract-release'
    objects=[obj('ConfigMap',name,namespace,data=data)]
    if a.contract_release: objects.append(obj('ConfigMap',release_name,namespace,data={'release.json':a.contract_release}))
    return objects


def authorizer_configuration(a):
    # A scoped API release must not change the ConfigMaps read by indexers.
    return backend_configuration(a,'cardano',authorizer=True) if holder_release(a) else []


def authorizer_infrastructure(a):
    # Only these three secret-free objects belong to the authorizer bring-up.
    return [obj('ServiceAccount','fee-authorizer','cardano',metadata={'name':'fee-authorizer','annotations':{'iam.gke.io/gcp-service-account':f'aggro-fee-authorizer@{a.project}.iam.gserviceaccount.com'}}),
        obj('NetworkPolicy','fee-authorizer-ingress','cardano',api='networking.k8s.io/v1',spec={'podSelector':{'matchLabels':{'app':'fee-authorizer'}},'policyTypes':['Ingress'],'ingress':[{'from':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'public'}},'podSelector':{'matchLabels':{'app':'api'}}}],'ports':[{'protocol':'TCP','port':8443}]}]}),
        obj('NetworkPolicy','api-to-fee-authorizer','public',api='networking.k8s.io/v1',spec={'podSelector':{'matchLabels':{'app':'api'}},'policyTypes':['Egress'],'egress':[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'cardano'}},'podSelector':{'matchLabels':{'app':'fee-authorizer'}}}],'ports':[{'protocol':'TCP','port':8443}]}]})]


def infrastructure(a):
    project=a.project
    resources=namespaces()
    resources += [obj('ServiceAccount','api','public',annotations={'iam.gke.io/gcp-service-account':f'aggro-media@{project}.iam.gserviceaccount.com'})]
    resources[-1]['metadata']['annotations']=resources[-1].pop('annotations')
    resources += [obj('ServiceAccount',n,'cardano') for n in ['chain-indexer','market-indexer']]
    resources += authorizer_infrastructure(a)
    resources += [obj('ServiceAccount','migrator','postgres')]
    resources += [obj('ObjectStore','aggro-backups','postgres',api='barmancloud.cnpg.io/v1',spec={
        'configuration':{'destinationPath':f'gs://{a.backup_bucket}/postgres','googleCredentials':{'gkeEnvironment':True},'wal':{'compression':'gzip'},'data':{'compression':'lz4'}},
        'retentionPolicy':'7d','instanceSidecarConfiguration':{'env':[{'name':'GOOGLE_CLOUD_PROJECT','value':project}],'resources':{'requests':{'cpu':'250m','memory':'512Mi'},'limits':{'cpu':'250m','memory':'512Mi'}}}})]
    resources += [obj('Cluster','aggro-pg','postgres',api='postgresql.cnpg.io/v1',spec={
        'instances':1,'imageName':'ghcr.io/cloudnative-pg/postgresql:16.13','enableSuperuserAccess':False,
        'storage':{'size':a.db_size,'storageClass':'premium-rwo'},
        'resources':{'requests':{'cpu':'2','memory':'8Gi'},'limits':{'cpu':'2','memory':'8Gi'}},
        'bootstrap':{'initdb':{'database':'aggro','owner':'aggro_migrator','secret':{'name':'aggro-db-migrator'}}},
        'postgresql':{'parameters':{'max_connections':'200','archive_timeout':'5min'},'pg_hba':['hostnossl all all 0.0.0.0/0 reject','hostnossl all all ::/0 reject']},
        'certificates':{'serverAltDNSNames':['aggro-pooler.postgres.svc','aggro-pooler.postgres.svc.cluster.local']},
        'managed':{'roles':[{'name':f'aggro_{role}','ensure':'present','login':True,'superuser':False,'createdb':False,'createrole':False,'passwordSecret':{'name':f'aggro-db-{role}'}} for role in ['api','indexer','authorizer']]},
        'serviceAccountTemplate':{'metadata':{'annotations':{'iam.gke.io/gcp-service-account':f'aggro-pg-backup@{project}.iam.gserviceaccount.com'}}},
        'plugins':[{'name':'barman-cloud.cloudnative-pg.io','isWALArchiver':True,'parameters':{'barmanObjectName':'aggro-backups'}}]})]
    resources += [obj('Pooler','aggro-pooler','postgres',api='postgresql.cnpg.io/v1',spec={
        'cluster':{'name':'aggro-pg'},'instances':2,'type':'rw',
        'pgbouncer':{'poolMode':'transaction','parameters':{'max_client_conn':'300','default_pool_size':'20','max_prepared_statements':'200','server_reset_query':'SET statement_timeout TO 20000','server_reset_query_always':'1'}},
        'template':{'spec':{'containers':[{'name':'pgbouncer','resources':{'requests':{'cpu':'250m','memory':'512Mi'},'limits':{'cpu':'250m','memory':'512Mi'}}}]}},
        'serviceTemplate':{'spec':{'type':'ClusterIP'}}})]
    resources += [obj('ScheduledBackup','aggro-daily','postgres',api='postgresql.cnpg.io/v1',spec={
        'schedule':'0 0 3 * * *','immediate':True,'backupOwnerReference':'self','cluster':{'name':'aggro-pg'},'method':'plugin','pluginConfiguration':{'name':'barman-cloud.cloudnative-pg.io'}})]
    # Default deny, with explicit DNS, metadata identity, providers and database paths.
    for ns in ['public','cardano','postgres']:
        resources.append(obj('NetworkPolicy','default-deny',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Ingress','Egress']}))
        resources.append(obj('NetworkPolicy','dns',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'kube-system'}}},{'ipBlock':{'cidr':'169.254.20.10/32'}},{'ipBlock':{'cidr':'169.254.169.254/32'}}],'ports':[{'protocol':'UDP','port':53},{'protocol':'TCP','port':53}]}]}))
        resources.append(obj('NetworkPolicy','https-and-identity',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[
            {'to':[{'ipBlock':{'cidr':'0.0.0.0/0','except':['10.0.0.0/8','172.16.0.0/12','192.168.0.0/16','169.254.0.0/16']}}],'ports':[{'protocol':'TCP','port':443}]},
            {'to':[{'ipBlock':{'cidr':'169.254.169.254/32'}}],'ports':[{'protocol':'TCP','port':80},{'protocol':'TCP','port':8080}]},
        ]}))
    resources.append(obj('NetworkPolicy','database-ingress','postgres',api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Ingress'],'ingress':[
        {'from':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':n}}} for n in ['public','cardano','postgres']],'ports':[{'protocol':'TCP','port':5432}]},
        {'from':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'cnpg-system'}}}],'ports':[{'protocol':'TCP','port':8000}]}
    ]}))
    resources.append(obj('NetworkPolicy','database-and-operator','postgres',api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[
        {'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'postgres'}}}],'ports':[{'protocol':'TCP','port':5432}]},
        {'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'cnpg-system'}}}],'ports':[{'protocol':'TCP','port':9090}]},
        {'to':[{'ipBlock':{'cidr':a.control_plane_cidr}}],'ports':[{'protocol':'TCP','port':443}]}
    ]}))
    for ns in ['public','cardano']:
        resources.append(obj('NetworkPolicy','database-egress',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'postgres'}}}],'ports':[{'protocol':'TCP','port':5432}]}]}))
    resources.append(obj('NetworkPolicy','gateway-ingress','public',api='networking.k8s.io/v1',spec={'podSelector':{'matchLabels':{'app':'api'}},'policyTypes':['Ingress'],'ingress':[{'from':[{'ipBlock':{'cidr':cidr}} for cidr in ['35.191.0.0/16','130.211.0.0/22']],'ports':[{'protocol':'TCP','port':8080}]}]}))
    for ns in ['public','cardano','postgres']:
        resources += backend_configuration(a,ns)
    resources += authorizer_configuration(a)
    # No public route targets the authorizer. Network policy allows only the
    # public API workload to reach its private TLS port; OIDC authenticates it.
    resources.append(obj('Gateway','api','public',api='gateway.networking.k8s.io/v1',spec={
        'gatewayClassName':'gke-l7-global-external-managed','addresses':[{'type':'NamedAddress','value':'aggro-api'}],
        'listeners':[{'name':'https','protocol':'HTTPS','port':443,'hostname':a.api_host,'allowedRoutes':{'namespaces':{'from':'Same'}}}]}))
    resources[-1]['metadata']['annotations']={'networking.gke.io/certmap':'aggro-api'}
    resources.append(obj('HTTPRoute','api','public',api='gateway.networking.k8s.io/v1',spec={'parentRefs':[{'name':'api','sectionName':'https'}],'hostnames':[a.api_host],'rules':[{'backendRefs':[{'name':'api','port':8080}]}]}))
    return resources


def pod(a, command, namespace):
    resources={'requests':{'cpu':'500m','memory':'1Gi'},'limits':{'cpu':'500m','memory':'1Gi'}}
    service={'api':'public-api','chain-indexer':'cardano-chain-indexer','market-indexer':'cardano-market-indexer','migrate':'public-api','fee-authorizer':'public-api'}[command]
    image=getattr(a,'images',{}).get(service,a.image)
    container={'name':'backend','image':image,'args':[command], 'resources':resources,
        'securityContext':{'allowPrivilegeEscalation':False,'readOnlyRootFilesystem':True,'runAsNonRoot':True,'runAsUser':65532,'capabilities':{'drop':['ALL']},'seccompProfile':{'type':'RuntimeDefault'}},
        'envFrom':[{'configMapRef':{'name':'fee-authorizer-config' if command=='fee-authorizer' else 'backend-config'}},{'secretRef':{'name':f'backend-{command if command!="migrate" else "migrator"}'}}],
        'volumeMounts':[{'name':'db-ca','mountPath':'/db-ca','readOnly':True}]}
    volumes=[{'name':'db-ca','configMap':{'name':'database-ca'}}]
    if a.contract_release:
        volumes.append({'name':'contract-release','configMap':{'name':'fee-authorizer-release' if command=='fee-authorizer' else 'contract-release'}})
        container['volumeMounts'].append({'name':'contract-release','mountPath':'/contract-release','readOnly':True})
    if command in ['api','fee-authorizer'] and holder_release(a):
        container.setdefault('env',[]).extend([{'name':'FEE_AUTHORIZER_URL','value':'https://fee-authorizer.cardano.svc:8443'},{'name':'FEE_AUTHORIZER_AUDIENCE','value':'https://fee-authorizer.cardano.svc:8443'}])
        if command=='api':
            container['env'].append({'name':'FEE_AUTHORIZER_CA_FILE','value':'/fee-authorizer-ca/ca.crt'})
            volumes.append({'name':'fee-authorizer-ca','configMap':{'name':'fee-authorizer-ca'}})
            container['volumeMounts'].append({'name':'fee-authorizer-ca','mountPath':'/fee-authorizer-ca','readOnly':True})
        else:
            container['env'].extend([{'name':'FEE_AUTHORIZER_CALLER_EMAIL','value':f'aggro-media@{a.project}.iam.gserviceaccount.com'},{'name':'FEE_AUTHORIZER_TLS_CERT','value':'/fee-authorizer-tls/tls.crt'},{'name':'FEE_AUTHORIZER_TLS_KEY','value':'/fee-authorizer-tls/tls.key'}])
            volumes.append({'name':'fee-authorizer-tls','secret':{'secretName':'fee-authorizer-tls','defaultMode':292}})
            container['volumeMounts'].append({'name':'fee-authorizer-tls','mountPath':'/fee-authorizer-tls','readOnly':True})
            container.update(ports=[{'containerPort':8443}],readinessProbe={'tcpSocket':{'port':8443},'periodSeconds':10},livenessProbe={'tcpSocket':{'port':8443},'periodSeconds':20})
    if command=='api':
        container.update(ports=[{'containerPort':8080}],readinessProbe={'httpGet':{'path':'/health/ready','port':8080},'periodSeconds':10},livenessProbe={'httpGet':{'path':'/health/live','port':8080},'periodSeconds':20},startupProbe={'httpGet':{'path':'/health/live','port':8080},'failureThreshold':30,'periodSeconds':5})
        # Native sleep lifecycle action works with the distroless image. Allow
        # 30s drain plus endpoint-removal latency before Go receives SIGTERM.
        container['lifecycle']={'preStop':{'sleep':{'seconds':60}}}
    return {'serviceAccountName':command if command!='migrate' else 'migrator','automountServiceAccountToken':False,'terminationGracePeriodSeconds':100 if command=='api' else 40,'securityContext':{'runAsNonRoot':True,'seccompProfile':{'type':'RuntimeDefault'}},'containers':[container],'volumes':volumes}


def holder_release(a):
    raw=getattr(a,'contract_release',None)
    if not raw: return False
    release=json.loads(raw) if isinstance(raw,str) else raw
    return release.get('serviceFeeVersion')=='holder-v1'


def applications(a, scope='all'):
    out=[]
    for command,ns in ([('api','public'),('chain-indexer','cardano'),('market-indexer','cardano')]+([('fee-authorizer','cardano')] if holder_release(a) else [])):
        if scope=='api' and command not in ['api','fee-authorizer'] or scope=='indexers' and command in ['api','fee-authorizer']: continue
        out.append(obj('Deployment',command,ns,api='apps/v1',spec={'replicas':2 if command=='api' else 1,'selector':{'matchLabels':{'app':command}},'strategy':{'type':'RollingUpdate','rollingUpdate':{'maxUnavailable':0,'maxSurge':1}},'template':{'metadata':{'labels':{'app':command},'annotations':{'aggro.pro/config-revision':hashlib.sha256(json.dumps({k:getattr(a,k) for k in ['api_host','storefront_host','media_bucket','contract_release']},sort_keys=True).encode()).hexdigest()}},'spec':pod(a,command,ns)}}))
    if scope!='indexers' and holder_release(a):
        out.append(obj('Service','fee-authorizer','cardano',spec={'type':'ClusterIP','selector':{'app':'fee-authorizer'},'ports':[{'port':8443,'targetPort':8443}]}))
    if scope!='indexers':
        out.append(obj('GCPBackendPolicy','api','public',api='networking.gke.io/v1',spec={'default':{'timeoutSec':30,'connectionDraining':{'drainingTimeoutSec':30}},'targetRef':{'group':'','kind':'Service','name':'api'}}))
        out += [obj('Service','api','public',spec={'type':'ClusterIP','selector':{'app':'api'},'ports':[{'port':8080,'targetPort':8080}]}),obj('HealthCheckPolicy','api','public',api='networking.gke.io/v1',spec={'default':{'config':{'type':'HTTP','httpHealthCheck':{'port':8080,'requestPath':'/health/ready'}}},'targetRef':{'group':'','kind':'Service','name':'api'}}),obj('PodDisruptionBudget','api','public',api='policy/v1',spec={'minAvailable':1,'selector':{'matchLabels':{'app':'api'}}})]
    return out


def migration(a, name):
    spec=pod(a,'migrate','postgres');spec['restartPolicy']='Never'
    if getattr(a,'console_migration',False):
        container=spec['containers'][0]
        container['envFrom']=[{'secretRef':{'name':'backend-migrator'}}]
        container['env']=[{'name':'NETWORK','value':'mainnet'},{'name':'DATABASE_SSL_CA_FILE','value':'/db-ca/ca.crt'},{'name':'DATABASE_SSL_SERVERNAME','value':'aggro-pg-rw.postgres.svc'}]
        container['volumeMounts']=[v for v in container['volumeMounts'] if v['name']=='db-ca']
        spec['volumes']=[v for v in spec['volumes'] if v['name']=='db-ca']
    return obj('Job',name,'postgres',api='batch/v1',spec={'backoffLimit':0,'activeDeadlineSeconds':600,'ttlSecondsAfterFinished':86400,'template':{'metadata':{'labels':{'app':'migrator'}},'spec':spec}})


def restore(a, name):
    source=next(v for v in infrastructure(a) if v['kind']=='Cluster')
    spec=copy.deepcopy(source['spec'])
    spec.pop('plugins');spec.pop('managed');spec['enableSuperuserAccess']=False
    spec['storage']['size']=a.db_size
    spec['serviceAccountTemplate']['metadata']['annotations']['iam.gke.io/gcp-service-account']=f'aggro-pg-restore@{a.project}.iam.gserviceaccount.com'
    spec['bootstrap']={'recovery':{'source':'primary-backup'}}
    spec['externalClusters']=[{'name':'primary-backup','plugin':{'name':'barman-cloud.cloudnative-pg.io','parameters':{'barmanObjectName':'aggro-backups','serverName':'aggro-pg'}}}]
    return obj('Cluster',name,'postgres',api='postgresql.cnpg.io/v1',spec=spec)


CONSOLE_DEFAULT_NAMESPACES = 'public,cardano,postgres,cnpg-system,cert-manager'
# Console providers must use public unicast destinations. Test overlap rather
# than only network endpoints: is_global can accept a supernet containing
# private space (or multicast), and its classifications vary by Python version.
# Special-use ranges: https://www.iana.org/assignments/iana-ipv4-special-registry/
CONSOLE_OGMIOS_EXCLUDED_NETWORKS = tuple(ipaddress.ip_network(cidr) for cidr in [
    '0.0.0.0/8', '10.0.0.0/8', '100.64.0.0/10', '127.0.0.0/8',
    '169.254.0.0/16', '172.16.0.0/12', '192.0.0.0/24', '192.0.2.0/24',
    '192.88.99.0/24', '192.168.0.0/16', '198.18.0.0/15',
    '198.51.100.0/24', '203.0.113.0/24', '224.0.0.0/4', '240.0.0.0/4',
])


def console_namespaces(a):
    import re
    names = getattr(a, 'console_namespaces', CONSOLE_DEFAULT_NAMESPACES).split(',')
    if not names or len(names)>8 or len(names) != len(set(names)) or any(not re.fullmatch(r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?', n) for n in names):
        raise ValueError('CONSOLE_NAMESPACES must contain distinct namespace names')
    return names


def console_infrastructure(a):
    # Deliberately separate from infrastructure(): ordinary API/indexer operations
    # neither provision console identities nor add a listener to the shared Gateway.
    ns = 'console'
    names = console_namespaces(a)
    objects = [obj('Namespace', ns, metadata={'name':ns, 'labels':{'pod-security.kubernetes.io/enforce':'restricted'}})]
    objects += [obj('ServiceAccount', command, ns, automountServiceAccountToken=False) for command in ['admin','admin-collector']]
    objects.append(obj('ConfigMap','console-config',ns,data={
        'CONSOLE_ORIGIN':'https://'+getattr(a,'console_host','console.aggro.pro'),
        'CONSOLE_ASSET_DIR':'/app/console','CONSOLE_DEV_LOOPBACK':'false',
        'CONSOLE_NAMESPACES':','.join(names),'NETWORK':'mainnet',
        'DATABASE_SSL_CA_FILE':'/db-ca/ca.crt','DATABASE_SSL_SERVERNAME':'aggro-pg-rw.postgres.svc'}))
    if getattr(a,'gateway_ip',''):
        objects[-1]['data'].update(TRUSTED_PROXY_CIDRS='35.191.0.0/16,130.211.0.0/22',TRUSTED_FRONTEND_IP=a.gateway_ip)
    objects.append(obj('NetworkPolicy','default-deny',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Ingress','Egress']}))
    def policy(name, selector, direction, rules, namespace=ns):
        return obj('NetworkPolicy',name,namespace,api='networking.k8s.io/v1',spec={'podSelector':selector,'policyTypes':[direction],direction.lower():rules})
    objects.append(policy('dns',{},'Egress',[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'kube-system'}}},{'ipBlock':{'cidr':'169.254.20.10/32'}}],'ports':[{'protocol':'UDP','port':53},{'protocol':'TCP','port':53}]}]))
    objects.append(policy('database-egress',{},'Egress',[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'postgres'}}}],'ports':[{'protocol':'TCP','port':5432}]}]))
    console_peer={'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':ns}}}
    objects.append(policy('console-database-ingress',{'matchLabels':{'cnpg.io/poolerName':'aggro-pooler'}},'Ingress',[{'from':[console_peer],'ports':[{'protocol':'TCP','port':5432}]}],'postgres'))
    collector={'matchLabels':{'app':'admin-collector'}}
    objects.append(policy('collector-kubernetes',collector,'Egress',[{'to':[{'ipBlock':{'cidr':a.control_plane_cidr}}],'ports':[{'protocol':'TCP','port':443}]}]))
    exporter_peer={'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'postgres'}},'podSelector':{'matchLabels':{'cnpg.io/cluster':'aggro-pg'}}}
    objects.append(policy('collector-exporter',collector,'Egress',[{'to':[exporter_peer],'ports':[{'protocol':'TCP','port':9187}]}]))
    objects.append(policy('console-exporter-ingress',{'matchLabels':{'cnpg.io/cluster':'aggro-pg'}},'Ingress',[{'from':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':ns}},'podSelector':collector}],'ports':[{'protocol':'TCP','port':9187}]}],'postgres'))
    cidrs=getattr(a,'console_ogmios_cidrs','')
    if cidrs:
        peers=[]
        for cidr in cidrs.split(','):
            network=ipaddress.ip_network(cidr,strict=True)
            if (network.version != 4 or network.prefixlen == 0 or not network.is_global
                    or any(network.overlaps(excluded) for excluded in CONSOLE_OGMIOS_EXCLUDED_NETWORKS)):
                raise ValueError('Console Ogmios CIDRs must be public unicast IPv4 networks without special-use overlap')
            peers.append({'ipBlock':{'cidr':str(network)}})
        objects.append(policy('collector-ogmios',collector,'Egress',[{'to':peers,'ports':[{'protocol':'TCP','port':443}]}]))
    objects.append(policy('gateway-ingress',{'matchLabels':{'app':'admin'}},'Ingress',[{'from':[{'ipBlock':{'cidr':cidr}} for cidr in ['35.191.0.0/16','130.211.0.0/22']],'ports':[{'protocol':'TCP','port':8080}]}]))
    rules=[{'apiGroups':[''],'resources':['pods','events','persistentvolumeclaims'],'verbs':['get','list']},
           {'apiGroups':['apps'],'resources':['deployments','replicasets','statefulsets','daemonsets'],'verbs':['get','list']},
           {'apiGroups':['batch'],'resources':['jobs'],'verbs':['get','list']},
           {'apiGroups':['metrics.k8s.io'],'resources':['pods'],'verbs':['get','list']},
           {'apiGroups':['postgresql.cnpg.io'],'resources':['clusters','poolers','backups','scheduledbackups'],'verbs':['get','list']}]
    for target in names:
        objects.append(obj('Role','console-observer',target,api='rbac.authorization.k8s.io/v1',rules=copy.deepcopy(rules)))
        objects.append(obj('RoleBinding','console-observer',target,api='rbac.authorization.k8s.io/v1',roleRef={'apiGroup':'rbac.authorization.k8s.io','kind':'Role','name':'console-observer'},subjects=[{'kind':'ServiceAccount','name':'admin-collector','namespace':ns}]))
    objects.append(obj('ClusterRole','console-node-observer',api='rbac.authorization.k8s.io/v1',rules=[{'apiGroups':[''],'resources':['nodes'],'verbs':['get','list']},{'apiGroups':['metrics.k8s.io'],'resources':['nodes'],'verbs':['get','list']}]))
    objects.append(obj('ClusterRoleBinding','console-node-observer',api='rbac.authorization.k8s.io/v1',roleRef={'apiGroup':'rbac.authorization.k8s.io','kind':'ClusterRole','name':'console-node-observer'},subjects=[{'kind':'ServiceAccount','name':'admin-collector','namespace':ns}]))
    return objects


def console_gateway(a):
    # A separate apply field manager owns this additional named listener. Keeping
    # it out of normal infra rendering prevents an implicit console activation.
    return obj('Gateway','api','public',api='gateway.networking.k8s.io/v1',spec={'listeners':[{
        'name':'console-https','protocol':'HTTPS','port':443,'hostname':a.console_host,
        'allowedRoutes':{'namespaces':{'from':'Selector','selector':{'matchLabels':{'kubernetes.io/metadata.name':'console'}}}}}]})


def console_applications(a):
    image=getattr(a,'console_image','')
    if not image: raise ValueError('An immutable console image is required')
    out=[]
    config=console_infrastructure(a)[3]['data']
    for command in ['admin','admin-collector']:
        container={'name':'backend','image':image,'args':[command],
            'resources':{'requests':{'cpu':'250m','memory':'512Mi'},'limits':{'cpu':'250m','memory':'512Mi'}},
            'securityContext':{'allowPrivilegeEscalation':False,'readOnlyRootFilesystem':True,'runAsNonRoot':True,'runAsUser':65532,'capabilities':{'drop':['ALL']},'seccompProfile':{'type':'RuntimeDefault'}},
            'envFrom':[{'configMapRef':{'name':'console-config'}},{'secretRef':{'name':'backend-'+command}}],
            'volumeMounts':[{'name':'db-ca','mountPath':'/db-ca','readOnly':True}]}
        if command=='admin':
            container.update(ports=[{'containerPort':8080}],readinessProbe={'httpGet':{'path':'/health/ready','port':8080},'periodSeconds':10},livenessProbe={'httpGet':{'path':'/health/live','port':8080},'periodSeconds':20})
        pod={'serviceAccountName':command,'automountServiceAccountToken':command=='admin-collector',
             'securityContext':{'runAsNonRoot':True,'seccompProfile':{'type':'RuntimeDefault'}},
             'containers':[container],'volumes':[{'name':'db-ca','configMap':{'name':'database-ca'}}]}
        out.append(obj('Deployment',command,'console',api='apps/v1',spec={'replicas':1,'selector':{'matchLabels':{'app':command}},'template':{'metadata':{'labels':{'app':command},'annotations':{'aggro.pro/config-revision':hashlib.sha256(json.dumps(config,sort_keys=True).encode()).hexdigest()}},'spec':pod}}))
    out.append(obj('Service','admin','console',spec={'type':'ClusterIP','selector':{'app':'admin'},'ports':[{'port':8080,'targetPort':8080}]}))
    out.append(obj('HealthCheckPolicy','admin','console',api='networking.gke.io/v1',spec={'default':{'config':{'type':'HTTP','httpHealthCheck':{'port':8080,'requestPath':'/health/ready'}}},'targetRef':{'group':'','kind':'Service','name':'admin'}}))
    out.append(obj('HTTPRoute','admin','console',api='gateway.networking.k8s.io/v1',spec={'parentRefs':[{'name':'api','namespace':'public','sectionName':'console-https'}],'hostnames':[a.console_host],'rules':[{'backendRefs':[{'name':'admin','port':8080}]}]}))
    return out
