#!/usr/bin/env python3
"""One reviewed timed broker job. No provider calls from GitHub; no env writes.

Preparation is GET-only. A lost POST is reconciled, never retried. Receipts
contain projections, never provider keys, database URLs or raw application logs.
"""
import argparse
import datetime as dt
from decimal import Decimal, InvalidOperation
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import time
from urllib.parse import urlencode, urlsplit

SPEC = importlib.util.spec_from_file_location('delivery', Path(__file__).with_name('render-delivery.py'))
d = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(d)
require, Refused = d.require, d.Refused
SID = d.ROLES['broker'][0]
PLAN = 'plan-srv-008'
MARKER = 'nft203-timed-broker-v1'
UPGRADE = '9ebdec58006fea068b5347c8a50814320f6cbf2bd0e8049266cdf46187281b70'
PREFIX = '/services/' + SID + '/jobs'
TERMINAL = {'succeeded', 'failed', 'canceled'}
PATHS = ('/app/backend', '/app/runtimecheck', '/app/dbbackup', '/app/aggro-adder', '/app/entrypoint', '/app/qualify-broker')
COMMAND = '/app/qualify-broker'
MAX_CHARGED_SECONDS = 900
PREFLIGHT_JOB = 'job-dbnmtf0u01pc73d6s90g'
PREFLIGHT_SOURCE = '1c9c8d94a5390e4f3613400617bd13e64e21d583'
PREFLIGHT_SCRIPT = '53a95099f2b119c0299d502fe30b53d8b4b231ce7b6a4029c661d16f4d512213'


def preflight_failure_binding(value):
    require(isinstance(value, dict) and set(value) == {'jobId', 'createdAt', 'finishedAt', 'imageSource', 'inventory'}, 'preflight_exemption_shape')
    require(value['jobId'] == PREFLIGHT_JOB and value['imageSource'] == PREFLIGHT_SOURCE
            and value['createdAt'] == '2026-11-07T18:32:28.099694Z'
            and value['finishedAt'] == '2026-11-07T18:32:43Z', 'preflight_exemption_identity')
    pins = value['inventory']
    require(isinstance(pins, dict) and set(pins) == set(PATHS)
            and all(isinstance(v, str) and re.fullmatch('[a-f0-9]{64}', v) for v in pins.values())
            and pins['/app/qualify-broker'] == PREFLIGHT_SCRIPT, 'preflight_exemption_inventory')
    return value


def read_json(path, limit=65536):
    raw = Path(path).read_bytes()
    require(len(raw) <= limit, 'input_size')
    return d.strict_json(raw)


def sha(value):
    return hashlib.sha256(value).hexdigest()


def admission(path, execute=False, now=None):
    value = read_json(path)
    require(value['schemaVersion'] == 1 and value['experiment'] == MARKER, 'admission_identity')
    require(value['meteringBasis'] == 'pinned-official-source-and-bounded-target-observations'
            and value['meteringSourceCommit'] == '6ec8e2cceb8fcc17104d5e2ad2b7e1633aab6bf8'
            and all(value[k] is False for k in ('deployedProviderVersionKnown', 'accountBillingPipelineVerified', 'physicalSocketRetirementProved')), 'metering_basis')
    require(value['utxorpcURL'] == 'https://cardano-mainnet.utxorpc-m1.demeter.run'
            and value['ogmiosURL'] == 'wss://cardano-mainnet-v7.ogmios-m1.dmtr.host', 'approved_native_targets')
    if 'preflightFailureExemption' in value:
        preflight_failure_binding(value['preflightFailureExemption'])
    if execute:
        require(value['armed'] is True, 'admission_not_armed')
        require(0 < (d.timestamp(value['expiresAt']) - (now or d.utcnow())).total_seconds() <= 86400, 'admission_expired')
        for receipt in (value['originalBytesReceiptSHA256'], value['meteringReceiptSHA256'], value['budget']['quoteReceiptSHA256']):
            require(isinstance(receipt, str) and re.fullmatch('[a-f0-9]{64}', receipt), 'admission_receipt')
        b = value['budget']
        try:
            money = {k: Decimal(str(b[k])) for k in ('reservedUSD', 'ledgerBeforeUSD', 'capUSD', 'hourlyRateUSD', 'providerAllowanceUSD')}
        except (InvalidOperation, ValueError):
            raise Refused('qualification_budget') from None
        require(all(n.is_finite() for n in money.values()) and b['planId'] == PLAN
                and money['reservedUSD'] == Decimal('1.00') and money['ledgerBeforeUSD'] >= 0 and money['capUSD'] == 50
                and money['ledgerBeforeUSD'] + money['reservedUSD'] <= money['capUSD']
                and money['hourlyRateUSD'] == Decimal('0.035') and money['providerAllowanceUSD'] >= 0
                and money['reservedUSD'] >= money['hourlyRateUSD'] * Decimal(MAX_CHARGED_SECONDS) / 3600 + money['providerAllowanceUSD'], 'qualification_budget')
        if 'preflightFailureExemption' in value:
            require(money['ledgerBeforeUSD'] >= Decimal('47.2555575886'), 'preflight_previous_reserve_retained')
        require(0 <= ((now or d.utcnow()) - d.timestamp(b['quotedAt'])).total_seconds() <= 86400, 'quote_freshness')
        require(value['kupoURL'] == 'https://cardano-mainnet-v2.kupo-m1.dmtr.host', 'kupo_target')
        require(re.fullmatch('[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]', value['evidenceBucket']), 'archive_bucket')
    return value


