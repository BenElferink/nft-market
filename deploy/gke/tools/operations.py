#!/usr/bin/env python3
"""GKE operations with explicit cluster identity and secret-safe subprocess boundaries."""
import argparse
import base64
import hashlib
import ipaddress
import json
import os
import re
import shutil
import signal
import subprocess
import sys
import time
import tempfile
import threading
import uuid
from pathlib import Path
from urllib.parse import quote
from urllib.request import Request, build_opener, HTTPRedirectHandler
from urllib.error import URLError
from env_file import read_env
import resources
import operator_resources
from registry_retention import PREFIX as RETENTION_PREFIX, registry_lock

ROOT=Path(__file__).resolve().parents[3]
CNPG='1.30.1'
BARMAN='0.15.1'
CERT_MANAGER='1.21.2'
IMAGE_SERVICES=('public-api','cardano-chain-indexer','cardano-market-indexer')
DOCKER_PREFLIGHT_TIMEOUT=30
REGISTRY_TIMEOUT=60
CONTEXT_IGNORE=shutil.ignore_patterns('.git','node_modules','.next','.env*','*.pem','*.key')
_REGISTRY_LOCK_STATE=threading.local()


def check_registry_lock():
    lock=getattr(_REGISTRY_LOCK_STATE,'active',None)
    if lock is not None: lock.check_health()


def run(args, data=None, private=False, check=True, timeout=None):
    check_registry_lock()
    try:
        result=subprocess.run(args,input=data,text=True,capture_output=True,cwd=ROOT,timeout=timeout)
    except subprocess.TimeoutExpired:
        raise RuntimeError('Command timed out: '+args[0]) from None
    if check and result.returncode:
        if not private:
            print(result.stderr.strip(),file=sys.stderr)
        raise RuntimeError('Command failed: '+args[0]+(' (secret operation; output withheld)' if private else ' '+args[1]))
    return result


def value(args,timeout=None):
    return json.loads(run(args,timeout=timeout).stdout)


def stop_process_group(process,with_pipes=False):
    for signum in (signal.SIGTERM,signal.SIGKILL):
        try:
            os.killpg(process.pid,signum)
        except ProcessLookupError:
            pass
        try:
            if with_pipes: process.communicate(timeout=5)
            else: process.wait(timeout=5)
            if signum==signal.SIGTERM:
                # The CLI may exit before children that closed their pipes.
                try:
                    os.killpg(process.pid,signal.SIGKILL)
                except ProcessLookupError:
                    pass
            return
        except subprocess.TimeoutExpired:
            continue
    raise RuntimeError('Could not stop command process group after timeout')


def run_docker_preflight_command(argv,timeout=DOCKER_PREFLIGHT_TIMEOUT):
    check_registry_lock()
    process=subprocess.Popen(argv,cwd=ROOT,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True,start_new_session=True)
    try:
        stdout,stderr=process.communicate(timeout=timeout)
    except BaseException as error:
        stop_process_group(process,with_pipes=True)
        if isinstance(error,subprocess.TimeoutExpired):
            raise RuntimeError('Docker preflight timed out: '+' '.join(argv[:2])) from None
        raise
    if process.returncode:
        raise RuntimeError('Docker preflight failed: '+' '.join(argv[:2]))
    return subprocess.CompletedProcess(argv,process.returncode,stdout,stderr)


def docker_build_preflight():
    # Both checks must finish before registry/auth operations can begin.
    for argv in (['docker','info','--format','{{.ServerVersion}}'],
                 ['docker','buildx','inspect','--bootstrap']):
        try:
            run_docker_preflight_command(argv,timeout=DOCKER_PREFLIGHT_TIMEOUT)
        except (RuntimeError,OSError) as error:
            raise RuntimeError('Docker build preflight failed; start Docker Desktop, wait for BuildKit, then retry: '+str(error)) from error


def registry_image_missing(probe):
    if probe.returncode == 0: return False
    diagnostic = (probe.stderr + "\n" + probe.stdout).strip()
    if re.search(r'PERMISSION_DENIED|UNAUTHENTICATED|permission denied|timed out|timeout|connection (?:failed|reset|refused)|TLS|DNS', diagnostic, re.IGNORECASE):
        return False
    command = 'ERROR: (gcloud.artifacts.docker.images.describe) '
    missing = command + 'Image not found.'
    help_text = ('A valid container image can be referenced by tag or digest, has the format of\n'
                 '  LOCATION-docker.pkg.dev/PROJECT-ID/REPOSITORY-ID/IMAGE:tag\n'
                 '  LOCATION-docker.pkg.dev/PROJECT-ID/REPOSITORY-ID/IMAGE@sha256:digest')
    # Accept complete known diagnostics, never a substring in an ambiguous error.
    return (diagnostic in {missing, missing + '\n\n' + help_text} or
            bool(re.fullmatch(r'(?:' + re.escape(command) + r')?NOT_FOUND:[^\r\n]+', diagnostic)))


def build_log_dir(version):
    parent=ROOT/'deploy/build-logs'
    parent.mkdir(parents=True,exist_ok=True,mode=0o700)
    path=parent/(version+'-'+time.strftime('%Y%m%dT%H%M%SZ',time.gmtime())+'-'+uuid.uuid4().hex[:8])
    path.mkdir(mode=0o700)
    return path


def run_image_build(argv,service,log_path,timeout,pushed=False):
    check_registry_lock()
    # Docker build output has no secret inputs; keep even failed logs private to
    # the local user so failed, long-running builds remain diagnosable.
    start=time.monotonic()
    last_progress=0
    descriptor=os.open(log_path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
    with os.fdopen(descriptor,'w',encoding='utf-8') as log:
        print(f'Building {service}; {timeout}s deadline; log: {log_path}',flush=True)
        process=subprocess.Popen(argv,cwd=ROOT,stdout=log,stderr=subprocess.STDOUT,start_new_session=True)
        try:
            while True:
                check_registry_lock()
                remaining=timeout-(time.monotonic()-start)
                if remaining<=0: raise subprocess.TimeoutExpired(argv,timeout)
                try:
                    # A held Lease must be checked during the build/push as well
                    # as before it, so renewal loss stops the local CLI promptly.
                    interval=1 if getattr(_REGISTRY_LOCK_STATE,'active',None) is not None else 30
                    code=process.wait(timeout=min(interval,remaining))
                    break
                except subprocess.TimeoutExpired:
                    elapsed=int(time.monotonic()-start)
                    if elapsed-last_progress>=30:
                        print(f'Building {service}: {elapsed}s elapsed; log: {log_path}',flush=True)
                        last_progress=elapsed
        except BaseException as error:
            stop_process_group(process)
            if isinstance(error,subprocess.TimeoutExpired):
                recovery=' Check all service tags in the registry before choosing a new version; Docker daemon work may continue after the CLI stops.' if pushed else ''
                raise RuntimeError(f'{service} build exceeded {timeout}s; log: {log_path}.{recovery}') from None
            if pushed and isinstance(error,RuntimeError):
                raise RuntimeError(f'{service} publication interrupted: {error}; log: {log_path}. Check all service tags before choosing a new version; Docker daemon work may continue after the CLI stops.') from error
            raise
    if code:
        recovery=' Check all service tags in the registry before choosing a new version; a partial push may exist.' if pushed else ''
        raise RuntimeError(f'{service} build failed (exit {code}); log: {log_path}.{recovery}')
    print(f'Built {service} in {int(time.monotonic()-start)}s; log: {log_path}',flush=True)


def gc(a,*args): return ['gcloud',*args,'--project',a.project,'--quiet']
def kc(a,*args): return ['kubectl','--context',a.context,*args]
def digest(text): return hashlib.sha256(text.encode()).hexdigest()


def verify_context(a):
    expected=f'gke_{a.project}_{a.region}_{a.cluster}'
    if a.context != expected: raise ValueError('CONTEXT must explicitly match '+expected)
    current=run(['kubectl','config','current-context']).stdout.strip()
    if current != expected: raise ValueError('Current kubectl context is not the explicitly selected cluster; run make gke-credentials')
    cluster=value(gc(a,'container','clusters','describe',a.cluster,'--region',a.region,'--format=json'))
    config=value(kc(a,'config','view','--minify','--raw','-o','json'))
    selected=config['clusters'][0]['cluster']
    if not cluster.get('autopilot',{}).get('enabled') or cluster['name']!=a.cluster: raise ValueError('Expected GKE Autopilot cluster')
    endpoints={cluster.get('endpoint'),cluster.get('privateClusterConfig',{}).get('privateEndpoint'),cluster.get('privateClusterConfig',{}).get('publicEndpoint')}
    if selected.get('server') not in {f'https://{e}' for e in endpoints if e} or selected.get('certificate-authority-data')!=cluster['masterAuth']['clusterCaCertificate']:
        raise ValueError('Kubernetes endpoint or certificate does not match the verified GKE cluster')
    private=cluster.get('privateClusterConfig',{})
    a.control_plane_cidr=private.get('masterIpv4CidrBlock') or (private.get('privateEndpoint') or cluster['endpoint'])+'/32'
    a.gateway_ip=value(gc(a,'compute','addresses','describe','aggro-api','--global','--format=json'))['address']
    return cluster


def apply(a,objects,private=False):
    body=json.dumps({'apiVersion':'v1','kind':'List','items':objects})
    run(kc(a,'apply','--server-side','--field-manager=aggro-operator','-f','-'),data=body,private=private)


def release_file(a):
    if not re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z0-9.-]+)?',a.version): raise ValueError('VERSION must be an explicit version such as v0.1.0')
    return ROOT/'deploy/releases'/f'{a.version}.json'


