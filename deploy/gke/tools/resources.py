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
    return [obj('Namespace', n, metadata={'name':n,'labels':{'pod-security.kubernetes.io/enforce':'restricted'}}) for n in ['public','cardano','postgres','console']]


def console_host(a):
    return getattr(a,'console_host',None) or 'console.aggro.pro'


def infrastructure(a):
    project=a.project
    resources=namespaces()
    resources += [obj('ServiceAccount','api','public',annotations={'iam.gke.io/gcp-service-account':f'aggro-media@{project}.iam.gserviceaccount.com'})]
    resources[-1]['metadata']['annotations']=resources[-1].pop('annotations')
    resources += [obj('ServiceAccount',n,'cardano') for n in ['chain-indexer','market-indexer']]
    resources += [obj('ServiceAccount','fee-authorizer','cardano',metadata={'name':'fee-authorizer','annotations':{'iam.gke.io/gcp-service-account':f'aggro-fee-authorizer@{project}.iam.gserviceaccount.com'}})]
    resources += [obj('ServiceAccount','migrator','postgres')]
    resources += [obj('ServiceAccount','console','console',metadata={'name':'console','annotations':{'iam.gke.io/gcp-service-account':f'aggro-console@{project}.iam.gserviceaccount.com'}})]
    # metrics.k8s.io serves PodMetrics and NodeMetrics as resources pods and nodes.
    resources.append(obj('ClusterRole','console',api='rbac.authorization.k8s.io/v1',rules=[
        {'apiGroups':[''],'resources':['pods','nodes','persistentvolumeclaims','namespaces'],'verbs':['get','list']},
        {'apiGroups':['apps'],'resources':['deployments','replicasets'],'verbs':['get','list']},
        {'apiGroups':['metrics.k8s.io'],'resources':['pods','nodes'],'verbs':['get','list']},
    ]))
    resources.append(obj('ClusterRoleBinding','console',api='rbac.authorization.k8s.io/v1',roleRef={'apiGroup':'rbac.authorization.k8s.io','kind':'ClusterRole','name':'console'},subjects=[{'kind':'ServiceAccount','name':'console','namespace':'console'}]))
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
        'managed':{'roles':[{'name':f'aggro_{role}','ensure':'present','login':True,'superuser':False,'createdb':False,'createrole':False,'passwordSecret':{'name':f'aggro-db-{role}'}} for role in ['api','indexer','authorizer','console']]},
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
    for ns in ['public','cardano','postgres','console']:
        resources.append(obj('NetworkPolicy','default-deny',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Ingress','Egress']}))
        resources.append(obj('NetworkPolicy','dns',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'kube-system'}}},{'ipBlock':{'cidr':'169.254.20.10/32'}},{'ipBlock':{'cidr':'169.254.169.254/32'}}],'ports':[{'protocol':'UDP','port':53},{'protocol':'TCP','port':53}]}]}))
        resources.append(obj('NetworkPolicy','https-and-identity',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[
            {'to':[{'ipBlock':{'cidr':'0.0.0.0/0','except':['10.0.0.0/8','172.16.0.0/12','192.168.0.0/16','169.254.0.0/16']}}],'ports':[{'protocol':'TCP','port':443}]},
            {'to':[{'ipBlock':{'cidr':'169.254.169.254/32'}}],'ports':[{'protocol':'TCP','port':80},{'protocol':'TCP','port':8080}]},
        ]}))
    resources.append(obj('NetworkPolicy','database-ingress','postgres',api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Ingress'],'ingress':[
        {'from':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':n}}} for n in ['public','cardano','postgres','console']],'ports':[{'protocol':'TCP','port':5432}]},
        {'from':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'cnpg-system'}}}],'ports':[{'protocol':'TCP','port':8000}]}
    ]}))
    resources.append(obj('NetworkPolicy','database-and-operator','postgres',api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[
        {'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'postgres'}}}],'ports':[{'protocol':'TCP','port':5432}]},
        {'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'cnpg-system'}}}],'ports':[{'protocol':'TCP','port':9090}]},
        {'to':[{'ipBlock':{'cidr':a.control_plane_cidr}}],'ports':[{'protocol':'TCP','port':443}]}
    ]}))
    for ns in ['public','cardano','console']:
        resources.append(obj('NetworkPolicy','database-egress',ns,api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'postgres'}}}],'ports':[{'protocol':'TCP','port':5432}]}]}))
    resources.append(obj('NetworkPolicy','kube-api','console',api='networking.k8s.io/v1',spec={'podSelector':{},'policyTypes':['Egress'],'egress':[{'to':[{'ipBlock':{'cidr':a.control_plane_cidr}}],'ports':[{'protocol':'TCP','port':443}]}]}))
    resources.append(obj('NetworkPolicy','gateway-ingress','public',api='networking.k8s.io/v1',spec={'podSelector':{'matchLabels':{'app':'api'}},'policyTypes':['Ingress'],'ingress':[{'from':[{'ipBlock':{'cidr':cidr}} for cidr in ['35.191.0.0/16','130.211.0.0/22']],'ports':[{'protocol':'TCP','port':8080}]}]}))
    resources.append(obj('NetworkPolicy','gateway-ingress','console',api='networking.k8s.io/v1',spec={'podSelector':{'matchLabels':{'app':'admin'}},'policyTypes':['Ingress'],'ingress':[{'from':[{'ipBlock':{'cidr':cidr}} for cidr in ['35.191.0.0/16','130.211.0.0/22']],'ports':[{'protocol':'TCP','port':8080}]}]}))
    config={'GOOGLE_CLOUD_PROJECT':project,'NETWORK':'mainnet','HISTORY_SOURCE':'ogmios','STOREFRONT_ORIGIN':f'https://{a.storefront_host}','API_ORIGIN':f'https://{a.api_host}','MEDIA_BUCKET':a.media_bucket,'DATABASE_SSL_CA_FILE':'/db-ca/ca.crt','DATABASE_SSL_SERVERNAME':'aggro-pg-rw.postgres.svc'}
    if getattr(a,'gateway_ip',''):
        config.update(TRUSTED_PROXY_CIDRS='35.191.0.0/16,130.211.0.0/22',TRUSTED_FRONTEND_IP=a.gateway_ip)
    for ns in ['public','cardano','postgres','console']:
        data={k:v for k,v in config.items() if ns=='public' or k not in ['MEDIA_BUCKET','TRUSTED_PROXY_CIDRS']}
        if a.contract_release: data['CONTRACT_RELEASE_FILE']='/contract-release/release.json'
        resources.append(obj('ConfigMap','backend-config',ns,data=data))
        if a.contract_release: resources.append(obj('ConfigMap','contract-release',ns,data={'release.json':a.contract_release}))
    # No public route targets the authorizer. Network policy allows only the
    # public API workload to reach its private TLS port; OIDC authenticates it.
    resources.append(obj('NetworkPolicy','fee-authorizer-ingress','cardano',api='networking.k8s.io/v1',spec={'podSelector':{'matchLabels':{'app':'fee-authorizer'}},'policyTypes':['Ingress'],'ingress':[{'from':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'public'}},'podSelector':{'matchLabels':{'app':'api'}}}],'ports':[{'protocol':'TCP','port':8443}]}]}))
    resources.append(obj('NetworkPolicy','api-to-fee-authorizer','public',api='networking.k8s.io/v1',spec={'podSelector':{'matchLabels':{'app':'api'}},'policyTypes':['Egress'],'egress':[{'to':[{'namespaceSelector':{'matchLabels':{'kubernetes.io/metadata.name':'cardano'}},'podSelector':{'matchLabels':{'app':'fee-authorizer'}}}],'ports':[{'protocol':'TCP','port':8443}]}]}))
    host=console_host(a)
    resources.append(obj('Gateway','api','public',api='gateway.networking.k8s.io/v1',spec={
        'gatewayClassName':'gke-l7-global-external-managed','addresses':[{'type':'NamedAddress','value':'aggro-api'}],
        'listeners':[
            {'name':'https','protocol':'HTTPS','port':443,'hostname':a.api_host,'allowedRoutes':{'namespaces':{'from':'Same'}}},
            {'name':'console','protocol':'HTTPS','port':443,'hostname':host,'allowedRoutes':{'namespaces':{'from':'Selector','selector':{'matchLabels':{'kubernetes.io/metadata.name':'console'}}}}},
        ]}))
    resources[-1]['metadata']['annotations']={'networking.gke.io/certmap':'aggro-api'}
    resources.append(obj('HTTPRoute','api','public',api='gateway.networking.k8s.io/v1',spec={'parentRefs':[{'name':'api','sectionName':'https'}],'hostnames':[a.api_host],'rules':[{'backendRefs':[{'name':'api','port':8080}]}]}))
    resources.append(obj('ReferenceGrant','console','public',api='gateway.networking.k8s.io/v1beta1',spec={
        'from':[{'group':'gateway.networking.k8s.io','kind':'HTTPRoute','namespace':'console'}],
        'to':[{'group':'gateway.networking.k8s.io','kind':'Gateway','name':'api'}],
    }))
    resources.append(obj('HTTPRoute','admin','console',api='gateway.networking.k8s.io/v1',spec={
        'parentRefs':[{'name':'api','namespace':'public','sectionName':'console'}],'hostnames':[host],'rules':[{'backendRefs':[{'name':'admin','port':8080}]}]
    }))
    return resources