def github_context():
    source = os.environ.get('GITHUB_SHA', '')
    require(os.environ.get('GITHUB_ACTIONS') == 'true' and os.environ.get('GITHUB_REPOSITORY') == d.REPOSITORY
            and os.environ.get('GITHUB_EVENT_NAME') == 'workflow_dispatch' and os.environ.get('GITHUB_REF') == 'refs/heads/main'
            and os.environ.get('GITHUB_RUN_ATTEMPT') == '1' and re.fullmatch('[a-f0-9]{40}', source), 'github_context')
    d.current_main(source)
    return source


def release_inputs(run_id, source, directory):
    require(re.fullmatch('[1-9][0-9]{0,19}', str(run_id)), 'delivery_run_id')
    run = d.github('/actions/runs/' + str(run_id))
    require(run['head_sha'] == source and run['head_branch'] == 'main' and run['event'] == 'workflow_run'
            and run['path'] == '.github/workflows/render-delivery.yml' and run['name'] == 'Render delivery'
            and run['status'] == 'completed' and run['conclusion'] == 'success', 'delivery_not_verified')
    name = 'render-delivery-' + source + '-' + str(run['run_attempt'])
    artifacts = d.github('/actions/runs/' + str(run_id) + '/artifacts?per_page=100')
    require(artifacts['total_count'] < 100 and len(artifacts['artifacts']) == artifacts['total_count'], 'artifact_list_bound')
    selected = [a for a in artifacts['artifacts'] if a['name'] == name]
    require(len(selected) == 1 and not selected[0]['expired'] and 0 < selected[0]['size_in_bytes'] <= 2*1024*1024, 'artifact_bound')
    directory.mkdir(mode=0o700, exist_ok=False)
    result = subprocess.run(['gh', 'run', 'download', str(run_id), '--repo', d.REPOSITORY, '--name', name, '--dir', str(directory)],
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=60, check=False)
    require(result.returncode == 0, 'delivery_artifact_download')
    completed = directory / 'delivery-receipts' / 'complete.json'
    if not completed.exists():
        completed = directory / 'delivery-receipts' / 'already-live.json'
    r = read_json(completed)
    require(r['source'] == source and set(r['deployments']) == set(d.ROLES), 'delivery_receipt')
    image_digest = r['image'].removeprefix(d.IMAGE + '@')
    require(r['image'] == d.IMAGE + '@' + image_digest, 'delivery_image')
    platform = d.manifest(directory / 'image-index.json', image_digest)
    require(platform == r['platform'], 'delivery_platform')
    inventory = load_inventory(directory / 'runtime-inventory.txt')
    return r, image_digest, platform, inventory