def embedded_checksums():
    return {str(p.relative_to(ROOT/'backend/migrations')):hashlib.sha256(p.read_bytes()).hexdigest() for p in sorted((ROOT/'backend/migrations').rglob('*.sql'))}


def schema_checksums():
    return {p.name:hashlib.sha256(p.read_bytes()).hexdigest() for p in sorted((ROOT/'backend/migrations').glob('*.sql'))}


def backend_source_checksums(root= None):
    root=ROOT if root is None else root
    files={}
    for directory,dirs,names in os.walk(root/'backend',followlinks=False):
        ignored=CONTEXT_IGNORE(directory,dirs+names)
        dirs[:]=[name for name in dirs if name not in ignored]
        for name in dirs+names:
            path=Path(directory)/name
            if name not in ignored and path.is_symlink(): raise ValueError('Backend build context cannot contain symlinks')
        for name in names:
            path=Path(directory)/name
            if name not in ignored and path.is_file(): files[str(path.relative_to(root))]=hashlib.sha256(path.read_bytes()).hexdigest()
    if (root/'.dockerignore').exists(): files['.dockerignore']=hashlib.sha256((root/'.dockerignore').read_bytes()).hexdigest()
    return files


def verify_contract_release(release):
    if release is None: return
    if not isinstance(release,dict) or release.get('network')!='mainnet': raise ValueError('Deployment supports mainnet releases only')
    with tempfile.TemporaryDirectory(prefix='aggro-release-verify-') as directory:
        path=Path(directory)/'release.json'
        path.write_text(json.dumps(release))
        run(['pnpm','--filter','@aggro/tx','exec','tsx','src/release-cli.ts','--verify-file',str(path)])
    # The compiler invocation above rejects substituted bytes; require the same
    # versioned input that codegen embeds in the Go image and browser as well.
    pinned=json.loads((ROOT/'packages/contracts/releases/mainnet.json').read_text())
    if pinned!=release: raise ValueError('Release must be versioned in Go/browser manifests before image publication')


def image_reference(a):
    path=release_file(a)
    record=json.loads(path.read_text())
    if any(record.get(k)!=getattr(a,k) for k in ['project','region','cluster','api_host','storefront_host','media_bucket','backup_bucket']): raise ValueError('Release deployment configuration differs; use the arguments recorded for this version')
    if 'images' in record:
        images=record['images']
        if not isinstance(images,dict) or set(images)!=set(IMAGE_SERVICES): raise ValueError('Release must contain all three service image digests')
        for service,image in images.items():
            if not isinstance(image,str) or not re.fullmatch(re.escape(a.registry+'/'+service)+r'@sha256:[a-f0-9]{64}',image): raise ValueError('Service image must be a digest in its selected repository')
        a.images=images
        a.image=images['public-api']
    else:
        # Older immutable records remain usable for a compatible rollback.
        image=record['image']
        if not isinstance(image,str) or not re.fullmatch(re.escape(a.registry+'/backend')+r'@sha256:[a-f0-9]{64}',image): raise ValueError('Release image must be a digest in the selected repository')
        a.image=image
        a.images={service:image for service in IMAGE_SERVICES}
    a.contract_release=record.get('contract_release')
    if a.contract_release:
        verify_contract_release(json.loads(a.contract_release))
    return record


def ca_config(a,namespaces=('public','cardano','postgres')):
    secret=value(kc(a,'get','secret','aggro-pg-ca','-n','postgres','-o','json'))
    ca=base64.b64decode(secret['data']['ca.crt']).decode()
    if 'BEGIN CERTIFICATE' not in ca: raise ValueError('Database CA unavailable')
    apply(a,[resources.obj('ConfigMap','database-ca',n,data={'ca.crt':ca}) for n in namespaces])


def secret(a):
    verify_context(a)
    env=read_env(a.env_file)
    allowed={'CONSOLE_PASSWORD_HASH','DB_CONSOLE_WEB_PASSWORD','DB_CONSOLE_COLLECTOR_PASSWORD','KUPO_URL','KUPO_API_KEY','OGMIOS_URL','OGMIOS_API_KEY','BLOCKFROST_PROJECT_ID','BLOCKFROST_FALLBACK_UNTIL','KOIOS_URL','DB_MIGRATOR_PASSWORD','DB_INDEXER_PASSWORD','DB_API_PASSWORD','DB_AUTHORIZER_PASSWORD','FEE_AUTHORIZER_KMS_KEY_VERSION'}
    if set(env)-allowed: raise ValueError('Unsupported backend env keys: '+', '.join(sorted(set(env)-allowed)))
    if any(not env.get(k) for k in ['KUPO_URL','OGMIOS_URL','DB_MIGRATOR_PASSWORD','DB_INDEXER_PASSWORD','DB_API_PASSWORD','DB_AUTHORIZER_PASSWORD']): raise ValueError('Missing required provider URL or database role credential')
    if len({env[k] for k in ['DB_MIGRATOR_PASSWORD','DB_INDEXER_PASSWORD','DB_API_PASSWORD','DB_AUTHORIZER_PASSWORD']})!=4 or any(len(env[k])<24 for k in ['DB_MIGRATOR_PASSWORD','DB_INDEXER_PASSWORD','DB_API_PASSWORD','DB_AUTHORIZER_PASSWORD']): raise ValueError('Use distinct generated database role passwords of at least 24 characters')
    apply(a,resources.namespaces())
    objects=[]
    for role in ['migrator','indexer','api','authorizer']:
        objects.append(resources.obj('Secret','aggro-db-'+role,'postgres',metadata={'name':'aggro-db-'+role,'labels':{'cnpg.io/reload':'true'}},type='kubernetes.io/basic-auth',stringData={'username':'aggro_'+role,'password':env['DB_'+role.upper()+'_PASSWORD']}))
    provider={k:v for k,v in env.items() if not k.startswith(('DB_','FEE_AUTHORIZER_','CONSOLE_')) and v}
    revisions={}
    revoked_fields=[]
    for command,ns,role in [('migrator','postgres','migrator'),('chain-indexer','cardano','indexer'),('market-indexer','cardano','indexer'),('api','public','api'),('fee-authorizer','cardano','authorizer')]:
        host='aggro-pg-rw.postgres.svc' if role=='migrator' else 'aggro-pooler.postgres.svc'
        data={**(provider if role!='migrator' else {}),'DATABASE_URL':f'postgresql://aggro_{role}:{quote(env["DB_"+role.upper()+"_PASSWORD"],safe="")}@{host}:5432/aggro'}
        if command=='fee-authorizer' and env.get('FEE_AUTHORIZER_KMS_KEY_VERSION'): data['FEE_AUTHORIZER_KMS_KEY_VERSION']=env['FEE_AUTHORIZER_KMS_KEY_VERSION']
        objects.append(resources.obj('Secret','backend-'+command,ns,stringData=data))
        revisions[command]=digest(json.dumps(data,sort_keys=True))
        revoked={key:None for key in ('BLOCKFROST_PROJECT_ID','BLOCKFROST_FALLBACK_UNTIL','PINATA_GATEWAY_TOKEN') if key not in data}
        if revoked: revoked_fields.append((command,ns,revoked))
    apply(a,objects,private=True)
    # Server-side apply of stringData can retain old data keys. Revoke omitted
    # Blockfrost fields and the retired gateway key before workload rollouts.
    for command,ns,revoked in revoked_fields:
        patch=json.dumps({'data':revoked},sort_keys=True)
        run(kc(a,'patch','secret','backend-'+command,'-n',ns,'--type=merge','-p',patch),private=True)
    # The annotation is only an opaque hash; actual secret values never appear in args/logs.
    for command,ns in [('api','public'),('chain-indexer','cardano'),('market-indexer','cardano'),('fee-authorizer','cardano')]:
        exists=run(kc(a,'get','deployment',command,'-n',ns,'-o','name'),check=False)
        if exists.returncode==0:
            patch=json.dumps({'spec':{'template':{'metadata':{'annotations':{'aggro.pro/secret-revision':revisions[command]}}}}})
            run(kc(a,'patch','deployment',command,'-n',ns,'--type=merge','-p',patch))
    print('Namespace-specific credentials applied; affected existing workloads will roll.')


def wait_job(a,name):
    run(kc(a,'wait','--for=condition=complete','job/'+name,'-n','postgres','--timeout=600s'))


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def public_json(url):
    # The default HTTPS handler verifies the certificate and hostname. Refuse
    # redirects and bound both time and bytes; never accept a Gateway HTML page.
    with build_opener(NoRedirect()).open(Request(url,headers={'Accept':'application/json'}),timeout=5) as response:
        if response.status != 200 or response.headers.get_content_type() != 'application/json':
            raise ValueError('Public API response is not successful JSON')
        raw=response.read(1048577)
        if len(raw)>1048576: raise ValueError('Public API response exceeds readiness bound')
        body=json.loads(raw)
        if not isinstance(body,dict): raise ValueError('Public API response must be an object')
        return body


