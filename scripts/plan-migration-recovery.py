#!/usr/bin/env python3
"""Bind a review-only recovery plan to a rendered NFT-191 plan and source inventory.

This module has no cloud clients, subprocesses or execution/approval mode.
"""
import argparse
from datetime import datetime, timedelta, timezone
from decimal import Decimal, InvalidOperation
import hashlib
import json
from pathlib import Path
import re
import os
import uuid

ROLE_CAPS={'aggro_api':32,'aggro_authorizer':8,'aggro_indexer':16,'aggro_console_web':8,
           'aggro_console_collector':4,'aggro_capacity_controller':4,'aggro_migrator':2,'aggro_operator':2}
SHA=re.compile(r'^[0-9a-f]{64}$')


def require(ok,message):
    if not ok: raise ValueError(message)


def pairs(items):
    result={}
    for k,v in items:
        require(k not in result,'duplicate JSON key')
        result[k]=v
    return result


def read(path):
    with Path(path).open('rb') as f:raw=f.read(1048577)
    require(len(raw)<=1048576,'plan input exceeds 1MiB')
    return json.loads(raw,object_pairs_hook=pairs,parse_constant=lambda _: (_ for _ in ()).throw(ValueError('nonfinite JSON'))),hashlib.sha256(raw).hexdigest()


def stamp(raw):
    require(isinstance(raw,str),'timestamp required')
    value=datetime.fromisoformat(raw.replace('Z','+00:00'))
    require(value.tzinfo is not None,'timestamp timezone required')
    return value


def money(raw):
    require(isinstance(raw,str) and re.fullmatch(r'[0-9]+(?:\.[0-9]{1,6})?',raw) is not None,'decimal USD string required')
    try:return Decimal(raw)
    except InvalidOperation:raise ValueError('decimal USD string required') from None