def load_inventory(path):
    raw = Path(path).read_text()
    require(len(raw) < 8192, 'inventory_size')
    inventory = {}
    for line in raw.splitlines():
        match = re.fullmatch(r'([a-f0-9]{64})  (/app/[a-z-]+)', line)
        if match:
            require(match[2] not in inventory and match[2] in PATHS, 'inventory_duplicate')
            inventory[match[2]] = match[1]
    require(set(inventory) == set(PATHS), 'inventory_missing')
    return inventory


def config_report(env, a):
    # Values are inspected only in memory; report presence/equality, never hashes of keys.
    result = {}
    for prefix, field in (('UTXORPC', 'utxorpcURL'), ('OGMIOS', 'ogmiosURL'), ('KUPO', 'kupoURL')):
        result[prefix + '_API_KEY_present'] = bool(env.get(prefix + '_API_KEY'))
        result[prefix + '_URL_matches'] = bool(a[field]) and env.get(prefix + '_URL') == a[field]
    for key, expected in {'HISTORY_SOURCE': 'adder', 'NETWORK': 'mainnet', 'PROVIDER_PLAN': 'free',
                          'UTXORPC_KEY_HEADER': 'dmtr-api-key', 'EVIDENCE_ARCHIVE_ENABLED': 'true',
                          'EVIDENCE_ARCHIVE_EVICTION_ENABLED': 'false', 'EVIDENCE_ARCHIVE_PREFIX': 'evidence/',
                          'AWS_REGION': 'us-east-2', 'AWS_ROLE_ARN': 'arn:aws:iam::374315430813:role/aggro-render-broker',
                          'SERVICE_CA_FILE': '/etc/secrets/ca.pem', 'SERVICE_CERT_FILE': '/etc/secrets/service.pem',
                          'SERVICE_KEY_FILE': '/etc/secrets/service.key'}.items():
        result[key + '_matches'] = env.get(key, expected if key in ('PROVIDER_PLAN', 'UTXORPC_KEY_HEADER') else None) == expected
    result['archive_bucket_matches'] = bool(a['evidenceBucket']) and env.get('EVIDENCE_ARCHIVE_BUCKET') == a['evidenceBucket']
    u = urlsplit(env.get('DATABASE_URL', ''))
    result['restricted_database_matches'] = (u.scheme in ('postgres', 'postgresql') and u.hostname == d.DATABASE
        and u.username == 'aggro_render_broker_login' and bool(u.password) and u.path == '/aggro'
        and u.port in (None, 5432) and not u.query and not u.fragment)
    result['no_emergency_fallback'] = not any(env.get(k) for k in ('BLOCKFROST_PROJECT_ID', 'BLOCKFROST_FALLBACK_UNTIL'))
    return result


def make_command(root, inventory, deadline):
    require(type(deadline) is int and deadline > 0, 'command_deadline')
    for path in PATHS:
        require(re.fullmatch('[a-f0-9]{64}', inventory[path]), 'binary_hash')
    script = (root / 'scripts/render-broker-qualification-remote.sh').read_bytes()
    require(inventory['/app/qualify-broker'] == sha(script), 'installed_script_identity')
    require(re.search(rb'^admission_deadline=' + str(deadline).encode() + rb'$', script, re.M), 'installed_deadline')
    return COMMAND