def true_condition(conditions,kind,generation=None):
    return any(c.get('type')==kind and c.get('status')=='True' and (generation is None or c.get('observedGeneration')==generation) for c in conditions)


def public_ready(a):
    objects=value(kc(a,'get','gateway,httproute,healthcheckpolicy','-n','public','-o','json','--request-timeout=10s'),timeout=15)['items']
    selected={o['kind']:o for o in objects if o['metadata']['name']=='api'}
    gateway,route,policy=(selected.get(kind,{}) for kind in ('Gateway','HTTPRoute','HealthCheckPolicy'))
    if not true_condition(gateway.get('status',{}).get('conditions',[]),'Programmed',gateway.get('metadata',{}).get('generation')): return False
    if not true_condition(policy.get('status',{}).get('conditions',[]),'Attached'): return False
    parents=route.get('status',{}).get('parents',[])
    generation=route.get('metadata',{}).get('generation')
    if not any(p.get('controllerName')=='networking.gke.io/gateway' and p.get('parentRef',{}).get('name')=='api' and p.get('parentRef',{}).get('sectionName')=='https' and all(true_condition(p.get('conditions',[]),k,generation) for k in ('Accepted','ResolvedRefs','Reconciled')) for p in parents): return False
    origin='https://'+a.api_host
    if public_json(origin+'/health/ready').get('ok') is not True: return False
    config=public_json(origin+'/config')
    release=json.loads(a.contract_release) if a.contract_release else None
    expected={'network':'mainnet','networkMagic':764824073,'apiOrigin':origin,'storefrontOrigin':'https://'+a.storefront_host,'release':release}
    available=config.get('tradingAvailable')
    # Installing scripts precedes the operator's registry initialization. A
    # healthy deployment may correctly report trading unavailable until then.
    return isinstance(available,bool) and (release is not None or available is False) and all(config.get(k)==v for k,v in expected.items())


def wait_public_api(a,timeout=600):
    deadline=time.monotonic()+timeout
    print('Waiting for Gateway reconciliation and verified public HTTPS API readiness...')
    while time.monotonic()<deadline:
        try:
            if public_ready(a):
                print('Public HTTPS health and mainnet release configuration verified.')
                return
        except (ValueError,RuntimeError,OSError,KeyError,URLError):
            pass
        time.sleep(5)
    raise ValueError('Public HTTPS API did not become ready; inspect Gateway, HTTPRoute and backend health before cutover')


def metadata_cutover_fence(a):
    # SQL006 freezes the old decoder's prefix. A normal rolling update would
    # let that decoder write beyond the target after migration.
    if '006_history_metadata.sql' not in schema_checksums(): return
    deployments=value(kc(a,'get','deployments','-n','cardano','-o','json'))['items']
    if not any(d.get('metadata',{}).get('name')=='chain-indexer' for d in deployments): return
    if '006_history_metadata' in migration_checksums(a): return
    run(kc(a,'scale','deployment/chain-indexer','-n','cardano','--replicas=0'))
    deadline=time.monotonic()+180
    while time.monotonic()<deadline:
        pods=value(kc(a,'get','pods','-n','cardano','-l','app=chain-indexer','-o','json'))['items']
        if not pods:
            print('Legacy chain writers stopped before freezing the metadata repair target.')
            return
        time.sleep(2)
    raise ValueError('Legacy chain writers did not stop; metadata migration blocked')


def migrate(a):
    ca_config(a)
    deadline=time.monotonic()+180
    while time.monotonic()<deadline:
        pods=value(kc(a,'get','pods','-n','postgres','-l','cnpg.io/cluster=aggro-pg,cnpg.io/instanceRole=primary','-o','json'))['items']
        if len(pods)==1:
            check=run(kc(a,'exec','-n','postgres',pods[0]['metadata']['name'],'-c','postgres','--','psql','-U','postgres','-d','aggro','-At','-c',"SELECT count(*) FROM pg_roles WHERE rolname IN ('aggro_api','aggro_indexer','aggro_authorizer') AND rolcanlogin AND NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole"),check=False)
            if check.returncode==0 and check.stdout.strip()=='3': break
        time.sleep(3)
    else: raise ValueError('Scoped managed database roles are not ready for baseline grants')
    metadata_cutover_fence(a)
    name='migrate-'+a.version.replace('.','-')+'-'+str(int(time.time()))
    apply(a,[resources.migration(a,name)])
    wait_job(a,name)
    print('Migrations completed: '+name)


def migration_checksums(a,cluster='aggro-pg'):
    pods=value(kc(a,'get','pods','-n','postgres','-l','cnpg.io/cluster='+cluster+',cnpg.io/instanceRole=primary','-o','json'))['items']
    if len(pods)!=1: raise ValueError('Database primary unavailable')
    result=run(kc(a,'exec','-n','postgres',pods[0]['metadata']['name'],'-c','postgres','--','psql','-U','postgres','-d','aggro','-At','-c','SELECT id || chr(9) || checksum FROM schema_migrations ORDER BY id'))
    rows=[line.split('\t',1) for line in result.stdout.splitlines()]
    if not rows or any(len(row)!=2 or not all(row) for row in rows): raise ValueError('Database migration ledger unavailable')
    installed=dict(rows)
    if len(installed)!=len(rows): raise ValueError('Database migration ledger has duplicate IDs')
    return installed


def schema_fingerprint(installed):
    return digest(json.dumps(installed,sort_keys=True,separators=(',',':')))


def restored_schema_fingerprint(a,cluster):
    restored=migration_checksums(a,cluster)
    current=migration_checksums(a)
    if restored!=current: raise ValueError('Restored migration schema differs from the current primary; run a fresh restore-check')
    return schema_fingerprint(current)


def require_restore(a):
    proof=value(kc(a,'get','configmap','verified-restore','-n','postgres','-o','json'))['data']
    current=value(kc(a,'get','cluster','aggro-pg','-n','postgres','-o','json'))['metadata']['uid']
    if proof.get('sourceUID')!=current: raise ValueError('Restore verification belongs to another database; run make restore-check before backfill')
    expected=schema_fingerprint(migration_checksums(a))
    if proof.get('schemaSHA256')!=expected: raise ValueError('Restore verification does not cover the current migration schema; run make restore-check before backfill')


def schema_compatible(a,record):
    # No SQL reversal. Require the exact migration set and checksums recorded for this image.
    installed=migration_checksums(a)
    if set(installed)!=set(filename.removesuffix('.sql') for filename in record['migrations']): raise ValueError('Installed schema differs from this release; compatibility must be established before rollback')
    for filename,checksum in record['migrations'].items():
        migration=filename.removesuffix('.sql')
        if installed.get(migration)!=checksum: raise ValueError('Image schema compatibility not established for '+migration)


def backup_check(a):
    timeout=getattr(a,'backup_timeout_seconds',7200)
    if not isinstance(timeout,int) or isinstance(timeout,bool) or not 0<timeout<=86400:
        raise ValueError('BACKUP_TIMEOUT_SECONDS must be a positive integer at most 86400')
    verify_context(a)
    name='operator-backup-'+str(int(time.time()))
    apply(a,[resources.obj('Backup',name,'postgres',api='postgresql.cnpg.io/v1',spec={'cluster':{'name':'aggro-pg'},'method':'plugin','pluginConfiguration':{'name':'barman-cloud.cloudnative-pg.io'}})])
    # The Backup API reports a phase, not a complete condition.
    print(f'Backup started: {name}; {timeout}s deadline',flush=True)
    deadline=time.monotonic()+timeout
    while time.monotonic()<deadline:
        phase=value(kc(a,'get','backup',name,'-n','postgres','-o','json')).get('status',{}).get('phase')
        if phase=='completed': print('Backup verified: '+name); return name
        if phase=='failed': raise ValueError('Backup failed; inspect the Backup and plugin events')
        time.sleep(5)
    raise ValueError(f'Backup {name} did not finish before the {timeout}s operator deadline; inspect this Backup before starting another')