def build(platform,source,platform_sha,source_sha,forecast,maximum,hours,now):
    require(type(platform.get('schemaVersion')) is int and platform.get('schemaVersion')==1 and platform.get('kind')=='AggroOfflineCloudRunPlan' and platform.get('execution')=='not-authorized','reviewed NFT-191 offline plan required')
    require(SHA.fullmatch(platform_sha) and SHA.fullmatch(source_sha) and SHA.fullmatch(platform.get('configSha256','')),'input hashes required')
    target=platform['target'];prefix=target['resourcePrefix']
    require(target['project']=='ben-gcloud' and target['region']=='us-central1' and target['idStatus']=='proposed' and re.fullmatch(r'[a-z][a-z0-9-]{1,13}[a-z0-9]',prefix),'unexpected proposed target identity')
    require(re.fullmatch(r'[0-9a-f]{40}',target['sourceRevision']) is not None,'immutable revision required')
    sql=[r for r in platform['resources'] if r['key']=='sql']
    require(len(sql)==1 and sql[0]['body']['name']==prefix+'-sql' and sql[0]['body']['databaseVersion']=='POSTGRES_16','exact planned PG16 target required')
    settings=sql[0]['body']['settings'];require(settings['edition']=='ENTERPRISE','Enterprise target required')
    backup=settings['backupConfiguration']
    require(backup['enabled'] is True and backup['pointInTimeRecoveryEnabled'] is True and backup['transactionLogRetentionDays']==7,'native daily backup and seven-day PITR definition required')
    budget=platform['roleBudget'];roles=budget['roles']
    actual={r['role']:r['connectionLimit'] for r in roles}
    require(len(actual)==len(roles)==8 and actual==ROLE_CAPS,'complete reviewed role caps required')
    reserve=budget['reservedConnections'];limit=budget['maxConnections']
    require(type(reserve) is int and reserve>0 and type(limit) is int and sum(actual.values())+reserve<=limit*70//100,'reviewed role and reserve budget exceeds70%')
    require(budget['instanceConnectionName']=='ben-gcloud:us-central1:'+prefix+'-sql','role budget belongs to another target')
    overlap=platform['budget']
    require(stamp(overlap['createdAt'])<=now<stamp(overlap['expiresAt']) and now-stamp(overlap['costEvidenceAt'])<=timedelta(hours=48) and stamp(overlap['costEvidenceAt'])<=now,'current overlap/cost evidence required')
    require(overlap['approvalRef'] is None and overlap['cleanupOwner'],'source plan cannot grant approval')
    require(set(source)=={'schemaVersion','observedAt','clusterResource','primaryUID','database','databaseOID','schemaSha256','writers'},'complete bounded source inventory required')
    require(type(source['schemaVersion']) is int and source['schemaVersion']==1 and now-timedelta(hours=24)<=stamp(source['observedAt'])<=now,'fresh source inventory required')
    require(source['database']=='aggro' and type(source['databaseOID']) is int and 0<source['databaseOID']<4294967296 and SHA.fullmatch(source['schemaSha256']),'exact source database identity required')
    require(str(uuid.UUID(source['primaryUID']))==source['primaryUID'] and re.fullmatch(r'projects/ben-gcloud/locations/[a-z0-9-]+/clusters/[a-z0-9-]+',source['clusterResource']) is not None,'source cluster/primary UID required')
    writers=source['writers'];require(isinstance(writers,list) and 1<=len(writers)<=64,'bounded complete source writer inventory required')
    seen=set()
    for w in writers:
        require(set(w)=={'resource','sqlRole'} and isinstance(w['resource'],str) and 0<len(w['resource'])<=512 and not any(ord(c)<32 for c in w['resource']) and w['sqlRole'] in ROLE_CAPS and w['resource'] not in seen,'invalid/duplicate source writer')
        seen.add(w['resource'])
    proposed=money(forecast);ceiling=money(maximum)
    require(0<proposed<=ceiling<=Decimal('450') and type(hours)is int and 1<=hours<=4,'temporary recovery forecast/budget/TTL refused')
    resource='projects/ben-gcloud/instances/'+prefix+'-sql'
    temporary='projects/ben-gcloud/instances/'+prefix+'-restore-'+platform_sha[:8]
    return {'schemaVersion':1,'kind':'AggroRecoveryReviewPlan','execution':'not-authorized',
            'source':source,'sourceInventorySha256':source_sha,'platformPlanSha256':platform_sha,
            'platformConfigSha256':platform['configSha256'],'sourceRevision':target['sourceRevision'],
            'target':{'resource':resource,'database':'aggro','observedCreateTime':None,'identityStatus':'proposed; actual target readback pending'},
            'temporaryRecovery':{'resource':temporary,'maximumCount':1,'maximumHours':hours,
                                 'forecastUsd':str(proposed),'maximumUsd':str(ceiling),'cleanupOwner':overlap['cleanupOwner'],
                                 'cleanupRequires':['exact creation receipt ID/createTime matches this approved resource','retained proof copied to Linear','actual resource deletion and dependent disk absence verified'],
                                 'noAutomaticSourceDeletion':True},
            'overlapBudget':overlap,'roleBudget':budget,
            'recoveryDefinition':{'dailyNativeBackup':True,'pitrDays':7,'rpoMaximumSeconds':300,'rtoMaximumSeconds':14400,'targetEvidenceVerified':False},
            'approvalReceipts':{'namedTarget':None,'temporaryRestoreBudgetAndTTL':None,'forcedPITR':None,'singleWriterCutover':None,'rollbackAfterTargetWrites':None},
            'requiredGates':['NFT-191 actual target/role/connector/default/headroom readback','NFT-192 before/after durable transaction markers and target PITR/cleanup proof','NFT-195 maintenance fence/recovery; this does not quiesce application writers','NFT-119 holder-fee and NFT-180 application/canonical replay acceptance','NFT-198 separately approved single-writer hosting cutover','NFT-199 separate Adder/archive activation; trading remains with NFT-9'],
            'sequence':['pin source/target identities, revision, migration and manifest fingerprints; obtain exact approvals','acquire durable maintenance fence; disable controller and all inventoried SQL writers; drain/record leases, pending intent and in-flight candidates','complete final full logical transfer with ACLs and explicit owner/default rebinding; reconcile application/archived-byte invariants','keep old source frozen; start one target writer from the exact saved slot/hash and new owner fence using the already verified source','after target writes, stop target writers and reconcile all receipts/credits/claims/checkpoints before any reviewed rollback','retain old backups/Barman/soft-delete and frozen source through the approved seven-day rollback window; clean only exact separately approved resources'],
            'evidenceGaps':['operator-supplied identities/inventory require actual named-target readback','no cloud operation, target PITR/RPO/RTO/headroom/role privilege or cleanup proof was performed','local dump durations and fixture size do not qualify target performance or storage']}


def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--platform-plan',required=True);p.add_argument('--source-inventory',required=True)
    p.add_argument('--recovery-forecast-usd',required=True);p.add_argument('--maximum-recovery-usd',default='25.00')
    p.add_argument('--maximum-recovery-hours',type=int,default=4);p.add_argument('--out',required=True,type=Path)
    a=p.parse_args();platform,ph=read(a.platform_plan);source,sh=read(a.source_inventory)
    plan=build(platform,source,ph,sh,a.recovery_forecast_usd,a.maximum_recovery_usd,a.maximum_recovery_hours,datetime.now(timezone.utc))
    fd=os.open(a.out,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600)
    with os.fdopen(fd,'w',encoding='utf-8') as f:json.dump(plan,f,indent=2);f.write('\n')

if __name__=='__main__':
    try:main()
    except (OSError,ValueError,KeyError,TypeError) as e:raise SystemExit('Recovery plan refused: '+str(e))