def pod(a, command, namespace):
    resources={'requests':{'cpu':'500m','memory':'1Gi'},'limits':{'cpu':'500m','memory':'1Gi'}}
    service={'api':'public-api','chain-indexer':'cardano-chain-indexer','market-indexer':'cardano-market-indexer','migrate':'public-api','fee-authorizer':'public-api','admin':'admin-console'}[command]
    images=getattr(a,'images',None) or {}
    if command=='admin':
        image=images.get('admin-console')
        if not image: raise ValueError('Release has no admin-console digest')
    else:
        image=images.get(service,a.image)
    container={'name':'backend','image':image,'args':[command], 'resources':resources,
        'securityContext':{'allowPrivilegeEscalation':False,'readOnlyRootFilesystem':True,'runAsNonRoot':True,'runAsUser':65532,'capabilities':{'drop':['ALL']},'seccompProfile':{'type':'RuntimeDefault'}},
        'envFrom':[{'configMapRef':{'name':'backend-config'}},{'secretRef':{'name':f'backend-{command if command!="migrate" else "migrator"}'}}],
        'volumeMounts':[{'name':'db-ca','mountPath':'/db-ca','readOnly':True}]}
    volumes=[{'name':'db-ca','configMap':{'name':'database-ca'}}]
    if a.contract_release:
        volumes.append({'name':'contract-release','configMap':{'name':'contract-release'}})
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
    if command in ['api','admin']:
        container.update(ports=[{'containerPort':8080}],readinessProbe={'httpGet':{'path':'/health/ready','port':8080},'periodSeconds':10},livenessProbe={'httpGet':{'path':'/health/live','port':8080},'periodSeconds':20},startupProbe={'httpGet':{'path':'/health/live','port':8080},'failureThreshold':30,'periodSeconds':5})
    if command=='api':
        # Native sleep lifecycle action works with the distroless image. Allow
        # 30s drain plus endpoint-removal latency before Go receives SIGTERM.
        container['lifecycle']={'preStop':{'sleep':{'seconds':60}}}
    account='migrator' if command=='migrate' else 'console' if command=='admin' else command
    return {'serviceAccountName':account,'automountServiceAccountToken':command=='admin','terminationGracePeriodSeconds':100 if command=='api' else 40,'securityContext':{'runAsNonRoot':True,'seccompProfile':{'type':'RuntimeDefault'}},'containers':[container],'volumes':volumes}


