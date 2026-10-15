"""Secret-free Kubernetes objects. Rendered JSON is valid Kubernetes manifest syntax."""
import copy
import hashlib
import json


def obj(kind, name, namespace=None, spec=None, api='v1', **extra):
    value={'apiVersion':api,'kind':kind,'metadata':{'name':name},**extra}
    if namespace: value['metadata']['namespace']=namespace
    if spec is not None: value['spec']=spec
    return value


def namespaces():
    return [obj('Namespace', n, metadata={'name':n,'labels':{'pod-security.kubernetes.io/enforce':'restricted'}}) for n in ['public','cardano','postgres']]


def infrastructure(a):
    project=a.project
    resources=namespaces()
    resources += [obj('ServiceAccount','api','public',annotations={'iam.gke.io/gcp-service-account':f'aggro-media@{project}.iam.gserviceaccount.com'})]
    resources[-1]['metadata']['annotations']=resources[-1].pop('annotations')
    resources += [obj('ServiceAccount',n,'cardano') for n in ['chain-indexer','market-indexer']]
    resources += [obj('ServiceAccount','migrator','postgres')]
    resources += [obj('ObjectStore','aggro-backups','postgres',api='barmancloud.cnpg.io/v1',spec={
        'configuration':{'destinationPath':f'gs://{a.backup_bucket}/postgres','googleCredentials':{'gkeEnvironment':True},'wal':{'compression':'gzip'},'data':{'compression':'gzip'}},
        'retentionPolicy':'14d','instanceSidecarConfiguration':{'env':[{'name':'GOOGLE_CLOUD_PROJECT','value':project}],'resources':{'requests':{'cpu':'250m','memory':'512Mi'},'limits':{'cpu':'250m','memory':'512Mi'}}}})]
    resources += [obj('Cluster','aggro-pg','postgres',api='postgresql.cnpg.io/v1',spec={
        'instances':1,'imageName':'ghcr.io/cloudnative-pg/postgresql:16.13','enableSuperuserAccess':False,
        'storage':{'size':a.db_size,'storageClass':'premium-rwo'},
        'resources':{'requests':{'cpu':'2','memory':'8Gi'},'limits':{'cpu':'2','memory':'8Gi'}},
        'bootstrap':{'initdb':{'database':'aggro','owner':'aggro_migrator','secret':{'name':'aggro-db-migrator'}}},
        'postgresql':{'parameters':{'max_connections':'200','archive_timeout':'5min'},'pg_hba':['hostnossl all all 0.0.0.0/0 reject','hostnossl all all ::/0 reject']},
        'certificates':{'serverAltDNSNames':['aggro-pooler.postgres.svc','aggro-pooler.postgres.svc.cluster.local']},
        'managed':{'roles':[{'name':f'aggro_{role}','ensure':'present','login':True,'superuser':False,'createdb':False,'createrole':False,'passwordSecret':{'name':f'aggro-db-{role}'}} for role in ['api','indexer']]},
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
    config={'GOOGLE_CLOUD_PROJECT':project,'NETWORK':'mainnet','HISTORY_SOURCE':'ogmios','STOREFRONT_ORIGIN':f'https://{a.storefront_host}','API_ORIGIN':f'https://{a.api_host}','MEDIA_BUCKET':a.media_bucket,'DATABASE_SSL_CA_FILE':'/db-ca/ca.crt','DATABASE_SSL_SERVERNAME':'aggro-pg-rw.postgres.svc'}
    if getattr(a,'gateway_ip',''):
        config.update(TRUSTED_PROXY_CIDRS='35.191.0.0/16,130.211.0.0/22',TRUSTED_FRONTEND_IP=a.gateway_ip)
    for ns in ['public','cardano','postgres']:
        data={k:v for k,v in config.items() if ns=='public' or k not in ['MEDIA_BUCKET','TRUSTED_PROXY_CIDRS']}
        if a.contract_release: data['CONTRACT_RELEASE_FILE']='/contract-release/release.json'
        resources.append(obj('ConfigMap','backend-config',ns,data=data))
        if a.contract_release: resources.append(obj('ConfigMap','contract-release',ns,data={'release.json':a.contract_release}))
    resources.append(obj('Gateway','api','public',api='gateway.networking.k8s.io/v1',spec={
        'gatewayClassName':'gke-l7-global-external-managed','addresses':[{'type':'NamedAddress','value':'aggro-api'}],
        'listeners':[{'name':'https','protocol':'HTTPS','port':443,'hostname':a.api_host,'allowedRoutes':{'namespaces':{'from':'Same'}}}]}))
    resources[-1]['metadata']['annotations']={'networking.gke.io/certmap':'aggro-api'}
    resources.append(obj('HTTPRoute','api','public',api='gateway.networking.k8s.io/v1',spec={'parentRefs':[{'name':'api','sectionName':'https'}],'hostnames':[a.api_host],'rules':[{'backendRefs':[{'name':'api','port':8080}]}]}))
    return resources


def pod(a, command, namespace):
    resources={'requests':{'cpu':'500m','memory':'1Gi'},'limits':{'cpu':'500m','memory':'1Gi'}}
    service={'api':'public-api','chain-indexer':'cardano-chain-indexer','market-indexer':'cardano-market-indexer','migrate':'public-api'}[command]
    image=getattr(a,'images',{}).get(service,a.image)
    container={'name':'backend','image':image,'args':[command], 'resources':resources,
        'securityContext':{'allowPrivilegeEscalation':False,'readOnlyRootFilesystem':True,'runAsNonRoot':True,'runAsUser':65532,'capabilities':{'drop':['ALL']},'seccompProfile':{'type':'RuntimeDefault'}},
        'envFrom':[{'configMapRef':{'name':'backend-config'}},{'secretRef':{'name':f'backend-{command if command!="migrate" else "migrator"}'}}],
        'volumeMounts':[{'name':'db-ca','mountPath':'/db-ca','readOnly':True}]}
    volumes=[{'name':'db-ca','configMap':{'name':'database-ca'}}]
    if a.contract_release:
        volumes.append({'name':'contract-release','configMap':{'name':'contract-release'}})
        container['volumeMounts'].append({'name':'contract-release','mountPath':'/contract-release','readOnly':True})
    if command=='api':
        container.update(ports=[{'containerPort':8080}],readinessProbe={'httpGet':{'path':'/health/ready','port':8080},'periodSeconds':10},livenessProbe={'httpGet':{'path':'/health/live','port':8080},'periodSeconds':20},startupProbe={'httpGet':{'path':'/health/live','port':8080},'failureThreshold':30,'periodSeconds':5})
        # Native sleep lifecycle action works with the distroless image. Allow
        # 30s drain plus endpoint-removal latency before Go receives SIGTERM.
        container['lifecycle']={'preStop':{'sleep':{'seconds':60}}}
    return {'serviceAccountName':command if command!='migrate' else 'migrator','automountServiceAccountToken':False,'terminationGracePeriodSeconds':100 if command=='api' else 40,'securityContext':{'runAsNonRoot':True,'seccompProfile':{'type':'RuntimeDefault'}},'containers':[container],'volumes':volumes}


def applications(a, scope='all'):
    out=[]
    for command,ns in [('api','public'),('chain-indexer','cardano'),('market-indexer','cardano')]:
        if scope=='api' and command!='api' or scope=='indexers' and command=='api': continue
        out.append(obj('Deployment',command,ns,api='apps/v1',spec={'replicas':2 if command=='api' else 1,'selector':{'matchLabels':{'app':command}},'strategy':{'type':'RollingUpdate','rollingUpdate':{'maxUnavailable':0,'maxSurge':1}},'template':{'metadata':{'labels':{'app':command},'annotations':{'aggro.pro/config-revision':hashlib.sha256(json.dumps({k:getattr(a,k) for k in ['api_host','storefront_host','media_bucket','contract_release']},sort_keys=True).encode()).hexdigest()}},'spec':pod(a,command,ns)}}))
    if scope!='indexers':
        out.append(obj('GCPBackendPolicy','api','public',api='networking.gke.io/v1',spec={'default':{'timeoutSec':30,'connectionDraining':{'drainingTimeoutSec':30}},'targetRef':{'group':'','kind':'Service','name':'api'}}))
        out += [obj('Service','api','public',spec={'type':'ClusterIP','selector':{'app':'api'},'ports':[{'port':8080,'targetPort':8080}]}),obj('HealthCheckPolicy','api','public',api='networking.gke.io/v1',spec={'default':{'config':{'type':'HTTP','httpHealthCheck':{'port':8080,'requestPath':'/health/ready'}}},'targetRef':{'group':'','kind':'Service','name':'api'}}),obj('PodDisruptionBudget','api','public',api='policy/v1',spec={'minAvailable':1,'selector':{'matchLabels':{'app':'api'}}})]
    return out


def migration(a, name):
    spec=pod(a,'migrate','postgres');spec['restartPolicy']='Never'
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