def cleanup_restore(a,name,run_id,created_uid=None):
    # Only the random, marked Cluster created by this invocation is eligible.
    if not re.fullmatch(r'aggro-restore-[0-9]+-[a-f0-9]{8}',name) or not re.fullmatch(r'[a-f0-9]{32}',run_id) or name.rsplit('-',1)[-1]!=run_id[:8]:
        raise ValueError('Invalid temporary restore identity')
    deadline=time.monotonic()+180
    def budget():
        left=deadline-time.monotonic()
        if left<=0: raise RuntimeError('Temporary restore cleanup timed out; inspect '+name+' and its recovery volumes')
        return min(30,left)
    def execute(*args,**kwargs): return run(kc(a,*args),timeout=budget(),**kwargs)
    def read(*args): return value(kc(a,*args),timeout=budget())
    observed=execute('get','cluster',name,'-n','postgres','--ignore-not-found','-o','json').stdout.strip()
    if observed:
        cluster=json.loads(observed)
        metadata=cluster['metadata']
        if metadata.get('name')!=name or metadata.get('namespace')!='postgres' or metadata.get('labels',{}).get('aggro.pro/restore-run')!=run_id or not metadata.get('uid') or created_uid is not None and metadata['uid']!=created_uid:
            raise ValueError('Temporary restore identity differs; refusing cleanup')
        # If create's response was lost, the full random run marker identifies
        # its outcome. A known created UID must match, including before GET.
        uid=metadata['uid']
        claims=read('get','pvc','-n','postgres','-l','cnpg.io/cluster='+name,'-o','json')['items']
        for claim in claims:
            if not any(owner.get('kind')=='Cluster' and owner.get('uid')==uid for owner in claim['metadata'].get('ownerReferences',[])):
                raise ValueError('Recovery PVC ownership differs; refusing cleanup')
            volume=claim.get('spec',{}).get('volumeName')
            if volume:
                pv=read('get','pv',volume,'-o','json')
                reference=pv['spec'].get('claimRef',{})
                if reference.get('uid')!=claim['metadata']['uid'] or reference.get('namespace')!='postgres' or pv['spec'].get('persistentVolumeReclaimPolicy')!='Delete':
                    raise ValueError('Recovery volume ownership/reclaim policy differs; refusing cleanup')
        # UID precondition prevents deleting a replacement with the same name.
        options={'apiVersion':'v1','kind':'DeleteOptions','propagationPolicy':'Background','preconditions':{'uid':uid}}
        try:
            execute('delete','--raw','/apis/postgresql.cnpg.io/v1/namespaces/postgres/clusters/'+name,'-f','-',data=json.dumps(options))
        except RuntimeError:
            # A failed client response does not establish whether DELETE took
            # effect. Continue only after observing absence or the same UID
            # already deleting; never accept/retry deletion of a replacement.
            after=execute('get','cluster',name,'-n','postgres','--ignore-not-found','-o','json').stdout.strip()
            if after:
                metadata=json.loads(after)['metadata']
                if metadata.get('uid')!=uid: raise ValueError('Temporary restore was replaced; refusing cleanup') from None
                if not metadata.get('deletionTimestamp'): raise RuntimeError('Temporary restore deletion failed; inspect '+name) from None
    # Observe late PV provisioning and already absent Clusters too. These reads
    # cannot delete unrelated volumes; normal owner GC and CSI reclaim do that.
    while True:
        remaining=execute('get','cluster',name,'-n','postgres','--ignore-not-found','-o','name').stdout.strip()
        dependents=read('get','pods,pvc','-n','postgres','-l','cnpg.io/cluster='+name,'-o','json')['items']
        disks=[pv for pv in read('get','pv','-o','json')['items'] if pv.get('spec',{}).get('claimRef',{}).get('namespace')=='postgres' and pv['spec']['claimRef'].get('name','').startswith(name+'-')]
        if not remaining and not dependents and not disks: break
        time.sleep(min(2,budget()))
    member=f'serviceAccount:{a.project}.svc.id.goog[postgres/{name}]'
    identity=f'aggro-pg-restore@{a.project}.iam.gserviceaccount.com'
    policy=value(gc(a,'iam','service-accounts','get-iam-policy',identity,'--format=json'),timeout=budget())
    if any(binding.get('role')=='roles/iam.workloadIdentityUser' and not binding.get('condition') and member in binding.get('members',[]) for binding in policy.get('bindings',[])):
        run(gc(a,'iam','service-accounts','remove-iam-policy-binding',identity,'--member',member,'--role','roles/iam.workloadIdentityUser','--condition=None'),timeout=budget())
    print('Temporary restore cluster, volumes and identity binding removed: '+name)


def restore_timeout_seconds(a):
    timeout=getattr(a,'restore_timeout_seconds',3600)
    if not isinstance(timeout,int) or isinstance(timeout,bool) or not 0<timeout<=86400:
        raise ValueError('RESTORE_TIMEOUT_SECONDS must be a positive integer at most 86400')
    return timeout


def restore_check(a):
    timeout=restore_timeout_seconds(a)
    verify_context(a)
    backup=backup_check(a)
    run_id=uuid.uuid4().hex
    name='aggro-restore-'+str(int(time.time()))+'-'+run_id[:8]
    created_uid=None
    print('Temporary restore (automatically removed on exit): '+name,flush=True)
    try:
        run(gc(a,'iam','service-accounts','add-iam-policy-binding',f'aggro-pg-restore@{a.project}.iam.gserviceaccount.com','--member',f'serviceAccount:{a.project}.svc.id.goog[postgres/{name}]','--role','roles/iam.workloadIdentityUser'))
        cluster=resources.restore(a,name)
        cluster['metadata']['labels']={'aggro.pro/restore-run':run_id}
        # Creation must never overwrite an existing recovery or primary Cluster.
        created=json.loads(run(kc(a,'create','-f','-','-o','json'),data=json.dumps(cluster)).stdout)
        created_uid=created['metadata']['uid']
        run(kc(a,'wait','--for=condition=Ready','cluster/'+name,'-n','postgres',f'--timeout={timeout}s'))
        pods=value(kc(a,'get','pods','-n','postgres','-l','cnpg.io/cluster='+name+',cnpg.io/instanceRole=primary','-o','json'))['items']
        if len(pods)!=1: raise ValueError('Restore primary missing')
        query="SELECT current_setting('server_version_num')::integer / 10000, (SELECT count(*) FROM schema_migrations), (SELECT count(*) FROM assets), (SELECT count(*) FROM listings)"
        result=run(kc(a,'exec','-n','postgres',pods[0]['metadata']['name'],'-c','postgres','--','psql','-U','postgres','-d','aggro','-At','-c',query)).stdout.strip()
        fields=result.split('|')
        if len(fields)!=4 or fields[0]!='16' or int(fields[1])<1: raise ValueError('Restored database schema/version check failed')
        fingerprint=restored_schema_fingerprint(a,name)
        source=value(kc(a,'get','cluster','aggro-pg','-n','postgres','-o','json'))['metadata']['uid']
        apply(a,[resources.obj('ConfigMap','verified-restore','postgres',data={'schemaSHA256':fingerprint,'sourceUID':source,'backup':backup,'restoredCluster':name,'verifiedAt':str(int(time.time())),'result':result})])
    finally:
        # Success and failure both release billable copies; durable backup and
        # proof remain. Hard interruption still requires manual cleanup.
        cleanup_restore(a,name,run_id,created_uid)
    print('Restore verified; proof recorded in verified-restore: '+name)


def configure_webhook_firewall(a):
    cluster=value(gc(a,'container','clusters','describe',a.cluster,'--region',a.region,'--format=json'))
    rules=value(gc(a,'compute','firewall-rules','list','--filter',f'network:aggro AND name~^gke-{a.cluster}-','--format=json'))
    network=f'projects/{a.project}/global/networks/aggro'
    subnet_id=f'projects/{a.project}/regions/{a.region}/subnetworks/aggro'
    def identity(raw, expected):
        return raw in {expected, 'https://www.googleapis.com/compute/v1/'+expected, 'aggro'}
    if not identity(cluster.get('network'),network) or not identity(cluster.get('subnetwork'),subnet_id): raise ValueError('Cluster network differs')
    if any(not isinstance(r.get('name'),str) for r in rules): raise ValueError('Invalid firewall rule identity')
    def matches_network(r):
        return identity(r.get('network'),network) and r.get('direction')=='INGRESS'
    def permits_webhook(r):
        try:
            for protocol in r.get('allowed',[]):
                if protocol.get('IPProtocol')!='tcp': continue
                ports=protocol.get('ports',['0-65535'])
                if not isinstance(ports,list): return False
                for port in ports:
                    if not isinstance(port,str) or not re.fullmatch(r'[0-9]+(?:-[0-9]+)?',port): return False
                    bounds=list(map(int,port.split('-')))
                    lo,hi=(bounds[0],bounds[-1])
                    if not 0<=lo<=hi<=65535: return False
                    if lo<=9443<=hi: return True
        except (TypeError,ValueError,AttributeError): return False
        return False
    masters=[r for r in rules if r['name'].endswith('-master')]
    if not masters:
        # PSC clusters have no peered master CIDR or -master firewall rule.
        # Their in-cluster proxy path is already covered by the node subnet
        # rule. Verify that exact private subnet/tag/port boundary rather than
        # opening an invented control-plane range.
        private=cluster.get('privateClusterConfig',{})
        endpoint=private.get('privateEndpoint')
        subnet=value(gc(a,'compute','networks','subnets','describe','aggro','--region',a.region,'--format=json'))
        if not identity(subnet.get('network'),network) or not identity(subnet.get('selfLink'),subnet_id) or private.get('masterIpv4CidrBlock') or not endpoint or ipaddress.ip_address(endpoint) not in ipaddress.ip_network(subnet['ipCidrRange']):
            raise ValueError('Cannot verify the PSC control-plane network')
        vms=[r for r in rules if r['name'].endswith('-vms') and r.get('sourceRanges')==[subnet['ipCidrRange']] and r.get('targetTags') and not r.get('disabled') and matches_network(r)]
        if len(vms)!=1 or not permits_webhook(vms[0]):
            raise ValueError('PSC node subnet firewall does not permit the operator webhook')
        return
    if len(masters)!=1 or not masters[0].get('targetTags') or not masters[0].get('sourceRanges') or masters[0].get('disabled') or not matches_network(masters[0]) or masters[0]['sourceRanges'] != [cluster.get('privateClusterConfig',{}).get('masterIpv4CidrBlock')]:
        raise ValueError('Cannot establish scoped private-cluster webhook firewall identity')
    rule='aggro-control-plane-webhooks'
    existing=run(gc(a,'compute','firewall-rules','describe',rule,'--format=json'),check=False)
    if not existing.returncode:
        current=json.loads(existing.stdout)
        if not matches_network(current):
            raise ValueError('Existing webhook firewall identity differs')
    action='create' if existing.returncode else 'update'
    flags=['--network=aggro','--direction=INGRESS'] if action=='create' else []
    run(gc(a,'compute','firewall-rules',action,rule,*flags,'--no-disabled','--allow=tcp:9443','--source-ranges',','.join(masters[0]['sourceRanges']),'--target-tags',','.join(masters[0]['targetTags'])))