def holder_release(a):
    raw=getattr(a,'contract_release',None)
    if not raw: return False
    release=json.loads(raw) if isinstance(raw,str) else raw
    return release.get('serviceFeeVersion')=='holder-v1'


def applications(a, scope='all'):
    out=[]
    if scope=='console':
        workloads=[('admin','console')]
    else:
        workloads=[('api','public'),('chain-indexer','cardano'),('market-indexer','cardano')]+([('fee-authorizer','cardano')] if holder_release(a) else [])
    for command,ns in workloads:
        if scope=='api' and command not in ['api','fee-authorizer'] or scope=='indexers' and command in ['api','fee-authorizer']: continue
        identity={k:getattr(a,k) for k in ['api_host','storefront_host','media_bucket','contract_release']}
        if command=='admin': identity['console_host']=console_host(a)
        out.append(obj('Deployment',command,ns,api='apps/v1',spec={'replicas':2 if command=='api' else 1,'selector':{'matchLabels':{'app':command}},'strategy':{'type':'RollingUpdate','rollingUpdate':{'maxUnavailable':0,'maxSurge':1}},'template':{'metadata':{'labels':{'app':command},'annotations':{'aggro.pro/config-revision':hashlib.sha256(json.dumps(identity,sort_keys=True).encode()).hexdigest()}},'spec':pod(a,command,ns)}}))
    if scope=='console':
        out += [obj('Service','admin','console',spec={'type':'ClusterIP','selector':{'app':'admin'},'ports':[{'port':8080,'targetPort':8080}]}),obj('HealthCheckPolicy','admin','console',api='networking.gke.io/v1',spec={'default':{'config':{'type':'HTTP','httpHealthCheck':{'port':8080,'requestPath':'/health/ready'}}},'targetRef':{'group':'','kind':'Service','name':'admin'}}),obj('PodDisruptionBudget','admin','console',api='policy/v1',spec={'maxUnavailable':1,'selector':{'matchLabels':{'app':'admin'}}})]
        return out
    if scope!='indexers' and holder_release(a):
        out.append(obj('Service','fee-authorizer','cardano',spec={'type':'ClusterIP','selector':{'app':'fee-authorizer'},'ports':[{'port':8443,'targetPort':8443}]}))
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
