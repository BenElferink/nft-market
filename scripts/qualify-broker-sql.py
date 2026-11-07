#!/usr/bin/env python3
"""Disposable local PG18 execution of every installed qualification SQL query.

No host ports or external services. Supply the separately reviewed forward SQL;
its SHA is fixed here. This exercises SQL privileges, not native Render behavior
or the Go upgrade command. Fixture credentials are generated and discarded.
"""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parent.parent
UPGRADE = '9ebdec58006fea068b5347c8a50814320f6cbf2bd0e8049266cdf46187281b70'
GROUPS = ['aggro_render_'+r for r in ('api','broker','authorizer','console','backup')]
IMAGE = 'postgres:18.4-bookworm'


def require(ok, label):
    if not ok:
        raise RuntimeError(label)


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--upgrade-sql',required=True,type=Path)
    parser.add_argument('--receipt',required=True,type=Path)
    args=parser.parse_args()
    upgrade=args.upgrade_sql.read_bytes()
    require(hashlib.sha256(upgrade).hexdigest()==UPGRADE,'upgrade_hash')
    remote=(ROOT/'scripts/render-broker-qualification-remote.sh').read_text()
    pre=re.findall(r'^test "\$\(sql "(SELECT .*?)"\)" = t$',remote,re.M)
    snap=re.findall(r'^snapshot\(\) \{ sql "(SELECT .*?)"; \}$',remote,re.M)
    require(len(pre)==len(snap)==1 and remote.count('sql "')==2,'exact_remote_sql_extraction')
    sql_function = next(line for line in remote.splitlines() if line.startswith('sql()'))
    require('operations.provider_admission_ports' not in snap[0],'private_table_read')
    spec=importlib.util.spec_from_file_location('timed_qualification',ROOT/'scripts/render-broker-qualification.py')
    module=importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    baseline=hashlib.sha256()
    for name in ('schema.sql','grants.sql'):
        baseline.update(name.encode()+b'\0'+(ROOT/'backend/baseline'/name).read_bytes())
    name='aggro-broker-sql-'+secrets.token_hex(5)
    password=secrets.token_hex(24)
    started=time.monotonic()
    created=network=False
    checks=[]
    directory=Path(tempfile.mkdtemp(prefix='aggro-broker-sql-'))
    os.chmod(directory,0o755)  # disposable server can traverse to its certificate

    def command(argv,data=None,check=True,limit=30):
        remaining=180-(time.monotonic()-started)
        require(remaining>0,'fixture_deadline')
        result=subprocess.run(argv,input=data,stdout=subprocess.PIPE,stderr=subprocess.PIPE,timeout=min(limit,remaining))
        require(len(result.stdout)<=2*1024*1024 and len(result.stderr)<=2*1024*1024,'fixture_output_bound')
        if check:require(result.returncode==0,'local_command_failed')
        return result

    def sql(text,role='aggro_owner',readonly=False,check=True,secret=password):
        opts=['-e','PGPASSWORD='+secret,'-e','PGSSLMODE=require']
        if readonly:
            # Exercise the installed shell function, including libpq URL handling.
            # Extracting only the SELECT previously missed a connection failure.
            url='postgresql://'+role+':'+secret+'@'+address+'/aggro'
            return command(['docker','exec','-i','-e','DATABASE_URL='+url,name,
                            '/bin/sh','-ec',sql_function+'\nsql "$1"','qualification-sql',text],check=check)
        return command(['docker','exec','-i',*opts,name,'psql','-h',address,'-U',role,'-d','aggro','-XAtq','--set','ON_ERROR_STOP=1'],text.encode(),check=check)

    try:
        command(['docker','image','inspect',IMAGE])  # use an already available official image
        command(['openssl','req','-x509','-newkey','rsa:2048','-nodes','-keyout',str(directory/'server.key'),'-out',str(directory/'server.crt'),'-days','1','-subj','/CN=aggro-local-fixture'])
        (directory/'password').write_text(password);os.chmod(directory/'password',0o600)
        network=True
        command(['docker','network','create','--internal',name])
        created=True
        command(['docker','run','-d','--name',name,'--network',name,'--tmpfs','/var/lib/postgresql','-v',str(directory)+':/fixture','-e','POSTGRES_PASSWORD_FILE=/fixture/password','-e','POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256','--entrypoint','/bin/sh',IMAGE,'-ec','chown postgres:postgres /fixture/server.key; chmod 0600 /fixture/server.key; exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/fixture/server.crt -c ssl_key_file=/fixture/server.key'])
        address=command(['docker','inspect','--format','{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}',name]).stdout.decode().strip()
        require(re.fullmatch(r'(?:10|172|192)\.[0-9.]+',address),'private_fixture_address')
        for _ in range(40):
            ready=command(['docker','exec',name,'pg_isready','-h',address,'-U','postgres'],check=False)
            if ready.returncode==0:break
            time.sleep(.25)
        else:raise RuntimeError('postgres_not_ready')
        admin=['docker','exec','-i','-e','PGPASSWORD='+password,'-e','PGSSLMODE=require',name,'psql','-h',address,'-U','postgres','-d','postgres','-XAtq','--set','ON_ERROR_STOP=1']
        setup="CREATE ROLE aggro_owner LOGIN NOSUPERUSER CREATEDB CREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '"+password+"'; CREATE DATABASE aggro OWNER aggro_owner;"
        setup+=''.join('CREATE ROLE '+r+' NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT;' for r in GROUPS)
        setup+="CREATE ROLE aggro_render_broker_login LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS INHERIT PASSWORD '"+password+"'; GRANT aggro_render_broker TO aggro_render_broker_login;"
        command(admin,setup.encode())
        install='BEGIN;'+(ROOT/'backend/baseline/schema.sql').read_text()+(ROOT/'backend/baseline/grants.sql').read_text()+upgrade.decode()
        # Exact receipt table/SELECT grants from reviewed PR100 forward.go; this
        # fixture does not assert execution of that separate owner command.
        install+="""CREATE TABLE operations.forward_upgrades(id text PRIMARY KEY,artifact_sha256 text NOT NULL CHECK(artifact_sha256 ~ '^[a-f0-9]{64}$'),base_sha256 text NOT NULL CHECK(base_sha256 ~ '^[a-f0-9]{64}$'),installed_at timestamptz NOT NULL DEFAULT clock_timestamp()); REVOKE ALL ON operations.forward_upgrades FROM PUBLIC;
GRANT SELECT ON operations.forward_upgrades TO aggro_render_api,aggro_render_broker,aggro_render_authorizer,aggro_render_console,aggro_render_backup;"""
        install+="INSERT INTO operations.forward_upgrades(id,artifact_sha256,base_sha256) VALUES('provider-recovery-budget-v1','"+UPGRADE+"','"+baseline.hexdigest()+"'); COMMIT;"
        sql(install)
        role='aggro_render_broker_login'
        require(sql('SELECT 1',role,secret='wrong-fixture-password',check=False).returncode!=0,'scram_negative')
        checks.append('actual_scram_wrong_password_rejected')
        require(sql("SELECT NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole AND NOT rolbypassrls AND pg_has_role(current_user,'aggro_render_broker','MEMBER') FROM pg_roles WHERE rolname=current_user",role).stdout.strip()==b't','restricted_role')
        require(sql(pre[0],role,True).stdout.strip()==b't','actual_preflight')
        checks+=['restricted_broker_login','exact_preflight_private_tls_pg18_forward_receipt']
        empty=module.snapshot(sql(snap[0],role,True).stdout.decode())
        require(empty['ownedSessions']==0 and empty['provider']==[] and empty['cursor'] is None,'empty_snapshot')
        checks.append('exact_empty_snapshot')
        denied=sql('SELECT * FROM operations.provider_admission_ports',role,True,check=False)
        require(denied.returncode!=0 and sql("SELECT has_table_privilege(current_user,'operations.provider_admission_ports','SELECT')",role,True).stdout.strip()==b'f','underlying_read_not_denied')
        checks.append('underlying_table_remains_denied')
        sql("""INSERT INTO operations.provider_admission_ports(network,provider,port_id,lease_owner,expires_at,requests_admitted,sessions_admitted,protocol_calls,protocol_messages,stream_events) VALUES
('mainnet','ogmios',repeat('a',64),'active',clock_timestamp()+interval '1 hour',2,3,4,5,6),
('mainnet','ogmios',repeat('b',64),'expired',clock_timestamp()-interval '1 hour',7,8,9,10,11),
('mainnet','kupo',repeat('c',64),'',clock_timestamp()-interval '1 hour',13,0,0,0,0),
('preprod','ogmios',repeat('d',64),'foreign',clock_timestamp()+interval '1 hour',100,100,100,100,100);""")
        populated=module.snapshot(sql(snap[0],role,True).stdout.decode())
        require(populated['ownedSessions']==2,'active_and_blocked_expired_owner_count')
        require(populated['provider']==[{'provider':'kupo','requests':13,'sessions':0,'calls':0,'messages':0,'events':0},{'provider':'ogmios','requests':9,'sessions':11,'calls':13,'messages':15,'events':17}],'exact_mainnet_metrics')
        checks+=['active_and_expired_owners_counted','released_and_other_network_owners_excluded','exact_aggregated_provider_counters']
        sql("UPDATE operations.provider_admission_ports SET lease_owner='' WHERE network='mainnet'")
        released=module.snapshot(sql(snap[0],role,True).stdout.decode())
        require(released['ownedSessions']==0 and released['provider']==populated['provider'],'released_owner_metrics')
        require(sql(pre[0],role,True).stdout.strip()==b't','repeat_preflight')
        checks.append('released_owner_zero_counters_preserved')
    finally:
        # Cleanup is independent of the experiment deadline and must prove absence.
        unresolved=[]
        for enabled,remove,inspect,label in (
            (created,['docker','rm','-f',name],['docker','ps','-aq','--filter','name=^/'+name+'$'],'container'),
            (network,['docker','network','rm',name],['docker','network','ls','-q','--filter','name=^'+name+'$'],'network'),
        ):
            if not enabled:continue
            try:
                subprocess.run(remove,capture_output=True,timeout=30)
                result=subprocess.run(inspect,capture_output=True,timeout=10)
                if result.returncode or result.stdout.strip():unresolved.append(label)
            except subprocess.TimeoutExpired:unresolved.append(label)
        if not unresolved:shutil.rmtree(directory)
        require(not unresolved,'owned_fixture_cleanup_unresolved')
    receipt={'schemaVersion':1,'checks':checks,'remoteScriptSHA256':hashlib.sha256(remote.encode()).hexdigest(),'forwardArtifactSHA256':UPGRADE,'baselineSHA256':baseline.hexdigest(),'postgresImage':IMAGE,'localSQLOnly':True,'nativeRenderVerified':False,'cleanupComplete':True}
    with args.receipt.open('x') as f:json.dump(receipt,f,indent=2);f.write('\n')
    print('PASS: '+str(len(checks))+' actual restricted-role SQL checks; owned container and network removed')


if __name__=='__main__':main()