def bootstrap(a):
    for service in ['container.googleapis.com','artifactregistry.googleapis.com','iamcredentials.googleapis.com','storage.googleapis.com','certificatemanager.googleapis.com']:
        run(gc(a,'services','enable',service))
    # Private nodes need explicit outbound NAT to reach managed chain providers.
    if run(gc(a,'compute','networks','describe','aggro','--format=json'),check=False).returncode:
        run(gc(a,'compute','networks','create','aggro','--subnet-mode=custom'))
    if run(gc(a,'compute','networks','subnets','describe','aggro','--region',a.region,'--format=json'),check=False).returncode:
        run(gc(a,'compute','networks','subnets','create','aggro','--network=aggro','--region',a.region,'--range=10.60.0.0/20','--secondary-range=pods=10.64.0.0/14,services=10.68.0.0/20','--enable-private-ip-google-access'))
    if run(gc(a,'compute','routers','describe','aggro','--region',a.region,'--format=json'),check=False).returncode:
        run(gc(a,'compute','routers','create','aggro','--network=aggro','--region',a.region))
    if run(gc(a,'compute','routers','nats','describe','aggro','--router=aggro','--region',a.region,'--format=json'),check=False).returncode:
        run(gc(a,'compute','routers','nats','create','aggro','--router=aggro','--region',a.region,'--nat-all-subnet-ip-ranges','--auto-allocate-nat-external-ips'))
    existing=run(gc(a,'container','clusters','describe',a.cluster,'--region',a.region,'--format=json'),check=False)
    if existing.returncode:
        run(gc(a,'container','clusters','create-auto',a.cluster,'--region',a.region,'--release-channel=regular','--enable-private-nodes','--network=aggro','--subnetwork=aggro','--cluster-secondary-range-name=pods','--services-secondary-range-name=services'))
    run(gc(a,'container','clusters','update',a.cluster,'--region',a.region,'--gateway-api=standard'))
    configure_webhook_firewall(a)
    for name in ['aggro-media','aggro-pg-backup','aggro-pg-restore']:
        email=f'{name}@{a.project}.iam.gserviceaccount.com'
        if run(gc(a,'iam','service-accounts','describe',email),check=False).returncode: run(gc(a,'iam','service-accounts','create',name))
    for bucket,account,ksa,role in [(a.media_bucket,'aggro-media','public/api','roles/storage.objectUser'),(a.backup_bucket,'aggro-pg-backup','postgres/aggro-pg','roles/storage.objectAdmin')]:
        uri='gs://'+bucket
        if run(gc(a,'storage','buckets','describe',uri,'--format=json'),check=False).returncode:
            run(gc(a,'storage','buckets','create',uri,'--location',a.region,'--uniform-bucket-level-access','--public-access-prevention'))
        run(gc(a,'storage','buckets','update',uri,'--uniform-bucket-level-access','--public-access-prevention'))
        run(gc(a,'storage','buckets','add-iam-policy-binding',uri,'--member',f'serviceAccount:{account}@{a.project}.iam.gserviceaccount.com','--role',role))
        run(gc(a,'iam','service-accounts','add-iam-policy-binding',f'{account}@{a.project}.iam.gserviceaccount.com','--member',f'serviceAccount:{a.project}.svc.id.goog[{ksa}]','--role','roles/iam.workloadIdentityUser'))
    run(gc(a,'storage','buckets','add-iam-policy-binding','gs://'+a.backup_bucket,'--member',f'serviceAccount:aggro-pg-restore@{a.project}.iam.gserviceaccount.com','--role','roles/storage.objectViewer'))
    # Barman checks bucket existence before object I/O. Object roles omit
    # storage.buckets.get, so grant metadata read only on this backup bucket.
    for account in ['aggro-pg-backup','aggro-pg-restore']:
        run(gc(a,'storage','buckets','add-iam-policy-binding','gs://'+a.backup_bucket,'--member',f'serviceAccount:{account}@{a.project}.iam.gserviceaccount.com','--role','roles/storage.legacyBucketReader'))
    run(gc(a,'artifacts','repositories','update',a.registry.rsplit('/',1)[1],'--location',a.region,'--immutable-tags'))
    if run(gc(a,'compute','addresses','describe','aggro-api','--global','--format=json'),check=False).returncode: run(gc(a,'compute','addresses','create','aggro-api','--global'))
    # DNS authorization can be created before the API certificate becomes active.
    if run(gc(a,'certificate-manager','dns-authorizations','describe','aggro-api','--location=global','--format=json'),check=False).returncode:
        run(gc(a,'certificate-manager','dns-authorizations','create','aggro-api','--domain',a.api_host,'--location=global'))
    if run(gc(a,'certificate-manager','certificates','describe','aggro-api','--location=global','--format=json'),check=False).returncode:
        run(gc(a,'certificate-manager','certificates','create','aggro-api','--domains',a.api_host,'--dns-authorizations=aggro-api','--location=global'))
    if run(gc(a,'certificate-manager','maps','describe','aggro-api','--location=global','--format=json'),check=False).returncode:
        run(gc(a,'certificate-manager','maps','create','aggro-api','--location=global'))
    if run(gc(a,'certificate-manager','maps','entries','describe','aggro-api','--map=aggro-api','--location=global','--format=json'),check=False).returncode:
        run(gc(a,'certificate-manager','maps','entries','create','aggro-api','--map=aggro-api','--hostname',a.api_host,'--certificates=aggro-api','--location=global'))
    print('Infrastructure provisioned. DNS records needed:')
    dns=value(gc(a,'certificate-manager','dns-authorizations','describe','aggro-api','--location=global','--format=json'))['dnsResourceRecord']
    address=value(gc(a,'compute','addresses','describe','aggro-api','--global','--format=json'))['address']
    print(json.dumps({'apiARecord':{'name':a.api_host,'address':address},'certificateAuthorization':dns},indent=2))


def client_operator_manifest(a):
    # A local no-op patch parses unknown CRDs without API discovery. Client
    # dry-run create still REST-maps GVKs and fails before fresh CRDs exist.
    rendered=run(kc(a,'patch','--local','--type=merge','-p','{}','-f',f'https://github.com/cloudnative-pg/plugin-barman-cloud/releases/download/v{BARMAN}/manifest.yaml','-o','json'))
    return operator_resources.parse_manifest(rendered.stdout)


def existing_barman_deployment(a):
    # Missing Deployment/namespace is expected during a fresh installation.
    # --ignore-not-found leaves forbidden, transport and other API errors fatal.
    current=run(kc(a,'get','deployment/barman-cloud','-n','cnpg-system','--ignore-not-found','-o','json'),timeout=30).stdout
    return json.loads(current) if current.strip() else None


def install_operators(a, profile, include_cnpg=False):
    # Local rendering never queries discovery or creates resources.
    # Prepare and validate the upstream shape before Helm or apply can mutate.
    manifest=client_operator_manifest(a)
    manifest=operator_resources.barman_manifest(manifest,profile)
    values=operator_resources.helm_values(profile)
    run(['helm','upgrade','--install','cert-manager','oci://quay.io/jetstack/charts/cert-manager','--kube-context',a.context,'--namespace','cert-manager','--create-namespace','--version','v'+CERT_MANAGER,'--reset-values','--set','crds.enabled=true','--set','global.leaderElection.namespace=cert-manager','--values','-','--wait','--timeout','10m'],data=json.dumps(values))
    if include_cnpg:
        run(kc(a,'apply','--server-side','-f',f'https://raw.githubusercontent.com/cloudnative-pg/cloudnative-pg/release-{CNPG.rsplit(".",1)[0]}/releases/cnpg-{CNPG}.yaml'))
        run(kc(a,'rollout','status','deployment/cnpg-controller-manager','-n','cnpg-system','--timeout=600s'))
    # Omitted limits owned by other field managers survive server-side apply.
    # Reconcile before apply: retained low limits could reject desired requests.
    # Change only this resource block, with atomic identity/version guards.
    deployment=existing_barman_deployment(a)
    resource_patch=operator_resources.barman_resource_patch(deployment,profile) if deployment is not None else []
    if resource_patch:
        run(kc(a,'patch','deployment/barman-cloud','-n','cnpg-system','--type=json','-p',json.dumps(resource_patch)),timeout=30)
    run(kc(a,'apply','--server-side','-f','-'),data=json.dumps(manifest))
    run(kc(a,'rollout','status','deployment/barman-cloud','-n','cnpg-system','--timeout=600s'))



