"""Explicit operator recovery. No cursor rewinds, source resets or automatic cutover.

Production enters maintenance while an independent CNPG database replays from
the fresh baseline. Cutover imports that entire database, then atomically
renames databases, retaining the original under an archival name.
"""
import base64
import copy
import hashlib
import json
import re
import subprocess
import tempfile
import time
from urllib.parse import urlsplit, urlunsplit

import resources


def identity(a):
    if not re.fullmatch(r'[a-z][a-z0-9]{2,19}', a.replay_id):
        raise ValueError('REPLAY_ID must be 3–20 lowercase letters/digits, starting with a letter')
    return 'aggro-replay-' + a.replay_id


def quote(value):
    return "'" + value.replace("'", "''") + "'"


def record_hash(record):
    return hashlib.sha256(json.dumps(record, sort_keys=True).encode()).hexdigest()


class Replay:
    def __init__(self, op, a):
        self.op, self.a = op, a
        self.name = identity(a)

    def primary(self, cluster):
        pods = self.op.value(self.op.kc(self.a, 'get', 'pods', '-n', 'postgres', '-l',
            'cnpg.io/cluster=' + cluster + ',cnpg.io/instanceRole=primary', '-o', 'json'))['items']
        if len(pods) != 1:
            raise ValueError('Recovery requires exactly one primary for ' + cluster)
        return pods[0]['metadata']['name']

    def sql_args(self, cluster, database='postgres'):
        return self.op.kc(self.a, 'exec', '-i', '-n', 'postgres', self.primary(cluster), '-c', 'postgres', '--',
            'psql', '-X', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', database, '-At')

    def sql(self, cluster, text, database='postgres'):
        # SQL and exported data travel only on stdin, never argv/logs.
        return self.op.run(self.sql_args(cluster, database), data='SET standard_conforming_strings=on;\n' + text,
                           private=True).stdout.strip()

    def cluster(self, name):
        return self.op.value(self.op.kc(self.a, 'get', 'cluster', name, '-n', 'postgres', '-o', 'json'))

    def load(self, record):
        cm = self.op.value(self.op.kc(self.a, 'get', 'configmap', 'replay-active', '-n', 'postgres', '-o', 'json'))
        state = json.loads(cm['data']['state.json'])
        if state['id'] != self.a.replay_id or state['recordSHA256'] != record_hash(record):
            raise ValueError('Recovery ID or immutable release differs from the recorded recovery')
        if state['sourceUID'] != self.cluster('aggro-pg')['metadata']['uid']:
            raise ValueError('Recovery belongs to a different production database cluster')
        if state['phase'] == 'preparing' and self.a.command == 'replay-status':
            return cm, state
        if state.get('replayUID') != self.cluster(self.name)['metadata']['uid']:
            raise ValueError('Replay cluster was replaced; verification is invalid')
        active_oid = int(self.sql('aggro-pg', "SELECT oid FROM pg_database WHERE datname='aggro';").splitlines()[-1])
        expected_oid = state.get('replacementDatabaseOID') if state['phase'] in ['cutover-awaiting-restore', 'completed'] else state['sourceDatabaseOID']
        # A committed swap whose state write was interrupted is handled only by
        # replay-finish, after checking both archived and replacement OIDs.
        if active_oid != expected_oid and not (self.a.command in ['replay-finish', 'replay-status'] and state['phase'] == 'cutting-over'):
            raise ValueError('Production database identity changed during replay')
        return cm, state

    def save(self, cm, state):
        cm['data']['state.json'] = json.dumps(state, sort_keys=True)
        # resourceVersion is retained: simultaneous operators fail the CAS.
        updated = self.op.run(self.op.kc(self.a, 'replace', '-f', '-', '-o', 'json'), data=json.dumps(cm))
        cm.clear(); cm.update(json.loads(updated.stdout))

    def phase(self, cm, state, allowed, next_phase):
        if state['phase'] not in allowed:
            raise ValueError('Recovery phase is ' + state['phase'] + '; operation refused')
        state['phase'] = next_phase
        self.save(cm, state)

    def stop(self, replay=False):
        if replay:
            targets = [(self.name + '-chain', 'cardano'), (self.name + '-market', 'cardano')]
        else:
            targets = [('api', 'public'), ('chain-indexer', 'cardano'), ('market-indexer', 'cardano')]
        for name, ns in targets:
            self.op.run(self.op.kc(self.a, 'scale', 'deployment/' + name, '-n', ns, '--replicas=0'))
        # Wait for terminated Pods, not just desired replica counts. Old leased
        # workers must be gone before exporting data or permitting a cutover.
        for name, ns in targets:
            self.op.run(self.op.kc(self.a, 'wait', '--for=delete', 'pods', '-n', ns, '-l', 'app=' + name, '--timeout=180s'))
        cluster = self.name if replay else 'aggro-pg'
        self.sql(cluster, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='aggro';")

    def fence(self, cluster, connections=0):
        self.sql(cluster, 'ALTER DATABASE aggro CONNECTION LIMIT ' + str(connections) + ';')

    def assert_stopped(self):
        for name, ns in [('api', 'public'), ('chain-indexer', 'cardano'), ('market-indexer', 'cardano'),
                         (self.name + '-chain', 'cardano'), (self.name + '-market', 'cardano')]:
            d = self.op.value(self.op.kc(self.a, 'get', 'deployment', name, '-n', ns, '-o', 'json'))
            pods = self.op.value(self.op.kc(self.a, 'get', 'pods', '-n', ns, '-l', 'app=' + name, '-o', 'json'))['items']
            if d['spec'].get('replicas', 1) != 0 or pods:
                raise ValueError('Every production/replay writer must be stopped')
        for cluster in ['aggro-pg', self.name]:
            if self.sql(cluster, "SELECT datconnlimit FROM pg_database WHERE datname='aggro';").splitlines()[-1] != '0':
                raise ValueError('Database connection fence missing')
            if self.sql(cluster, "SELECT count(*) FROM pg_stat_activity WHERE datname='aggro';").splitlines()[-1] != '0':
                raise ValueError('Database still has connected writers')

    def schema(self, cluster, record, database='aggro'):
        result = self.sql(cluster, "SELECT id||chr(9)||checksum FROM schema_migrations ORDER BY id;", database)
        installed = dict(line.split('\t', 1) for line in result.splitlines() if '\t' in line)
        if installed != {p.removesuffix('.sql'): h for p, h in record['migrations'].items()}:
            raise ValueError('Replay schema does not match the immutable release')

    def pod(self, command):
        pod = resources.pod(self.a, command, 'postgres' if command == 'migrate' else 'cardano')
        c = pod['containers'][0]
        c['env'] = [{'name': 'DATABASE_SSL_SERVERNAME', 'value': self.name + '-rw.postgres.svc'}]
        c['envFrom'][1]['secretRef']['name'] = self.name + '-' + command
        pod['volumes'][0]['configMap']['name'] = self.name + '-ca'
        return pod

    def workers(self, replicas):
        objects = []
        for command, suffix in [('chain-indexer', 'chain'), ('market-indexer', 'market')]:
            name = self.name + '-' + suffix
            objects.append(resources.obj('Deployment', name, 'cardano', api='apps/v1', spec={
                'replicas': replicas, 'selector': {'matchLabels': {'app': name}},
                'strategy': {'type': 'Recreate'}, 'template': {'metadata': {'labels': {'app': name}},
                'spec': self.pod(command)}}))
        return objects

    def start(self, record):
        source = self.cluster('aggro-pg')
        if source['metadata']['name'] == self.name:
            raise ValueError('Replay must be separate from the production cluster')
        if self.sql('aggro-pg', "SELECT count(*) FROM collections WHERE chain<>'cardano';", 'aggro').splitlines()[-1] != '0':
            raise ValueError('Recovery must be extended/reviewed before preserving another chain')
        existing = self.op.run(self.op.kc(self.a, 'get', 'cluster', self.name, '-n', 'postgres', '--ignore-not-found', '-o', 'name'))
        if existing.stdout.strip(): raise ValueError('Replay cluster already exists; use a fresh REPLAY_ID')
        source_oid, limit = self.sql('aggro-pg', "SELECT oid||'|'||datconnlimit FROM pg_database WHERE datname='aggro';").splitlines()[-1].split('|')
        cm = resources.obj('ConfigMap', 'replay-active', 'postgres', data={'state.json': json.dumps({
            'id': self.a.replay_id, 'phase': 'preparing', 'sourceUID': source['metadata']['uid'],
            'sourceDatabaseOID': int(source_oid), 'connectionLimit': int(limit),
            'recordSHA256': record_hash(record), 'version': self.a.version})})
        previous = self.op.run(self.op.kc(self.a, 'get', 'configmap', 'replay-active', '-n', 'postgres', '--ignore-not-found', '-o', 'json'))
        if previous.stdout.strip():
            old = json.loads(previous.stdout)
            old_state = json.loads(old['data']['state.json'])
            if old_state['phase'] != 'completed':
                raise ValueError('A previous recovery is unfinished; inspect its retained state before starting another')
            history = resources.obj('ConfigMap', 'replay-history-' + old_state['id'], 'postgres', data=old['data'], immutable=True)
            self.op.run(self.op.kc(self.a, 'create', '-f', '-'), data=json.dumps(history))
            cm['metadata']['resourceVersion'] = old['metadata']['resourceVersion']
            self.op.run(self.op.kc(self.a, 'replace', '-f', '-'), data=json.dumps(cm))
        else:
            # Create, never apply: simultaneous operators cannot claim a run.
            self.op.run(self.op.kc(self.a, 'create', '-f', '-'), data=json.dumps(cm))
        self.fence('aggro-pg')
        self.stop()
        spec = copy.deepcopy(next(x['spec'] for x in resources.infrastructure(self.a) if x['kind'] == 'Cluster'))
        spec.pop('plugins')
        spec.pop('serviceAccountTemplate')
        spec['certificates'] = {'serverAltDNSNames': [self.name + '-rw.postgres.svc']}
        fresh = resources.obj('Cluster', self.name, 'postgres', api='postgresql.cnpg.io/v1', spec=spec)
        self.op.run(self.op.kc(self.a, 'create', '-f', '-'), data=json.dumps(fresh))
        self.op.run(self.op.kc(self.a, 'wait', '--for=condition=Ready', 'cluster/' + self.name, '-n', 'postgres', '--timeout=1200s'))
        ca = self.op.value(self.op.kc(self.a, 'get', 'secret', self.name + '-ca', '-n', 'postgres', '-o', 'json'))
        cert = base64.b64decode(ca['data']['ca.crt'], validate=True).decode()
        private, public = [], []
        provider_secret = self.op.value(self.op.kc(self.a, 'get', 'secret', 'backend-chain-indexer', '-n', 'cardano', '-o', 'json'))
        provider = {k: base64.b64decode(v, validate=True).decode() for k, v in provider_secret['data'].items() if k != 'DATABASE_URL'}
        for command, ns in [('migrate', 'postgres'), ('chain-indexer', 'cardano'), ('market-indexer', 'cardano')]:
            original = 'backend-migrator' if command == 'migrate' else 'backend-' + command
            secret = self.op.value(self.op.kc(self.a, 'get', 'secret', original, '-n', ns, '-o', 'json'))
            data = {k: base64.b64decode(v, validate=True).decode() for k, v in secret['data'].items()}
            if command == 'migrate': data = {**provider, **data}
            uri = urlsplit(data['DATABASE_URL'])
            if uri.path != '/aggro' or not uri.username or not uri.password or uri.query or uri.fragment:
                raise ValueError('Unexpected source database credential format')
            data['DATABASE_URL'] = urlunsplit((uri.scheme, uri.netloc.rsplit('@', 1)[0] + '@' + self.name + '-rw.postgres.svc:5432', '/aggro', '', ''))
            private.append(resources.obj('Secret', self.name + '-' + command, ns, stringData=data))
        for ns in ['postgres', 'cardano']:
            public.append(resources.obj('ConfigMap', self.name + '-ca', ns, data={'ca.crt': cert}))
        self.op.apply(self.a, private, private=True)
        self.op.apply(self.a, public)
        name = self.name + '-migrate'
        pod = self.pod('migrate'); pod['restartPolicy'] = 'Never'
        self.op.apply(self.a, [resources.obj('Job', name, 'postgres', api='batch/v1', spec={
            'backoffLimit': 0, 'activeDeadlineSeconds': 600, 'template': {'spec': pod}})])
        self.op.wait_job(self.a, name)
        self.schema(self.name, record)
        cm = self.op.value(self.op.kc(self.a, 'get', 'configmap', 'replay-active', '-n', 'postgres', '-o', 'json'))
        state = json.loads(cm['data']['state.json'])
        state.update(phase='running', replayUID=self.cluster(self.name)['metadata']['uid'])
        self.save(cm, state)
        self.op.apply(self.a, self.workers(1))
        print('Isolated replay started; production remains fenced in maintenance. No original data was deleted.')

    def check_job(self, slot):
        name = self.name + '-check-' + str(int(time.time()))
        pod = self.pod('migrate'); pod['restartPolicy'] = 'Never'
        # Existing migrator credentials are read-only in effect for this command;
        # no public endpoint accepts a replay slot or administrative operation.
        pod['containers'][0]['args'] = ['replay-check', str(slot)]
        self.op.apply(self.a, [resources.obj('Job', name, 'postgres', api='batch/v1', spec={
            'backoffLimit': 0, 'activeDeadlineSeconds': 360, 'template': {'spec': pod}})])
        self.op.wait_job(self.a, name)
        result = self.op.run(self.op.kc(self.a, 'logs', 'job/' + name, '-n', 'postgres')).stdout
        proof = json.loads(result)
        if proof.get('coverageSlot') != slot or not re.fullmatch(r'[a-f0-9]{64}', proof.get('chainHash', '')):
            raise ValueError('Invalid replay verification result')
        return proof

    def verify(self, cm, state, record):
        if not str(self.a.replay_slot).isdigit() or int(self.a.replay_slot) < 1:
            raise ValueError('REPLAY_SLOT must be an operator-reviewed positive minimum coverage slot')
        self.phase(cm, state, ['running', 'paused'], 'verifying')
        try:
            self.stop(True)
            self.fence(self.name)
            self.assert_stopped()
            self.schema(self.name, record)
            self.fence(self.name, 1)
            proof = self.check_job(int(self.a.replay_slot))
        except BaseException:
            self.fence(self.name)
            state['phase'] = 'paused'; self.save(cm, state)
            raise
        self.fence(self.name)
        state.update(phase='verified', proof=proof, verifiedAt=int(time.time()))
        self.save(cm, state)
        print(json.dumps(proof, sort_keys=True))
        print('Replay verified and remains stopped. Cutover requires the separate replay-cutover command.')

    def stream(self, args, stdin=None, stdout=None):
        with tempfile.TemporaryFile() as errors:
            result = subprocess.run(args, stdin=stdin, stdout=stdout, stderr=errors, cwd=self.op.ROOT)
        if result.returncode:
            raise RuntimeError('Recovery transfer failed; databases retained, private output withheld')

    def preserve_owner_data(self):
        # Key-range pages bound memory independently of the catalog size. Source
        # is fenced; merge all owner records/media/receipts in one target tx.
        with tempfile.TemporaryFile(mode='w+') as script:
            script.write("SET standard_conforming_strings=on; BEGIN;\n")
            for table, key, where in [('collections', 'policy_id', '(cms_revision>0 OR title_owner_set OR media_owner_set)'),
                                      ('media', 'id', 'true'), ('signed_write_receipts', 'id', 'true')]:
                last = ''
                while True:
                    select = "to_jsonb(t)" if table != 'collections' else "jsonb_build_object('chain',chain,'policy_id',policy_id,'title',title,'description',description,'logo',logo,'banner',banner,'socials',socials,'title_owner_set',title_owner_set,'media_owner_set',media_owner_set,'cms_revision',cms_revision)"
                    text = self.sql('aggro-pg', f"SELECT {select} FROM {table} t WHERE {where} AND {key}>{quote(last)} ORDER BY {key} LIMIT 500;", 'aggro')
                    rows = [json.loads(line) for line in text.splitlines() if line.startswith('{')]
                    if not rows: break
                    for row in rows:
                        script.write(owner_merge_sql(table, row) + '\n')
                    last = rows[-1][key]
            script.write('COMMIT;\n'); script.flush(); script.seek(0)
            self.stream(self.sql_args(self.name, 'aggro'), stdin=script, stdout=subprocess.DEVNULL)

    def reauthenticate(self, state):
        # Import/restore can be long. Recheck immediately at each publication
        # boundary, not merely before the transfer started.
        try:
            self.fence(self.name, 1)
            proof = self.check_job(state['proof']['coverageSlot'])
            if (proof['chainSlot'], proof['chainHash']) != (state['proof']['chainSlot'], state['proof']['chainHash']):
                raise ValueError('Frozen replay point changed after verification')
            return proof
        finally:
            self.fence(self.name)

    def cutover(self, cm, state, record):
        self.phase(cm, state, ['verified'], 'cutting-over')
        self.assert_stopped()
        self.schema('aggro-pg', record)
        self.schema(self.name, record)
        self.preserve_owner_data()
        # Reauthenticate the frozen checkpoint immediately before publication;
        # an earlier proof does not survive a subsequent upstream fork.
        state['proof'] = self.reauthenticate(state)
        size = int(self.sql(self.name, "SELECT pg_database_size('aggro');").splitlines()[-1])
        available = self.op.run(self.op.kc(self.a, 'exec', '-n', 'postgres', self.primary('aggro-pg'), '-c', 'postgres', '--',
            'df', '-Pk', '/var/lib/postgresql/data')).stdout.splitlines()[-1].split()[3]
        if int(available) * 1024 < size * 1.25 + 2 * 1024**3:
            raise ValueError('Insufficient primary disk headroom to retain both databases during import')
        staging = 'aggro_replay_' + self.a.replay_id
        archive = 'aggro_archive_' + self.a.replay_id
        # Neither source nor replay is overwritten. A failed import is retained
        # for inspection and the original remains fenced, never half-published.
        self.sql('aggro-pg', f'CREATE DATABASE {staging} OWNER aggro_migrator TEMPLATE template0 CONNECTION LIMIT 0;')
        with tempfile.TemporaryFile() as dump:
            self.stream(self.op.kc(self.a, 'exec', '-n', 'postgres', self.primary(self.name), '-c', 'postgres', '--',
                'pg_dump', '-U', 'postgres', '-d', 'aggro', '--format=custom'), stdout=dump)
            dump.seek(0)
            self.stream(self.op.kc(self.a, 'exec', '-i', '-n', 'postgres', self.primary('aggro-pg'), '-c', 'postgres', '--',
                'pg_restore', '-U', 'postgres', '-d', staging, '--exit-on-error', '--single-transaction'), stdin=dump, stdout=subprocess.DEVNULL)
        self.schema('aggro-pg', record, staging)
        tables = self.sql(self.name, "SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename;", 'aggro').splitlines()
        for table in tables:
            if table == 'SET': continue
            if not re.fullmatch(r'[a-z_]+', table): raise ValueError('Unexpected table identity')
            before = self.sql(self.name, f'SELECT count(*) FROM {table};', 'aggro').splitlines()[-1]
            after = self.sql('aggro-pg', f'SELECT count(*) FROM {table};', staging).splitlines()[-1]
            if before != after: raise ValueError('Replay import row-count mismatch in ' + table)
        source_oid = int(self.sql('aggro-pg', "SELECT oid FROM pg_database WHERE datname='aggro';").splitlines()[-1])
        staged_oid = int(self.sql('aggro-pg', f"SELECT oid FROM pg_database WHERE datname={quote(staging)};").splitlines()[-1])
        state.update(sourceDatabaseOID=source_oid, replacementDatabaseOID=staged_oid, archive=archive)
        self.save(cm, state)
        self.reauthenticate(state)
        self.sql('aggro-pg', "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='aggro';")
        self.sql('aggro-pg', swap_sql(staging, archive, source_oid, staged_oid))
        state['phase'] = 'cutover-awaiting-restore'; self.save(cm, state)
        self.finish(cm, state)

    def finish(self, cm, state):
        if state['phase'] == 'cutting-over' and state.get('replacementDatabaseOID'):
            archived = int(self.sql('aggro-pg', f"SELECT oid FROM pg_database WHERE datname={quote(state['archive'])};").splitlines()[-1])
            actual = int(self.sql('aggro-pg', "SELECT oid FROM pg_database WHERE datname='aggro';").splitlines()[-1])
            if archived != state['sourceDatabaseOID'] or actual != state['replacementDatabaseOID']:
                raise ValueError('Atomic swap has not committed; original database remains preserved')
            state['phase'] = 'cutover-awaiting-restore'; self.save(cm, state)
        if state['phase'] != 'cutover-awaiting-restore':
            raise ValueError('Finish requires a committed cutover awaiting fresh restore proof')
        actual = int(self.sql('aggro-pg', "SELECT oid FROM pg_database WHERE datname='aggro';").splitlines()[-1])
        if actual != state['replacementDatabaseOID']:
            raise ValueError('Replacement database identity changed')
        self.op.restore_check(self.a)
        self.reauthenticate(state)
        self.sql('aggro-pg', 'ALTER DATABASE aggro CONNECTION LIMIT ' + str(state['connectionLimit']) + ';')
        self.op.apply(self.a, resources.applications(self.a))
        for name, ns in [('api', 'public'), ('chain-indexer', 'cardano'), ('market-indexer', 'cardano')]:
            self.op.run(self.op.kc(self.a, 'rollout', 'status', 'deployment/' + name, '-n', ns, '--timeout=600s'))
        self.op.wait_public_api(self.a)
        state['phase'] = 'completed'; self.save(cm, state)
        print('Verified replay is serving. Original database retained as ' + state['archive'] + '; replay cluster retained.')


def owner_merge_sql(table, row):
    payload = quote(json.dumps(row, separators=(',', ':')))
    if table == 'collections':
        body = {'titleOwnerSet': row['title_owner_set'], 'mediaOwnerSet': row['media_owner_set']}
        if row['title_owner_set']:
            body.update({k: row[k] for k in ['title', 'description', 'socials']})
        if row['media_owner_set']:
            body.update({k: row[k] for k in ['logo', 'banner']})
        row = dict(row, body=body)
        payload = quote(json.dumps(row, separators=(',', ':')))
        # No ownership, royalty, cursor, supply or book field crosses databases.
        fields = ['title', 'description', 'logo', 'banner', 'socials', 'title_owner_set', 'media_owner_set', 'cms_revision']
        cols = ','.join(['chain', 'policy_id', *fields, 'body'])
        updates = ','.join(f'{f}=CASE WHEN EXCLUDED.title_owner_set THEN EXCLUDED.{f} ELSE collections.{f} END' for f in ['title', 'description', 'socials'])
        updates += ',' + ','.join(f'{f}=CASE WHEN EXCLUDED.media_owner_set THEN EXCLUDED.{f} ELSE collections.{f} END' for f in ['logo', 'banner'])
        updates += ',title_owner_set=EXCLUDED.title_owner_set,media_owner_set=EXCLUDED.media_owner_set,cms_revision=EXCLUDED.cms_revision,body=collections.body||EXCLUDED.body'
        return f'INSERT INTO collections({cols}) SELECT {cols} FROM jsonb_populate_record(NULL::collections,{payload}::jsonb) ON CONFLICT(chain,policy_id) DO UPDATE SET {updates};'
    if table not in ['media', 'signed_write_receipts']:
        raise ValueError('Unsupported preserved table')
    return f'INSERT INTO {table} SELECT * FROM jsonb_populate_record(NULL::{table},{payload}::jsonb) ON CONFLICT(id) DO NOTHING;'


def swap_sql(staging, archive, source_oid, staged_oid):
    if not re.fullmatch(r'aggro_replay_[a-z][a-z0-9]{2,19}', staging) or not re.fullmatch(r'aggro_archive_[a-z][a-z0-9]{2,19}', archive):
        raise ValueError('Invalid archival database identity')
    return f"""BEGIN;
SELECT pg_advisory_xact_lock(714903519);
DO $$ BEGIN
 IF (SELECT oid FROM pg_database WHERE datname='aggro') IS DISTINCT FROM {int(source_oid)}::oid
 OR (SELECT oid FROM pg_database WHERE datname='{staging}') IS DISTINCT FROM {int(staged_oid)}::oid
 OR EXISTS(SELECT FROM pg_database WHERE datname='{archive}')
 THEN RAISE EXCEPTION 'Database identities changed'; END IF;
END $$;
ALTER DATABASE aggro RENAME TO {archive};
ALTER DATABASE {staging} RENAME TO aggro;
COMMIT;"""


def guard(op, a):
    result = op.run(op.kc(a, 'get', 'configmap', 'replay-active', '-n', 'postgres', '--ignore-not-found', '-o', 'json'))
    if result.stdout.strip():
        state = json.loads(json.loads(result.stdout)['data']['state.json'])
        if state['phase'] != 'completed':
            raise ValueError('Production is fenced for recovery ' + state['id'] + '; use replay commands, not normal rollout/secrets')


def execute(op, a, record):
    if 'replay-check' not in record.get('operatorCommands', []):
        raise ValueError('This image release predates replay-check; publish/select a recovery-capable release')
    recovery = Replay(op, a)
    if a.command == 'replay-start':
        op.schema_compatible(a, record)
        op.require_restore(a)
        recovery.start(record)
        return
    cm, state = recovery.load(record)
    if a.command == 'replay-status':
        if state['phase'] != 'preparing':
            query = """SELECT jsonb_build_object(
                'chainSlot',(SELECT max(slot) FROM block_cursors),
                'collections',(SELECT count(*) FROM collections),
                'catalogIncomplete',(SELECT count(*) FROM collections WHERE assets_complete IS DISTINCT FROM true),
                'assets',(SELECT count(*) FROM assets),
                'pendingJobs',(SELECT count(*) FROM indexer_jobs WHERE finished_at IS NULL),
                'unresolvedFailures',(SELECT count(*) FROM index_sync_failures WHERE resolved_at IS NULL),
                'marketFloor',(SELECT min(LEAST(COALESCE((body->>'createdSlot')::bigint,0),COALESCE((body->>'spentSlot')::bigint,0))) FROM discover_addresses));"""
            state['observedProgress'] = json.loads(recovery.sql(recovery.name, query, 'aggro').splitlines()[-1])
        print(json.dumps(state, indent=2, sort_keys=True))
    elif a.command == 'replay-verify':
        recovery.verify(cm, state, record)
    elif a.command == 'replay-resume':
        recovery.phase(cm, state, ['paused', 'verified'], 'running')
        state.pop('proof', None); recovery.save(cm, state)
        recovery.fence(recovery.name, -1)
        op.apply(a, recovery.workers(1))
    elif a.command == 'replay-cutover':
        recovery.cutover(cm, state, record)
    elif a.command == 'replay-finish':
        recovery.finish(cm, state)