def snapshot(raw):
    v = d.strict_json(raw)
    counts = ('ownedSessions', 'jobs', 'finishedJobs', 'failedJobs', 'records', 'pending', 'verified', 'failedBatches', 'manifests')
    require(set(v) == set(counts) | {'cursor', 'sourceLive', 'manifestSample', 'provider'}, 'snapshot_fields')
    require(type(v['sourceLive']) is bool and all(type(v[k]) is int and 0 <= v[k] < 2**63 for k in counts), 'snapshot_counts')
    if v['cursor'] is not None:
        p = v['cursor']
        require(set(p) == {'height', 'slot', 'hash', 'watch', 'covered'} and all(type(p[k]) is int and 0 <= p[k] < 2**63 for k in ('height', 'slot', 'covered'))
                and all(re.fullmatch('[a-f0-9]{64}', p[k]) for k in ('hash', 'watch')) and p['covered'] >= p['slot'], 'snapshot_cursor')
    require(isinstance(v['provider'], list) and len(v['provider']) <= 3, 'snapshot_provider')
    seen = set()
    for p in v['provider']:
        require(set(p) == {'provider', 'requests', 'sessions', 'calls', 'messages', 'events'} and p['provider'] in ('kupo', 'ogmios', 'utxorpc') and p['provider'] not in seen
                and all(type(p[k]) is int and 0 <= p[k] < 2**63 for k in ('requests', 'sessions', 'calls', 'messages', 'events')), 'snapshot_provider')
        seen.add(p['provider'])
    require(isinstance(v['manifestSample'], list) and len(v['manifestSample']) <= 16, 'snapshot_manifests')
    for m in v['manifestSample']:
        require(set(m) == {'sha256', 'pack_object', 'pack_version_id', 'manifest_object', 'manifest_version_id', 'compressed_bytes', 'raw_bytes'}
                and re.fullmatch('[a-f0-9]{64}', m['sha256']) and m['manifest_object'] == 'evidence/manifests/' + m['sha256'] + '.json'
                and re.fullmatch(r'evidence/[a-zA-Z0-9/_.-]{1,240}', m['pack_object'])
                and all(re.fullmatch(r'[a-zA-Z0-9_.+/=-]{1,1024}', m[k]) for k in ('pack_version_id', 'manifest_version_id'))
                and all(type(m[k]) is int and 0 < m[k] <= 20*1024*1024 for k in ('compressed_bytes', 'raw_bytes')), 'snapshot_manifest')
    return v