def console_release_file(a):
    return release_file(a).with_name('console-'+a.version+'.json')


def console_image_reference(a):
    record=json.loads(console_release_file(a).read_text())
    if any(record.get(k)!=getattr(a,k) for k in ['project','region','cluster','console_host','console_namespaces','console_ogmios_cidrs']):
        raise ValueError('Console release configuration differs from the immutable record')
    image=record.get('images',{}).get('admin-console','')
    if not isinstance(image,str) or not re.fullmatch(re.escape(a.registry+'/admin-console')+r'@sha256:[a-f0-9]{64}',image):
        raise ValueError('Console image must be an immutable admin-console digest')
    a.console_image=image
    return record


def console_source_checksums(root=None):
    root=ROOT if root is None else root
    result=backend_source_checksums(root)
    for relative in ['apps/console','patches','package.json','pnpm-lock.yaml','pnpm-workspace.yaml','tsconfig.base.json']:
        source=root/relative
        if not source.exists(): raise ValueError('Console build input missing: '+relative)
        if source.is_symlink(): raise ValueError('Console build input cannot be a symlink')
        paths=source.rglob('*') if source.is_dir() else [source]
        for path in paths:
            if any(part in {'node_modules','dist','.git','.next'} or part.startswith('.env') for part in path.relative_to(root).parts): continue
            if path.is_symlink(): raise ValueError('Console build input cannot contain symlinks')
            if path.is_file(): result[str(path.relative_to(root))]=hashlib.sha256(path.read_bytes()).hexdigest()
    return result


def console_publish(a, push):
    path=console_release_file(a)
    if push and path.exists(): raise ValueError('Immutable console release record already exists')
    if a.platform not in ['linux/amd64','linux/arm64'] or set(a.platforms.split(','))!={'linux/amd64','linux/arm64'}: raise ValueError('Use amd64/arm64; published releases must contain both')
    if not 0<a.build_timeout_seconds<=86400: raise ValueError('Invalid build timeout')
    resources.console_infrastructure(a)  # validate namespace and network allowlists before side effects
    if push and not a.console_ogmios_cidrs: raise ValueError('CONSOLE_OGMIOS_CIDRS is required for a deployable console release')
    docker_build_preflight()
    ref=a.registry+'/admin-console:'+a.version
    if push:
        probe=run(gc(a,'artifacts','docker','images','describe',ref,'--format=json'),check=False,timeout=REGISTRY_TIMEOUT)
        if probe.returncode==0: raise ValueError('Published console version exists; choose a new immutable VERSION')
        if not registry_image_missing(probe): raise RuntimeError('Unable to verify console tag availability')
        run(gc(a,'auth','configure-docker',a.registry.split('/')[0]),timeout=REGISTRY_TIMEOUT)
    source=console_source_checksums()
    logs=build_log_dir('console-'+a.version)
    with tempfile.TemporaryDirectory(prefix='aggro-console-build-') as temporary:
        context=Path(temporary)
        for relative in ['backend','apps/console','patches']:
            shutil.copytree(ROOT/relative,context/relative,ignore=shutil.ignore_patterns('node_modules','dist','.git','.env*','*.pem','*.key'))
        for relative in ['package.json','pnpm-lock.yaml','pnpm-workspace.yaml','tsconfig.base.json','.dockerignore']:
            if (ROOT/relative).exists(): shutil.copy2(ROOT/relative,context/relative)
        if console_source_checksums(context)!=source: raise ValueError('Console sources changed preparing image context')
        run_image_build(['docker','buildx','build','--progress=plain','--platform',a.platforms if push else a.platform,'--file',str(context/'backend/Dockerfile'),'--target','admin-console','--tag',ref,'--push' if push else '--load',str(context)],'admin-console',logs/'admin-console.log',a.build_timeout_seconds,pushed=push)
    if console_source_checksums()!=source: raise ValueError('Console sources changed during build; use a stable tree')
    if not push: return
    immutable=value(gc(a,'artifacts','docker','images','describe',ref,'--format=json'),timeout=REGISTRY_TIMEOUT)['image_summary']['digest']
    if not isinstance(immutable,str) or not re.fullmatch(r'sha256:[a-f0-9]{64}',immutable): raise ValueError('Invalid registry console digest')
    record={k:getattr(a,k) for k in ['version','project','region','cluster','console_host','console_namespaces','console_ogmios_cidrs']}
    record.update(images={'admin-console':a.registry+'/admin-console@'+immutable},sourceSHA256=digest(json.dumps(source,sort_keys=True)),migrations={Path(name).name:checksum for name,checksum in source.items() if name.startswith('backend/migrations/') and name.endswith('.sql') and len(Path(name).parts)==3})
    path.parent.mkdir(parents=True,exist_ok=True)
    # Exclusive creation preserves immutable records across retries and concurrent operators.
    with path.open('x') as output: output.write(json.dumps(record,indent=2)+'\n')
    print('Published immutable console record '+str(path.relative_to(ROOT)))


def console_secret(a):
    verify_context(a)
    env=read_env(a.env_file)
    required=['CONSOLE_PASSWORD_HASH','DB_CONSOLE_WEB_PASSWORD','DB_CONSOLE_COLLECTOR_PASSWORD','OGMIOS_URL']
    if any(not env.get(k) for k in required): raise ValueError('Missing console password hash, database credentials or fixed Ogmios URL')
    if not env['CONSOLE_PASSWORD_HASH'].startswith('$argon2id$v=19$'): raise ValueError('Generate CONSOLE_PASSWORD_HASH using console-password-hash')
    passwords=[env[key] for key in ['DB_CONSOLE_WEB_PASSWORD','DB_CONSOLE_COLLECTOR_PASSWORD']]
    if any(password in {v for k,v in env.items() if k.startswith('DB_') and k not in ['DB_CONSOLE_WEB_PASSWORD','DB_CONSOLE_COLLECTOR_PASSWORD']} for password in passwords): raise ValueError('Console credentials must differ from backend database roles')
    if len(set(passwords))!=2 or any(len(password)<24 for password in passwords): raise ValueError('Console database passwords must be distinct and at least 24 characters')
    from urllib.parse import urlparse
    endpoint=urlparse(env['OGMIOS_URL'])
    try: port=endpoint.port
    except ValueError: raise ValueError('Console Ogmios URL must use HTTPS port 443') from None
    if port not in [None,443]: raise ValueError('Console Ogmios URL must use HTTPS port 443')
    if endpoint.scheme!='https' or not endpoint.hostname or endpoint.username or endpoint.password or endpoint.query or endpoint.fragment:
        raise ValueError('Console Ogmios URL must be a fixed HTTPS origin/path without credentials or query')
    objects=[resources.console_infrastructure(a)[0]]
    for role in ['web','collector']:
        objects.append(resources.obj('Secret','aggro-db-console-'+role,'postgres',metadata={'name':'aggro-db-console-'+role,'labels':{'cnpg.io/reload':'true'}},type='kubernetes.io/basic-auth',stringData={'username':'aggro_console_'+role,'password':env['DB_CONSOLE_'+role.upper()+'_PASSWORD']}))
        command='admin' if role=='web' else 'admin-collector'
        data={'DATABASE_URL':'postgresql://aggro_console_'+role+':'+quote(env['DB_CONSOLE_'+role.upper()+'_PASSWORD'],safe='')+'@aggro-pooler.postgres.svc:5432/aggro'}
        if role=='web': data['CONSOLE_PASSWORD_HASH']=env['CONSOLE_PASSWORD_HASH']
        else: data.update({key:env[key] for key in ['OGMIOS_URL','OGMIOS_API_KEY'] if env.get(key)})
        objects.append(resources.obj('Secret','backend-'+command,'console',stringData=data))
    apply(a,objects,private=True)
    for command in ['admin','admin-collector']:
        data=next(o['stringData'] for o in objects if o['metadata']['name']=='backend-'+command)
        current=json.loads(run(kc(a,'get','secret','backend-'+command,'-n','console','-o','json'),private=True).stdout)
        # Replacement always runs, even before first rollout, to revoke old fields.
        body=resources.obj('Secret','backend-'+command,'console',type='Opaque',data={k:base64.b64encode(v.encode()).decode() for k,v in data.items()})
        body['metadata']['resourceVersion']=current['metadata']['resourceVersion']
        run(kc(a,'replace','-f','-'),data=json.dumps(body),private=True)
        if run(kc(a,'get','deployment',command,'-n','console','-o','name'),check=False).returncode==0:
            # Replacement removes previously injected keys; avoid stale provider/IAM credentials.
            run(kc(a,'patch','deployment',command,'-n','console','--type=merge','-p',json.dumps({'spec':{'template':{'metadata':{'annotations':{'aggro.pro/secret-revision':digest(json.dumps(data,sort_keys=True))}}}}})))
    print('Console credentials applied only to their designated roles and workloads.')


def console_database_roles(a):
    # JSON patch preserves existing roles and gives normal SSA infra no ownership
    # of the optional console entries. Guard against concurrent cluster changes.
    cluster=value(kc(a,'get','cluster','aggro-pg','-n','postgres','-o','json'))
    roles=cluster.get('spec',{}).get('managed',{}).get('roles',[])
    edits=[{'op':'test','path':'/metadata/resourceVersion','value':cluster['metadata']['resourceVersion']}]
    for role in ['web','collector']:
        name='aggro_console_'+role
        expected={'name':name,'ensure':'present','login':True,'superuser':False,'createdb':False,'createrole':False,'passwordSecret':{'name':'aggro-db-console-'+role}}
        index=next((i for i,item in enumerate(roles) if item.get('name')==name),None)
        if index is None: edits.append({'op':'add','path':'/spec/managed/roles/-','value':expected})
        elif roles[index]!=expected: edits.append({'op':'replace','path':'/spec/managed/roles/'+str(index),'value':expected})
    if len(edits)>1: run(kc(a,'patch','cluster','aggro-pg','-n','postgres','--type=json','-p',json.dumps(edits)))


def console_bootstrap(a):
    # Explicit console-only target; never reached by infra-bootstrap/deploy-infra.
    for kind, name, args in [
        ('dns-authorizations','aggro-console',['--domain',a.console_host]),
        ('certificates','aggro-console',['--domains',a.console_host,'--dns-authorizations=aggro-console'])]:
        if run(gc(a,'certificate-manager',kind,'describe',name,'--location=global','--format=json'),check=False).returncode:
            run(gc(a,'certificate-manager',kind,'create',name,*args,'--location=global'))
    if run(gc(a,'certificate-manager','maps','entries','describe','aggro-console','--map=aggro-api','--location=global','--format=json'),check=False).returncode:
        run(gc(a,'certificate-manager','maps','entries','create','aggro-console','--map=aggro-api','--hostname',a.console_host,'--certificates=aggro-console','--location=global'))
    print(json.dumps(value(gc(a,'certificate-manager','dns-authorizations','describe','aggro-console','--location=global','--format=json'))['dnsResourceRecord'],indent=2))


def console_diagnostic_binding(a):
    # This privileged fixed SQL runs only during an explicitly requested console migration.
    pods=value(kc(a,'get','pods','-n','postgres','-l','cnpg.io/cluster=aggro-pg,cnpg.io/instanceRole=primary','-o','json'))['items']
    if len(pods)!=1: raise ValueError('Expected one primary for console diagnostic binding')
    sql=(ROOT/'deploy/gke/console-diagnostics.sql').read_text()
    run(kc(a,'exec','-i','-n','postgres',pods[0]['metadata']['name'],'-c','postgres','--','psql','-v','ON_ERROR_STOP=1','-U','postgres','-d','aggro'),data=sql)


def console_prepare_indexes(a):
    # Fixed reviewed DDL only; never accept identifiers or SQL from the browser.
    pods=value(kc(a,'get','pods','-n','postgres','-l','cnpg.io/cluster=aggro-pg,cnpg.io/instanceRole=primary','-o','json'))['items']
    if len(pods)!=1: raise ValueError('Expected one primary for console index preparation')
    sql=(ROOT/'deploy/gke/console-indexes.sql').read_text()
    run(kc(a,'exec','-i','-n','postgres',pods[0]['metadata']['name'],'-c','postgres','--','psql','-X','-v','ON_ERROR_STOP=1','-U','postgres','-d','aggro'),data=sql)


def console_execute(a):
    c=a.command
    resources.console_infrastructure(a)
    if c in ['console-image-build','console-image-push','console-release']:
        return console_publish(a,c!='console-image-build')
    if c=='console-secrets': return console_secret(a)
    if c=='console-bootstrap':
        verify_context(a);return console_bootstrap(a)
    record=console_image_reference(a)
    if c=='console-render':
        print(json.dumps({'apiVersion':'v1','kind':'List','items':resources.console_infrastructure(a)+[resources.console_gateway(a)]+resources.console_applications(a)},indent=2));return
    verify_context(a)
    if not a.console_ogmios_cidrs: raise ValueError('CONSOLE_OGMIOS_CIDRS is required; collector has no generic internet egress')
    if c=='console-infra':
        apply(a,resources.console_infrastructure(a))
        console_database_roles(a)
        body=json.dumps(resources.console_gateway(a))
        run(kc(a,'apply','--server-side','--field-manager=aggro-console','-f','-'),data=body)
        ca_config(a,('console',));return
    if c=='console-migrate':
        deadline=time.monotonic()+180
        while time.monotonic()<deadline:
            pods=value(kc(a,'get','pods','-n','postgres','-l','cnpg.io/cluster=aggro-pg,cnpg.io/instanceRole=primary','-o','json'))['items']
            if len(pods)==1:
                check=run(kc(a,'exec','-n','postgres',pods[0]['metadata']['name'],'-c','postgres','--','psql','-U','postgres','-d','aggro','-At','-c',"SELECT count(*) FROM pg_roles WHERE rolname IN ('aggro_console_web','aggro_console_collector') AND rolcanlogin AND NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole"),check=False)
                if check.returncode==0 and check.stdout.strip()=='2': break
            time.sleep(3)
        else: raise ValueError('Console managed roles are not ready; run console-secrets and console-infra first')
        if any(name.startswith('019_console_') for name in record.get('migrations',{})):
            console_prepare_indexes(a)
        a.image=a.console_image;a.images={'public-api':a.console_image};a.console_migration=True
        migrate(a)
        name='console-grants-'+a.version.replace('.','-')+'-'+str(int(time.time()))
        job=resources.migration(a,name)
        job['spec']['template']['spec']['containers'][0]['args']=['console-grants']
        apply(a,[job]);wait_job(a,name)
        console_diagnostic_binding(a)
        return
    if c=='deploy-console':
        schema_compatible(a,record)
        ca_config(a,('console',))
        apply(a,resources.console_applications(a))
        for command in ['admin','admin-collector']:
            run(kc(a,'rollout','status','deployment/'+command,'-n','console','--timeout=600s'))
        print('Console workloads rolled out; authenticated browser and source freshness verification remain separate operator acceptance steps.')


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('command',choices=['console-render','console-bootstrap','console-infra','console-secrets','console-image-build','console-image-push','console-release','console-migrate','deploy-console','doctor','infra-plan','infra-bootstrap','gke-credentials','deploy-infra','deploy-operators','operator-resource-report','operator-lease-report','image-build','image-push','release','secrets','deploy','deploy-api','deploy-indexers','status','backup-check','restore-check','rollback','render','replay-start','replay-status','replay-verify','replay-resume','replay-cutover','replay-finish'])
    parser.add_argument('--operator-resource-profile',default=str(operator_resources.DEFAULT_PATH))
    parser.add_argument('--operator-previous-snapshot',dest='previous_json',default='')
    parser.add_argument('--replay-id',default='')
    parser.add_argument('--replay-slot',default='')
    parser.add_argument('--build-timeout-seconds',type=int,default=1800)
    parser.add_argument('--backup-timeout-seconds',type=int,default=7200)
    parser.add_argument('--restore-timeout-seconds',type=int,default=3600)
    parser.add_argument('--api-replicas',type=int,choices=(1,2),default=2)
    parser.add_argument('--pooler-instances',type=int,choices=(1,2),default=2)
    for name,default in {'console-host':'console.aggro.pro','console-namespaces':resources.CONSOLE_DEFAULT_NAMESPACES,'console-ogmios-cidrs':'','project':'ben-gcloud','region':'us-central1','cluster':'aggro','registry':'us-central1-docker.pkg.dev/ben-gcloud/nft-market','version':'','platform':'linux/arm64','platforms':'linux/amd64,linux/arm64','env-file':'deploy/gke/.env.local','api-host':'api.aggro.pro','storefront-host':'aggro.pro','media-bucket':'ben-gcloud-nft-market-media','backup-bucket':'ben-gcloud-nft-market-pg-backups','db-size':'200Gi','context':'gke_ben-gcloud_us-central1_aggro','release-path':'','gateway-ip':'','control-plane-cidr':'172.16.0.0/28'}.items(): parser.add_argument('--'+name,default=default)
    a=parser.parse_args();a.image='';a.contract_release=None
    # Reject an invalid recovery budget before any command can mutate resources.
    restore_timeout_seconds(a)
    for name in ['project','region','cluster','api_host','storefront_host','console_host','media_bucket','backup_bucket']:
        if not re.fullmatch(r'[a-z0-9][a-z0-9.-]*',getattr(a,name)): raise ValueError('Invalid deployment identifier '+name)
    if a.release_path:
        release=json.loads(Path(a.release_path).read_text())
        if release is not None:
            verify_contract_release(release)
            a.contract_release=json.dumps(release,separators=(',',':'))
    if a.command in REGISTRY_MUTATIONS and a.registry==RETENTION_PREFIX.rstrip('/'):
        expected=f'gke_{a.project}_{a.region}_{a.cluster}'
        if a.context != expected: raise ValueError('CONTEXT must explicitly match '+expected)
        with registry_lock(a.context,allow_missing=True,
                           command_runner=lambda argv,data=None: run(argv,data=data,private=True,timeout=30)) as lock:
            lock.check()
            _REGISTRY_LOCK_STATE.active=lock
            try:
                execute(a)
            finally:
                # Lease renewal/release commands use their own checks. Keep the
                # main-thread gate out of those paths, including exception exit.
                _REGISTRY_LOCK_STATE.active=None
            lock.check()
    else:
        execute(a)