class Qualification:
    def __init__(self, delivery, a, inventory, root, clock=d.utcnow, sleep=time.sleep):
        self.d, self.a, self.inventory, self.root = delivery, a, inventory, root
        self.clock, self.sleep = clock, sleep
        self.job = None
        self.exempted_preflight_job = None
        self.command = None
        self.issued = None
        self.cancel_intent = self.d.root / 'cancel-intent.json'

    def save(self, name, value):
        self.d.receipt(name, value)

    def prepare(self):
        self.database = self.d.database_state()
        self.states = {}
        self.deploys = {}
        for role in d.ROLES:
            self.states[role] = self.d.state(role, self.d.image)
            current = self.d.latest(role, self.d.image, platform=self.d.platform)
            require(current['status'] == 'live', 'role_not_live')
            self.deploys[role] = current['id']
        env = self.d.collection('broker', '/env-vars', 'envVar', 'key', 'value')
        report = config_report(env, self.a)
        self.save('configuration-prepared', {'configuration': report, 'ready': all(report.values()), 'mutations': False})
        return all(report.values())

    def unchanged(self):
        require(self.d.database_state() == self.database, 'database_drift')
        for role in d.ROLES:
            # During our active job state()'s quiet guard would correctly refuse;
            # recheck the original service/config after the job is terminal.
            require(self.d.state(role, self.d.image) == self.states[role], 'service_drift')
            require(self.d.latest(role, self.d.image, self.deploys[role], self.d.platform)['status'] == 'live', 'deploy_drift')

    def shape(self, job):
        require(re.fullmatch(r'job-[a-z0-9]{20}', job['id']) and job['serviceId'] == SID and job['planId'] == PLAN
                and job['startCommand'] == self.command and job['status'] in TERMINAL | {'pending', 'running'}
                and self.issued - dt.timedelta(seconds=2) <= d.timestamp(job['createdAt']) <= self.clock() + dt.timedelta(seconds=5), 'job_identity')
        if self.job:
            require(job['id'] == self.job, 'job_id_drift')
        return job

    def prior_attempts(self, rows):
        require(isinstance(rows, list) and len(rows) < 100, 'job_list_limit')
        jobs = [row.get('job', row) for row in rows]
        require(all(isinstance(job, dict) and isinstance(job.get('id'), str) for job in jobs)
                and len({job['id'] for job in jobs}) == len(jobs), 'job_list_identity')
        return [job for job in jobs if job.get('startCommand') == COMMAND]

    def verify_preflight_failure(self, listed):
        approved = preflight_failure_binding(self.a['preflightFailureExemption'])
        identifier = approved['jobId']
        # Fresh native identity and complete log read, never the old local projection alone.
        job = self.d.api('GET', PREFIX + '/' + identifier)
        for observed in (listed, job):
            require(observed['id'] == identifier and observed['serviceId'] == SID
                    and observed['planId'] == PLAN and observed['startCommand'] == COMMAND
                    and observed['status'] == 'failed' and observed['createdAt'] == approved['createdAt']
                    and observed['finishedAt'] == approved['finishedAt'], 'preflight_job_identity')
        start, end = d.timestamp(approved['createdAt']), d.timestamp(approved['finishedAt'])
        require(start <= end <= self.clock() and (end-start).total_seconds() < 30, 'preflight_job_time')
        query = urlencode({'ownerId': d.WORKSPACE, 'resource': identifier, 'type': 'app', 'limit': 100,
                           'direction': 'forward', 'startTime': start.isoformat(), 'endTime': (end+dt.timedelta(seconds=2)).isoformat()})
        logs = self.d.api('GET', '/logs?' + query)
        expected = ['AGGRO_BROKER_BINARY_' + path.removeprefix('/app/') + ':' + approved['inventory'][path] for path in PATHS]
        expected += ['AGGRO_BROKER_IDENTITY:verified', 'AGGRO_BROKER_FAIL:database']
        require(isinstance(logs, dict) and logs.get('hasMore') is False
                and isinstance(logs.get('logs'), list) and len(logs['logs']) == len(expected), 'preflight_complete_logs')
        previous = start
        for row, message in zip(logs['logs'], expected):
            stamp = d.timestamp(row['timestamp'])
            labels = {item['name']: item['value'] for item in row['labels']}
            require(len(labels) == len(row['labels']) and labels.get('resource') == identifier
                    and labels.get('type') == 'app' and previous <= stamp <= end+dt.timedelta(seconds=2)
                    and row.get('message') == message, 'preflight_log_identity')
            previous = stamp
        proof = {'jobId': identifier, 'createdAt': approved['createdAt'], 'finishedAt': approved['finishedAt'],
                 'historicalScriptSHA256': PREFLIGHT_SCRIPT, 'terminalAndCompleteLogsVerified': True, 'ingestionOpportunityConsumed': False}
        path = self.d.root / 'prior-preflight-exempted.json'
        if path.exists():
            saved = read_json(path)
            require(saved['source'] == self.d.source and saved['image'] == self.d.image
                    and saved['platform'] == self.d.platform and all(saved.get(k) == v for k, v in proof.items()), 'preflight_saved_identity')
        else:
            self.save('prior-preflight-exempted', proof)
        self.exempted_preflight_job = identifier

    def check_prior_attempts(self, rows):
        matches = self.prior_attempts(rows)
        if 'preflightFailureExemption' in self.a:
            approved = preflight_failure_binding(self.a['preflightFailureExemption'])
            require(len(matches) == 1 and matches[0]['id'] == approved['jobId'], 'one_use_job_already_attempted')
            self.verify_preflight_failure(matches[0])
        else:
            require(not matches, 'one_use_job_already_attempted')

    def reconcile(self):
        rows = self.d.api('GET', PREFIX + '?limit=100')
        matches = [job for job in self.prior_attempts(rows) if job['id'] != self.exempted_preflight_job]
        require(len(matches) <= 1, 'duplicate_job')
        if matches:
            self.job = self.shape(matches[0])['id']
            self.save('job-created', {'jobId': self.job, 'reconciled': True})

    def cancel(self):
        if not self.job:
            return
        job = self.shape(self.d.api('GET', PREFIX + '/' + self.job))
        if job['status'] not in TERMINAL:
            if self.cancel_intent.exists():
                old = read_json(self.cancel_intent)
                require(old['source'] == self.d.source and old['jobId'] == self.job, 'cancel_intent_identity')
            else:
                d.write_receipt(self.cancel_intent, {'source': self.d.source, 'jobId': self.job, 'at': self.clock().isoformat()})
                try:
                    self.d.api('POST', PREFIX + '/' + self.job + '/cancel', None)
                except Exception:
                    pass  # Never retry the cancellation POST; GET reconciles it.
            end = self.clock() + dt.timedelta(seconds=60)
            mono_end = time.monotonic() + 60
            while self.clock() < end and time.monotonic() < mono_end:
                job = self.shape(self.d.api('GET', PREFIX + '/' + self.job))
                if job['status'] in TERMINAL:
                    break
                self.sleep(5)
        require(job['status'] in TERMINAL, 'job_cleanup_unresolved')
        self.save('job-cleanup', {'jobId': self.job, 'status': job['status'], 'terminal': True})

    def logs(self, job, observation=0):
        start, end = d.timestamp(job['createdAt']), d.timestamp(job['finishedAt'])
        require(start <= end <= self.clock() + dt.timedelta(seconds=5) and (end-start).total_seconds() <= 600, 'job_duration')
        query = urlencode({'ownerId': d.WORKSPACE, 'resource': self.job, 'type': 'app', 'limit': 100,
                           'direction': 'forward', 'startTime': start.isoformat(), 'endTime': (end+dt.timedelta(seconds=2)).isoformat()})
        value = self.d.api('GET', '/logs?' + query)
        require(value.get('hasMore') is False and len(value['logs']) <= 100, 'log_bound')
        evidence = {}
        order = []
        ignored = 0
        continuations = 0
        position = 0
        while position < len(value['logs']):
            row = value['logs'][position]
            position += 1
            message = row.get('message', '')
            if not isinstance(message, str) or not message.startswith('AGGRO_BROKER_'):
                ignored += 1
                continue
            labels = {x['name']: x['value'] for x in row['labels']}
            require(len(labels) == len(row['labels']) and labels.get('resource') == self.job and labels.get('type') == 'app'
                    and start <= d.timestamp(row['timestamp']) <= end+dt.timedelta(seconds=2) and len(message.encode('utf-8')) <= 32768, 'log_identity')
            kind, sep, body = message.partition(':')
            require(sep and kind not in evidence, 'log_duplicate')
            order.append(kind)
            if kind.startswith('AGGRO_BROKER_BINARY_'):
                path = '/app/' + kind.removeprefix('AGGRO_BROKER_BINARY_')
                require(path in PATHS and body == self.inventory[path], 'runtime_binary_identity')
                evidence[kind] = body
            elif kind in ('AGGRO_BROKER_BEFORE', 'AGGRO_BROKER_AFTER'):
                # PostgreSQL json_agg inserts line breaks between entries. Render
                # exposes those as separate log rows; retain the original JSON
                # only after every continuation passes the same identity bounds.
                stamp = d.timestamp(row['timestamp'])
                while True:
                    try:
                        evidence[kind] = snapshot(body)
                        break
                    except json.JSONDecodeError:
                        require(position < len(value['logs']), 'snapshot_incomplete')
                        extra = value['logs'][position]
                        text = extra.get('message', '')
                        extra_labels = {x['name']: x['value'] for x in extra['labels']}
                        next_stamp = d.timestamp(extra['timestamp'])
                        require(isinstance(text, str) and not text.startswith('AGGRO_BROKER_')
                                and len(extra_labels) == len(extra['labels'])
                                and extra_labels.get('resource') == self.job and extra_labels.get('type') == 'app'
                                and stamp <= next_stamp <= end+dt.timedelta(seconds=2)
                                and len(body.encode('utf-8')) + len(text.encode('utf-8')) + 1 <= 32768, 'snapshot_continuation')
                        body += '\n' + text
                        stamp = next_stamp
                        position += 1
                        continuations += 1
            elif kind == 'AGGRO_BROKER_IDENTITY':
                require(body == 'verified', 'identity_receipt'); evidence[kind] = body
            elif kind == 'AGGRO_BROKER_EXIT':
                require(re.fullmatch('[0-9]{1,3}:[0-9]{1,3}', body), 'exit_receipt')
                status, elapsed = map(int, body.split(':'))
                evidence[kind] = {'status': status, 'elapsedSeconds': elapsed}
            elif kind == 'AGGRO_BROKER_FINISHED':
                require(body == 'bounded', 'finish_receipt'); evidence[kind] = body
            elif kind == 'AGGRO_BROKER_FAIL':
                require(body in ('preflight', 'identity', 'database', 'before', 'broker', 'after'), 'failure_receipt'); evidence[kind] = body
            else:
                raise Refused('unknown_receipt')
        self.save('job-evidence' + ('' if observation == 0 else '-' + str(observation)), {'jobId': self.job, 'evidence': evidence, 'unretainedNonReceiptRows': ignored, 'snapshotContinuationRows': continuations})
        binaries = ['AGGRO_BROKER_BINARY_' + p.removeprefix('/app/') for p in PATHS]
        require(job['status'] == 'succeeded' and set(evidence) == set(binaries) | {'AGGRO_BROKER_BEFORE', 'AGGRO_BROKER_AFTER', 'AGGRO_BROKER_IDENTITY', 'AGGRO_BROKER_EXIT', 'AGGRO_BROKER_FINISHED'}
                and evidence['AGGRO_BROKER_EXIT']['status'] == 0
                and 120 <= evidence['AGGRO_BROKER_EXIT']['elapsedSeconds'] <= 165, 'experiment_incomplete')
        require(order == binaries + ['AGGRO_BROKER_IDENTITY', 'AGGRO_BROKER_BEFORE', 'AGGRO_BROKER_EXIT', 'AGGRO_BROKER_AFTER', 'AGGRO_BROKER_FINISHED'], 'receipt_order')
        before, after = evidence['AGGRO_BROKER_BEFORE'], evidence['AGGRO_BROKER_AFTER']
        require(not before['sourceLive'] and not after['sourceLive'] and after['ownedSessions'] == 0, 'source_not_released')
        old = before['cursor']
        require(after['cursor'] is not None and (old is None or after['cursor']['height'] > old['height'])
                and (old is None or after['cursor']['watch'] == old['watch'])
                and after['failedJobs'] == before['failedJobs'] and after['failedBatches'] == before['failedBatches'], 'ingestion_progress')
        return {'checkpointAdvanced': True, 'objectsVerifiedDelta': after['verified'] - before['verified'],
                'nativeCheckpointAttributionVerified': False, 'fullHistoryComplete': False,
                'tradingEnabled': False, 'billingKnown': False, 'physicalClosureProved': False}

    def execute(self, revision_guard):
        admission(self.root / 'scripts/render-broker-qualification-admission.json', True, self.clock())
        require(sha((self.root / 'backend/baseline/upgrades/provider-recovery-budget-v1.sql').read_bytes()) == UPGRADE, 'upgrade_source_missing')
        require(self.prepare(), 'configuration_not_ready')
        rows = self.d.api('GET', PREFIX + '?limit=100')
        self.check_prior_attempts(rows)
        revision_guard()
        self.unchanged()
        self.issued = self.clock()
        deadline = int(d.timestamp(self.a['expiresAt']).timestamp())
        self.command = make_command(self.root, self.inventory, deadline)
        self.save('job-intent', {'commandSHA256': sha(self.command.encode()), 'deadlineUnix': deadline, 'issuedAt': self.issued.isoformat()})
        try:
            try:
                job = self.d.api('POST', PREFIX, {'startCommand': self.command, 'planId': PLAN})
            except Exception:
                self.reconcile()
                require(self.job is not None, 'create_outcome_unknown_do_not_retry')
            else:
                # Persist the returned syntactically valid ID before further identity checks.
                require(re.fullmatch(r'job-[a-z0-9]{20}', job['id']), 'created_job_id')
                self.job = job['id']
                self.save('job-created', {'jobId': self.job, 'reconciled': False})
                self.shape(job)
            end = self.issued + dt.timedelta(seconds=600)
            mono_end = time.monotonic() + 600
            while self.clock() < end and time.monotonic() < mono_end:
                job = self.shape(self.d.api('GET', PREFIX + '/' + self.job))
                if job['status'] in TERMINAL:
                    break
                self.sleep(5)
            else:
                raise Refused('job_deadline')
            self.save('job-terminal', {'jobId': self.job, 'status': job['status'], 'createdAt': job['createdAt'], 'finishedAt': job.get('finishedAt')})
            for observation in range(3):
                try:
                    result = self.logs(job, observation)
                    break
                except Refused as error:
                    # Only incomplete terminal-success log delivery may flush.
                    # Identity, malformed receipts and actual failed jobs stop.
                    if str(error) != 'experiment_incomplete' or job['status'] != 'succeeded' or observation == 2:
                        raise
                    self.sleep(5)
            self.unchanged()
            self.save('verified', result)
        finally:
            previous = {s: signal.signal(s, signal.SIG_IGN) for s in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)}
            try:
                self.cancel()
            finally:
                for s, handler in previous.items():
                    signal.signal(s, handler)