# These commands publish images or change workload image references. One outer
# Lease avoids nested locks in migration/replay helpers and keeps the complete
# mutation serialized with scheduled pruning. Bootstrap and read-only/build
# commands continue to work before the cleaner has been installed.
REGISTRY_MUTATIONS=frozenset({'image-push','release','console-image-push','console-release',
    'deploy','deploy-api','deploy-indexers','rollback','deploy-console','console-migrate',
    'replay-start','replay-verify','replay-resume','replay-cutover','replay-finish'})


def execute(a):
    # Direct Python callers get the same validation before any cloud operation.
    resources.replica_counts(a)
    c=a.command
    if c.startswith('console-') or c=='deploy-console':
        return console_execute(a)
    if c=='doctor':
        missing=[name for name in ['go','docker','gcloud','kubectl','helm','python3','gke-gcloud-auth-plugin'] if not shutil.which(name)]
        print('Missing tools: '+', '.join(missing) if missing else 'Operator tools found')
        if shutil.which('docker'): run(['docker','info','--format','{{.ServerVersion}}'])
        if missing: raise ValueError('Install listed tooling before deployment')
    elif c=='infra-plan':
        print(json.dumps({'project':a.project,'cluster':a.cluster,'region':a.region,'autopilot':True,'namespaces':['public','cardano','postgres'],'privateBuckets':[a.media_bucket,a.backup_bucket],'postgres':{'instances':1,'version':16,'storage':a.db_size,'recoveryRetention':'14d'},'apiHost':a.api_host,'operatorPins':{'cnpg':CNPG,'barman':BARMAN,'certManager':CERT_MANAGER},'provisionsBillableResources':True},indent=2))
    elif c=='infra-bootstrap': bootstrap(a)
    elif c=='gke-credentials': run(gc(a,'container','clusters','get-credentials',a.cluster,'--region',a.region));verify_context(a);print('Verified '+a.context)
    elif c=='operator-resource-report':
        import operator_report
        verify_context(a)
        print(json.dumps(operator_report.collect(a,value),indent=2))
    elif c=='operator-lease-report':
        import operator_leases
        verify_context(a)
        print(json.dumps(operator_leases.collect(a,lambda argv: value(argv,timeout=30)),indent=2))
    elif c in ['deploy-infra','deploy-operators']:
        import replay
        profile=operator_resources.load_profile(a.operator_resource_profile)
        verify_context(a);replay.guard(sys.modules[__name__],a)
        install_operators(a,profile,include_cnpg=c=='deploy-infra')
        if c=='deploy-operators': return
        secret(a);apply(a,resources.infrastructure(a))
        run(kc(a,'wait','--for=condition=Ready','cluster/aggro-pg','-n','postgres','--timeout=1200s'));ca_config(a)
    elif c in ['image-build','image-push','release']:
        release_file(a)
        if a.platform not in ['linux/amd64','linux/arm64'] or set(a.platforms.split(','))!={'linux/amd64','linux/arm64'}: raise ValueError('Use amd64/arm64; published releases must contain both')
        if not 0<a.build_timeout_seconds<=86400: raise ValueError('BUILD_TIMEOUT_SECONDS must be a positive integer at most 86400')
        refs={service:a.registry+'/'+service+':'+a.version for service in IMAGE_SERVICES}
        docker_build_preflight()
        if c=='image-build':
            logs=build_log_dir(a.version)
            for service,ref in refs.items():
                run_image_build(['docker','buildx','build','--progress=plain','--platform',a.platform,'--file','backend/Dockerfile','--target',service,'--tag',ref,'--load','.'],service,logs/(service+'.log'),a.build_timeout_seconds)
                print('Built '+ref)
            return
        for ref in refs.values():
            probe=run(gc(a,'artifacts','docker','images','describe',ref,'--format=json'),check=False,timeout=REGISTRY_TIMEOUT)
            if probe.returncode==0: raise ValueError('Published service version exists; choose a new immutable VERSION')
            if not registry_image_missing(probe):
                raise RuntimeError('Unable to verify whether image tag exists; check registry access before publishing: '+ref)
        run(gc(a,'auth','configure-docker',a.registry.split('/')[0]),timeout=REGISTRY_TIMEOUT)
        before=embedded_checksums()
        source=backend_source_checksums()
        images={}
        logs=build_log_dir(a.version)
        # Each target uses the same private snapshot, so parallel editor work
        # cannot create a mixed-source release across separate Docker builds.
        with tempfile.TemporaryDirectory(prefix='aggro-service-build-') as temporary:
            context=Path(temporary)
            shutil.copytree(ROOT/'backend',context/'backend',ignore=CONTEXT_IGNORE)
            if (ROOT/'.dockerignore').exists(): shutil.copy2(ROOT/'.dockerignore',context/'.dockerignore')
            if backend_source_checksums(context)!=source: raise ValueError('Backend sources changed while preparing image context; publish again from a stable tree')
            for service,ref in refs.items():
                run_image_build(['docker','buildx','build','--progress=plain','--platform',a.platforms,'--file',str(context/'backend/Dockerfile'),'--target',service,'--tag',ref,'--push',str(context)],service,logs/(service+'.log'),a.build_timeout_seconds,pushed=True)
                try:
                    published=value(gc(a,'artifacts','docker','images','describe',ref,'--format=json'),timeout=REGISTRY_TIMEOUT)
                    immutable=published['image_summary']['digest']
                except (RuntimeError,KeyError,TypeError,ValueError) as error:
                    raise RuntimeError('Could not confirm published image digest; check all service tags in the registry before choosing a new version: '+ref) from error
                if not isinstance(immutable,str) or not re.fullmatch(r'sha256:[a-f0-9]{64}',immutable): raise ValueError('Registry did not return an immutable image digest; check all service tags before choosing a new version: '+ref)
                images[service]=a.registry+'/'+service+'@'+immutable
        if embedded_checksums()!=before: raise ValueError('Migration sources changed during image build; publish a new version from a stable tree')
        if backend_source_checksums()!=source: raise ValueError('Backend sources changed during image build; publish a new version from a stable tree')
        record={k:getattr(a,k) for k in ['version','project','region','cluster','api_host','storefront_host','media_bucket','backup_bucket']}
        record.update(embeddedSQL=before,backendSourceSHA256=digest(json.dumps(source,sort_keys=True)),images=images,migrations={path:checksum for path,checksum in before.items() if '/' not in path},contract_release=a.contract_release,operatorCommands=['replay-check'])
        path=release_file(a);path.parent.mkdir(parents=True,exist_ok=True)
        if path.exists() and json.loads(path.read_text())!=record: raise ValueError('Immutable release record already exists')
        path.write_text(json.dumps(record,indent=2)+'\n');print('Published immutable release record '+str(path.relative_to(ROOT)))
    elif c.startswith('replay-'):
        import replay
        verify_context(a);record=image_reference(a)
        replay.execute(sys.modules[__name__],a,record)
    elif c=='secrets':
        import replay
        verify_context(a);replay.guard(sys.modules[__name__],a);secret(a)
    elif c in ['deploy','deploy-api','deploy-indexers','rollback']:
        import replay
        verify_context(a);record=image_reference(a)
        replay.guard(sys.modules[__name__],a)
        if c=='deploy':
            secret(a)
            apply(a,[v for v in resources.infrastructure(a) if v['kind']=='ConfigMap'])
            migrate(a)
            proof=run(kc(a,'get','configmap','verified-restore','-n','postgres','-o','name'),check=False)
            if proof.returncode: restore_check(a)
        schema_compatible(a,record)
        if c!='deploy-api': require_restore(a)
        scope='api' if c=='deploy-api' else 'indexers' if c=='deploy-indexers' else 'all'
        namespaces={'public'} if scope=='api' else {'cardano'} if scope=='indexers' else {'public','cardano','postgres'}
        apply(a,[v for v in resources.infrastructure(a) if v['kind']=='ConfigMap' and v['metadata'].get('namespace') in namespaces])
        ca_config(a,namespaces)
        apply(a,resources.applications(a,scope))
        for command,ns in [('api','public'),('chain-indexer','cardano'),('market-indexer','cardano')]:
            if scope=='api' and command!='api' or scope=='indexers' and command=='api': continue
            run(kc(a,'rollout','status','deployment/'+command,'-n',ns,'--timeout=600s'))
        if scope!='indexers': wait_public_api(a)
        print('Applied compatible immutable '+a.version+'; no SQL or data was reversed')
    elif c=='backup-check': backup_check(a)
    elif c=='restore-check': restore_check(a)
    elif c=='status':
        verify_context(a)
        for ns in ['public','cardano','postgres']: print(run(kc(a,'get','pods,deployments,services','-n',ns)).stdout)
        print(run(kc(a,'get','clusters,poolers,backups,scheduledbackups','-n','postgres')).stdout)
        print(run(kc(a,'get','gateway','api','-n','public')).stdout)
    elif c=='render':
        record=image_reference(a)
        print(json.dumps({'apiVersion':'v1','kind':'List','items':resources.infrastructure(a)+resources.applications(a)},indent=2))

if __name__=='__main__':
    try: main()
    except (ValueError,RuntimeError,OSError,KeyError) as error:
        print(str(error),file=sys.stderr);sys.exit(1)