def cleanup(root):
    # The always() step is independent of current-main, admission expiry and
    # provider/config readiness. It can only reconcile/cancel this exact command.
    intent_path = Path('qualification-receipts/job-intent.json')
    if not intent_path.exists():
        return
    v = read_json(intent_path)
    require(v['source'] == os.environ.get('GITHUB_SHA') and re.fullmatch('[a-f0-9]{40}', v['source']), 'cleanup_source')
    image = v['image'].removeprefix(d.IMAGE + '@')
    require(re.fullmatch(r'sha256:[a-f0-9]{64}', image) and re.fullmatch(r'sha256:[a-f0-9]{64}', v['platform']), 'cleanup_image')
    delivery = d.Delivery(v['source'], image, v['platform'], 'qualification-cleanup-receipts')
    inventory = load_inventory('qualification-release-inputs/runtime-inventory.txt')
    q = Qualification(delivery, {}, inventory, root)
    q.cancel_intent = Path('qualification-receipts/cancel-intent.json')
    q.issued = d.timestamp(v['issuedAt'])
    q.command = make_command(root, inventory, v['deadlineUnix'])
    require(sha(q.command.encode()) == v['commandSHA256'], 'cleanup_command')
    created = Path('qualification-receipts/job-created.json')
    if created.exists():
        q.job = read_json(created)['jobId']
        require(re.fullmatch(r'job-[a-z0-9]{20}', q.job), 'cleanup_job')
    else:
        q.a = read_json(root / 'scripts/render-broker-qualification-admission.json')
        if 'preflightFailureExemption' in q.a:
            rows = q.prior_attempts(q.d.api('GET', PREFIX + '?limit=100'))
            old = [job for job in rows if job['id'] == PREFLIGHT_JOB]
            require(len(old) == 1, 'preflight_cleanup_identity')
            q.verify_preflight_failure(old[0])
        q.reconcile()
        require(q.job is not None, 'create_outcome_unknown_do_not_retry')
    q.cancel()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('mode', choices=('prepare', 'execute', 'cleanup'))
    p.add_argument('--delivery-run')
    args = p.parse_args()
    root = Path(__file__).resolve().parent.parent
    if args.mode == 'cleanup':
        require(os.environ.get('GITHUB_ACTIONS') == 'true' and os.environ.get('GITHUB_REPOSITORY') == d.REPOSITORY
                and os.environ.get('GITHUB_REF') == 'refs/heads/main', 'github_cleanup')
        cleanup(root)
        return
    source = github_context()
    a = admission(root / 'scripts/render-broker-qualification-admission.json', args.mode == 'execute')
    r, image, platform, inventory = release_inputs(args.delivery_run, source, Path('qualification-release-inputs'))
    delivery = d.Delivery(source, image, platform, 'qualification-receipts')
    q = Qualification(delivery, a, inventory, root)
    if args.mode == 'prepare':
        q.prepare()
    else:
        q.execute(lambda: d.current_main(source))


if __name__ == '__main__':
    def interrupted(*_):
        raise KeyboardInterrupt()
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, interrupted)
    try:
        main()
    except (Exception, KeyboardInterrupt):
        # Fixed text only: arbitrary API bodies and local credential values stay private.
        print('broker qualification refused; preserve receipts and reconcile before another attempt', file=sys.stderr)
        sys.exit(1)
